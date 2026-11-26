package plan

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Where unpack writes the files that add a third-party apt repository, as
// root.
const (
	// KeyringDir holds the keyrings of the repositories, one file each
	// (Debian's recommended place for keys referenced by Signed-By).
	KeyringDir = "/etc/apt/keyrings"
	// SourcesDir holds the deb822 sources of the repositories.
	SourcesDir = "/etc/apt/sources.list.d"
	// filePrefix starts the name of every file valise writes there.
	filePrefix = "valise-"
)

// repoIDPattern is a repository id safe in a file name: lowercase letters
// and digits separated by single hyphens, as the catalog validates them.
var repoIDPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// KeyringPath is where unpack writes the keyring of r, such as
// /etc/apt/keyrings/valise-docker.gpg.
func (r Repo) KeyringPath() string {
	return path.Join(KeyringDir, filePrefix+r.ID+".gpg")
}

// SourcesPath is where unpack writes the deb822 source of r, such as
// /etc/apt/sources.list.d/valise-docker.sources.
func (r Repo) SourcesPath() string {
	return path.Join(SourcesDir, filePrefix+r.ID+".sources")
}

// Sources returns the deb822 source of r for the Debian architecture arch,
// which r must publish, with Signed-By pointing at KeyringPath:
//
//	Types: deb
//	URIs: https://download.docker.com/linux/debian
//	Suites: trixie
//	Components: stable
//	Architectures: amd64
//	Signed-By: /etc/apt/keyrings/valise-docker.gpg
//
// The values come from the validated catalog; Sources still rejects any
// value that is empty or has white space or control characters, which
// would change the meaning of the file.
func (r Repo) Sources(arch string) (string, error) {
	if !repoIDPattern.MatchString(r.ID) {
		return "", fmt.Errorf("repository id %q is not a valid file name", r.ID)
	}
	if arch == "" {
		return "", fmt.Errorf("repository %s: unknown architecture of this machine", r.ID)
	}
	if !slices.Contains(r.Architectures, arch) {
		return "", fmt.Errorf("repository %s has no packages for %s", r.ID, arch)
	}
	fields := []struct {
		name   string
		values []string
	}{
		{"Types", []string{"deb"}},
		{"URIs", r.URIs},
		{"Suites", []string{r.Suite}},
		{"Components", r.Components},
		{"Architectures", []string{arch}},
		{"Signed-By", []string{r.KeyringPath()}},
	}
	var b strings.Builder
	b.WriteString("# Added by valise unpack: repository " + r.ID + ".\n")
	for _, f := range fields {
		if len(f.values) == 0 {
			return "", fmt.Errorf("repository %s: %s is empty", r.ID, f.name)
		}
		for _, v := range f.values {
			if err := checkWord(v); err != nil {
				return "", fmt.Errorf("repository %s: %s %q: %w", r.ID, f.name, v, err)
			}
		}
		b.WriteString(f.name + ": " + strings.Join(f.values, " ") + "\n")
	}
	return b.String(), nil
}

// checkWord rejects a deb822 value word that is empty or has white space
// or control characters.
func checkWord(w string) error {
	if w == "" {
		return errors.New("empty value")
	}
	if strings.ContainsFunc(w, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return errors.New("white space or control characters")
	}
	return nil
}

// FileKind tells what a RepoFile holds.
type FileKind int

// Kinds of repository files.
const (
	// KeyringFile is the signing key of the repository, selected by its
	// pinned fingerprint after it is downloaded.
	KeyringFile FileKind = iota
	// SourcesFile is the deb822 source of the repository.
	SourcesFile
)

// RepoFile is a file unpack writes as root to add a repository.
type RepoFile struct {
	Repo Repo
	Kind FileKind
	// Path is where the file is written, such as
	// /etc/apt/keyrings/valise-docker.gpg.
	Path string
	// Content is the content of a SourcesFile. A KeyringFile has none: it
	// is downloaded from Repo.Key.URL when the plan is applied.
	Content string
}

// Name is the base name of the file, such as valise-docker.gpg.
func (f RepoFile) Name() string { return path.Base(f.Path) }

// RepoFiles returns the files that add the repositories of p, in the order
// unpack writes them: for each repository its keyring, then its source.
// The sources are for the architecture of p.Target. Two repositories with
// the same id would write the same files, so they are an error.
func (p Plan) RepoFiles() ([]RepoFile, error) {
	var files []RepoFile
	for _, r := range p.Repos {
		sources, err := r.Sources(p.Target.Arch)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(files, func(f RepoFile) bool { return f.Path == r.KeyringPath() || f.Path == r.SourcesPath() }) {
			return nil, fmt.Errorf("repository %s is listed twice: its files would be written twice", r.ID)
		}
		files = append(files,
			RepoFile{Repo: r, Kind: KeyringFile, Path: r.KeyringPath()},
			RepoFile{Repo: r, Kind: SourcesFile, Path: r.SourcesPath(), Content: sources},
		)
	}
	return files, nil
}

// KeyringDirCommand creates KeyringDir, which exists on recent releases,
// readable by everyone.
func KeyringDirCommand() Command {
	return Command{Sudo: true, Argv: []string{"install", "-d", "-m", "0755", KeyringDir}}
}

// StdinPath is the file a command reads its standard input from.
const StdinPath = "/dev/stdin"

// InstallFileCommand writes what it reads on its standard input to dest,
// as a file of root that everyone can read, as apt needs keyrings and
// sources. Whoever runs it gives the content on standard input: no file
// of the user is ever copied as root, so none can be replaced by a
// symbolic link or changed on the way.
func InstallFileCommand(dest string) Command {
	return Command{Sudo: true, Argv: []string{"install", "-m", "0644", "-o", "root", "-g", "root", StdinPath, dest}}
}

// RemoveFilesCommand removes the files that add repositories, such as the
// ones of RepoFiles: for each repository its source, then its keyring, so
// that apt never reads a source whose keyring is gone. A file that is not
// there is not an error (-f).
func RemoveFilesCommand(files []RepoFile) Command {
	argv := []string{"rm", "-f", "--"}
	for _, f := range files {
		if f.Kind == SourcesFile {
			argv = append(argv, f.Path, f.Repo.KeyringPath())
		}
	}
	return Command{Sudo: true, Argv: argv}
}

// WithoutConfiguredRepos returns p without the repositories that are
// already configured on this machine, which it lists in Configured: those
// whose packages Verify found offered from their URIs, so that every tool
// that needs them is Verified. Writing them again would make apt fail with
// conflicting Signed-By values for the same source. apt-get update is
// dropped when no repository is left to add. A plan Verify did not check
// is returned unchanged: there is no way to tell.
func (p Plan) WithoutConfiguredRepos() Plan {
	if !p.Checked || len(p.Repos) == 0 {
		return p
	}
	status := map[string]CheckStatus{}
	for _, pkg := range p.Packages {
		status[pkg.ToolID] = pkg.Check.Status
	}
	out := p
	out.Repos, out.Configured = nil, slices.Clone(p.Configured)
	for _, r := range p.Repos {
		configured := !slices.ContainsFunc(r.Tools, func(id string) bool { return status[id] != Verified })
		if configured {
			out.Configured = append(out.Configured, r)
		} else {
			out.Repos = append(out.Repos, r)
		}
	}
	if len(out.Repos) == 0 {
		out.Update = nil
	}
	return out
}
