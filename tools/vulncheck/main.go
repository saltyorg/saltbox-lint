// Command vulncheck runs the required pinned govulncheck source/symbol scan
// across root, maintained Nuri, and maintained go-yaml scopes with a shared
// retrieved official vulnerability database and structured evidence retention.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/saltyorg/saltbox-lint/tools/internal/gosource"
	"github.com/saltyorg/saltbox-lint/tools/internal/procrun"
)

const (
	databaseURL    = "https://vuln.go.dev"
	scannerVersion = "v1.8.0"
	scannerSum     = "h1:clG4qBU6zH5VKjti8n5j8BBuYzoSha392xXMkXS351U="
)

var (
	advisoryIDPattern = regexp.MustCompile(`^GO-\d{4}-\d{4,}$`)
	indexIDPattern    = regexp.MustCompile(`^GO-\d{4}-\d+$`)
)

type operationalErr struct {
	Phase    string `json:"phase"`
	Message  string `json:"message"`
	Stderr   string `json:"stderr,omitempty"`
	ExitCode *int   `json:"exitCode,omitempty"`
}

type retrievalRecord struct {
	URL          string `json:"url"`
	RetrievedAt  string `json:"retrievedAt"`
	Status       int    `json:"status,omitempty"`
	Date         string `json:"date,omitempty"`
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"last-modified,omitempty"`
	ContentType  string `json:"content-type,omitempty"`
	Bytes        int    `json:"bytes,omitempty"`
	SHA256       string `json:"sha256,omitempty"`
	Error        string `json:"error,omitempty"`
}

type fileRef struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

type replacementInfo struct {
	Path         string  `json:"path"`
	Version      *string `json:"version"`
	SourceSHA256 string  `json:"sourceSHA256"`
}

type scopeModule struct {
	Path        string           `json:"path"`
	Version     *string          `json:"version"`
	Main        bool             `json:"main"`
	Sum         *string          `json:"sum"`
	Replacement *replacementInfo `json:"replacement,omitempty"`
}

type inconclusiveAdvisory struct {
	Module string `json:"module"`
	OSV    string `json:"osv"`
	Reason string `json:"reason"`
}

type localCoverage struct {
	Module     string   `json:"module"`
	Matching   string   `json:"matching"`
	Advisories []string `json:"advisories"`
}

type scopeCounts struct {
	Discovered   int `json:"discovered"`
	Imported     int `json:"imported"`
	Reachable    int `json:"reachable"`
	Inconclusive int `json:"inconclusive"`
}

type scopeRecord struct {
	Name                string                 `json:"name"`
	Packages            []string               `json:"packages"`
	Modules             []scopeModule          `json:"modules"`
	Status              string                 `json:"status"`
	Options             []string               `json:"options,omitempty"`
	Protocol            *fileRef               `json:"protocol,omitempty"`
	Inconclusive        []inconclusiveAdvisory `json:"inconclusive,omitempty"`
	LocalSourceCoverage []localCoverage        `json:"localSourceCoverage,omitempty"`
	Config              map[string]any         `json:"config,omitempty"`
	SBOM                map[string]any         `json:"sbom,omitempty"`
	Discovered          []string               `json:"discovered,omitempty"`
	Imported            []string               `json:"imported,omitempty"`
	Reachable           []string               `json:"reachable,omitempty"`
	Findings            []any                  `json:"findings,omitempty"`
	Counts              *scopeCounts           `json:"counts,omitempty"`
}

type scanManifest struct {
	SchemaVersion int              `json:"schemaVersion"`
	Status        string           `json:"status"`
	StartedAt     string           `json:"startedAt"`
	FinishedAt    string           `json:"finishedAt,omitempty"`
	Commit        string           `json:"commit,omitempty"`
	WorktreeDirty bool             `json:"worktreeDirty"`
	Source        *inputDigest     `json:"source,omitempty"`
	Go            map[string]any   `json:"go,omitempty"`
	Tool          *toolIdentity    `json:"tool,omitempty"`
	Database      databaseManifest `json:"database"`
	Scopes        []*scopeRecord   `json:"scopes"`
	Errors        []operationalErr `json:"errors"`
}

type inputDigest struct {
	SHA256 string            `json:"sha256"`
	Inputs map[string]string `json:"inputs"`
}

type toolIdentity struct {
	Version   string `json:"version"`
	SHA256    string `json:"sha256"`
	BuildInfo string `json:"buildInfo"`
}

type databaseManifest struct {
	Origin     string              `json:"origin"`
	Modified   string              `json:"modified,omitempty"`
	Consistent bool                `json:"consistent,omitempty"`
	Indexes    map[string]*fileRef `json:"indexes,omitempty"`
	Retrievals []*retrievalRecord  `json:"retrievals"`
}

type advisoryDoc struct {
	ID        string `json:"id"`
	Withdrawn string `json:"withdrawn"`
	Affected  []struct {
		Package struct {
			Name string `json:"name"`
		} `json:"package"`
	} `json:"affected"`
}

type classification struct {
	Config     map[string]any
	SBOM       map[string]any
	Discovered []string
	Imported   []string
	Reachable  []string
	Findings   []any
}

type malformedFindingError struct {
	msg            string
	classification classification
}

func (e *malformedFindingError) Error() string { return e.msg }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: go run ./tools/vulncheck SCANNER OUTPUT_DIRECTORY")
		os.Exit(1)
	}
	scanner, err := filepath.Abs(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(scan(ctx, scanner, os.Args[2]))
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func nonEmptyString(v any) bool {
	s, ok := v.(string)
	return ok && strings.TrimSpace(s) != ""
}

func onlyAllowedKeys(m map[string]any, allowed []string) bool {
	for k := range m {
		if !slices.Contains(allowed, k) {
			return false
		}
	}
	return true
}

func validFinding(raw any) bool {
	finding, ok := raw.(map[string]any)
	if !ok || !onlyAllowedKeys(finding, []string{"osv", "fixed_version", "trace"}) {
		return false
	}
	osv, _ := finding["osv"].(string)
	if !advisoryIDPattern.MatchString(osv) {
		return false
	}
	if fv, exists := finding["fixed_version"]; exists && !nonEmptyString(fv) {
		return false
	}
	trace, ok := finding["trace"].([]any)
	if !ok || len(trace) == 0 {
		return false
	}
	for _, rawFrame := range trace {
		frame, ok := rawFrame.(map[string]any)
		if !ok || !onlyAllowedKeys(frame, []string{"module", "version", "package", "function", "receiver", "position"}) {
			return false
		}
		if !nonEmptyString(frame["module"]) {
			return false
		}
		for _, field := range []string{"version", "package", "function", "receiver"} {
			if val, exists := frame[field]; exists && !nonEmptyString(val) {
				return false
			}
		}
		hasPkg := nonEmptyString(frame["package"])
		hasFn := nonEmptyString(frame["function"])
		hasRecv := nonEmptyString(frame["receiver"])
		if (hasFn && !hasPkg) || (hasRecv && !hasFn) {
			return false
		}
		if rawPos, exists := frame["position"]; exists {
			pos, ok := rawPos.(map[string]any)
			if !hasFn || !ok || !onlyAllowedKeys(pos, []string{"filename", "offset", "line", "column"}) {
				return false
			}
			if fn, exists := pos["filename"]; exists && !nonEmptyString(fn) {
				return false
			}
			if !validIntField(pos["offset"], 0) || !validIntField(pos["line"], 1) || !validIntField(pos["column"], 1) {
				return false
			}
		}
	}
	first := trace[0].(map[string]any)
	if nonEmptyString(first["function"]) {
		for _, rawFrame := range trace {
			frame := rawFrame.(map[string]any)
			if !nonEmptyString(frame["package"]) || !nonEmptyString(frame["function"]) {
				return false
			}
		}
		return true
	}
	return len(trace) == 1
}

func validIntField(v any, minVal int64) bool {
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		return err == nil && i >= minVal
	case float64:
		return n == float64(int64(n)) && int64(n) >= minVal
	default:
		return false
	}
}

func scannerEnvironment() []string {
	var env []string
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "GOVERSION=") || strings.HasPrefix(entry, "GOFLAGS=") || strings.HasPrefix(entry, "GOWORK=") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "GOFLAGS=-mod=readonly", "GOWORK=off")
}

// decodeStream parses consecutive JSON objects from govulncheck or go list -json.
func decodeStream(raw string) ([]map[string]any, error) {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var out []map[string]any
	for {
		var obj map[string]any
		err := dec.Decode(&obj)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, fmt.Errorf("invalid scanner JSON stream: %w", err)
		}
		if obj == nil {
			return out, errors.New("invalid scanner JSON stream: null object")
		}
		out = append(out, obj)
	}
	if len(out) == 0 {
		return out, errors.New("incomplete scanner JSON stream")
	}
	return out, nil
}

func classify(stream []map[string]any, expectedGo string) (classification, error) {
	validKinds := []string{"config", "progress", "SBOM", "osv", "finding"}
	configs, sboms := 0, 0
	for _, msg := range stream {
		if len(msg) != 1 {
			return classification{}, errors.New("invalid scanner protocol messages")
		}
		for k := range msg {
			if !slices.Contains(validKinds, k) {
				return classification{}, errors.New("invalid scanner protocol messages")
			}
			if k == "config" {
				configs++
			}
			if k == "SBOM" {
				sboms++
			}
		}
	}
	if configs != 1 || sboms != 1 {
		return classification{}, errors.New("invalid scanner protocol messages")
	}

	cfg, ok := stream[0]["config"].(map[string]any)
	if !ok {
		return classification{}, errors.New("incomplete or unexpected scanner configuration")
	}
	dbMod, _ := cfg["db_last_modified"].(string)
	if cfg["protocol_version"] != "v1.0.0" ||
		cfg["scanner_name"] != "govulncheck" ||
		cfg["scanner_version"] != scannerVersion ||
		cfg["scan_level"] != "symbol" ||
		cfg["scan_mode"] != "source" ||
		cfg["go_version"] != expectedGo ||
		strings.TrimSpace(dbMod) == "" ||
		!validTimestamp(dbMod) {
		return classification{}, errors.New("incomplete or unexpected scanner configuration")
	}

	var sbom map[string]any
	for _, msg := range stream {
		if v, exists := msg["SBOM"]; exists {
			sbom, _ = v.(map[string]any)
			break
		}
	}
	if !validSBOM(sbom) {
		return classification{}, errors.New("scanner did not report its source/module scope")
	}

	var findings []any
	var valid []map[string]any
	for _, msg := range stream {
		if f, exists := msg["finding"]; exists {
			findings = append(findings, f)
			if validFinding(f) {
				valid = append(valid, f.(map[string]any))
			}
		}
	}

	discoveredSet, importedSet, reachableSet := map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{}
	for _, f := range valid {
		id := f["osv"].(string)
		discoveredSet[id] = struct{}{}
		first := f["trace"].([]any)[0].(map[string]any)
		if nonEmptyString(first["package"]) {
			importedSet[id] = struct{}{}
		}
		if nonEmptyString(first["function"]) {
			reachableSet[id] = struct{}{}
		}
	}
	res := classification{
		Config:     cfg,
		SBOM:       sbom,
		Discovered: sortedKeys(discoveredSet),
		Imported:   sortedKeys(importedSet),
		Reachable:  sortedKeys(reachableSet),
		Findings:   findings,
	}
	if len(valid) != len(findings) {
		return res, &malformedFindingError{msg: "malformed scanner finding", classification: res}
	}
	return res, nil
}

func validTimestamp(s string) bool {
	if _, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return true
	}
	_, err := time.Parse(time.RFC3339, s)
	return err == nil
}

func validSBOM(sbom map[string]any) bool {
	if sbom == nil {
		return false
	}
	roots, ok := sbom["roots"].([]any)
	if !ok || len(roots) == 0 {
		return false
	}
	for _, r := range roots {
		if !nonEmptyString(r) {
			return false
		}
	}
	mods, ok := sbom["modules"].([]any)
	if !ok || len(mods) == 0 {
		return false
	}
	for _, rawMod := range mods {
		mod, ok := rawMod.(map[string]any)
		if !ok || !onlyAllowedKeys(mod, []string{"path", "version"}) || !nonEmptyString(mod["path"]) {
			return false
		}
		if v, exists := mod["version"]; exists && !nonEmptyString(v) {
			return false
		}
	}
	return true
}

func sortedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func toOpError(err error, phase string) operationalErr {
	oe := operationalErr{Phase: phase, Message: err.Error()}
	var ce *procrun.CommandError
	if errors.As(err, &ce) {
		oe.Stderr = ce.Stderr
		if ce.HasExit {
			code := ce.ExitCode
			oe.ExitCode = &code
		}
	}
	return oe
}

func scanProtocol(run func() (string, error), record *scopeRecord, outputDir, expectedGo, dbModified string) []operationalErr {
	var errs []operationalErr
	raw, err := run()
	if err != nil {
		var ce *procrun.CommandError
		if errors.As(err, &ce) && raw == "" {
			raw = ce.Stdout
		}
		errs = append(errs, toOpError(err, "source scanner"))
	}
	filename := record.Name + ".govulncheck.json"
	_ = os.WriteFile(filepath.Join(outputDir, filename), []byte(raw), 0o644)
	record.Protocol = &fileRef{
		File:   filename,
		SHA256: sha256Hex([]byte(raw)),
		Bytes:  len(raw),
	}

	stream, decErr := decodeStream(raw)
	if decErr != nil {
		errs = append(errs, toOpError(decErr, "scanner protocol"))
	}
	record.Findings = nil
	for _, msg := range stream {
		if f, exists := msg["finding"]; exists {
			record.Findings = append(record.Findings, f)
		}
	}

	cls, clsErr := classify(stream, expectedGo)
	if clsErr != nil {
		var mf *malformedFindingError
		if errors.As(clsErr, &mf) {
			applyClassification(record, mf.classification)
		}
		errs = append(errs, toOpError(clsErr, "scanner protocol"))
	} else {
		applyClassification(record, cls)
		if cls.Config["db_last_modified"] != dbModified {
			errs = append(errs, operationalErr{
				Phase:   "scanner protocol",
				Message: "scanner database identity differs from retrieved metadata",
			})
		}
	}

	switch {
	case len(errs) > 0 || len(record.Inconclusive) > 0:
		record.Status = "inconclusive"
	case len(record.Reachable) > 0:
		record.Status = "vulnerable"
	default:
		record.Status = "pass"
	}
	record.Counts = &scopeCounts{
		Discovered:   len(record.Discovered),
		Imported:     len(record.Imported),
		Reachable:    len(record.Reachable),
		Inconclusive: len(record.Inconclusive) + len(errs),
	}
	return errs
}

func applyClassification(record *scopeRecord, cls classification) {
	record.Config = cls.Config
	record.SBOM = cls.SBOM
	record.Discovered = cls.Discovered
	record.Imported = cls.Imported
	record.Reachable = cls.Reachable
	record.Findings = cls.Findings
}

func localAdvisories(modules []scopeModule, advisories []advisoryDoc) []inconclusiveAdvisory {
	var out []inconclusiveAdvisory
	for _, mod := range modules {
		if !mod.Main && mod.Replacement == nil {
			continue
		}
		for _, adv := range advisories {
			if adv.Withdrawn != "" {
				continue
			}
			matched := false
			for _, aff := range adv.Affected {
				if aff.Package.Name == mod.Path {
					matched = true
					break
				}
			}
			if matched {
				out = append(out, inconclusiveAdvisory{
					Module: mod.Path,
					OSV:    adv.ID,
					Reason: "local source has no scanner-comparable version",
				})
			}
		}
	}
	return out
}

type fetcherFunc func(ctx context.Context, targetURL string) (int, http.Header, []byte, error)

func defaultFetcher() fetcherFunc {
	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("unexpected redirect")
		},
	}
	return func(ctx context.Context, targetURL string) (int, http.Header, []byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if err != nil {
			return 0, nil, nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, nil, nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
		if err != nil {
			return resp.StatusCode, resp.Header, nil, err
		}
		return resp.StatusCode, resp.Header, body, nil
	}
}

func retrieve(ctx context.Context, endpoint string, mu *sync.Mutex, records *[]*retrievalRecord, fetch fetcherFunc) ([]byte, error) {
	targetURL := fmt.Sprintf("%s/%s.json", databaseURL, endpoint)
	rec := &retrievalRecord{URL: targetURL, RetrievedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	mu.Lock()
	*records = append(*records, rec)
	mu.Unlock()

	status, headers, body, err := fetch(ctx, targetURL)
	rec.Status = status
	if headers != nil {
		rec.Date = headers.Get("date")
		rec.ETag = headers.Get("etag")
		rec.LastModified = headers.Get("last-modified")
		rec.ContentType = headers.Get("content-type")
	}
	if err != nil {
		rec.Error = err.Error()
		return nil, fmt.Errorf("database retrieval failed for %s: %w", targetURL, err)
	}
	if status < 200 || status >= 300 {
		rec.Error = fmt.Sprintf("database HTTP status %d", status)
		return nil, fmt.Errorf("database retrieval failed for %s: %s", targetURL, rec.Error)
	}
	rec.Bytes = len(body)
	rec.SHA256 = sha256Hex(body)
	return body, nil
}

func inputIdentity(root string, files []string) (*inputDigest, error) {
	inputs := make(map[string]string, len(files))
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			return nil, err
		}
		inputs[f] = sha256Hex(data)
	}
	encoded, err := json.Marshal(inputs)
	if err != nil {
		return nil, err
	}
	return &inputDigest{SHA256: sha256Hex(encoded), Inputs: inputs}, nil
}

func fileURL(dir string) string {
	slash := filepath.ToSlash(dir)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return (&url.URL{Scheme: "file", Path: slash}).String()
}

func scan(ctx context.Context, scanner, outputDirectory string) int {
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	output, err := filepath.Abs(outputDirectory)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if output != filepath.Join(root, "bin", "vulnerability") {
		fmt.Fprintln(os.Stderr, "vulnerability evidence must use the ignored bin/vulnerability directory")
		return 1
	}
	if err := os.RemoveAll(output); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := os.MkdirAll(output, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	manifest := &scanManifest{
		SchemaVersion: 1,
		Status:        "inconclusive",
		StartedAt:     time.Now().UTC().Format(time.RFC3339Nano),
		Database:      databaseManifest{Origin: databaseURL, Retrievals: []*retrievalRecord{}},
		Scopes:        []*scopeRecord{},
		Errors:        []operationalErr{},
	}

	temporary, err := os.MkdirTemp("", "saltbox-vulnerability-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	env := scannerEnvironment()
	runCmd := func(exe string, args []string, cwd string) (string, error) {
		res, err := procrun.Run(ctx, exe, args, procrun.Options{
			Phase:          "vulnerability check",
			Dir:            cwd,
			Env:            env,
			Timeout:        5 * time.Minute,
			MaxOutputBytes: 16 * 1024 * 1024,
		})
		return res.Stdout, err
	}

	var before *inputDigest
	phase := "source identity"

	runErr := func() error {
		files, err := gosource.SourceFiles(ctx, root)
		if err != nil {
			return err
		}
		before, err = inputIdentity(root, files)
		if err != nil {
			return err
		}
		manifest.Source = before

		commit, err := runCmd("git", []string{"rev-parse", "HEAD"}, root)
		if err != nil {
			return err
		}
		manifest.Commit = strings.TrimSpace(commit)

		statusOut, err := runCmd("git", []string{"status", "--porcelain", "--untracked-files=normal"}, root)
		if err != nil {
			return err
		}
		manifest.WorktreeDirty = strings.TrimSpace(statusOut) != ""

		goEnvRaw, err := runCmd("go", []string{"env", "-json", "GOVERSION", "GOOS", "GOARCH"}, root)
		if err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(goEnvRaw), &manifest.Go); err != nil {
			return err
		}

		phase = "scanner identity"
		scannerBytes, err := os.ReadFile(scanner)
		if err != nil {
			return err
		}
		buildInfo, err := runCmd("go", []string{"version", "-m", scanner}, root)
		if err != nil {
			return err
		}
		manifest.Tool = &toolIdentity{
			Version:   scannerVersion,
			SHA256:    sha256Hex(scannerBytes),
			BuildInfo: buildInfo,
		}
		if !strings.Contains(buildInfo, fmt.Sprintf("mod\tgolang.org/x/vuln\t%s\t%s", scannerVersion, scannerSum)) {
			return errors.New("scanner binary does not match the published pin")
		}

		phase = "module/source scope"
		rootPkgs, err := gosource.Packages(ctx, root, files, env)
		if err != nil {
			return err
		}
		nuriPkgs := []string{".", "./internal/grammar", "./internal/tokenizer", "./internal/fidelity", "./internal/shared"}
		type scopeDef struct {
			name    string
			cwd     string
			pkgs    []string
			modules []scopeModule
		}
		scopes := []*scopeDef{
			{name: "root", cwd: root, pkgs: rootPkgs},
			{name: "nuri", cwd: filepath.Join(root, "third_party", "nuri"), pkgs: nuriPkgs},
		}
		replacements := map[string]string{
			"github.com/frostybee/nuri": "third_party/nuri",
		}
		for _, mod := range gosource.MaintainedModules(root, files) {
			scopes = append(scopes, &scopeDef{
				name: mod.Name,
				cwd:  filepath.Join(root, filepath.FromSlash(mod.Directory)),
				pkgs: mod.Packages,
			})
			replacements[mod.Path] = mod.Directory
		}

		modulePaths := map[string]struct{}{"stdlib": {}}
		for _, sc := range scopes {
			modOut, err := runCmd("go", []string{"list", "-m", "-json", "all"}, sc.cwd)
			if err != nil {
				return err
			}
			modObjs, err := decodeStream(modOut)
			if err != nil {
				return err
			}
			for _, m := range modObjs {
				path, _ := m["Path"].(string)
				var version, sum *string
				if v, ok := m["Version"].(string); ok {
					version = &v
				}
				if s, ok := m["Sum"].(string); ok {
					sum = &s
				}
				isMain, _ := m["Main"].(bool)
				sm := scopeModule{Path: path, Version: version, Main: isMain, Sum: sum}
				if repRaw, ok := m["Replace"].(map[string]any); ok {
					repPath, _ := repRaw["Path"].(string)
					expectedDir, known := replacements[path]
					if !known || repPath != "./"+expectedDir {
						return errors.New("unsupported replacement identity requires explicit source coverage")
					}
					var repVer *string
					if rv, ok := repRaw["Version"].(string); ok {
						repVer = &rv
					}
					var repFiles []string
					for _, f := range files {
						if strings.HasPrefix(f, expectedDir+"/") {
							repFiles = append(repFiles, f)
						}
					}
					repDigest, err := inputIdentity(root, repFiles)
					if err != nil {
						return err
					}
					sm.Replacement = &replacementInfo{
						Path:         repPath,
						Version:      repVer,
						SourceSHA256: repDigest.SHA256,
					}
				}
				sc.modules = append(sc.modules, sm)
				modulePaths[path] = struct{}{}
			}
			manifest.Scopes = append(manifest.Scopes, &scopeRecord{
				Name:     sc.name,
				Packages: sc.pkgs,
				Modules:  sc.modules,
				Status:   "inconclusive",
			})
		}

		phase = "database retrieval"
		var recMu sync.Mutex
		fetch := defaultFetcher()
		dbBytes, err := retrieve(ctx, "index/db", &recMu, &manifest.Database.Retrievals, fetch)
		if err != nil {
			return err
		}
		var dbMeta struct {
			Modified string `json:"modified"`
		}
		if err := json.Unmarshal(dbBytes, &dbMeta); err != nil || dbMeta.Modified == "" || !validTimestamp(dbMeta.Modified) {
			return errors.New("database has no valid modification time")
		}
		modIdxBytes, err := retrieve(ctx, "index/modules", &recMu, &manifest.Database.Retrievals, fetch)
		if err != nil {
			return err
		}
		var modIdx []struct {
			Path  string `json:"path"`
			Vulns []struct {
				ID string `json:"id"`
			} `json:"vulns"`
		}
		if err := json.Unmarshal(modIdxBytes, &modIdx); err != nil {
			return errors.New("invalid database module index")
		}
		manifest.Database.Modified = dbMeta.Modified
		manifest.Database.Indexes = map[string]*fileRef{
			"metadata": {File: "database.metadata.json", SHA256: sha256Hex(dbBytes), Bytes: len(dbBytes)},
			"modules":  {File: "database.modules.json", SHA256: sha256Hex(modIdxBytes), Bytes: len(modIdxBytes)},
		}
		if err := os.WriteFile(filepath.Join(output, "database.metadata.json"), dbBytes, 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(output, "database.modules.json"), modIdxBytes, 0o644); err != nil {
			return err
		}
		writeDB := func(endpoint string, data []byte) error {
			dst := filepath.Join(temporary, filepath.FromSlash(endpoint)+".json")
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			return os.WriteFile(dst, data, 0o644)
		}
		if err := writeDB("index/db", dbBytes); err != nil {
			return err
		}
		if err := writeDB("index/modules", modIdxBytes); err != nil {
			return err
		}

		idSet := map[string]struct{}{}
		for _, entry := range modIdx {
			if _, wanted := modulePaths[entry.Path]; !wanted {
				continue
			}
			for _, v := range entry.Vulns {
				if !indexIDPattern.MatchString(v.ID) {
					return errors.New("invalid database advisory ID")
				}
				idSet[v.ID] = struct{}{}
			}
		}
		ids := sortedKeys(idSet)

		var advMu sync.Mutex
		advisories := make([]advisoryDoc, 0, len(ids))
		var fetchErrs []error
		ch := make(chan string, len(ids))
		for _, id := range ids {
			ch <- id
		}
		close(ch)

		workers := min(10, len(ids))
		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for id := range ch {
					data, err := retrieve(ctx, "ID/"+id, &recMu, &manifest.Database.Retrievals, fetch)
					if err != nil {
						advMu.Lock()
						fetchErrs = append(fetchErrs, err)
						advMu.Unlock()
						continue
					}
					var doc advisoryDoc
					if err := json.Unmarshal(data, &doc); err != nil || doc.ID != id || (doc.Withdrawn != "" && !validTimestamp(doc.Withdrawn)) {
						advMu.Lock()
						fetchErrs = append(fetchErrs, fmt.Errorf("invalid advisory %s", id))
						advMu.Unlock()
						continue
					}
					if err := writeDB("ID/"+id, data); err != nil {
						advMu.Lock()
						fetchErrs = append(fetchErrs, err)
						advMu.Unlock()
						continue
					}
					advMu.Lock()
					advisories = append(advisories, doc)
					advMu.Unlock()
				}
			}()
		}
		wg.Wait()
		if len(fetchErrs) > 0 {
			return errors.Join(fetchErrs...)
		}

		dbAfter, err := retrieve(ctx, "index/db", &recMu, &manifest.Database.Retrievals, fetch)
		if err != nil {
			return err
		}
		modIdxAfter, err := retrieve(ctx, "index/modules", &recMu, &manifest.Database.Retrievals, fetch)
		if err != nil {
			return err
		}
		if !bytes.Equal(dbBytes, dbAfter) || !bytes.Equal(modIdxBytes, modIdxAfter) {
			return errors.New("database changed during retrieval; rerun the required scan")
		}
		manifest.Database.Consistent = true

		phase = "source scanner"
		expectedGo, _ := manifest.Go["GOVERSION"].(string)
		for i, sc := range scopes {
			rec := manifest.Scopes[i]
			rec.Inconclusive = localAdvisories(sc.modules, advisories)
			for _, mod := range sc.modules {
				if !mod.Main && mod.Replacement == nil {
					continue
				}
				var matched []string
				for _, inc := range rec.Inconclusive {
					if inc.Module == mod.Path {
						matched = append(matched, inc.OSV)
					}
				}
				rec.LocalSourceCoverage = append(rec.LocalSourceCoverage, localCoverage{
					Module:     mod.Path,
					Matching:   "all non-withdrawn advisories, without version filtering",
					Advisories: matched,
				})
			}
			args := append([]string{"-json", "-mode=source", "-scan=symbol", "-test", "-db=" + fileURL(temporary)}, sc.pkgs...)
			rec.Options = []string{"-json", "-mode=source", "-scan=symbol", "-test", "-db=<retrieved-database>"}
			errs := scanProtocol(func() (string, error) {
				return runCmd(scanner, args, sc.cwd)
			}, rec, output, expectedGo, manifest.Database.Modified)
			manifest.Errors = append(manifest.Errors, errs...)
		}

		manifest.Status = "pass"
		for _, sc := range manifest.Scopes {
			if sc.Status == "inconclusive" {
				manifest.Status = "inconclusive"
				break
			}
			if sc.Status == "vulnerable" {
				manifest.Status = "vulnerable"
			}
		}
		return nil
	}()

	if runErr != nil {
		manifest.Errors = append(manifest.Errors, toOpError(runErr, phase))
		manifest.Status = "inconclusive"
		for _, sc := range manifest.Scopes {
			if sc.Status == "vulnerable" {
				manifest.Status = "vulnerable"
				break
			}
		}
	}

	if before != nil {
		filesAfter, err := gosource.SourceFiles(ctx, root)
		if err != nil {
			manifest.Status = "inconclusive"
			manifest.Errors = append(manifest.Errors, operationalErr{Phase: "source identity", Message: err.Error()})
		} else if after, err := inputIdentity(root, filesAfter); err != nil {
			manifest.Status = "inconclusive"
			manifest.Errors = append(manifest.Errors, operationalErr{Phase: "source identity", Message: err.Error()})
		} else if before.SHA256 != after.SHA256 {
			manifest.Status = "inconclusive"
			manifest.Errors = append(manifest.Errors, operationalErr{Phase: "source identity", Message: "source inputs changed during the scan"})
		}
	}

	_ = os.RemoveAll(temporary)
	manifest.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	encoded, _ := json.MarshalIndent(manifest, "", "  ")
	encoded = append(encoded, '\n')
	_ = os.WriteFile(filepath.Join(output, "scan.json"), encoded, 0o644)

	fmt.Printf("Vulnerability scan %s; evidence: %s\n", manifest.Status, filepath.Join(output, "scan.json"))
	for _, sc := range manifest.Scopes {
		if sc.Counts != nil {
			fmt.Printf("%s: %d discovered; %d imported; %d reachable; %d inconclusive\n",
				sc.Name, sc.Counts.Discovered, sc.Counts.Imported, sc.Counts.Reachable, sc.Counts.Inconclusive)
		}
		for _, id := range sc.Reachable {
			fmt.Fprintf(os.Stderr, "%s: reachable %s; inspect source traces and fixed_version in scan.json\n", sc.Name, id)
		}
		for _, inc := range sc.Inconclusive {
			fmt.Fprintf(os.Stderr, "%s: inconclusive %s for %s; %s\n", sc.Name, inc.OSV, inc.Module, inc.Reason)
		}
	}
	for _, e := range manifest.Errors {
		fmt.Fprintln(os.Stderr, e.Message)
	}
	if manifest.Status == "pass" {
		return 0
	}
	return 1
}
