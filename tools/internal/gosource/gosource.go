package gosource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/saltyorg/saltbox-lint/tools/internal/procrun"
)

// MaintainedModule describes an in-tree replacement Go module that receives its
// own test, vet, lint, tidy, and vulnerability scanner scope.
type MaintainedModule struct {
	Directory string
	Name      string
	Path      string
	Packages  []string
}

// PackageOptions holds leading --only or --except package filters.
type PackageOptions struct {
	Only   []string
	Except []string
}

var sha256Pattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

// MaintainedModules returns maintained replacement modules present in files.
func MaintainedModules(root string, files []string) []MaintainedModule {
	const directory = "third_party/go-yaml"
	if !slices.Contains(files, directory+"/go.mod") {
		return nil
	}
	dirs := map[string]struct{}{}
	prefix := directory + "/"
	for _, file := range files {
		if !strings.HasPrefix(file, prefix) || !strings.HasSuffix(file, ".go") {
			continue
		}
		rel := file[len(prefix):]
		parts := strings.Split(rel, "/")
		folders := parts[:len(parts)-1]
		if excludedFolder(folders) || hasNestedGoMod(filepath.Join(root, directory), folders) {
			continue
		}
		if len(folders) == 0 {
			dirs["."] = struct{}{}
		} else {
			dirs["./"+strings.Join(folders, "/")] = struct{}{}
		}
	}
	pkgs := make([]string, 0, len(dirs))
	for d := range dirs {
		pkgs = append(pkgs, d)
	}
	slices.Sort(pkgs)
	return []MaintainedModule{{
		Directory: directory,
		Name:      "go-yaml",
		Path:      "github.com/goccy/go-yaml",
		Packages:  pkgs,
	}}
}

func excludedFolder(folders []string) bool {
	for _, part := range folders {
		if part == "testdata" || part == "vendor" || strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_") {
			return true
		}
	}
	return false
}

func hasNestedGoMod(base string, folders []string) bool {
	cur := base
	for _, folder := range folders {
		cur = filepath.Join(cur, folder)
		if _, err := os.Stat(filepath.Join(cur, "go.mod")); err == nil {
			return true
		}
	}
	return false
}

func withLocaleC(env []string) []string {
	if env == nil {
		env = os.Environ()
	}
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if strings.HasPrefix(entry, "LC_ALL=") {
			continue
		}
		out = append(out, entry)
	}
	return append(out, "LC_ALL=C")
}

// SourceFiles returns the sorted list of current project source file paths
// (using forward slashes relative to root).
func SourceFiles(ctx context.Context, root string) ([]string, error) {
	gitArgs := []string{"ls-files", "--cached", "--others", "--exclude-standard", "-z"}
	captureGit := func() ([]string, error) {
		res, err := procrun.Run(ctx, "git", gitArgs, procrun.Options{
			Phase:          "project Go source discovery",
			Dir:            root,
			Env:            withLocaleC(nil),
			MaxOutputBytes: 16 * 1024 * 1024,
		})
		if err != nil {
			return nil, err
		}
		return strings.Split(res.Stdout, "\x00"), nil
	}

	_, provErr := os.Stat(filepath.Join(root, "SOURCE-PROVENANCE.json"))
	_, gitDirErr := os.Stat(filepath.Join(root, ".git"))

	var files []string
	if provErr == nil && errors.Is(gitDirErr, os.ErrNotExist) {
		// An unpacked archive may live inside an ignored directory of another
		// checkout. Prefer Git whenever this module actually has Git inputs.
		candidates, err := captureGit()
		if err != nil {
			var ce *procrun.CommandError
			noRepo := errors.As(err, &ce) && ce.HasExit && ce.ExitCode == 128 &&
				strings.HasPrefix(ce.Stderr, "fatal: not a git repository")
			noGit := errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist)
			if !noRepo && !noGit {
				return nil, err
			}
			candidates = nil
		}
		if slices.Contains(candidates, "go.mod") {
			files = candidates
		} else {
			var err error
			files, err = provenanceInputs(filepath.Join(root, "SOURCE-PROVENANCE.json"))
			if err != nil {
				return nil, err
			}
		}
	} else {
		var err error
		files, err = captureGit()
		if err != nil {
			return nil, err
		}
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}

	unique := map[string]struct{}{}
	for _, f := range files {
		if f != "" {
			unique[f] = struct{}{}
		}
	}
	sorted := make([]string, 0, len(unique))
	for f := range unique {
		sorted = append(sorted, f)
	}
	slices.Sort(sorted)

	selected := make([]string, 0, len(sorted))
	for _, file := range sorted {
		if filepath.IsAbs(file) || strings.HasPrefix(file, "/") {
			return nil, fmt.Errorf("source input escapes the module: %s", file)
		}
		resolved := filepath.Join(absRoot, filepath.FromSlash(file))
		rel, err := filepath.Rel(absRoot, resolved)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("source input escapes the module: %s", file)
		}
		info, err := os.Lstat(resolved)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		if info.IsDir() {
			continue
		}
		selected = append(selected, file)
	}

	// Preserve existing ignored go.mod boundaries above any .go file for tidy snapshots.
	inputSet := map[string]struct{}{}
	for _, f := range selected {
		inputSet[f] = struct{}{}
	}
	for _, file := range selected {
		if !strings.HasSuffix(file, ".go") {
			continue
		}
		parts := strings.Split(file, "/")
		folders := parts[:len(parts)-1]
		for count := 1; count <= len(folders); count++ {
			marker := strings.Join(folders[:count], "/") + "/go.mod"
			if _, err := os.Stat(filepath.Join(absRoot, filepath.FromSlash(marker))); err == nil {
				inputSet[marker] = struct{}{}
			}
		}
	}
	result := make([]string, 0, len(inputSet))
	for f := range inputSet {
		result = append(result, f)
	}
	slices.Sort(result)
	return result, nil
}

func provenanceInputs(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("invalid SOURCE-PROVENANCE.json: %w", err)
	}
	inputsRaw, ok := raw["inputs"]
	if !ok {
		return nil, errors.New("source provenance must contain an inputs object")
	}
	var inputs map[string]any
	if err := json.Unmarshal(inputsRaw, &inputs); err != nil || inputs == nil {
		return nil, errors.New("source provenance must contain an inputs object")
	}
	out := make([]string, 0, len(inputs))
	for k, v := range inputs {
		h, ok := v.(string)
		if k == "" || !ok || !sha256Pattern.MatchString(h) {
			return nil, errors.New("source provenance inputs must map paths to SHA-256 hashes")
		}
		out = append(out, k)
	}
	return out, nil
}

// Packages returns the sorted project-relative Go package directories matching
// active build constraints (GOOS/GOARCH/tags).
func Packages(ctx context.Context, root string, files []string, env []string) ([]string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	dirSet := map[string]struct{}{}
	for _, file := range files {
		if !strings.HasSuffix(file, ".go") {
			continue
		}
		parts := strings.Split(file, "/")
		skip := false
		for _, part := range parts {
			if strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_") {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		folders := parts[:len(parts)-1]
		if excludedFolder(folders) || hasNestedGoMod(absRoot, folders) {
			continue
		}
		if len(folders) == 0 {
			dirSet["."] = struct{}{}
		} else {
			dirSet["./"+strings.Join(folders, "/")] = struct{}{}
		}
	}
	if len(dirSet) == 0 {
		return nil, errors.New("no project Go source directories found")
	}
	dirs := make([]string, 0, len(dirSet))
	for d := range dirSet {
		dirs = append(dirs, d)
	}
	slices.Sort(dirs)

	args := append([]string{
		"list",
		"-e",
		"-f",
		`{{if or .GoFiles .CgoFiles .TestGoFiles .XTestGoFiles .InvalidGoFiles}}{{.Dir}}{{end}}{{"\x00"}}`,
	}, dirs...)
	res, err := procrun.Run(ctx, "go", args, procrun.Options{
		Phase:          "project Go source discovery",
		Dir:            absRoot,
		Env:            withLocaleC(env),
		MaxOutputBytes: 16 * 1024 * 1024,
	})
	if err != nil {
		return nil, err
	}

	raw := strings.ReplaceAll(res.Stdout, "\x00\r\n", "\x00\n")
	parts := strings.Split(raw, "\x00\n")
	selected := make([]string, 0, len(parts))
	for _, entry := range parts {
		if entry != "" {
			selected = append(selected, entry)
		}
	}
	if len(selected) == 0 {
		return nil, errors.New("no project Go packages match the current build constraints")
	}

	canonicalRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(selected))
	for _, dir := range selected {
		canonicalDir, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(canonicalRoot, canonicalDir)
		if err != nil {
			return nil, err
		}
		slash := filepath.ToSlash(rel)
		if slash == ".." || strings.HasPrefix(slash, "../") || filepath.IsAbs(rel) {
			return nil, fmt.Errorf("package %s is outside the project %s", dir, root)
		}
		if slash == "." || slash == "" {
			out = append(out, ".")
		} else {
			out = append(out, "./"+slash)
		}
	}
	return out, nil
}

// ParsePackageOptions splits leading --only= and --except= flags from command args.
func ParsePackageOptions(argv []string) (PackageOptions, []string, error) {
	var opts PackageOptions
	index := 0
	for ; index < len(argv); index++ {
		arg := argv[index]
		var list *[]string
		var raw string
		switch {
		case strings.HasPrefix(arg, "--only="):
			list = &opts.Only
			raw = arg[len("--only="):]
		case strings.HasPrefix(arg, "--except="):
			list = &opts.Except
			raw = arg[len("--except="):]
		default:
			goto done
		}
		names := strings.Split(raw, ",")
		for _, name := range names {
			if name == "" {
				return PackageOptions{}, nil, fmt.Errorf("empty package name in %s", arg)
			}
		}
		*list = append(*list, names...)
	}
done:
	if len(opts.Only) > 0 && len(opts.Except) > 0 {
		return PackageOptions{}, nil, errors.New("use --only or --except, not both")
	}
	return opts, argv[index:], nil
}

// SelectPackages filters discovered packages using --only or --except.
func SelectPackages(discovered []string, opts PackageOptions) ([]string, error) {
	named := opts.Only
	if len(named) == 0 {
		named = opts.Except
	}
	var unknown []string
	for _, name := range named {
		if !slices.Contains(discovered, name) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf("unknown project Go packages: %s", strings.Join(unknown, ", "))
	}
	var selected []string
	if len(opts.Only) > 0 {
		for _, pkg := range discovered {
			if slices.Contains(opts.Only, pkg) {
				selected = append(selected, pkg)
			}
		}
	} else {
		for _, pkg := range discovered {
			if !slices.Contains(opts.Except, pkg) {
				selected = append(selected, pkg)
			}
		}
	}
	if len(selected) == 0 {
		return nil, errors.New("no project Go packages selected")
	}
	return selected, nil
}
