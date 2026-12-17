// Command gocheck runs Go tidy, vet, lint, and test commands scoped to the
// current project's tracked plus nonignored Go packages and maintained modules.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/saltyorg/saltbox-lint/tools/internal/gosource"
	"github.com/saltyorg/saltbox-lint/tools/internal/procrun"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	code, err := execute(ctx, os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

func execute(ctx context.Context, argv []string) (int, error) {
	root, err := os.Getwd()
	if err != nil {
		return 1, err
	}
	opts, rest, err := gosource.ParsePackageOptions(argv)
	if err != nil {
		return 1, err
	}
	if len(rest) == 0 {
		return 1, errors.New("usage: go run ./tools/gocheck tidy | [--only=PACKAGES | --except=PACKAGES] COMMAND [ARGS]")
	}
	command, args := rest[0], rest[1:]
	if command == "tidy" && (len(opts.Only) > 0 || len(opts.Except) > 0) {
		return 1, errors.New("tidy checks whole modules and takes no package options")
	}

	files, err := gosource.SourceFiles(ctx, root)
	if err != nil {
		return 1, err
	}

	if command == "tidy" {
		return runTidy(ctx, root, files)
	}

	discovered, err := gosource.Packages(ctx, root, files, nil)
	if err != nil {
		return 1, err
	}
	selected, err := gosource.SelectPackages(discovered, opts)
	if err != nil {
		return 1, err
	}
	cmdArgs := make([]string, 0, len(args)+len(selected))
	cmdArgs = append(cmdArgs, args...)
	cmdArgs = append(cmdArgs, selected...)

	code, err := runCommand(ctx, command, cmdArgs, root)
	if err != nil || code != 0 {
		return code, err
	}

	// Maintained modules run with the unfiltered or --except share, so a split
	// still runs each of their packages once.
	if len(opts.Only) == 0 {
		for _, mod := range gosource.MaintainedModules(root, files) {
			modArgs := make([]string, 0, len(args)+len(mod.Packages))
			modArgs = append(modArgs, args...)
			modArgs = append(modArgs, mod.Packages...)
			code, err = runCommand(ctx, command, modArgs, filepath.Join(root, filepath.FromSlash(mod.Directory)))
			if err != nil || code != 0 {
				return code, err
			}
		}
	}
	return 0, nil
}

func runCommand(ctx context.Context, command string, args []string, cwd string) (int, error) {
	_, err := procrun.Run(ctx, command, args, procrun.Options{
		Phase:        "project Go check",
		Dir:          cwd,
		InheritStdio: true,
	})
	if err == nil {
		return 0, nil
	}
	var ce *procrun.CommandError
	if errors.As(err, &ce) && ce.HasExit {
		return ce.ExitCode, nil
	}
	return 1, err
}

func runTidy(ctx context.Context, root string, files []string) (int, error) {
	// go mod tidy discovers directories itself and takes no package list.
	// Copy current source inputs into an ephemeral directory so ignored
	// developer dependencies cannot skew discovery.
	snapshot, err := os.MkdirTemp("", "saltbox-lint-go-tidy-")
	if err != nil {
		return 1, err
	}
	defer func() { _ = os.RemoveAll(snapshot) }()

	for _, file := range files {
		if err := copyFile(filepath.Join(root, filepath.FromSlash(file)), filepath.Join(snapshot, filepath.FromSlash(file))); err != nil {
			return 1, err
		}
	}
	code, err := runCommand(ctx, "go", []string{"mod", "tidy", "-diff"}, snapshot)
	if err != nil || code != 0 {
		return code, err
	}
	for _, mod := range gosource.MaintainedModules(root, files) {
		code, err = runCommand(ctx, "go", []string{"mod", "tidy", "-diff"}, filepath.Join(snapshot, filepath.FromSlash(mod.Directory)))
		if err != nil || code != 0 {
			return code, err
		}
	}
	return 0, nil
}

func copyFile(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}
