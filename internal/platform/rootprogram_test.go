package platform

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
)

// fakeInspector describes the files in files and reads the symbolic links
// in links (path of the link to its content, one link at a time).
type fakeInspector struct {
	files map[string]fileInfo
	links map[string]string
}

func (f fakeInspector) Lstat(path string) (fileInfo, error) {
	if info, ok := f.files[path]; ok {
		return info, nil
	}
	return fileInfo{}, &fs.PathError{Op: "lstat", Path: path, Err: fs.ErrNotExist}
}

func (f fakeInspector) Readlink(path string) (string, error) {
	if dest, ok := f.links[path]; ok {
		return dest, nil
	}
	return "", &fs.PathError{Op: "readlink", Path: path, Err: fs.ErrInvalid}
}

// File descriptions for fakeInspector.
var (
	rootDir  = fileInfo{mode: fs.ModeDir | 0o755, ownerKnown: true}
	rootExec = fileInfo{mode: 0o755, ownerKnown: true}
	rootLink = fileInfo{mode: fs.ModeSymlink | 0o777, ownerKnown: true}
)

// userUID is the user id of a normal user.
const userUID = 1000

// ownedByUser returns info owned by userUID.
func ownedByUser(info fileInfo) fileInfo {
	info.uid = userUID
	return info
}

// withMode returns info with mode.
func withMode(info fileInfo, mode fs.FileMode) fileInfo {
	info.mode = mode
	return info
}

// systemFiles are /, /usr and the system directories, all owned by root,
// plus files.
func systemFiles(files map[string]fileInfo) map[string]fileInfo {
	all := map[string]fileInfo{
		"/": rootDir, "/usr": rootDir, "/usr/sbin": rootDir, "/usr/bin": rootDir, "/sbin": rootDir, "/bin": rootDir,
	}
	for path, info := range files {
		all[path] = info
	}
	return all
}

func TestLookRootProgram(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		program string
		files   map[string]fileInfo
		links   map[string]string
		want    string
		wantErr string
	}{
		{
			name: "first system directory that has it", program: "apt-get",
			files: map[string]fileInfo{"/usr/bin/apt-get": rootExec, "/bin/apt-get": rootExec},
			want:  "/usr/bin/apt-get",
		},
		{
			name: "sbin before bin", program: "service",
			files: map[string]fileInfo{"/usr/sbin/service": rootExec, "/usr/bin/service": rootExec},
			want:  "/usr/sbin/service",
		},
		{
			name: "symbolic link to a root file", program: "systemctl",
			files: map[string]fileInfo{
				"/usr/bin/systemctl": rootLink, "/lib/systemd/systemctl": rootExec, "/lib/systemd": rootDir, "/lib": rootDir,
			},
			links: map[string]string{"/usr/bin/systemctl": "/lib/systemd/systemctl"},
			want:  "/usr/bin/systemctl",
		},
		{
			name: "missing", program: "apt-get",
			wantErr: "apt-get is not in /usr/sbin, /usr/bin, /sbin, /bin",
		},
		{
			name: "the first one found is the one checked", program: "apt-get",
			files:   map[string]fileInfo{"/usr/bin/apt-get": ownedByUser(rootExec), "/bin/apt-get": rootExec},
			wantErr: "/usr/bin/apt-get is owned by uid 1000, not root",
		},
		{
			name: "writable by group", program: "apt-get",
			files:   map[string]fileInfo{"/usr/bin/apt-get": withMode(rootExec, 0o775)},
			wantErr: "/usr/bin/apt-get is writable by its group or others (mode -rwxrwxr-x)",
		},
		{
			name: "writable by others", program: "apt-get",
			files:   map[string]fileInfo{"/usr/bin/apt-get": withMode(rootExec, 0o757)},
			wantErr: "/usr/bin/apt-get is writable by its group or others",
		},
		{
			name: "unknown owner", program: "apt-get",
			files:   map[string]fileInfo{"/usr/bin/apt-get": {mode: 0o755}},
			wantErr: "cannot tell the owner of /usr/bin/apt-get",
		},
		{
			name: "not executable", program: "apt-get",
			files:   map[string]fileInfo{"/usr/bin/apt-get": withMode(rootExec, 0o644)},
			wantErr: "/usr/bin/apt-get is not executable",
		},
		{
			name: "directory", program: "apt-get",
			files:   map[string]fileInfo{"/usr/bin/apt-get": rootDir},
			wantErr: "/usr/bin/apt-get is not a regular file",
		},
		{
			name: "link owned by a user", program: "sudo",
			files:   map[string]fileInfo{"/usr/bin/sudo": ownedByUser(rootLink), "/opt/sudo": rootExec, "/opt": rootDir},
			links:   map[string]string{"/usr/bin/sudo": "/opt/sudo"},
			wantErr: "/usr/bin/sudo is owned by uid 1000, not root",
		},
		{
			name: "link to a user file", program: "sudo",
			files:   map[string]fileInfo{"/usr/bin/sudo": rootLink, "/home/me/sudo": ownedByUser(rootExec), "/home/me": rootDir, "/home": rootDir},
			links:   map[string]string{"/usr/bin/sudo": "/home/me/sudo"},
			wantErr: "/home/me/sudo (the target of /usr/bin/sudo) is owned by uid 1000, not root",
		},
		{
			name: "link into a user directory", program: "sudo",
			files:   map[string]fileInfo{"/usr/bin/sudo": rootLink, "/home/me/sudo": rootExec, "/home/me": ownedByUser(rootDir), "/home": rootDir},
			links:   map[string]string{"/usr/bin/sudo": "/home/me/sudo"},
			wantErr: "/home/me, the directory of /home/me/sudo (the target of /usr/bin/sudo), is owned by uid 1000, not root",
		},
		{
			name: "link into a world-writable directory", program: "sudo",
			files: map[string]fileInfo{
				"/usr/bin/sudo": rootLink, "/tmp/sudo": rootExec, "/tmp": withMode(rootDir, fs.ModeDir|fs.ModeSticky|0o777),
			},
			links:   map[string]string{"/usr/bin/sudo": "/tmp/sudo"},
			wantErr: "/tmp, the directory of /tmp/sudo (the target of /usr/bin/sudo), is writable by its group or others",
		},
		{
			name: "relative link resolved against its directory", program: "sudo",
			files: map[string]fileInfo{"/usr/bin/sudo": rootLink, "/usr/libexec/sudo": rootExec, "/usr/libexec": rootDir},
			links: map[string]string{"/usr/bin/sudo": "../libexec/./sudo"},
			want:  "/usr/bin/sudo",
		},
		{
			name: "chain of links through a linked directory", program: "service",
			files: map[string]fileInfo{
				"/usr/sbin/service": rootLink, "/lib": rootLink, "/usr/lib": rootDir,
				"/usr/lib/service": rootLink, "/usr/lib/real-service": rootExec,
			},
			links: map[string]string{"/usr/sbin/service": "/lib/service", "/lib": "usr/lib", "/usr/lib/service": "real-service"},
			want:  "/usr/sbin/service",
		},
		{
			name: "intermediate link owned by a user", program: "sudo",
			files: map[string]fileInfo{
				"/usr/bin/sudo": rootLink, "/opt/sudo": ownedByUser(rootLink), "/usr/libexec/sudo": rootExec, "/usr/libexec": rootDir,
				"/opt": rootDir,
			},
			links:   map[string]string{"/usr/bin/sudo": "/opt/sudo", "/opt/sudo": "/usr/libexec/sudo"},
			wantErr: "/opt/sudo (a symbolic link on the way to /usr/bin/sudo) is owned by uid 1000, not root",
		},
		{
			name: "intermediate link in a user directory", program: "sudo",
			files: map[string]fileInfo{
				"/usr/bin/sudo": rootLink, "/home/me/sudo": rootLink, "/usr/libexec/sudo": rootExec, "/usr/libexec": rootDir,
				"/home/me": ownedByUser(rootDir), "/home": rootDir,
			},
			links: map[string]string{"/usr/bin/sudo": "/home/me/sudo", "/home/me/sudo": "/usr/libexec/sudo"},
			wantErr: "/home/me, a directory on the way to /usr/libexec/sudo (the target of /usr/bin/sudo), " +
				"is owned by uid 1000, not root",
		},
		{
			name: "writable parent of the directory of the target", program: "sudo",
			files: map[string]fileInfo{
				"/usr/bin/sudo": rootLink, "/opt/tools/bin/sudo": rootExec, "/opt/tools/bin": rootDir,
				"/opt/tools": withMode(rootDir, fs.ModeDir|0o777), "/opt": rootDir,
			},
			links: map[string]string{"/usr/bin/sudo": "/opt/tools/bin/sudo"},
			wantErr: "/opt/tools, a directory on the way to /opt/tools/bin/sudo (the target of /usr/bin/sudo), " +
				"is writable by its group or others",
		},
		{
			name: "writable root directory", program: "apt-get",
			files:   map[string]fileInfo{"/": withMode(rootDir, fs.ModeDir|0o775), "/usr/bin/apt-get": rootExec},
			wantErr: "/, a directory on the way to /usr/bin/apt-get, is writable by its group or others",
		},
		{
			name: "system directory owned by a user", program: "apt-get",
			files:   map[string]fileInfo{"/usr/bin": ownedByUser(rootDir), "/usr/bin/apt-get": rootExec},
			wantErr: "/usr/bin, the directory of /usr/bin/apt-get, is owned by uid 1000, not root",
		},
		{
			name: "loop of links", program: "sudo",
			files:   map[string]fileInfo{"/usr/bin/sudo": rootLink, "/usr/bin/sudo2": rootLink},
			links:   map[string]string{"/usr/bin/sudo": "sudo2", "/usr/bin/sudo2": "sudo"},
			wantErr: "/usr/bin/sudo: more than 40 symbolic links",
		},
		{
			name: "file on the way is not a directory", program: "sudo",
			files:   map[string]fileInfo{"/usr/bin/sudo": rootLink, "/opt": rootExec},
			links:   map[string]string{"/usr/bin/sudo": "/opt/sudo"},
			wantErr: "/opt, on the way to /usr/bin/sudo, is not a directory",
		},
		{name: "path", program: "../sudo", wantErr: `"../sudo" is not a program name`},
		{name: "empty", program: "", wantErr: `"" is not a program name`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			files := fakeInspector{files: systemFiles(tt.files), links: tt.links}
			got, err := lookRootProgram(files, tt.program)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("lookRootProgram(%q) = %q, %v; want error containing %q", tt.program, got, err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("lookRootProgram(%q) = %q, %v; want %q", tt.program, got, err, tt.want)
			}
		})
	}
}

func TestLookRootProgramNotFound(t *testing.T) {
	t.Parallel()
	_, err := lookRootProgram(fakeInspector{files: systemFiles(nil)}, "sudo")
	var notFound *RootProgramNotFoundError
	if !errors.As(err, &notFound) || notFound.Name != "sudo" {
		t.Errorf("lookRootProgram(sudo) error = %v, want a *RootProgramNotFoundError for sudo", err)
	}
}

func TestRootProgramNotFoundErrorIsNotExist(t *testing.T) {
	t.Parallel()
	var err error = &RootProgramNotFoundError{Name: "git"}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("errors.Is(%v, fs.ErrNotExist) = false, want true", err)
	}
}
