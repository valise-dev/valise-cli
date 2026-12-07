// Command notices generates THIRD_PARTY_NOTICES: the license texts of the
// Go distribution and of every third-party module linked into the valise
// binary for the release targets.
//
//	go run ./internal/tools/notices > THIRD_PARTY_NOTICES   (make notices)
//	go run ./internal/tools/notices -check THIRD_PARTY_NOTICES   (make notices-check)
//	go run ./internal/tools/notices -dir <worktree> > <worktree>/THIRD_PARTY_NOTICES
//
// The go commands run in -dir (default: the current directory), which must
// be the root of a valise-cli checkout; the release workflow points it to
// the worktree of an older tag that has no THIRD_PARTY_NOTICES. It needs
// the go command in PATH and downloads missing modules into the module
// cache, as go list does.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

// mainPackage is the package of the release binary (.goreleaser.yaml main).
const mainPackage = "./cmd/valise"

// depsTemplate prints "path\tversion\tdir" for the module of each non-main
// package, or for its replacement when the module is replaced; packages of
// the standard library and of the main module print an empty line.
const depsTemplate = "{{with .Module}}{{if not .Main}}{{with or .Replace .}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}{{end}}"

func main() {
	check := flag.String("check", "", "compare the notices with this file, relative to the current directory, instead of printing them; fail if they differ")
	dir := flag.String("dir", ".", "root of the valise-cli checkout whose binary is listed; the go commands run there")
	flag.Parse()
	if err := run(context.Background(), execGo{dir: *dir}, *check, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, goCmd goCommand, check string, stdout io.Writer) error {
	g := generator{goCmd: goCmd, dirFS: os.DirFS}
	generated, err := g.Generate(ctx)
	if err != nil {
		return err
	}
	if check == "" {
		_, err := stdout.Write(generated)
		return err
	}
	name := path.Clean(filepath.ToSlash(check))
	committed, err := fs.ReadFile(os.DirFS("."), name)
	if err != nil {
		return fmt.Errorf("reading %s: %w (run 'make notices')", check, err)
	}
	return checkCurrent(check, committed, generated)
}

// execGo runs the go command found in PATH in dir.
type execGo struct {
	dir string
}

func (g execGo) ListDeps(ctx context.Context, t target) ([]byte, error) {
	return output(g.listDepsCmd(ctx, t))
}

func (g execGo) listDepsCmd(ctx context.Context, t target) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "go", "list", "-deps", "-f", depsTemplate, mainPackage)
	cmd.Dir = g.dir
	cmd.Env = append(os.Environ(), "GOOS="+t.goos, "GOARCH="+t.goarch, "CGO_ENABLED=0")
	return cmd
}

func (g execGo) GOROOT(ctx context.Context) (string, error) {
	out, err := output(g.envCmd(ctx))
	if err != nil {
		return "", err
	}
	goroot := strings.TrimSpace(string(out))
	if goroot == "" || strings.Contains(goroot, "\n") {
		return "", fmt.Errorf("unexpected go env output %q", out)
	}
	return goroot, nil
}

func (g execGo) envCmd(ctx context.Context) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "go", "env", "GOROOT")
	cmd.Dir = g.dir
	return cmd
}

// output runs cmd and returns its stdout; on failure the error carries
// its stderr.
func output(cmd *exec.Cmd) ([]byte, error) {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%s: %w: %s", strings.Join(cmd.Args, " "), err, msg)
		}
		return nil, fmt.Errorf("%s: %w", strings.Join(cmd.Args, " "), err)
	}
	return out, nil
}
