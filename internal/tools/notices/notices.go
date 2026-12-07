package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

// target is one GOOS/GOARCH pair of the release.
type target struct {
	goos   string
	goarch string
}

// releaseTargets are the pairs .goreleaser.yaml builds (builds: goos ×
// goarch, with CGO_ENABLED=0). Keep both lists in sync.
var releaseTargets = []target{
	{goos: "linux", goarch: "amd64"},
	{goos: "linux", goarch: "arm64"},
	{goos: "darwin", goarch: "amd64"},
	{goos: "darwin", goarch: "arm64"},
}

// licensePrefixes are the file name prefixes, compared in upper case, of
// the license files read from the root of a module and of GOROOT. PATENTS
// holds the patent grant of Go and of the golang.org/x modules.
var licensePrefixes = []string{"LICENSE", "LICENCE", "COPYING", "NOTICE", "PATENTS"}

// module is a non-main module linked into the binary (its replacement, if
// replaced). The version only detects a module linked at two versions: the
// notices hold no versions, so a dependency or Go update changes them only
// when the set of modules or a license text changes.
type module struct {
	path    string
	version string
	dir     string // root of the module source, in the module cache
}

// licenseFile is one license file of a module.
type licenseFile struct {
	name string
	text []byte
}

// moduleNotice is a module with the text of its license files.
type moduleNotice struct {
	module
	files []licenseFile
}

// goCommand is what the generator needs from the go command.
type goCommand interface {
	// ListDeps prints one "path\tversion\tdir" line per package linked into
	// the binary for t; packages of the standard library and of the main
	// module print an empty line.
	ListDeps(ctx context.Context, t target) ([]byte, error)
	// GOROOT returns the root of the Go distribution.
	GOROOT(ctx context.Context) (string, error)
}

// generator builds the notices file.
type generator struct {
	goCmd goCommand
	dirFS func(dir string) fs.FS
}

// Generate returns the notices of the Go distribution and of every module
// linked into the binary for any release target.
func (g generator) Generate(ctx context.Context) ([]byte, error) {
	var lists [][]module
	for _, t := range releaseTargets {
		out, err := g.goCmd.ListDeps(ctx, t)
		if err != nil {
			return nil, fmt.Errorf("listing the dependencies for %s/%s: %w", t.goos, t.goarch, err)
		}
		mods, err := parseDeps(out)
		if err != nil {
			return nil, fmt.Errorf("listing the dependencies for %s/%s: %w", t.goos, t.goarch, err)
		}
		lists = append(lists, mods)
	}
	mods, err := mergeModules(lists...)
	if err != nil {
		return nil, err
	}

	notices := make([]moduleNotice, 0, len(mods))
	for _, m := range mods {
		files, err := readLicenses(g.dirFS(m.dir))
		if err != nil {
			return nil, fmt.Errorf("module %s %s: %w", m.path, m.version, err)
		}
		notices = append(notices, moduleNotice{module: m, files: files})
	}

	goroot, err := g.goCmd.GOROOT(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading GOROOT: %w", err)
	}
	goFiles, err := readLicenses(g.dirFS(goroot))
	if err != nil {
		return nil, fmt.Errorf("the Go distribution: %w", err)
	}
	return render(goFiles, notices), nil
}

// parseDeps parses the output of ListDeps into its modules, in order,
// without duplicates. Empty lines are skipped.
func parseDeps(out []byte) ([]module, error) {
	var mods []module
	seen := map[string]bool{}
	for line := range strings.SplitSeq(string(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 3 || fields[0] == "" {
			return nil, fmt.Errorf("unexpected go list line %q", line)
		}
		if fields[2] == "" {
			return nil, fmt.Errorf("module %s %s is not in the module cache (run go mod download)", fields[0], fields[1])
		}
		if seen[fields[0]] {
			continue
		}
		seen[fields[0]] = true
		mods = append(mods, module{path: fields[0], version: fields[1], dir: fields[2]})
	}
	return mods, nil
}

// mergeModules returns the union of the lists, sorted by module path. The
// same module at two versions is an error.
func mergeModules(lists ...[]module) ([]module, error) {
	byPath := map[string]module{}
	for _, list := range lists {
		for _, m := range list {
			if prev, ok := byPath[m.path]; ok && prev.version != m.version {
				return nil, fmt.Errorf("module %s is linked at two versions: %s and %s", m.path, prev.version, m.version)
			}
			byPath[m.path] = m
		}
	}
	mods := make([]module, 0, len(byPath))
	for _, m := range byPath {
		mods = append(mods, m)
	}
	sort.Slice(mods, func(i, j int) bool { return mods[i].path < mods[j].path })
	return mods, nil
}

// errNoLicense is returned when a module has no license file at its root.
var errNoLicense = errors.New("no license file (LICENSE*, LICENCE*, COPYING*, NOTICE*, PATENTS*) at the root")

// readLicenses returns the license files at the root of fsys, sorted by
// name.
func readLicenses(fsys fs.FS) ([]licenseFile, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("reading the module root: %w", err)
	}
	var files []licenseFile
	for _, e := range entries {
		if !e.Type().IsRegular() || !isLicenseName(e.Name()) {
			continue
		}
		text, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", e.Name(), err)
		}
		files = append(files, licenseFile{name: e.Name(), text: text})
	}
	if len(files) == 0 {
		return nil, errNoLicense
	}
	return files, nil
}

// isLicenseName reports whether name is the name of a license file.
func isLicenseName(name string) bool {
	upper := strings.ToUpper(name)
	for _, p := range licensePrefixes {
		if strings.HasPrefix(upper, p) {
			return true
		}
	}
	return false
}

const rule = "================================================================================"

// render writes the notices file: the Go distribution first, then each
// module in the given order. It holds no dates, versions or local paths, so
// the same modules and license texts always give the same bytes.
func render(goFiles []licenseFile, notices []moduleNotice) []byte {
	var b bytes.Buffer
	b.WriteString("Third-party notices for valise\n\n")
	b.WriteString("The valise binary includes the Go runtime and standard library and the\n")
	b.WriteString("third-party Go modules listed below. Their license texts follow.\n\n")
	b.WriteString("Generated by `make notices`; do not edit by hand.\n")

	section(&b, "Go (runtime and standard library)")
	writeFiles(&b, goFiles)

	for _, n := range notices {
		section(&b, n.path)
		writeFiles(&b, n.files)
	}
	return b.Bytes()
}

// writeFiles writes each file under a "--- name ---" line.
func writeFiles(b *bytes.Buffer, files []licenseFile) {
	for i, f := range files {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(b, "--- %s ---\n\n", f.name)
		writeText(b, f.text)
	}
}

func section(b *bytes.Buffer, title string) {
	fmt.Fprintf(b, "\n%s\n%s\n%s\n\n", rule, title, rule)
}

// writeText writes text with exactly one trailing newline.
func writeText(b *bytes.Buffer, text []byte) {
	b.Write(bytes.TrimRight(text, "\r\n \t"))
	b.WriteString("\n")
}

// checkCurrent returns an error when the committed notices differ from the
// generated ones.
func checkCurrent(name string, committed, generated []byte) error {
	if !bytes.Equal(committed, generated) {
		return fmt.Errorf("%s is out of date: run 'make notices'", name)
	}
	return nil
}
