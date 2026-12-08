package cmd

import (
	"testing"

	"github.com/saltyorg/saltbox-lint/lint"
)

func TestSaltboxRootOptions(t *testing.T) {
	for _, tc := range []struct {
		name, flag, env, ci, root, fallback string
		required                            bool
	}{
		{"flag wins", "/flag", "/env", "", "/flag", lint.DefaultSaltboxRoot, false},
		{"environment", "", "/env", "", "/env", lint.DefaultSaltboxRoot, false},
		{"nothing set", "", "", "", "", lint.DefaultSaltboxRoot, false},
		{"CI requires a setting", "", "", "true", "", "", true},
		{"CI with environment", "", "/env", "true", "/env", "", true},
		{"other CI value", "", "", "1", "", lint.DefaultSaltboxRoot, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(saltboxRootVariable, tc.env)
			t.Setenv("CI", tc.ci)
			root, fallback, required := saltboxRootOptions(tc.flag)
			if root != tc.root || fallback != tc.fallback || required != tc.required {
				t.Fatalf("got %q %q %v want %q %q %v", root, fallback, required, tc.root, tc.fallback, tc.required)
			}
		})
	}
}
