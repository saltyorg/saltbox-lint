package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func sampleConfig(goVer, dbMod string) string {
	return `{"config":{"protocol_version":"v1.0.0","scanner_name":"govulncheck","scanner_version":"` + scannerVersion + `","scan_level":"symbol","scan_mode":"source","go_version":"` + goVer + `","db_last_modified":"` + dbMod + `"}}` + "\n" +
		`{"SBOM":{"roots":["example.test/app"],"modules":[{"path":"example.test/app","version":"v0.0.0"}]}}` + "\n"
}

func TestClassifyDistinguishesDiscoveredImportedAndReachable(t *testing.T) {
	raw := sampleConfig("go1.27.5", "2026-10-01T00:00:00Z") +
		`{"finding":{"osv":"GO-2026-0001","trace":[{"module":"example.test/a","version":"v1.0.0"}]}}` + "\n" +
		`{"finding":{"osv":"GO-2026-0002","trace":[{"module":"example.test/b","version":"v1.0.0","package":"example.test/b/pkg"}]}}` + "\n" +
		`{"finding":{"osv":"GO-2026-0003","fixed_version":"v1.0.1","trace":[{"module":"example.test/c","version":"v1.0.0","package":"example.test/c/pkg","function":"Vuln"}]}}` + "\n"

	stream, err := decodeStream(raw)
	if err != nil {
		t.Fatal(err)
	}
	cls, err := classify(stream, "go1.27.5")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cls.Discovered, []string{"GO-2026-0001", "GO-2026-0002", "GO-2026-0003"}) {
		t.Fatalf("discovered=%q", cls.Discovered)
	}
	if !slices.Equal(cls.Imported, []string{"GO-2026-0002", "GO-2026-0003"}) {
		t.Fatalf("imported=%q", cls.Imported)
	}
	if !slices.Equal(cls.Reachable, []string{"GO-2026-0003"}) {
		t.Fatalf("reachable=%q", cls.Reachable)
	}
}

func TestClassifyRejectsMalformedFindingWhilePreservingValidEvidence(t *testing.T) {
	raw := sampleConfig("go1.27.5", "2026-10-01T00:00:00Z") +
		`{"finding":{"osv":"GO-2026-0003","trace":[{"module":"example.test/c","package":"example.test/c/pkg","function":"Vuln"}]}}` + "\n" +
		`{"finding":{"osv":"NOT-AN-ID","trace":[{"module":"example.test/d"}]}}` + "\n"

	stream, err := decodeStream(raw)
	if err != nil {
		t.Fatal(err)
	}
	_, err = classify(stream, "go1.27.5")
	var mf *malformedFindingError
	if !errors.As(err, &mf) {
		t.Fatalf("expected *malformedFindingError, got %v", err)
	}
	if !slices.Equal(mf.classification.Reachable, []string{"GO-2026-0003"}) {
		t.Fatalf("valid reachable finding should be preserved: %q", mf.classification.Reachable)
	}
}

func TestScanProtocolMarksDatabaseMismatchInconclusive(t *testing.T) {
	rec := &scopeRecord{Name: "root"}
	errs := scanProtocol(func() (string, error) {
		return sampleConfig("go1.27.5", "2026-09-01T00:00:00Z"), nil
	}, rec, t.TempDir(), "go1.27.5", "2026-10-01T00:00:00Z")
	if len(errs) == 0 || rec.Status != "inconclusive" {
		t.Fatalf("expected inconclusive on db mismatch, got status=%s errs=%+v", rec.Status, errs)
	}
}

func TestLocalAdvisoriesFlagsMainAndReplacedModulesOnly(t *testing.T) {
	mods := []scopeModule{
		{Path: "github.com/saltyorg/saltbox-lint", Main: true},
		{Path: "github.com/goccy/go-yaml", Replacement: &replacementInfo{Path: "./third_party/go-yaml"}},
		{Path: "github.com/spf13/cobra"},
	}
	advs := []advisoryDoc{
		{ID: "GO-2026-1111", Affected: []struct {
			Package struct {
				Name string `json:"name"`
			} `json:"package"`
		}{{Package: struct {
			Name string `json:"name"`
		}{Name: "github.com/goccy/go-yaml"}}}},
		{ID: "GO-2026-2222", Withdrawn: "2026-10-02T00:00:00Z", Affected: []struct {
			Package struct {
				Name string `json:"name"`
			} `json:"package"`
		}{{Package: struct {
			Name string `json:"name"`
		}{Name: "github.com/goccy/go-yaml"}}}},
		{ID: "GO-2026-3333", Affected: []struct {
			Package struct {
				Name string `json:"name"`
			} `json:"package"`
		}{{Package: struct {
			Name string `json:"name"`
		}{Name: "github.com/spf13/cobra"}}}},
	}
	got := localAdvisories(mods, advs)
	if len(got) != 1 || got[0].OSV != "GO-2026-1111" || got[0].Module != "github.com/goccy/go-yaml" {
		t.Fatalf("unexpected local advisories: %+v", got)
	}
}

func TestScannerEnvironmentStripsGOVERSIONAndSetsReadonly(t *testing.T) {
	t.Setenv("GOVERSION", "go1.99.0")
	t.Setenv("GOFLAGS", "-tags=custom")
	t.Setenv("GOWORK", "/tmp/go.work")
	env := scannerEnvironment()
	for _, entry := range env {
		if strings.HasPrefix(entry, "GOVERSION=") {
			t.Fatalf("GOVERSION was not stripped: %s", entry)
		}
	}
	if !slices.Contains(env, "GOFLAGS=-mod=readonly") || !slices.Contains(env, "GOWORK=off") {
		t.Fatalf("expected GOFLAGS=-mod=readonly and GOWORK=off in env")
	}
}
