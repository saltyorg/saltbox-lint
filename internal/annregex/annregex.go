// Package annregex classifies one component of an announcements pattern the
// way sb does (announcements contract v1, "Patterns" and "Limits"): plain, a
// regex that compiles, or a regex that doesn't (ANN-C030 to ANN-C032).
//
// The answer comes from sb's own code over Rust's regex 1.13.1 and
// regex-syntax 0.8.11, with sb's features, compiled to WebAssembly
// (annregex.wasm, built from wasm-build/; see wasm-build/PROVENANCE.md) and
// run with wazero.
//
// Starting is cheap (about 40 ms) and the first calls are interpreted (about
// 1 to 30 ms each): an announcements file has few regex components. A
// Checker that has served interpretFor calls compiles the module to native
// code, which costs about a third of a second once and makes each later call
// twenty to forty times faster, so a file with many components stays fast
// too. BenchmarkStartup and BenchmarkClassify measure both.
package annregex

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"runtime"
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
// 16 MiB. The module starts at 22 pages (its 1 MiB stack and static data,
// mostly Unicode tables); the test vectors take it to 26 or 27, since
// regex's own 64 KiB size limit stops a big compile early. A call past the
// limit traps and returns an error.
const memoryLimitPages = 256

// interpretFor is how many calls a Checker interprets before it compiles
// the module to native code.
const interpretFor = 8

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

// Checker classifies components with one instance of the module at a time.
// Its methods are safe for concurrent use; calls are serialised.
type Checker struct {
	mu           sync.Mutex
	interpretFor int
	calls        int
	engine       *engine
	closed       bool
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
	module                                    api.Module
	alloc, free, classify, detail, detailSize api.Function
}

// NewChecker prepares the module for the interpreter. Close releases it.
func NewChecker(ctx context.Context) (*Checker, error) {
	return newChecker(ctx, interpretFor)
}

// newChecker returns a Checker that interprets its first interpretFor calls
// (all of them when negative) and compiles the module for the rest.
func newChecker(ctx context.Context, interpretFor int) (*Checker, error) {
	c := &Checker{interpretFor: interpretFor}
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

func newEngine(ctx context.Context, native bool) (*engine, error) {
	config := wazero.NewRuntimeConfigInterpreter()
	if native {
		config = wazero.NewRuntimeConfig()
	}
	rt := wazero.NewRuntimeWithConfig(ctx, config.WithMemoryLimitPages(memoryLimitPages))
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
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return Result{}, errors.New("annregex: checker is closed")
	}
	if !c.engine.native && c.interpretFor >= 0 && c.calls >= c.interpretFor && nativeCompiler() {
		native, err := newEngine(ctx, true)
		if err != nil {
			return Result{}, err
		}
		interpreted := c.engine
		c.engine = native
		if err := interpreted.runtime.Close(ctx); err != nil {
			return Result{}, fmt.Errorf("annregex: close interpreter: %w", err)
		}
	}
	c.calls++
	return c.engine.classify(ctx, component)
}

func (e *engine) classify(ctx context.Context, component string) (Result, error) {
	if e.inst == nil {
		inst, err := e.instantiate(ctx)
		if err != nil {
			return Result{}, err
		}
		e.inst = inst
	}
	result, err := e.inst.call(ctx, component)
	if err != nil {
		// A trap (a panic, or memory past the limit) can leave the
		// instance's heap inconsistent: drop it, so the next call starts
		// from a fresh one.
		inst := e.inst
		e.inst = nil
		return Result{}, errors.Join(err, inst.module.Close(ctx))
	}
	return result, nil
}

func (e *engine) instantiate(ctx context.Context) (*instance, error) {
	// An empty name lets a fresh instance replace a dropped one.
	module, err := e.runtime.InstantiateModule(ctx, e.compiled, wazero.NewModuleConfig().WithName(""))
	if err != nil {
		return nil, fmt.Errorf("annregex: instantiate module: %w", err)
	}
	inst := &instance{
		module:     module,
		alloc:      module.ExportedFunction("annregex_alloc"),
		free:       module.ExportedFunction("annregex_free"),
		classify:   module.ExportedFunction("annregex_classify"),
		detail:     module.ExportedFunction("annregex_detail_ptr"),
		detailSize: module.ExportedFunction("annregex_detail_len"),
	}
	if inst.alloc == nil || inst.free == nil || inst.classify == nil || inst.detail == nil || inst.detailSize == nil {
		return nil, errors.Join(errors.New("annregex: module lacks an export"), module.Close(ctx))
	}
	return inst, nil
}

func (inst *instance) call(ctx context.Context, component string) (Result, error) {
	size := uint64(len(component))
	var ptr uint64
	if size > 0 {
		out, err := inst.alloc.Call(ctx, size)
		if err != nil {
			return Result{}, fmt.Errorf("annregex: alloc: %w", err)
		}
		ptr = out[0]
		if ptr == 0 || !inst.module.Memory().WriteString(uint32(ptr), component) {
			return Result{}, errors.New("annregex: alloc gave no usable buffer")
		}
	}
	out, err := inst.classify.Call(ctx, ptr, size)
	if err != nil {
		return Result{}, fmt.Errorf("annregex: classify: %w", err)
	}
	code := uint32(out[0])
	detail, err := inst.readDetail(ctx)
	if err != nil {
		return Result{}, err
	}
	if size > 0 {
		if _, err := inst.free.Call(ctx, ptr, size); err != nil {
			return Result{}, fmt.Errorf("annregex: free: %w", err)
		}
	}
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

func (inst *instance) readDetail(ctx context.Context) (string, error) {
	ptr, err := inst.detail.Call(ctx)
	if err != nil {
		return "", fmt.Errorf("annregex: detail pointer: %w", err)
	}
	size, err := inst.detailSize.Call(ctx)
	if err != nil {
		return "", fmt.Errorf("annregex: detail length: %w", err)
	}
	if size[0] == 0 {
		return "", nil
	}
	bytes, ok := inst.module.Memory().Read(uint32(ptr[0]), uint32(size[0]))
	if !ok {
		return "", errors.New("annregex: detail is outside the module's memory")
	}
	return string(bytes), nil
}

var shared struct {
	once    sync.Once
	checker *Checker
	err     error
}

// Classify classifies component with a process-wide Checker, made on first
// use and kept for the life of the process. It is safe for concurrent use.
func Classify(component string) (Result, error) {
	shared.once.Do(func() {
		shared.checker, shared.err = NewChecker(context.Background())
	})
	if shared.err != nil {
		return Result{}, shared.err
	}
	return shared.checker.Classify(context.Background(), component)
}
