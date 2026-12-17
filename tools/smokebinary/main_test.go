package main

import "testing"

func TestExpectedHostMapping(t *testing.T) {
	for _, tc := range []struct {
		target   string
		wantOS   string
		wantArch string
	}{
		{"linux-x64", "linux", "amd64"},
		{"linux-arm64", "linux", "arm64"},
		{"alpine-x64", "linux", "amd64"},
		{"alpine-arm64", "linux", "arm64"},
		{"darwin-x64", "darwin", "amd64"},
		{"darwin-arm64", "darwin", "arm64"},
		{"win32-x64", "windows", "amd64"},
		{"win32-arm64", "windows", "arm64"},
	} {
		gotOS, gotArch, err := expectedHost(tc.target)
		if err != nil || gotOS != tc.wantOS || gotArch != tc.wantArch {
			t.Errorf("%s: got %s/%s err=%v, want %s/%s", tc.target, gotOS, gotArch, err, tc.wantOS, tc.wantArch)
		}
	}
}
