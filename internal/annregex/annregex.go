// Package annregex runs the announcements checks that need sb's own Rust
// crates (announcements contract v1): how a pattern component is read
// ("Patterns" and "Limits": plain, a regex that compiles, or a regex that
// doesn't, ANN-C030 to ANN-C032), and the Markdown problems of a message
// (ANN-E020 HTML, ANN-E021 an undefined reference link).
//
// The answers come from sb's own code over the crates and features sb
// uses (Rust's regex 1.13.1 and regex-syntax 0.8.11; pulldown-cmark 0.13.6
// and anstyle-parse 1.0.0), compiled to WebAssembly (annregex.wasm, built
// from wasm-build/; see wasm-build/PROVENANCE.md) and run with wazero.
//
// Starting is cheap (about 45 ms) and the first calls are interpreted
// (about half a millisecond for a short message or a name, up to 30 ms for
// a big regex): an announcements file has few regex components and short
// messages. A Checker that has served interpretFor calls, or is given a
// message longer than interpretBytes, compiles the module to native code,
// which costs about 0.4 s once and makes each later call five to forty
// times faster, so a file with many components or long messages stays fast
// too. BenchmarkStartup, BenchmarkClassify and BenchmarkMessageProblems
// measure both.
package annregex

import (
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

//go:embed annregex.wasm
var moduleBytes []byte

// Kind says how a component is read.
type Kind uint8

const (
	// Plain is a component that regex-syntax, Unicode off, parses to a
	// literal of its own bytes: a name, joined to the path as it is.
	Plain Kind = iota
	// Regex is any other component, whether or not it compiles.
	Regex
)

func (k Kind) String() string {
	switch k {
	case Plain:
		return "plain"
	case Regex:
		return "regex"
	}
	return fmt.Sprintf("Kind(%d)", uint8(k))
}

// The problem codes a regex component can have.
const (
	CodeRegexInvalid = "ANN-C030"
	CodeRegexTooBig  = "ANN-C031"
	CodeRegexTooDeep = "ANN-C032"
)

// MaxComponentBytes is the longest component Classify accepts: the contract's
// 4,096-byte value limit. Callers check the 255-byte component limit
// (ANN-C027) first, as sb does, so a longer component is a caller error.
const MaxComponentBytes = 4096

// memoryLimitPages bounds the module's linear memory, in 64 KiB pages, to
// 256 MiB. The module starts at 23 pages (its 1 MiB stack and static data,
// mostly Unicode tables). A component takes it to 28 pages at most, since
// regex's own 64 KiB size limit stops a big compile early. A message takes
// what pulldown-cmark's event tree needs, about one node per byte: the
// Markdown vectors stay under 32 pages, and the worst messages measured, of
// MaxMessageBytes (1.5 MiB of ">", "[", "<", "a\n" or "$"), take 3,133
// pages, 196 MiB, while it doubles the tree's capacity; 1 MiB takes 2,096.
// A call past the limit traps and returns an error.
const memoryLimitPages = 4096

// keepPages is the most memory, in pages, an instance may hold after a
// call and still serve the next: WebAssembly memory never shrinks, so an
// instance that grew past it for a huge message is dropped, freeing the
// memory, and the next call starts a fresh one.
const keepPages = 128

// interpretFor is how many calls a Checker interprets before it compiles
// the module to native code.
const interpretFor = 8

// interpretBytes is the longest input a Checker interprets: a longer one
// compiles the module first. Interpreting a message takes about 0.5 to 20
// microseconds a byte, so past 16 KiB the third of a second compiling costs
// is the cheaper way (a 1 MiB message can take 20 s interpreted, under a
// second compiled).
const interpretBytes = 16 << 10

// Result is a component's classification.
type Result struct {
	Kind Kind
	// Code is "" for a plain component or a regex that compiles, else
	// CodeRegexInvalid, CodeRegexTooBig or CodeRegexTooDeep.
	Code string
	// Detail is sb's reason when Code is set, else "". It is one line,
	// except where sb's is not: a regex that parses but whose printed form
	// doesn't, such as (?u)\w, gets regex's multi-line error, which quotes
	// the printed pattern.
	Detail string
}

// Result codes of the module's annregex_classify (wasm-build/src/lib.rs).
const (
	resultPlain   = 0
	resultRegex   = 1
	resultInvalid = 30
	resultTooBig  = 31
	resultTooDeep = 32
	resultNotUTF8 = 255
)

// The problem codes a message's Markdown can have.
const (
	CodeMessageHTML          = "ANN-E020"
	CodeMessageUndefinedLink = "ANN-E021"
)

// MaxMessageBytes is the longest message MessageProblems accepts: the
// longest a file within the contract's 1 MiB limit (ANN-F005) can hold. A
// message is longest when written in double quotes as \L or \P escapes,
// each two bytes that YAML decodes to U+2028 or U+2029, three bytes in
// UTF-8: no escape grows more, so the message is under 1.5 MiB.
const MaxMessageBytes = 3 << 19

// MessageProblem is one Markdown problem of a message.
type MessageProblem struct {
	// Code is CodeMessageHTML or CodeMessageUndefinedLink.
	Code string
	// Detail is sb's wording of the problem, unescaped: for HTML
	// "`message` has HTML, which sb shows as text: '<b>'", for a link
	// "`message` links to '[guide]', which it doesn't define".
	Detail string
	// Subject is what Detail quotes: the HTML's first line, trimmed and
	// cut to 40 characters (with "…" when cut), or the link's label as
	// pulldown-cmark gives it: case kept, outer ASCII whitespace trimmed and
	// inner runs of it, line breaks included, made one space.
	Subject string
}

// Problem codes in the output of the module's annregex_markdown, and its
// result for input that isn't UTF-8.
const (
	markdownHTML          = 20
	markdownUndefinedLink = 21
	markdownNotUTF8       = 1<<32 - 1
)

// Checker runs the module, one instance at a time. Its methods are safe for
// concurrent use; calls are serialised.
type Checker struct {
	mu           sync.Mutex
	interpretFor int
	calls        int
	engine       *engine
	closed       bool
	// compile prepares the module for native code: newEngine, but for a
	// test's injected failure.
	compile func(context.Context) (*engine, error)
}

// engine is the module compiled for one wazero runtime, and at most one
// instance of it.
type engine struct {
	native   bool
	runtime  wazero.Runtime
	compiled wazero.CompiledModule
	inst     *instance
}

type instance struct {
	module                                           api.Module
	alloc, free, classify, markdown, output, outSize api.Function
}

// NewChecker prepares the module for the interpreter. Close releases it.
func NewChecker(ctx context.Context) (*Checker, error) {
	return newChecker(ctx, interpretFor)
}

// newChecker returns a Checker that interprets its first interpretFor calls
// (all of them when negative) and compiles the module for the rest.
func newChecker(ctx context.Context, interpretFor int) (*Checker, error) {
	c := &Checker{interpretFor: interpretFor, compile: func(ctx context.Context) (*engine, error) { return newEngine(ctx, true) }}
	engine, err := newEngine(ctx, interpretFor == 0)
	if err != nil {
		return nil, err
	}
	c.engine = engine
	return c, nil
}

// nativeCompiler reports whether wazero compiles to native code here; it
// interprets on other architectures whichever runtime is asked for.
func nativeCompiler() bool {
	return runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64"
}

// compilationCache, when set, is shared by every runtime newEngine makes, so
// each engine compiles the module once for all of them. The package's tests
// set it, since they make many Checkers; a process compiles the module at
// most once for each engine without it.
var compilationCache wazero.CompilationCache

func newEngine(ctx context.Context, native bool) (*engine, error) {
	config := wazero.NewRuntimeConfigInterpreter()
	if native {
		config = wazero.NewRuntimeConfig()
	}
	if compilationCache != nil {
		config = config.WithCompilationCache(compilationCache)
	}
	// A call stops when its context is done: the instance is closed, and
	// the next call starts a fresh one.
	rt := wazero.NewRuntimeWithConfig(ctx, config.WithMemoryLimitPages(memoryLimitPages).WithCloseOnContextDone(true))
	compiled, err := rt.CompileModule(ctx, moduleBytes)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("annregex: compile module: %w", err), rt.Close(ctx))
	}
	return &engine{native: native, runtime: rt, compiled: compiled}, nil
}

// Close releases the module and its instance.
func (c *Checker) Close(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	engine := c.engine
	c.engine = nil
	return engine.runtime.Close(ctx)
}

// Classify classifies component. An error means the module couldn't answer
// (a caller error such as an over-long or non-UTF-8 component, or a fault in
// the module), never that the component is invalid.
func (c *Checker) Classify(ctx context.Context, component string) (Result, error) {
	if len(component) > MaxComponentBytes {
		return Result{}, fmt.Errorf("annregex: component is %d bytes, more than %d", len(component), MaxComponentBytes)
	}
	if !utf8.ValidString(component) {
		return Result{}, errors.New("annregex: component isn't UTF-8")
	}
	var result Result
	err := c.run(ctx, len(component), func(inst *instance) error {
		code, detail, err := inst.invoke(ctx, inst.classify, component)
		if err != nil {
			return fmt.Errorf("annregex: classify: %w", err)
		}
		result, err = classified(code, string(detail))
		return err
	})
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

func classified(code uint32, detail string) (Result, error) {
	switch code {
	case resultPlain:
		return Result{Kind: Plain}, nil
	case resultRegex:
		return Result{Kind: Regex}, nil
	case resultInvalid:
		return Result{Kind: Regex, Code: CodeRegexInvalid, Detail: detail}, nil
	case resultTooBig:
		return Result{Kind: Regex, Code: CodeRegexTooBig, Detail: detail}, nil
	case resultTooDeep:
		return Result{Kind: Regex, Code: CodeRegexTooDeep, Detail: detail}, nil
	case resultNotUTF8:
		return Result{}, errors.New("annregex: module rejected the component as not UTF-8")
	}
	return Result{}, fmt.Errorf("annregex: unknown result code %d", code)
}

// MessageProblems gives the Markdown problems sb finds in message, in the
// order sb reports them: after sanitising it as sb's terminal display does,
// one CodeMessageHTML per HTML block and per piece of inline HTML, and one
// CodeMessageUndefinedLink per full or collapsed reference link or image
// ([text][label], [label][], ![alt][label]) whose label the message
// doesn't define. An error means the module couldn't answer (a message
// over MaxMessageBytes or not UTF-8, or a fault in the module).
func (c *Checker) MessageProblems(ctx context.Context, message string) ([]MessageProblem, error) {
	if len(message) > MaxMessageBytes {
		return nil, fmt.Errorf("annregex: message is %d bytes, more than %d", len(message), MaxMessageBytes)
	}
	if !utf8.ValidString(message) {
		return nil, errors.New("annregex: message isn't UTF-8")
	}
	var problems []MessageProblem
	err := c.run(ctx, len(message), func(inst *instance) error {
		count, output, err := inst.invoke(ctx, inst.markdown, message)
		if err != nil {
			return fmt.Errorf("annregex: markdown: %w", err)
		}
		problems, err = messageProblems(count, output)
		return err
	})
	if err != nil {
		return nil, err
	}
	return problems, nil
}

// messageProblems decodes annregex_markdown's output (wasm-build/src/lib.rs):
// per problem its code byte, then its subject's length (u32, little-endian)
// and bytes.
func messageProblems(count uint32, output []byte) ([]MessageProblem, error) {
	if count == markdownNotUTF8 {
		return nil, errors.New("annregex: module rejected the message as not UTF-8")
	}
	// Each problem takes at least five bytes of output.
	if uint64(count) > uint64(len(output))/5 {
		return nil, fmt.Errorf("annregex: %d problems in %d bytes of output", count, len(output))
	}
	problems := make([]MessageProblem, 0, count)
	for range count {
		if len(output) < 5 {
			return nil, errors.New("annregex: markdown output ends early")
		}
		code, size := output[0], binary.LittleEndian.Uint32(output[1:5])
		output = output[5:]
		if uint64(size) > uint64(len(output)) {
			return nil, errors.New("annregex: markdown output ends early")
		}
		subject := string(output[:size])
		output = output[size:]
		switch code {
		case markdownHTML:
			problems = append(problems, MessageProblem{
				Code:    CodeMessageHTML,
				Detail:  "`message` has HTML, which sb shows as text: '" + subject + "'",
				Subject: subject,
			})
		case markdownUndefinedLink:
			problems = append(problems, MessageProblem{
				Code:    CodeMessageUndefinedLink,
				Detail:  "`message` links to '[" + subject + "]', which it doesn't define",
				Subject: subject,
			})
		default:
			return nil, fmt.Errorf("annregex: unknown markdown problem code %d", code)
		}
	}
	if len(output) > 0 {
		return nil, fmt.Errorf("annregex: %d bytes after the last markdown problem", len(output))
	}
	return problems, nil
}

// run calls call with the instance, under the lock, compiling the module
// first once the Checker has interpreted interpretFor calls or for an input
// of more than interpretBytes.
func (c *Checker) run(ctx context.Context, size int, call func(*instance) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("annregex: checker is closed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	compile := c.calls >= c.interpretFor || size > interpretBytes
	if !c.engine.native && c.interpretFor >= 0 && compile && nativeCompiler() {
		// Compiling only makes calls faster: when it fails, the interpreter
		// goes on answering, and compiling isn't tried again.
		if native, err := c.compile(ctx); err != nil {
			if ctx.Err() != nil {
				// The caller gave up; that says nothing of compiling.
				return err
			}
			c.interpretFor = -1
		} else {
			interpreted := c.engine
			c.engine = native
			if err := interpreted.runtime.Close(ctx); err != nil {
				return fmt.Errorf("annregex: close interpreter: %w", err)
			}
		}
	}
	c.calls++
	return c.engine.run(ctx, call)
}

func (e *engine) run(ctx context.Context, call func(*instance) error) error {
	if e.inst == nil {
		inst, err := e.instantiate(ctx)
		if err != nil {
			return err
		}
		e.inst = inst
	}
	if err := call(e.inst); err != nil {
		// A trap (a panic, or memory past the limit) can leave the
		// instance's heap inconsistent, and an answer the caller can't
		// read means the same: drop it, so the next call starts from a
		// fresh one.
		inst := e.inst
		e.inst = nil
		return errors.Join(err, inst.module.Close(ctx))
	}
	if e.inst.module.Memory().Size() > keepPages*65536 {
		inst := e.inst
		e.inst = nil
		if err := inst.module.Close(ctx); err != nil {
			return fmt.Errorf("annregex: release a grown instance: %w", err)
		}
	}
	return nil
}

func (e *engine) instantiate(ctx context.Context) (*instance, error) {
	// An empty name lets a fresh instance replace a dropped one.
	module, err := e.runtime.InstantiateModule(ctx, e.compiled, wazero.NewModuleConfig().WithName(""))
	if err != nil {
		return nil, fmt.Errorf("annregex: instantiate module: %w", err)
	}
	inst := &instance{
		module:   module,
		alloc:    module.ExportedFunction("annregex_alloc"),
		free:     module.ExportedFunction("annregex_free"),
		classify: module.ExportedFunction("annregex_classify"),
		markdown: module.ExportedFunction("annregex_markdown"),
		output:   module.ExportedFunction("annregex_output_ptr"),
		outSize:  module.ExportedFunction("annregex_output_len"),
	}
	if inst.alloc == nil || inst.free == nil || inst.classify == nil || inst.markdown == nil ||
		inst.output == nil || inst.outSize == nil {
		return nil, errors.Join(errors.New("annregex: module lacks an export"), module.Close(ctx))
	}
	return inst, nil
}

// invoke passes input to fn and returns its result and a copy of its output.
func (inst *instance) invoke(ctx context.Context, fn api.Function, input string) (uint32, []byte, error) {
	size := uint64(len(input))
	var ptr uint64
	if size > 0 {
		out, err := inst.alloc.Call(ctx, size)
		if err != nil {
			return 0, nil, fmt.Errorf("alloc: %w", err)
		}
		ptr = out[0]
		if ptr == 0 || !inst.module.Memory().WriteString(uint32(ptr), input) {
			return 0, nil, errors.New("alloc gave no usable buffer")
		}
	}
	out, err := fn.Call(ctx, ptr, size)
	if err != nil {
		return 0, nil, err
	}
	result := uint32(out[0])
	output, err := inst.readOutput(ctx)
	if err != nil {
		return 0, nil, err
	}
	if size > 0 {
		if _, err := inst.free.Call(ctx, ptr, size); err != nil {
			return 0, nil, fmt.Errorf("free: %w", err)
		}
	}
	return result, output, nil
}

func (inst *instance) readOutput(ctx context.Context) ([]byte, error) {
	ptr, err := inst.output.Call(ctx)
	if err != nil {
		return nil, fmt.Errorf("output pointer: %w", err)
	}
	size, err := inst.outSize.Call(ctx)
	if err != nil {
		return nil, fmt.Errorf("output length: %w", err)
	}
	if size[0] == 0 {
		return nil, nil
	}
	bytes, ok := inst.module.Memory().Read(uint32(ptr[0]), uint32(size[0]))
	if !ok {
		return nil, errors.New("output is outside the module's memory")
	}
	// Read's bytes are the module's memory, which the next call reuses.
	return slices.Clone(bytes), nil
}

var shared struct {
	once    sync.Once
	checker *Checker
	err     error
}

// sharedChecker is the process-wide Checker, made on first use and kept
// for the life of the process.
func sharedChecker() (*Checker, error) {
	shared.once.Do(func() {
		shared.checker, shared.err = NewChecker(context.Background())
	})
	return shared.checker, shared.err
}

// Classify classifies component with a process-wide Checker. It is safe for
// concurrent use.
func Classify(ctx context.Context, component string) (Result, error) {
	checker, err := sharedChecker()
	if err != nil {
		return Result{}, err
	}
	return checker.Classify(ctx, component)
}

// MessageProblems gives message's Markdown problems (see
// Checker.MessageProblems) with a process-wide Checker. It is safe for
// concurrent use.
func MessageProblems(ctx context.Context, message string) ([]MessageProblem, error) {
	checker, err := sharedChecker()
	if err != nil {
		return nil, err
	}
	return checker.MessageProblems(ctx, message)
}
