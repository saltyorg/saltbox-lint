package annregex

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
)

// The tests share one compilation cache, so each engine compiles the module
// once for the package rather than once for each Checker: under the race
// detector a native compile takes seconds, and the tests make about twenty
// compiling Checkers. The first compile is still a full one, and
// BenchmarkStartup measures cold starts without the cache.
func TestMain(m *testing.M) {
	compilationCache = wazero.NewCompilationCache()
	code := m.Run()
	if err := compilationCache.Close(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "annregex: close the compilation cache:", err)
		code = max(code, 1)
	}
	os.Exit(code)
}

// The conformance corpus's regex components (invalid-regex.yml,
// valid-regex-limits.yml, invalid-literal-pattern.yml and the patterns of
// valid-every-kind.yml), sb's own test cases and the contract's examples,
// each with the answer the contract or sb's tests give.
func TestComponentsAsTheContractReadsThem(t *testing.T) {
	stars := func(n int) string { return "a" + strings.Repeat("*", n) }
	cases := []struct {
		component string
		want      Result
	}{
		// invalid-regex.yml, with sb's reasons where its tests give them.
		{"(a", Result{Regex, CodeRegexInvalid, "unclosed group"}},
		{"a)|(?:.*", Result{Regex, CodeRegexInvalid, "unopened group"}},
		{"a{2,1}", Result{Regex, CodeRegexInvalid, "invalid repetition count range, the start must be <= the end"}},
		{`\p{L}+`, Result{Regex, CodeRegexInvalid, "Unicode not allowed here"}},
		{"a[b", Result{Regex, CodeRegexInvalid, "unclosed character class"}},
		{".{0,50000}", Result{Regex, CodeRegexTooBig, "it compiles to more than the 65536-byte limit"}},
		{stars(201), Result{Regex, CodeRegexTooDeep, "exceed the maximum number of nested parentheses/brackets (200)"}},
		// valid-regex-limits.yml.
		{"[a-z0-9._-]{1,255}", Result{Kind: Regex}},
		{stars(200), Result{Kind: Regex}},
		// invalid-literal-pattern.yml: every component plain but a+.
		{"sonarr-uhd", Result{Kind: Plain}},
		{"srv", Result{Kind: Plain}},
		{"b", Result{Kind: Plain}},
		{"a+", Result{Kind: Regex}},
		{"a#b&c~d]e}f", Result{Kind: Plain}},
		{"café", Result{Kind: Plain}},
		// valid-every-kind.yml's patterns.
		{`(delugevpn|qbittorrentvpn)\d*`, Result{Kind: Regex}},
		{"backups?", Result{Kind: Regex}},
		{`.*\.txt`, Result{Kind: Regex}},
		{"logs", Result{Kind: Plain}},
		{`a\.b`, Result{Kind: Regex}},
		{"a{2,3}", Result{Kind: Regex}},
		{`(?i)config\.ya?ml`, Result{Kind: Regex}},
		// sb's tests and the contract's examples.
		{"sonarr-4k", Result{Kind: Plain}},
		{"x+", Result{Kind: Regex}},
		{`\.\.`, Result{Kind: Regex}},
		{"(?x)a#c", Result{Kind: Regex}},
		{`\p{L}`, Result{Regex, CodeRegexInvalid, "Unicode not allowed here"}},
		{"日本", Result{Kind: Plain}},
		{"a b", Result{Kind: Plain}},
		{"a.b", Result{Kind: Regex}},
	}
	for _, tc := range cases {
		got, err := Classify(t.Context(), tc.component)
		if err != nil {
			t.Fatalf("Classify(%q): %v", tc.component, err)
		}
		if got != tc.want {
			t.Errorf("Classify(%q) = %+v, want %+v", tc.component, got, tc.want)
		}
	}
}

// regex-syntax's nesting limit counts repetitions, groups and classes
// together; 201 levels is past it (sb's
// the_regex_nesting_limit_counts_repetitions_and_classes).
func TestNestingCountsRepetitionsGroupsAndClasses(t *testing.T) {
	for _, delimiters := range [][2]string{{"", ""}, {"(", ")"}, {"[", "]"}} {
		levels := 0
		if delimiters[0] != "" {
			levels = 50
		}
		for stars, want := range map[int]string{200 - levels: "", 201 - levels: CodeRegexTooDeep} {
			component := strings.Repeat(delimiters[0], levels) + "a" + strings.Repeat(delimiters[1], levels) + strings.Repeat("*", stars)
			got, err := Classify(t.Context(), component)
			if err != nil {
				t.Fatal(err)
			}
			if got.Kind != Regex || got.Code != want {
				t.Errorf("%q with %d levels and %d stars: %+v, want code %q", delimiters[0], levels, stars, got, want)
			}
		}
	}
}

// sb runs on 64-bit hosts, where regex-automata counts an NFA state as 32
// bytes; unpatched, a wasm32 build counts 16 and lets a{2043} to a{4090}
// compile. The patched module gives the 64-bit answer.
func TestSizeLimitGivesTheSixtyFourBitAnswer(t *testing.T) {
	for component, want := range map[string]string{
		"a{2042}": "",
		"a{2043}": CodeRegexTooBig,
		"a{4090}": CodeRegexTooBig,
	} {
		got, err := Classify(t.Context(), component)
		if err != nil {
			t.Fatal(err)
		}
		if got.Kind != Regex || got.Code != want {
			t.Errorf("Classify(%q) = %+v, want code %q", component, got, want)
		}
	}
}

// The module's memory at the start (its 1 MiB stack and static data) and,
// at most, after every vector, in 64 KiB pages; memoryLimitPages's comment
// gives both.
const (
	startPages  = 23
	vectorPages = 32
)

type vector struct {
	line      int
	component string
	want      Result
	// detail is the recorded detail: its hex, or for a long one its
	// first bytes, length and FNV-1a hash (see wasm-build/tests/vectors.rs).
	detail string
}

func readVectors(t *testing.T) []vector {
	t.Helper()
	file, err := os.Open("testdata/vectors.txt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	var vectors []vector
	scanner := bufio.NewScanner(file)
	scanner.Buffer(nil, 1<<20)
	for line := 1; scanner.Scan(); line++ {
		text := scanner.Text()
		if strings.HasPrefix(text, "#") {
			continue
		}
		fields := strings.Fields(text)
		if len(fields) != 3 {
			t.Fatalf("vectors.txt:%d: want 3 fields, got %q", line, text)
		}
		component, err := unhex(fields[1])
		if err != nil {
			t.Fatalf("vectors.txt:%d: %v", line, err)
		}
		code, err := strconv.Atoi(fields[0])
		if err != nil {
			t.Fatalf("vectors.txt:%d: %v", line, err)
		}
		want := Result{Kind: Regex}
		switch code {
		case resultPlain:
			want.Kind = Plain
		case resultRegex:
		case resultInvalid:
			want.Code = CodeRegexInvalid
		case resultTooBig:
			want.Code = CodeRegexTooBig
		case resultTooDeep:
			want.Code = CodeRegexTooDeep
		default:
			t.Fatalf("vectors.txt:%d: unknown code %d", line, code)
		}
		vectors = append(vectors, vector{line: line, component: component, want: want, detail: fields[2]})
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(vectors) < 1000 {
		t.Fatalf("only %d vectors", len(vectors))
	}
	return vectors
}

func unhex(field string) (string, error) {
	if field == "-" {
		return "", nil
	}
	bytes, err := hex.DecodeString(field)
	return string(bytes), err
}

// recordedDetail renders detail as vectors.txt records it.
func recordedDetail(detail string) string {
	if detail == "" {
		return "-"
	}
	if len(detail) <= 256 {
		return hex.EncodeToString([]byte(detail))
	}
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(detail))
	return fmt.Sprintf("%s~%d~%016x", hex.EncodeToString([]byte(detail[:128])), len(detail), hash.Sum64())
}

// The module gives the answers the native build of the same Rust code
// records in testdata/vectors.txt (wasm-build/native-check.sh), with
// wazero's interpreter and with its compiler. Each engine's vectors are
// split over shards, each with its own Checker, run in parallel: the
// interpreter under the race detector takes over a minute for all of them
// in one goroutine.
func TestModuleGivesTheNativeAnswers(t *testing.T) {
	const shards = 8
	vectors := readVectors(t)
	ctx := context.Background()
	for _, engine := range engines {
		for shard := range shards {
			t.Run(fmt.Sprintf("%s/%d", engine.name, shard), func(t *testing.T) {
				t.Parallel()
				testVectors(t, ctx, engine.interpretFor, vectors, shard, shards)
			})
		}
	}
}

func testVectors(t *testing.T, ctx context.Context, interpretFor int, vectors []vector, shard, shards int) {
	checker, err := newChecker(ctx, interpretFor)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := checker.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	for i, v := range vectors {
		if i%shards != shard {
			continue
		}
		got, err := checker.Classify(ctx, v.component)
		if err != nil {
			t.Fatalf("vectors.txt:%d: %v", v.line, err)
		}
		detail := recordedDetail(got.Detail)
		got.Detail = ""
		if got != v.want || detail != v.detail {
			t.Errorf("vectors.txt:%d: Classify(%q) = %+v with detail %s, want %+v with detail %s",
				v.line, v.component, got, detail, v.want, v.detail)
		}
	}
	pages, ok := checker.engine.inst.module.Memory().Grow(0)
	if !ok || pages > vectorPages {
		t.Errorf("memory is %d pages after the vectors, want at most %d", pages, vectorPages)
	}
	t.Logf("memory after the vectors: %d pages", pages)
}

// The interpreter hands over to the compiler after interpretFor calls, and
// a closed Checker refuses work.
func TestCheckerCompilesAfterInterpreting(t *testing.T) {
	ctx := context.Background()
	checker, err := newChecker(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = checker.Close(ctx) })
	for call, component := range []string{"a+", "b", "(a", "c"} {
		got, err := checker.Classify(ctx, component)
		if err != nil {
			t.Fatal(err)
		}
		wantNative := call >= 2 && nativeCompiler()
		if checker.engine.native != wantNative {
			t.Errorf("call %d: native %v, want %v", call, checker.engine.native, wantNative)
		}
		if component == "(a" && got.Code != CodeRegexInvalid {
			t.Errorf("(a: %+v", got)
		}
	}
	if err := checker.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := checker.Close(ctx); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if _, err := checker.Classify(ctx, "a"); err == nil {
		t.Error("a closed Checker classified")
	}
}

// A failed native compile leaves the interpreter answering, the long input
// that asked for it included, and isn't tried again.
func TestFailedCompileKeepsTheInterpreter(t *testing.T) {
	ctx := context.Background()
	checker, err := newChecker(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = checker.Close(ctx) })
	attempts := 0
	checker.compile = func(context.Context) (*engine, error) {
		attempts++
		return nil, errors.New("injected compile failure")
	}
	for _, component := range []string{"a+", "(a", strings.Repeat("a", MaxComponentBytes)} {
		if _, err := checker.Classify(ctx, component); err != nil {
			t.Fatalf("%.10q: %v", component, err)
		}
	}
	got, err := checker.MessageProblems(ctx, strings.Repeat("<b>", interpretBytes))
	if err != nil || len(got) != interpretBytes {
		t.Fatalf("a long message: %d problems, %v", len(got), err)
	}
	if checker.engine.native {
		t.Error("the engine is native after a failed compile")
	}
	want := 0
	if nativeCompiler() {
		want = 1
	}
	if attempts != want {
		t.Errorf("%d compile attempts, want %d", attempts, want)
	}
	// A cancelled caller's failure is the caller's, not the compiler's.
	checker, err = newChecker(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = checker.Close(ctx) })
	checker.engine.native = false
	cancelled, cancel := context.WithCancel(ctx)
	// The caller gives up while the module compiles.
	checker.compile = func(ctx context.Context) (*engine, error) { cancel(); return nil, ctx.Err() }
	if _, err := checker.Classify(cancelled, "a"); nativeCompiler() && !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled compile: %v", err)
	}
	if nativeCompiler() && checker.interpretFor != 0 {
		t.Error("a cancelled compile stopped compiling")
	}
}

// A call stops when its context is done, interpreted or compiled, with the
// context's error; a done context stops a call before it starts; and the
// Checker answers the next call from a fresh instance.
func TestCancelledContextStopsACall(t *testing.T) {
	// 393,216 pieces of inline HTML: a call of seconds.
	long := strings.Repeat("<b> ", MaxMessageBytes/4)
	for _, interpretFor := range []int{-1, 0} {
		checker, err := newChecker(t.Context(), interpretFor)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = checker.Close(context.Background()) })
		ctx, cancel := context.WithCancel(t.Context())
		timer := time.AfterFunc(20*time.Millisecond, cancel)
		_, err = checker.MessageProblems(ctx, long)
		timer.Stop()
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("native %t: a cancelled long call gave %v, want it stopped", checker.engine.native, err)
		}
		cancel()
		if _, err := checker.Classify(ctx, "a+"); !errors.Is(err, context.Canceled) {
			t.Errorf("native %t: a call with a done context gave %v", checker.engine.native, err)
		}
		got, err := checker.MessageProblems(t.Context(), "<b>")
		if err != nil || !slices.Equal(got, []MessageProblem{html("<b>")}) {
			t.Errorf("native %t: after a cancelled call: %q, %v", checker.engine.native, got, err)
		}
	}
}

func TestCallerErrors(t *testing.T) {
	if _, err := Classify(t.Context(), strings.Repeat("a", MaxComponentBytes+1)); err == nil {
		t.Error("a component past MaxComponentBytes was classified")
	}
	if got, err := Classify(t.Context(), strings.Repeat("a", MaxComponentBytes)); err != nil || got.Kind != Plain {
		t.Errorf("a component of MaxComponentBytes: %+v, %v", got, err)
	}
	if _, err := Classify(t.Context(), "a\xffb"); err == nil {
		t.Error("a component that isn't UTF-8 was classified")
	}
}

// The memory limit holds: an allocation past it traps. A call that fails
// drops the instance, and the next call gets a fresh one.
func TestFailedCallDropsTheInstance(t *testing.T) {
	ctx := context.Background()
	checker, err := newChecker(ctx, -1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = checker.Close(ctx) })
	if _, err := checker.Classify(ctx, "a+"); err != nil {
		t.Fatal(err)
	}
	inst := checker.engine.inst
	memory := checker.engine.compiled.ExportedMemories()["memory"]
	if memory == nil {
		t.Fatal("the module exports no memory")
	}
	if memory.Min() != startPages {
		t.Errorf("the module starts at %d pages, want %d", memory.Min(), startPages)
	}
	if _, err := inst.alloc.Call(ctx, memoryLimitPages*65536); err == nil {
		t.Fatal("an allocation past the memory limit succeeded")
	}
	// Whatever state the trap left, a closed module fails every call.
	if err := inst.module.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := checker.Classify(ctx, "b"); err == nil {
		t.Fatal("a closed instance answered")
	}
	if checker.engine.inst != nil {
		t.Fatal("the failed instance was kept")
	}
	if got, err := checker.Classify(ctx, "(a"); err != nil || got.Code != CodeRegexInvalid {
		t.Errorf("after a failed call: %+v, %v", got, err)
	}
}

// Classify is safe for concurrent use, and concurrent callers get the
// answers a single caller gets (run with -race by make check).
func TestConcurrentCallers(t *testing.T) {
	components := []string{"a+", "sonarr-4k", "(a", ".{0,50000}", "a" + strings.Repeat("*", 201), "café", `\p{L}`, "[a-z0-9._-]{1,255}"}
	want := make([]Result, len(components))
	for i, component := range components {
		result, err := Classify(t.Context(), component)
		if err != nil {
			t.Fatal(err)
		}
		want[i] = result
	}
	var wait sync.WaitGroup
	errs := make(chan error, 8*len(components)*4)
	for worker := range 8 {
		wait.Go(func() {
			for round := range 4 {
				for i, component := range components {
					got, err := Classify(t.Context(), component)
					if err != nil {
						errs <- err
						return
					}
					if got != want[i] {
						errs <- fmt.Errorf("worker %d round %d: Classify(%q) = %+v, want %+v", worker, round, component, got, want[i])
					}
				}
			}
		})
	}
	wait.Wait()
	close(errs)
	var all []error
	for err := range errs {
		all = append(all, err)
	}
	if err := errors.Join(all...); err != nil {
		t.Error(err)
	}
}

// The embedded module is the one wasm-build/PROVENANCE.md records, so a
// changed module can't land without its provenance (and a rebuild check:
// wasm-build/build.sh --check).
func TestEmbeddedModuleMatchesProvenance(t *testing.T) {
	provenance, err := os.ReadFile("wasm-build/PROVENANCE.md")
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile("(?m)^- annregex\\.wasm sha256: `([0-9a-f]{64})`$").FindSubmatch(provenance)
	if match == nil {
		t.Fatal("PROVENANCE.md records no annregex.wasm sha256")
	}
	sum := sha256.Sum256(moduleBytes)
	if got := hex.EncodeToString(sum[:]); got != string(match[1]) {
		t.Errorf("embedded annregex.wasm is %s, PROVENANCE.md records %s", got, match[1])
	}
}

// The build's toolchain is named in four places, which change together: the
// Dockerfile's image, rust-toolchain.toml, PROVENANCE.md (toolchain and
// image) and the standard library notice. A dependency update of only some
// of them, or of both build files without a rebuild, fails here, since CI
// doesn't rebuild the module.
func TestBuildToolchainMatchesProvenance(t *testing.T) {
	read := func(name string) string {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	find := func(name, text, pattern string) []string {
		match := regexp.MustCompile(pattern).FindStringSubmatch(text)
		if match == nil {
			t.Fatalf("%s has no match for %s", name, pattern)
		}
		return match
	}
	image := find("Dockerfile", read("wasm-build/Dockerfile"), `(?m)^FROM (rust:([0-9.]+)-[a-z-]+@sha256:[0-9a-f]{64}) AS build$`)
	channel := find("rust-toolchain.toml", read("wasm-build/rust-toolchain.toml"), `(?m)^channel = "([0-9.]+)"$`)[1]
	provenance := read("wasm-build/PROVENANCE.md")
	toolchain := find("PROVENANCE.md", provenance, "(?m)^- Toolchain: Rust ([0-9.]+) \\(`rustc ([0-9.]+) ")
	recorded := find("PROVENANCE.md", provenance, "(?m)^- Image: `([^`]+)`")[1]
	if image[2] != channel || toolchain[1] != channel || toolchain[2] != channel {
		t.Errorf("Rust %s in the Dockerfile, %s in rust-toolchain.toml, %s and %s in PROVENANCE.md", image[2], channel, toolchain[1], toolchain[2])
	}
	if recorded != image[1] {
		t.Errorf("PROVENANCE.md records image %s, the Dockerfile builds in %s", recorded, image[1])
	}
	notice := "wasm-build/licenses/rust-std-" + channel + "-NOTICE"
	if !strings.HasPrefix(read(notice), "The Rust standard library, Rust "+channel+"\n") {
		t.Errorf("%s doesn't name Rust %s", notice, channel)
	}
}

var engines = []struct {
	name         string
	interpretFor int
}{{"interpreter", -1}, {"compiler", 0}}

// BenchmarkStartup measures a cold start: preparing the module and its
// first call, through the interpreter (as Classify starts) and the
// compiler.
func BenchmarkStartup(b *testing.B) {
	cache := compilationCache
	compilationCache = nil
	b.Cleanup(func() { compilationCache = cache })
	ctx := context.Background()
	for _, engine := range engines {
		b.Run(engine.name, func(b *testing.B) {
			for b.Loop() {
				checker, err := newChecker(ctx, engine.interpretFor)
				if err != nil {
					b.Fatal(err)
				}
				if _, err := checker.Classify(ctx, "a+"); err != nil {
					b.Fatal(err)
				}
				if err := checker.Close(ctx); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkClassify measures one call for typical components once started.
func BenchmarkClassify(b *testing.B) {
	ctx := context.Background()
	for _, engine := range engines {
		for _, component := range []string{"sonarr-4k", `(delugevpn|qbittorrentvpn)\d*`, "[a-z0-9._-]{1,255}"} {
			b.Run(engine.name+"/"+component, func(b *testing.B) {
				checker, err := newChecker(ctx, engine.interpretFor)
				if err != nil {
					b.Fatal(err)
				}
				b.Cleanup(func() { _ = checker.Close(ctx) })
				for b.Loop() {
					if _, err := checker.Classify(ctx, component); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
