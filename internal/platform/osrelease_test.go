package platform

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// readFixture returns the content of testdata/os-release/name.
func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(filepath.Join("testdata", "os-release", name)))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

var ubuntu2404 = Distro{
	ID:              "ubuntu",
	IDLike:          []string{"debian"},
	Name:            "Ubuntu",
	VersionID:       "24.04",
	VersionCodename: "noble",
	PrettyName:      "Ubuntu 24.04.1 LTS",
}

func TestParseOSReleaseFixtures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		fixture string
		want    Distro
	}{
		{"ubuntu-24.04", ubuntu2404},
		{"debian-12", Distro{
			ID: "debian", Name: "Debian GNU/Linux", VersionID: "12",
			VersionCodename: "bookworm", PrettyName: "Debian GNU/Linux 12 (bookworm)",
		}},
		{"fedora-41", Distro{
			ID: "fedora", Name: "Fedora Linux", VersionID: "41",
			PrettyName: "Fedora Linux 41 (Workstation Edition)", VariantID: "workstation",
		}},
		{"fedora-silverblue-43", Distro{
			ID: "fedora", Name: "Fedora Linux", VersionID: "43",
			PrettyName: "Fedora Linux 43.20261201.0 (Silverblue)", VariantID: "silverblue",
		}},
		{"steamos", Distro{
			ID: "steamos", IDLike: []string{"arch"}, Name: "SteamOS", VersionID: "3.7.13", VersionCodename: "holo",
			PrettyName: "SteamOS", VariantID: "steamdeck",
		}},
		{"arch", Distro{ID: "arch", Name: "Arch Linux", PrettyName: "Arch Linux"}},
		{"alpine", Distro{
			ID: "alpine", Name: "Alpine Linux", VersionID: "3.20.3", PrettyName: "Alpine Linux v3.20",
		}},
		{"linuxmint", Distro{
			ID: "linuxmint", IDLike: []string{"ubuntu", "debian"}, Name: "Linux Mint",
			VersionID: "22", VersionCodename: "wilma", PrettyName: "Linux Mint 22",
		}},
		{"quoted", Distro{
			ID:         "custom",
			IDLike:     []string{"rhel", "fedora"},
			Name:       "Single Quoted Name",
			VersionID:  "1.0",
			PrettyName: "Say \"hi\", pay $5, run `cmd` \\ keep \\n as is",
		}},
		{"comments", Distro{ID: "example", Name: "Example Linux", PrettyName: "Linux"}},
		{"malformed", Distro{ID: "good", Name: "Good Name", VersionID: "2", PrettyName: "Linux"}},
		{"empty", Distro{ID: "linux", Name: "Linux", PrettyName: "Linux"}},
	}
	for _, tt := range tests {
		t.Run(tt.fixture, func(t *testing.T) {
			t.Parallel()
			got, err := ParseOSRelease(readFixture(t, tt.fixture))
			if err != nil {
				t.Fatalf("ParseOSRelease() error: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseOSRelease() =\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}
}

func TestParseOSReleaseLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		line      string
		wantKey   string
		wantValue string
		wantOK    bool
	}{
		{"unquoted", `NAME=Plain`, "NAME", "Plain", true},
		{"empty unquoted", `NAME=`, "NAME", "", true},
		{"double quoted", `NAME="Two Words"`, "NAME", "Two Words", true},
		{"single quoted keeps backslashes", `NAME='a\"b'`, "NAME", `a\"b`, true},
		{"escaped quote", `NAME="a\"b"`, "NAME", `a"b`, true},
		{"escaped backslash", `NAME="a\\b"`, "NAME", `a\b`, true},
		{"escaped dollar", `NAME="\$HOME"`, "NAME", `$HOME`, true},
		{"escaped backtick", "NAME=\"\\`x\\`\"", "NAME", "`x`", true},
		{"other escape kept", `NAME="a\tb"`, "NAME", `a\tb`, true},
		{"surrounding spaces", "  NAME=\"x\"  ", "NAME", "x", true},
		{"CRLF line ending", "NAME=\"x\"\r", "NAME", "x", true},
		{"key with digits and underscores", `VERSION_ID2=1`, "VERSION_ID2", "1", true},
		{"escaped closing quote leaves it open", `NAME="a\"`, "", "", false},
		{"unterminated double quote", `NAME="a`, "", "", false},
		{"text after closing quote", `NAME="a"b`, "", "", false},
		{"quote inside single quotes", `NAME='a'b'`, "", "", false},
		{"lowercase key", `name=lower`, "", "", false},
		{"mixed case key", `Name=Mixed`, "", "", false},
		{"key starting with a digit", `1NAME=x`, "", "", false},
		{"key starting with underscore", `_NAME=x`, "", "", false},
		{"empty key", `=x`, "", "", false},
		{"no equals sign", `NAME`, "", "", false},
		{"comment", `# NAME=x`, "", "", false},
		{"blank", "   ", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			key, value, ok := parseOSReleaseLine(tt.line)
			if ok != tt.wantOK {
				t.Fatalf("parseOSReleaseLine(%q) ok = %v, want %v", tt.line, ok, tt.wantOK)
			}
			if ok && (key != tt.wantKey || value != tt.wantValue) {
				t.Errorf("parseOSReleaseLine(%q) = %q, %q, want %q, %q", tt.line, key, value, tt.wantKey, tt.wantValue)
			}
		})
	}
}

func TestParseOSReleaseRepeatedKeys(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		data string
		want string
	}{
		{"last value wins", "VERSION_ID=1\nVERSION_ID=2", "2"},
		{"malformed line does not override", "VERSION_ID=1\nVERSION_ID=\"2", "1"},
		{"lowercase key does not set the field", "VERSION_ID=1\nversion_id=2", "1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseOSRelease([]byte(tt.data))
			if err != nil {
				t.Fatalf("ParseOSRelease() error: %v", err)
			}
			if got.VersionID != tt.want {
				t.Errorf("VersionID = %q, want %q", got.VersionID, tt.want)
			}
		})
	}
}

func TestParseOSReleaseLineTooLong(t *testing.T) {
	t.Parallel()
	data := []byte("NAME=" + strings.Repeat("x", 70_000))
	if _, err := ParseOSRelease(data); err == nil {
		t.Fatal("ParseOSRelease() error = nil, want an error for a line too long")
	}
}
