//go:build windows

package main

import (
	"fmt"
	"os/exec"
)

// Windows directory junctions need no developer-mode or symlink privilege.
func createDirLink(target, link string) error {
	out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput()
	if err != nil {
		return fmt.Errorf("mklink /J %s -> %s: %w\n%s", link, target, err, out)
	}
	return nil
}
