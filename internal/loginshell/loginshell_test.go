package loginshell_test

import (
	"slices"
	"testing"

	"github.com/valise-dev/valise-cli/internal/loginshell"
)

const etcShells = "# /etc/shells: valid login shells\n/bin/sh\n/usr/bin/bash\n\n  /bin/zsh  \nzsh\n/usr/local/bin/fish\n" +
	"/bin/../bin/evil\n/opt/my shell\r\n/usr/bin/tmux\r\n"

func TestParseShells(t *testing.T) {
	t.Parallel()
	want := []string{"/bin/sh", "/usr/bin/bash", "/bin/zsh", "/usr/local/bin/fish", "/usr/bin/tmux"}
	if got := loginshell.ParseShells([]byte(etcShells)); !slices.Equal(got, want) {
		t.Errorf("ParseShells() = %q, want %q", got, want)
	}
	if got := loginshell.ParseShells(nil); got != nil {
		t.Errorf("ParseShells(nil) = %q", got)
	}
}

func TestPasswd(t *testing.T) {
	t.Parallel()
	data := []byte("root:x:0:0:root:/root:/bin/bash\n+jane::::::\njane:x:1000:1000:Jane,,,:/home/jane:/bin/bash\n" +
		"jane:x:1001:1001::/home/j2:/bin/zsh\nbad:x:nope:0::/:/bin/sh\nnoshell:x:1002:1002::/home/n:\r\n")
	tests := []struct {
		name string
		want loginshell.Account
		ok   bool
	}{
		{"jane", loginshell.Account{Name: "jane", UID: 1000, Shell: "/bin/bash"}, true},
		{"root", loginshell.Account{Name: "root", UID: 0, Shell: "/bin/bash"}, true},
		{"noshell", loginshell.Account{Name: "noshell", UID: 1002}, true},
		{"bad", loginshell.Account{}, false},
		{"ldapuser", loginshell.Account{}, false},
		{"", loginshell.Account{}, false},
	}
	for _, tt := range tests {
		got, ok := loginshell.Passwd(data, tt.name)
		if got != tt.want || ok != tt.ok {
			t.Errorf("Passwd(%q) = %+v, %v; want %+v, %v", tt.name, got, ok, tt.want, tt.ok)
		}
	}
}

func TestPick(t *testing.T) {
	t.Parallel()
	tests := []struct {
		shells []string
		name   string
		want   string
		ok     bool
	}{
		{[]string{"/bin/zsh", "/usr/bin/zsh"}, "zsh", "/usr/bin/zsh", true},
		{[]string{"/usr/local/bin/zsh", "/bin/zsh"}, "zsh", "/bin/zsh", true},
		{[]string{"/opt/homebrew/bin/fish", "/usr/local/bin/fish"}, "fish", "/usr/local/bin/fish", true},
		{[]string{"/opt/homebrew/bin/fish", "/opt/other/fish"}, "fish", "/opt/homebrew/bin/fish", true},
		{[]string{"/bin/bash", "/usr/bin/zsh5"}, "zsh", "", false},
		{nil, "bash", "", false},
	}
	for _, tt := range tests {
		got, ok := loginshell.Pick(tt.shells, tt.name)
		if got != tt.want || ok != tt.ok {
			t.Errorf("Pick(%q, %q) = %q, %v; want %q, %v", tt.shells, tt.name, got, ok, tt.want, tt.ok)
		}
	}
}

func TestValidUser(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"jane": true, "uconf": true, "_svc": true, "j.doe-2": true, "a$": true, "root": true,
		"": false, "-oops": false, "--shell": false, "Jane": false, "1abc": false, "a b": false, "a$b": false,
		"a/b": false, "abcdefghijklmnopqrstuvwxyz0123456": false, "abcdefghijklmnopqrstuvwxyz012345": true,
	} {
		if got := loginshell.ValidUser(name); got != want {
			t.Errorf("ValidUser(%q) = %v, want %v", name, got, want)
		}
	}
}
