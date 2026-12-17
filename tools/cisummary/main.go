// Command cisummary renders bounded, truthful GitHub Actions job summaries for
// Saltbox Lint's check, native, acceptance, and required CI jobs.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const evidenceLimit = 256 * 1024

var (
	sha40Pattern      = regexp.MustCompile(`^[a-f0-9]{40}$`)
	sha64Pattern      = regexp.MustCompile(`^[a-f0-9]{64}$`)
	digitsPattern     = regexp.MustCompile(`^\d+$`)
	repoPathPattern   = regexp.MustCompile(`^/[\w.-]+/[\w.-]+$`)
	controlCharRepl   = regexp.MustCompile(`[\r\n\x00-\x1f\x7f]`)
	validOutcomes     = []string{"success", "failure", "cancelled", "skipped"}
	outcomeLabels     = map[string]string{"success": "Passed", "failure": "Failed", "cancelled": "Cancelled", "skipped": "Not run"}
	platformNames     = map[string]string{"linux": "Linux", "darwin": "macOS", "win32": "Windows", "alpine": "Alpine Linux"}
	profileResultText = map[string]string{"passed": "Passed", "failed": "Failed", "running": "Running", "not_run": "Not run"}
)

type hostMatrix struct {
	Versions []string `json:"versions"`
	Modes    []string `json:"modes"`
}

type hostProfile struct {
	Version string `json:"version"`
	Mode    string `json:"mode"`
	Status  string `json:"status"`
}

type matrixFailure struct {
	Stage   string `json:"stage"`
	Version string `json:"version"`
	Mode    string `json:"mode,omitempty"`
}

type validatedHostResults struct {
	Profiles []hostProfile
	Status   string
	Failure  *matrixFailure
}

type summaryContext struct {
	Steps           map[string]any
	Needs           map[string]any
	JobStatus       string
	Target          string
	Commit          string
	RunID           string
	Attempt         string
	Repository      string
	ServerURL       string
	HostResults     any
	HostUnavailable string
	PackageMetadata any
}

type config struct {
	targets       map[string][2]string
	nativeTargets []string
	matrix        hostMatrix
}

func main() {
	if len(os.Args) != 2 || !slices.Contains([]string{"check", "native", "acceptance", "required"}, os.Args[1]) {
		fmt.Fprintln(os.Stderr, "Expected summary kind: check, native, acceptance or required")
		os.Exit(1)
	}
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	cfg, err := loadConfig(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	env := envMap()
	if _, err := writeSummary(root, cfg, os.Args[1], env, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func envMap() map[string]string {
	m := map[string]string{}
	for _, entry := range os.Environ() {
		if k, v, ok := strings.Cut(entry, "="); ok {
			m[k] = v
		}
	}
	return m
}

func loadConfig(root string) (config, error) {
	tBytes, err := os.ReadFile(filepath.Join(root, "extension/scripts/targets.json"))
	if err != nil {
		return config{}, err
	}
	var targets map[string][2]string
	if err := json.Unmarshal(tBytes, &targets); err != nil {
		return config{}, err
	}
	var native []string
	for k := range targets {
		if !strings.HasPrefix(k, "alpine-") {
			native = append(native, k)
		}
	}
	slices.Sort(native)

	mBytes, err := os.ReadFile(filepath.Join(root, "extension/scripts/host-matrix.json"))
	if err != nil {
		return config{}, err
	}
	var matrix hostMatrix
	if err := json.Unmarshal(mBytes, &matrix); err != nil {
		return config{}, err
	}
	return config{targets: targets, nativeTargets: native, matrix: matrix}, nil
}

func escapeMD(value string) string {
	runes := []rune(value)
	if len(runes) > 200 {
		value = string(runes[:200])
	}
	value = controlCharRepl.ReplaceAllString(value, " ")
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		"|", "&#124;",
		"`", "&#96;",
		"[", "&#91;",
		"]", "&#93;",
		"*", "&#42;",
		"_", "&#95;",
	)
	return replacer.Replace(value)
}

func (c config) targetName(target string) string {
	if target == "" || !slices.Contains(c.nativeTargets, target) {
		return "unknown target"
	}
	plat, arch, _ := strings.Cut(target, "-")
	archLabel := "arm64"
	if arch == "x64" {
		archLabel = "amd64"
	}
	return platformNames[plat] + " " + archLabel
}

func stepOutcome(steps map[string]any, id string) string {
	if steps == nil {
		return "unavailable"
	}
	step, ok := steps[id].(map[string]any)
	if !ok {
		return "unavailable"
	}
	out, ok := step["outcome"].(string)
	if ok && slices.Contains(validOutcomes, out) {
		return out
	}
	return "unavailable"
}

func overallResult(states []string, jobStatus string) string {
	if jobStatus == "cancelled" || slices.Contains(states, "cancelled") {
		return "Cancelled"
	}
	if jobStatus == "failure" || slices.Contains(states, "failure") {
		return "Failed"
	}
	if len(states) > 0 {
		allOK := true
		for _, s := range states {
			if s != "success" {
				allOK = false
				break
			}
		}
		if allOK {
			return "Passed"
		}
	}
	return "Incomplete"
}

func runURL(ctx summaryContext) string {
	server := ctx.ServerURL
	if server == "" {
		server = "https://github.com"
	}
	u, err := url.Parse(server)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	if !repoPathPattern.MatchString("/"+ctx.Repository) || !digitsPattern.MatchString(ctx.RunID) {
		return ""
	}
	p := fmt.Sprintf("/%s/actions/runs/%s", ctx.Repository, ctx.RunID)
	if digitsPattern.MatchString(ctx.Attempt) {
		p += "/attempts/" + ctx.Attempt
	}
	u.Path = p
	return u.String()
}

func identityLine(ctx summaryContext) string {
	sha := ""
	if sha40Pattern.MatchString(ctx.Commit) {
		sha = ctx.Commit
	}
	run := runURL(ctx)
	tested := "Commit unavailable"
	if sha != "" {
		if run != "" {
			if cu, err := url.Parse(run); err == nil {
				cu.Path = fmt.Sprintf("/%s/commit/%s", ctx.Repository, sha)
				tested = fmt.Sprintf("Commit [%s](%s)", sha[:7], cu.String())
			}
		}
		if tested == "Commit unavailable" {
			tested = "Commit " + sha[:7]
		}
	}
	attempt := "unavailable"
	if digitsPattern.MatchString(ctx.Attempt) {
		attempt = ctx.Attempt
	}
	if run != "" {
		return fmt.Sprintf("%s · [Run attempt %s](%s).", tested, attempt, run)
	}
	return fmt.Sprintf("%s; attempt %s.", tested, attempt)
}

func artifactURL(ctx summaryContext, id string) string {
	if stepOutcome(ctx.Steps, id) != "success" || ctx.Steps == nil {
		return ""
	}
	step, ok := ctx.Steps[id].(map[string]any)
	if !ok {
		return ""
	}
	outputs, ok := step["outputs"].(map[string]any)
	if !ok {
		return ""
	}
	raw, ok := outputs["artifact-url"].(string)
	run := runURL(ctx)
	if !ok || run == "" {
		return ""
	}
	u, err := url.Parse(raw)
	expected, err2 := url.Parse(run)
	if err != nil || err2 != nil {
		return ""
	}
	if u.Scheme != expected.Scheme || u.Host != expected.Host || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	pat := regexp.MustCompile(`^/` + regexp.QuoteMeta(ctx.Repository) + `/actions/runs/` + regexp.QuoteMeta(ctx.RunID) + `/artifacts/[0-9]+$`)
	if !pat.MatchString(u.Path) {
		return ""
	}
	return u.String()
}

func (c config) validateHostResults(raw any, ctx summaryContext) *validatedHostResults {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	verNum, ok := m["schemaVersion"].(float64)
	if !ok || verNum != 1 {
		return nil
	}
	if m["target"] != ctx.Target || m["commit"] != ctx.Commit || m["runId"] != ctx.RunID || m["attempt"] != ctx.Attempt {
		return nil
	}
	if !sha40Pattern.MatchString(ctx.Commit) || !digitsPattern.MatchString(ctx.RunID) || !digitsPattern.MatchString(ctx.Attempt) || !slices.Contains(c.nativeTargets, ctx.Target) {
		return nil
	}
	if !equalStringSlice(m["versions"], c.matrix.Versions) || !equalStringSlice(m["modes"], c.matrix.Modes) {
		return nil
	}
	rawProfiles, ok := m["profiles"].([]any)
	if !ok || len(rawProfiles) != len(c.matrix.Versions)*len(c.matrix.Modes) {
		return nil
	}
	status, ok := m["status"].(string)
	if !ok || !slices.Contains([]string{"running", "passed", "failed"}, status) {
		return nil
	}

	profiles := make([]hostProfile, 0, len(rawProfiles))
	seen := map[string]struct{}{}
	unfinished := false
	for i, item := range rawProfiles {
		entry, ok := item.(map[string]any)
		if !ok {
			return nil
		}
		v, ok1 := entry["version"].(string)
		mode, ok2 := entry["mode"].(string)
		st, ok3 := entry["status"].(string)
		if !ok1 || !ok2 || !ok3 || !slices.Contains(c.matrix.Versions, v) || !slices.Contains(c.matrix.Modes, mode) || !slices.Contains([]string{"not_run", "running", "passed", "failed"}, st) {
			return nil
		}
		key := v + "/" + mode
		if _, dup := seen[key]; dup {
			return nil
		}
		seen[key] = struct{}{}
		if unfinished && st != "not_run" {
			return nil
		}
		if st != "passed" {
			unfinished = true
		}
		expectedV := c.matrix.Versions[i/len(c.matrix.Modes)]
		expectedM := c.matrix.Modes[i%len(c.matrix.Modes)]
		if v != expectedV || mode != expectedM {
			return nil
		}
		profiles = append(profiles, hostProfile{Version: v, Mode: mode, Status: st})
	}

	var running, failed []hostProfile
	for _, p := range profiles {
		switch p.Status {
		case "running":
			running = append(running, p)
		case "failed":
			failed = append(failed, p)
		}
	}
	if len(running) > 1 || len(failed) > 1 || (len(running) > 0 && len(failed) > 0) ||
		(status == "passed" && unfinished) || (status == "running" && len(failed) > 0) || (status == "failed" && len(running) > 0) {
		return nil
	}

	var failure *matrixFailure
	if rawFail, exists := m["failure"]; exists && rawFail != nil {
		item, ok := rawFail.(map[string]any)
		if !ok || status != "failed" {
			return nil
		}
		v, ok1 := item["version"].(string)
		stage, ok2 := item["stage"].(string)
		if !ok1 || !ok2 || !slices.Contains(c.matrix.Versions, v) || !slices.Contains([]string{"download", "profile"}, stage) {
			return nil
		}
		modeVal, hasMode := item["mode"]
		if stage == "download" {
			if (hasMode && modeVal != nil) || len(failed) > 0 {
				return nil
			}
			failedIdx := slices.Index(c.matrix.Versions, v)
			for _, p := range profiles {
				pIdx := slices.Index(c.matrix.Versions, p.Version)
				if pIdx < failedIdx && p.Status != "passed" {
					return nil
				}
				if pIdx >= failedIdx && p.Status != "not_run" {
					return nil
				}
			}
			failure = &matrixFailure{Stage: stage, Version: v}
		} else {
			modeStr, ok := modeVal.(string)
			if !ok || len(failed) != 1 || failed[0].Version != v || failed[0].Mode != modeStr {
				return nil
			}
			failure = &matrixFailure{Stage: stage, Version: v, Mode: modeStr}
		}
	} else if status == "failed" {
		return nil
	}

	return &validatedHostResults{Profiles: profiles, Status: status, Failure: failure}
}

func equalStringSlice(raw any, want []string) bool {
	arr, ok := raw.([]any)
	if !ok || len(arr) != len(want) {
		return false
	}
	for i, v := range arr {
		s, ok := v.(string)
		if !ok || s != want[i] {
			return false
		}
	}
	return true
}

func renderTable(rows [][2]string) string {
	lines := make([]string, 0, len(rows)+2)
	lines = append(lines, "| Check | Result |", "| --- | --- |")
	for _, r := range rows {
		lines = append(lines, fmt.Sprintf("| %s | %s |", escapeMD(r[0]), escapeMD(r[1])))
	}
	return strings.Join(lines, "\n")
}

func (c config) packageCounts(ctx summaryContext) string {
	if stepOutcome(ctx.Steps, "build_package") != "success" {
		return ""
	}
	meta, ok := ctx.PackageMetadata.(map[string]any)
	if !ok || meta["commit"] != ctx.Commit {
		return ""
	}
	pkgs, ok := meta["packages"].([]any)
	if !ok || len(pkgs) != len(c.targets) {
		return ""
	}
	included := map[string]struct{}{}
	for _, item := range pkgs {
		entry, ok := item.(map[string]any)
		if !ok {
			return ""
		}
		target, ok1 := entry["target"].(string)
		filename, ok2 := entry["filename"].(string)
		sum, ok3 := entry["sha256"].(string)
		if !ok1 || !ok2 || !ok3 {
			return ""
		}
		if _, exists := c.targets[target]; !exists {
			return ""
		}
		if _, dup := included[target]; dup {
			return ""
		}
		if !strings.HasSuffix(filename, ".vsix") || !sha64Pattern.MatchString(sum) {
			return ""
		}
		included[target] = struct{}{}
	}
	return fmt.Sprintf("Verified %d CLI archives and %d platform VSIX packages. Native and installed editor qualification is reported by their own jobs.", len(c.nativeTargets), len(included))
}

type checkDef struct {
	id      string
	label   string
	omitted bool
}

func (c config) renderSummary(kind string, ctx summaryContext) (string, error) {
	windows := strings.HasPrefix(ctx.Target, "win32-")
	linux := strings.HasPrefix(ctx.Target, "linux-")

	var preparation []checkDef
	var checks []checkDef

	switch kind {
	case "required":
		checks = []checkDef{
			{id: "check", label: "Build and package"},
			{id: "native", label: "Native source checks"},
			{id: "acceptance", label: "Installed package acceptance"},
		}
	case "check":
		preparation = []checkDef{
			{id: "checkout", label: "Checkout"},
			{id: "go_setup", label: "Go setup"},
			{id: "node_setup", label: "Node setup"},
			{id: "npm_setup", label: "npm setup"},
		}
		checks = append(slices.Clone(preparation),
			checkDef{id: "workflow_lint", label: "Workflow and example lint"},
			checkDef{id: "build_package", label: "Quality gate and package verification"},
			checkDef{id: "source_rebuild", label: "Offline source rebuild and binary comparison"},
			checkDef{id: "test_fixtures", label: "Cross-platform test fixtures"},
			checkDef{id: "vulnerability_upload", label: "Vulnerability evidence upload"},
			checkDef{id: "release_upload", label: "Package artifact upload"},
		)
	case "native":
		preparation = []checkDef{
			{id: "checkout", label: "Checkout"},
			{id: "go_setup", label: "Go setup"},
			{id: "node_setup", label: "Node setup"},
			{id: "npm_setup", label: "npm setup"},
		}
		checks = append(slices.Clone(preparation),
			checkDef{id: "architecture", label: "Runner architecture"},
			checkDef{id: "windows_launcher", label: "Windows process launcher", omitted: !windows},
			checkDef{id: "go_build_nocgo", label: "CGO-free Go build"},
			checkDef{id: "go_tests", label: "Go tests (non-race)", omitted: ctx.Target != "win32-arm64"},
			checkDef{id: "nuri_tests", label: "Patched Nuri tests (non-race)", omitted: ctx.Target != "win32-arm64"},
			checkDef{id: "go_race", label: "Go race tests", omitted: ctx.Target == "win32-arm64"},
			checkDef{id: "go_race_lint", label: "Go race tests for lint", omitted: ctx.Target == "win32-arm64"},
			checkDef{id: "nuri_race", label: "Patched Nuri race tests", omitted: ctx.Target == "win32-arm64"},
			checkDef{id: "vet", label: "Go vet"},
			checkDef{id: "dependencies", label: "Extension dependencies"},
			checkDef{id: "build", label: "Extension bundle build"},
			checkDef{id: "unit_tests", label: "Extension unit tests"},
			checkDef{id: "release_tests", label: "Extension release tests"},
		)
	case "acceptance":
		preparation = []checkDef{
			{id: "checkout", label: "Checkout"},
			{id: "node_setup", label: "Node setup"},
			{id: "npm_setup", label: "npm setup"},
		}
		checks = append(slices.Clone(preparation),
			checkDef{id: "download_artifacts", label: "Package download"},
			checkDef{id: "download_fixtures", label: "Test fixture download"},
			checkDef{id: "package_tests", label: "Packaged CLI tests"},
			checkDef{id: "editor_dependencies", label: "Linux editor dependencies", omitted: !linux},
			checkDef{id: "editor_tests", label: "Installed editor tests"},
			checkDef{id: "alpine", label: "Alpine packaged CLI tests", omitted: !linux},
		)
	default:
		return "", fmt.Errorf("unknown CI summary kind: %s", kind)
	}

	states := make([]string, len(checks))
	for i, ch := range checks {
		if ch.omitted {
			o := stepOutcome(ctx.Steps, ch.id)
			if o == "skipped" || o == "unavailable" {
				states[i] = "not_applicable"
				continue
			}
		}
		if kind != "required" {
			states[i] = stepOutcome(ctx.Steps, ch.id)
			continue
		}
		if dep, ok := ctx.Needs[ch.id].(map[string]any); ok {
			if r, ok := dep["result"].(string); ok && slices.Contains(validOutcomes, r) {
				states[i] = r
				continue
			}
		}
		states[i] = "unavailable"
	}

	var actual *validatedHostResults
	if kind == "acceptance" {
		actual = c.validateHostResults(ctx.HostResults, ctx)
	}

	requiredSteps := [][2]string{
		{"checkout", "Required job checkout"},
		{"go_setup", "Required job Go setup"},
		{"gate", "Required job gate"},
	}
	var requiredStates []string
	if kind == "required" {
		for _, rs := range requiredSteps {
			requiredStates = append(requiredStates, stepOutcome(ctx.Steps, rs[0]))
		}
	}

	var activeStates []string
	for _, s := range states {
		if s != "not_applicable" {
			activeStates = append(activeStates, s)
		}
	}
	activeStates = append(activeStates, requiredStates...)

	status := overallResult(activeStates, ctx.JobStatus)
	if kind == "acceptance" && actual != nil && actual.Status == "failed" && status != "Cancelled" {
		status = "Failed"
	}
	if kind == "acceptance" && status == "Passed" && (actual == nil || actual.Status != "passed") {
		status = "Incomplete"
	}

	var title string
	switch kind {
	case "required":
		title = "CI " + strings.ToLower(status)
	case "check":
		title = "Build and package " + strings.ToLower(status)
	case "native":
		title = "Native checks " + strings.ToLower(status) + " on " + c.targetName(ctx.Target)
	case "acceptance":
		title = "Installed package acceptance " + strings.ToLower(status) + " on " + c.targetName(ctx.Target)
	}

	rows := make([][2]string, 0, len(checks)+len(requiredSteps))
	for i, ch := range checks {
		val := outcomeLabels[states[i]]
		if states[i] == "not_applicable" {
			if strings.Contains(ch.id, "race") {
				val = "Unavailable on Windows arm64"
			} else {
				val = "Not applicable"
			}
		} else if val == "" {
			val = "Unavailable"
		}
		rows = append(rows, [2]string{ch.label, val})
	}

	if kind == "required" {
		for i, rs := range requiredSteps {
			if requiredStates[i] != "success" {
				val := outcomeLabels[requiredStates[i]]
				if val == "" {
					val = "Unavailable"
				}
				rows = append(rows, [2]string{rs[1], val})
			}
		}
	} else {
		prepStates := states[:len(preparation)]
		setupStatus := overallResult(prepStates, "")
		collapsed := [][2]string{{"Setup", setupStatus}}
		for i, r := range rows {
			if i >= len(preparation) || states[i] != "success" {
				collapsed = append(collapsed, r)
			}
		}
		rows = collapsed
	}

	lines := []string{"## " + title, "", identityLine(ctx), "", renderTable(rows)}

	switch kind {
	case "required":
		configured := len(c.nativeTargets) * len(c.matrix.Versions) * len(c.matrix.Modes)
		lines = append(lines,
			"",
			fmt.Sprintf("Configured coverage: Linux, macOS and Windows on amd64 and arm64; %d native targets × %d editor versions × %d profiles = %d installed editor profiles. These are configured totals; actual completion appears in each target's summary.",
				len(c.nativeTargets), len(c.matrix.Versions), len(c.matrix.Modes), configured),
			"",
			"Coverage limits: Windows arm64 has no Go race runtime. Alpine amd64 and arm64 receive packaged CLI probes, without an editor host suite.",
		)
	case "check":
		counts := c.packageCounts(ctx)
		if counts == "" {
			counts = fmt.Sprintf("Configured package targets: %d CLI archives and %d platform VSIX packages. Verified package inventory is unavailable in this summary.",
				len(c.nativeTargets), len(c.targets))
		}
		lines = append(lines, "", counts)
		var links []string
		for _, item := range [][2]string{{"release_upload", "Download packages"}, {"vulnerability_upload", "Vulnerability evidence"}} {
			if u := artifactURL(ctx, item[0]); u != "" {
				links = append(links, fmt.Sprintf("[%s](%s)", item[1], u))
			}
		}
		if len(links) > 0 {
			lines = append(lines, "", strings.Join(links, " · "))
		}
	case "acceptance":
		lines = append(lines, "", "### Installed editor profiles", "")
		if actual == nil {
			reason := ": missing or invalid checkpoint for this target, commit and run attempt"
			if ctx.HostUnavailable != "" {
				reason = ": " + escapeMD(ctx.HostUnavailable)
			}
			lines = append(lines, "Profile evidence unavailable"+reason+". The editor step outcome does not establish completed profile coverage.")
		} else {
			lines = append(lines,
				"| VS Code | Passed | Failed | Running | Not run |",
				"| --- | ---: | ---: | ---: | ---: |",
			)
			for _, ver := range c.matrix.Versions {
				var passed, failed, running, notRun int
				for _, p := range actual.Profiles {
					if p.Version != ver {
						continue
					}
					switch p.Status {
					case "passed":
						passed++
					case "failed":
						failed++
					case "running":
						running++
					case "not_run":
						notRun++
					}
				}
				lines = append(lines, fmt.Sprintf("| %s | %d | %d | %d | %d |", escapeMD(ver), passed, failed, running, notRun))
			}
			if actual.Failure != nil {
				if actual.Failure.Stage == "download" {
					lines = append(lines, "", fmt.Sprintf("Editor download failed for VS Code %s.", escapeMD(actual.Failure.Version)))
				} else {
					lines = append(lines, "", fmt.Sprintf("Failed profile: VS Code %s, %s.", escapeMD(actual.Failure.Version), escapeMD(actual.Failure.Mode)))
				}
			}
			if actual.Status != "passed" || stepOutcome(ctx.Steps, "editor_tests") != "success" {
				lines = append(lines, "", "Installed editor coverage is incomplete.")
			}
			lines = append(lines,
				"",
				"<details>",
				"<summary>Profile results</summary>",
				"",
				"| VS Code | Profile | Result |",
				"| --- | --- | --- |",
			)
			for _, p := range actual.Profiles {
				lines = append(lines, fmt.Sprintf("| %s | %s | %s |", escapeMD(p.Version), escapeMD(p.Mode), profileResultText[p.Status]))
			}
			lines = append(lines, "", "</details>")
		}
	}

	return strings.Join(lines, "\n") + "\n", nil
}

func readEvidence(path string) (any, error) {
	if path == "" {
		return nil, errors.New("checkpoint was not supplied")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > evidenceLimit {
		return nil, errors.New("checkpoint is not a bounded regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() > evidenceLimit {
		return nil, errors.New("checkpoint identity changed")
	}
	data, err := io.ReadAll(io.LimitReader(f, evidenceLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > evidenceLimit {
		return nil, errors.New("checkpoint exceeded the size limit")
	}
	var parsed any
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, err
	}
	return parsed, nil
}

func parseContext(text string) (map[string]any, error) {
	if text == "" || len(text) > evidenceLimit {
		return nil, errors.New("CI summary context is missing or exceeds 256 KiB")
	}
	var parsed any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return nil, errors.New("CI summary context is malformed or is not an object")
	}
	obj, ok := parsed.(map[string]any)
	if !ok {
		return nil, errors.New("CI summary context must be an object")
	}
	return obj, nil
}

func writeSummary(root string, cfg config, kind string, env map[string]string, stdout io.Writer) (string, error) {
	ctx := summaryContext{
		JobStatus:  env["CI_SUMMARY_JOB_STATUS"],
		Target:     env["CI_SUMMARY_TARGET"],
		Commit:     env["GITHUB_SHA"],
		RunID:      env["GITHUB_RUN_ID"],
		Attempt:    env["GITHUB_RUN_ATTEMPT"],
		Repository: env["GITHUB_REPOSITORY"],
		ServerURL:  env["GITHUB_SERVER_URL"],
	}
	var reportingErr error
	if steps, err := parseContext(env["CI_SUMMARY_STEPS"]); err != nil {
		reportingErr = err
	} else {
		ctx.Steps = steps
	}
	if kind == "required" {
		if needs, err := parseContext(env["CI_SUMMARY_NEEDS"]); err != nil && reportingErr == nil {
			reportingErr = err
		} else if err == nil {
			ctx.Needs = needs
		}
	}
	if kind == "acceptance" {
		if hr, err := readEvidence(env["CI_SUMMARY_HOST_RESULTS"]); err != nil {
			ctx.HostUnavailable = "checkpoint is missing, unreadable, malformed or exceeds 256 KiB"
		} else {
			ctx.HostResults = hr
		}
	}
	if kind == "check" {
		if meta, err := readEvidence(filepath.Join(root, "dist/vsix-artifacts.json")); err == nil {
			ctx.PackageMetadata = meta
		}
	}

	md, err := cfg.renderSummary(kind, ctx)
	if err != nil {
		return "", err
	}
	if dest := env["GITHUB_STEP_SUMMARY"]; dest != "" {
		f, err := os.OpenFile(dest, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return "", err
		}
		_, writeErr := io.WriteString(f, md)
		closeErr := f.Close()
		if writeErr != nil {
			return "", writeErr
		}
		if closeErr != nil {
			return "", closeErr
		}
	} else if stdout != nil {
		_, _ = io.WriteString(stdout, md)
	}

	if reportingErr == nil && kind == "acceptance" && stepOutcome(ctx.Steps, "editor_tests") == "success" {
		actual := cfg.validateHostResults(ctx.HostResults, ctx)
		if actual == nil || actual.Status != "passed" {
			reportingErr = errors.New("the editor test step succeeded without valid completed profile evidence for this target, commit and run attempt")
		}
	}
	return md, reportingErr
}
