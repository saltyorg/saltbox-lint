//go:build !windows

package main

import "os"

func createDirLink(target, link string) error {
	return os.Symlink(target, link)
}
