package gosource

import (
	"slices"
	"strings"
	"testing"
)

func TestParsePackageOptions(t *testing.T) {
	opts, rest, err := ParsePackageOptions([]string{"--only=./lint,./cmd", "go", "test", "-race"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(opts.Only, []string{"./lint", "./cmd"}) || len(opts.Except) != 0 {
		t.Fatalf("unexpected opts: %+v", opts)
	}
	if !slices.Equal(rest, []string{"go", "test", "-race"}) {
		t.Fatalf("unexpected rest: %q", rest)
	}

	opts, rest, err = ParsePackageOptions([]string{"--except=./lint", "go", "test", "-race"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(opts.Except, []string{"./lint"}) || !slices.Equal(rest, []string{"go", "test", "-race"}) {
		t.Fatalf("unexpected except parse: %+v %q", opts, rest)
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--only=", "go", "test"}, "empty package name"},
		{[]string{"--only=./lint,", "go", "test"}, "empty package name"},
		{[]string{"--only=./lint", "--except=./cmd", "go", "test"}, "not both"},
	} {
		_, _, err := ParsePackageOptions(tc.args)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), tc.want) {
			t.Errorf("%q: want error containing %q, got %v", tc.args, tc.want, err)
		}
	}
}

func TestSelectPackages(t *testing.T) {
	discovered := []string{".", "./cmd", "./lint", "./report"}

	only, err := SelectPackages(discovered, PackageOptions{Only: []string{"./lint"}})
	if err != nil || !slices.Equal(only, []string{"./lint"}) {
		t.Fatalf("only=%q err=%v", only, err)
	}
	except, err := SelectPackages(discovered, PackageOptions{Except: []string{"./lint"}})
	if err != nil || !slices.Equal(except, []string{".", "./cmd", "./report"}) {
		t.Fatalf("except=%q err=%v", except, err)
	}
	if _, err := SelectPackages(discovered, PackageOptions{Only: []string{"./missing"}}); err == nil || !strings.Contains(err.Error(), "unknown project Go packages: ./missing") {
		t.Fatalf("expected unknown error, got %v", err)
	}
	if _, err := SelectPackages(discovered, PackageOptions{Except: discovered}); err == nil || !strings.Contains(err.Error(), "no project Go packages selected") {
		t.Fatalf("expected empty selection error, got %v", err)
	}
}
