package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/saltyorg/saltbox-lint/tools/internal/gosource"
)

func TestCIRaceSplitMatchesFullProjectPackagesOnce(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	files, err := gosource.SourceFiles(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	discovered, err := gosource.Packages(t.Context(), root, files, nil)
	if err != nil {
		t.Fatal(err)
	}

	workflowBytes, err := os.ReadFile(filepath.Join(root, ".github/workflows/ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`go run \./tools/gocheck ((?:--\S+ )*)go test -race`)
	matches := pattern.FindAllStringSubmatch(string(workflowBytes), -1)
	if len(matches) != 2 {
		t.Fatalf("want 2 split CI race steps, got %d", len(matches))
	}

	var covered []string
	maintainedRuns := 0
	for _, m := range matches {
		flags := strings.Fields(m[1])
		opts, rest, err := gosource.ParsePackageOptions(flags)
		if err != nil {
			t.Fatalf("parse %q: %v", m[1], err)
		}
		if len(rest) != 0 {
			t.Fatalf("unexpected trailing args in %q", m[1])
		}
		selected, err := gosource.SelectPackages(discovered, opts)
		if err != nil {
			t.Fatalf("select %q: %v", m[1], err)
		}
		covered = append(covered, selected...)
		if len(opts.Only) == 0 {
			maintainedRuns++
		}
	}
	if maintainedRuns != 1 {
		t.Fatalf("maintained modules must run once across split race steps, got %d", maintainedRuns)
	}
	slices.Sort(covered)
	want := slices.Clone(discovered)
	slices.Sort(want)
	if !slices.Equal(covered, want) {
		t.Fatalf("split race coverage %q differs from discovered %q", covered, want)
	}

	makefileBytes, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	makefile := string(makefileBytes)
	if !strings.Contains(makefile, "\tgo run ./tools/gocheck go test -race\n") {
		t.Fatal("Makefile must run unfiltered gocheck race tests")
	}
	if strings.Contains(makefile, "tools/gocheck --only=") || strings.Contains(makefile, "tools/gocheck --except=") {
		t.Fatal("Makefile must not split gocheck race tests")
	}
}
