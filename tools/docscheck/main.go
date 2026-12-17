// Command docscheck validates maintained Markdown links offline and checks or
// refreshes generated platform support documentation.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const repositoryPrefix = "https://github.com/saltyorg/saltbox-lint/"

var (
	fencePattern      = regexp.MustCompile(`^ {0,3}(` + "`{3,}" + `|~{3,})(.*)$`)
	headingPattern    = regexp.MustCompile(`(?m)^ {0,3}#{1,6}\s+(.+?)\s*#*\s*$`)
	mdLinkLabelStrip  = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	htmlTagPattern    = regexp.MustCompile(`<[^>]*>`)
	htmlIDPattern     = regexp.MustCompile(`<[^>]*\bid=["']([^"']+)["'][^>]*>`)
	refDefPattern     = regexp.MustCompile(`(?m)^ {0,3}\[([^\]]+)\]:\s*(<[^>]+>|\S+)`)
	inlineLinkPattern = regexp.MustCompile(`!?\[([^\]\n]*)\]\(\s*(<[^>\n]+>|[^\s)]+)(?:\s+["'][^\n]*?["'])?\s*\)`)
	refLinkPattern    = regexp.MustCompile(`!?\[([^\]\n]+)\]\[([^\]\n]*)\]`)
	shortcutRef       = regexp.MustCompile(`!?\[([^\]\n]+)\]`)
	htmlAttrPattern   = regexp.MustCompile(`\b(?:href|src)=["']([^"']+)["']`)
	schemePattern     = regexp.MustCompile(`(?i)^[a-z][a-z\d+.-]*:`)
	repoMainPattern   = regexp.MustCompile(`^(?:blob|tree)/main/(.+)$`)
	privateLinkRegex  = regexp.MustCompile(`(?:/opt/dev/codex-docs|file://)`)
	wsCollapse        = regexp.MustCompile(`\s+`)
)

func main() {
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := run(root, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(root string, args []string) error {
	switch {
	case len(args) == 0:
		docs, err := maintainedDocuments(root)
		if err != nil {
			return err
		}
		var allErrors []string
		for _, doc := range docs {
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(doc)))
			if err != nil {
				return err
			}
			if privateLinkRegex.Match(data) {
				allErrors = append(allErrors, fmt.Sprintf("%s: contains private local path or file:// link", doc))
			}
			allErrors = append(allErrors, checkDocument(root, doc)...)
		}
		if len(allErrors) > 0 {
			return errors.New(strings.Join(allErrors, "\n"))
		}
		fmt.Println("Maintained documentation links passed (offline).")
		return nil
	case len(args) == 1 && args[0] == "--platforms-check":
		targets, order, err := loadTargets(filepath.Join(root, "extension/scripts/targets.json"))
		if err != nil {
			return err
		}
		return checkPlatforms(filepath.Join(root, "docs/platforms.md"), platformDocument(targets, order))
	case len(args) == 1 && args[0] == "--platforms-write":
		targets, order, err := loadTargets(filepath.Join(root, "extension/scripts/targets.json"))
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(root, "docs/platforms.md"), []byte(platformDocument(targets, order)), 0o644)
	default:
		return errors.New("usage: go run ./tools/docscheck [--platforms-check | --platforms-write]")
	}
}

func withoutFences(markdown string) string {
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	fence := ""
	out := make([]string, len(lines))
	for i, line := range lines {
		m := fencePattern.FindStringSubmatch(line)
		if fence != "" {
			if m != nil && m[1][0] == fence[0] && len(m[1]) >= len(fence) && strings.TrimSpace(m[2]) == "" {
				fence = ""
			}
			out[i] = ""
			continue
		}
		if m != nil {
			fence = m[1]
			out[i] = ""
			continue
		}
		out[i] = line
	}
	return strings.Join(out, "\n")
}

// stripInlineCode strips markdown backtick code spans on a single line.
// When keepInsideBracket is true, code inside [...] labels keeps its inner text.
func stripInlineCode(text string, keepInsideBracket bool) string {
	var b strings.Builder
	b.Grow(len(text))
	i := 0
	for i < len(text) {
		if text[i] != '`' {
			b.WriteByte(text[i])
			i++
			continue
		}
		j := i
		for j < len(text) && text[j] == '`' {
			j++
		}
		delimLen := j - i
		delim := text[i:j]
		// Find matching closing backtick run on the same line.
		lineEnd := strings.IndexByte(text[j:], '\n')
		searchEnd := len(text)
		if lineEnd >= 0 {
			searchEnd = j + lineEnd
		}
		closeIdx := -1
		for k := j; k+delimLen <= searchEnd; k++ {
			if text[k:k+delimLen] == delim {
				// Ensure exact delimiter length (not part of a longer run).
				beforeOK := k == j || text[k-1] != '`'
				afterOK := k+delimLen == searchEnd || text[k+delimLen] != '`'
				if beforeOK && afterOK {
					closeIdx = k
					break
				}
			}
		}
		if closeIdx < 0 {
			b.WriteString(delim)
			i = j
			continue
		}
		if keepInsideBracket {
			before := text[:i]
			if strings.LastIndexByte(before, '[') > strings.LastIndexByte(before, ']') {
				b.WriteString(text[j:closeIdx])
			}
		}
		i = closeIdx + delimLen
	}
	return b.String()
}

func slugify(heading string) string {
	s := mdLinkLabelStrip.ReplaceAllString(heading, "$1")
	s = htmlTagPattern.ReplaceAllString(s, "")
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' || r == '-':
			b.WriteRune(r)
		case unicode.IsSpace(r):
			b.WriteByte('-')
		}
	}
	return b.String()
}

func anchors(markdown string) map[string]struct{} {
	stripped := withoutFences(markdown)
	found := map[string]struct{}{}
	counts := map[string]int{}
	for _, m := range headingPattern.FindAllStringSubmatch(stripped, -1) {
		slug := slugify(m[1])
		count := counts[slug]
		candidate := slug
		if count > 0 {
			candidate = fmt.Sprintf("%s-%d", slug, count)
		}
		for _, exists := found[candidate]; exists; _, exists = found[candidate] {
			count++
			candidate = fmt.Sprintf("%s-%d", slug, count)
		}
		counts[slug] = count + 1
		found[candidate] = struct{}{}
	}
	noCode := stripInlineCode(stripped, false)
	for _, m := range htmlIDPattern.FindAllStringSubmatch(noCode, -1) {
		found[m[1]] = struct{}{}
	}
	return found
}

func normalizeLabel(label string) string {
	return strings.ToLower(wsCollapse.ReplaceAllString(strings.TrimSpace(label), " "))
}

func trimAngle(s string) string {
	return strings.TrimSuffix(strings.TrimPrefix(s, "<"), ">")
}

func destinations(markdown string) []string {
	text := withoutFences(markdown)
	refs := map[string]string{}
	for _, m := range refDefPattern.FindAllStringSubmatch(text, -1) {
		refs[normalizeLabel(m[1])] = trimAngle(m[2])
	}
	prose := stripInlineCode(text, true)
	var results []string
	for _, m := range inlineLinkPattern.FindAllStringSubmatch(prose, -1) {
		results = append(results, trimAngle(m[2]))
	}
	for _, m := range refLinkPattern.FindAllStringSubmatch(prose, -1) {
		rawLabel := m[2]
		if rawLabel == "" {
			rawLabel = m[1]
		}
		label := normalizeLabel(rawLabel)
		if dest, ok := refs[label]; ok {
			results = append(results, dest)
		} else {
			results = append(results, "missing-reference:"+label)
		}
	}
	for _, loc := range shortcutRef.FindAllStringSubmatchIndex(prose, -1) {
		end := loc[1]
		if end < len(prose) && (prose[end] == '(' || prose[end] == ':' || prose[end] == '[') {
			continue
		}
		label := normalizeLabel(prose[loc[2]:loc[3]])
		if dest, ok := refs[label]; ok {
			results = append(results, dest)
		}
	}
	for _, m := range htmlAttrPattern.FindAllStringSubmatch(prose, -1) {
		results = append(results, m[1])
	}
	return results
}

func checkDocument(base, document string) []string {
	absBase, err := filepath.Abs(base)
	if err != nil {
		return []string{fmt.Sprintf("%s: %v", document, err)}
	}
	data, err := os.ReadFile(filepath.Join(absBase, filepath.FromSlash(document)))
	if err != nil {
		return []string{fmt.Sprintf("%s: %v", document, err)}
	}
	var errs []string
	for _, rawDest := range destinations(string(data)) {
		if err := validateDestination(absBase, document, rawDest); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %s: %v", document, rawDest, err))
		}
	}
	return errs
}

func validateDestination(absBase, document, destination string) error {
	if strings.HasPrefix(destination, "missing-reference:") {
		return errors.New(destination)
	}
	if strings.HasPrefix(destination, repositoryPrefix) {
		m := repoMainPattern.FindStringSubmatch(destination[len(repositoryPrefix):])
		if m == nil {
			return nil
		}
		destination = "/" + m[1]
	} else if schemePattern.MatchString(destination) || strings.HasPrefix(destination, "//") {
		return nil
	}

	pathAndQuery, fragment, hasFragment := strings.Cut(destination, "#")
	rawPath, _, _ := strings.Cut(pathAndQuery, "?")
	decodedPath, err := url.PathUnescape(rawPath)
	if err != nil {
		return err
	}

	var target string
	if strings.HasPrefix(decodedPath, "/") {
		target = filepath.Join(absBase, filepath.FromSlash(strings.TrimPrefix(decodedPath, "/")))
	} else if decodedPath == "" {
		target = filepath.Join(absBase, filepath.FromSlash(document))
	} else {
		target = filepath.Join(absBase, filepath.Dir(filepath.FromSlash(document)), filepath.FromSlash(decodedPath))
	}

	rel, err := filepath.Rel(absBase, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return errors.New("path escapes repository")
	}

	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	if hasFragment && fragment != "" {
		if !info.Mode().IsRegular() {
			return errors.New("anchor target is not a file")
		}
		if strings.HasSuffix(target, ".md") {
			decodedFragment, err := url.PathUnescape(fragment)
			if err != nil {
				return err
			}
			targetData, err := os.ReadFile(target)
			if err != nil {
				return err
			}
			if _, ok := anchors(string(targetData))[decodedFragment]; !ok {
				return fmt.Errorf("missing anchor #%s", fragment)
			}
		}
	}
	return nil
}

func maintainedDocuments(base string) ([]string, error) {
	docs := []string{
		"README.md",
		"extension/README.md",
		"extension/CHANGELOG.md",
		"extension/PRIVACY.md",
		"extension/SUPPORT.md",
		"tools/qualification/README.md",
		"tools/oracles/README.md",
		"highlight/ASSETS.md",
		"highlight/testdata/README.md",
		"highlight/semantics/testdata/README.md",
	}
	entries, err := os.ReadDir(filepath.Join(base, "docs"))
	if err != nil {
		return nil, err
	}
	var docFiles []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
			docFiles = append(docFiles, "docs/"+entry.Name())
		}
	}
	slices.Sort(docFiles)
	return append(docs, docFiles...), nil
}

// loadTargets reads the target map preserving JSON key order.
func loadTargets(path string) (map[string][2]string, []string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, nil, fmt.Errorf("expected JSON object in %s", path)
	}
	targets := map[string][2]string{}
	var order []string
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, nil, fmt.Errorf("expected string key in %s", path)
		}
		var pair [2]string
		if err := dec.Decode(&pair); err != nil {
			return nil, nil, err
		}
		targets[key] = pair
		order = append(order, key)
	}
	return targets, order, nil
}

func platformDocument(targets map[string][2]string, order []string) string {
	native := map[string]struct{}{}
	rows := make([]string, 0, len(order))
	for _, target := range order {
		pair := targets[target]
		goos, goarch := pair[0], pair[1]
		native[goos+"/"+goarch] = struct{}{}
		ext := "tar.gz"
		if goos == "windows" {
			ext = "zip"
		}
		archive := fmt.Sprintf("saltbox-lint_VERSION_%s_%s.%s", goos, goarch, ext)
		rows = append(rows, fmt.Sprintf("| %s | %s/%s | `%s` | `saltbox-lint-VERSION-%s.vsix` |", target, goos, goarch, archive, target))
	}
	return fmt.Sprintf(`# Supported platforms

<!-- Generated by tools/docscheck. Run make docs-update to refresh. -->

The packaging target map in [targets.json](../extension/scripts/targets.json)
is authoritative. %d VSIX targets share %d standalone CLI targets. Replace
`+"`VERSION`"+` with the published version without its leading `+"`v`"+`, such as `+"`0.1.0`"+`.

| Extension host target | CLI target | Standalone archive | VSIX package |
| --- | --- | --- | --- |
%s

Choose the VSIX for the machine running the workspace extension host, which can
be a remote machine. The desktop's OS and architecture may differ. Alpine uses
the CGO-free Linux CLI for the same architecture. Its packaged binaries receive
musl probes; Alpine does not run the full installed editor host suite.

All %d native targets run source and packaged acceptance checks. Windows arm64
has no Go race runtime; the other native targets run race checks too.
Installed extension tests run at both configured editor versions on all native
targets. These describe required coverage, not evidence for a particular
release. Inspect that release commit's CI before claiming it passed.

See [CLI installation](../README.md#install),
[extension installation](../extension/README.md#platforms-and-installation), and
[release validation](extension-release.md).
`, len(rows), len(native), strings.Join(rows, "\n"), len(native))
}

func checkPlatforms(path, expected string) error {
	actual, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if string(actual) != expected {
		return errors.New("docs/platforms.md is stale; run make docs-update")
	}
	return nil
}
