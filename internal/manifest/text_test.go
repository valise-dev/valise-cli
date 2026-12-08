package manifest

import (
	"errors"
	"slices"
	"testing"
)

func TestSegments(t *testing.T) {
	t.Parallel()
	lit := func(s string) Segment { return Segment{Kind: Literal, Text: s} }
	tpl := func(s string) Segment { return Segment{Kind: Template, Text: s} }
	sec := func(s string) Segment { return Segment{Kind: Secret, Text: s} }
	tests := []struct {
		in   string
		want []Segment
	}{
		{"", nil},
		{"plain", []Segment{lit("plain")}},
		{"{{ user.home }}/go", []Segment{tpl("user.home"), lit("/go")}},
		{"${secret:TOKEN}", []Segment{sec("TOKEN")}},
		{
			"https://{{user.name}}:${secret:PASS}@{{ host.name }}/${secret:PASS}x",
			[]Segment{lit("https://"), tpl("user.name"), lit(":"), sec("PASS"), lit("@"), tpl("host.name"), lit("/"), sec("PASS"), lit("x")},
		},
		{"a {{ os", []Segment{lit("a {{ os")}},
		{"a ${secret:X", []Segment{lit("a ${secret:X")}},
		{"${secret:A}}}", []Segment{sec("A"), lit("}}")}},
	}
	for _, tt := range tests {
		if got := Segments(tt.in); !slices.Equal(got, tt.want) {
			t.Errorf("Segments(%q) = %+v, want %+v", tt.in, got, tt.want)
		}
	}
}

func TestSecretNames(t *testing.T) {
	t.Parallel()
	got := SecretNames("${secret:B}:${secret:A}{{ os }}${secret:B}")
	if want := []string{"A", "B"}; !slices.Equal(got, want) {
		t.Errorf("SecretNames() = %q, want %q", got, want)
	}
	if got := SecretNames("{{ user.home }}"); got != nil {
		t.Errorf("SecretNames() = %q, want none", got)
	}
}

func TestTemplateValues(t *testing.T) {
	t.Parallel()
	tv := TemplateValues{HostName: "box", UserName: "jane", UserHome: "/home/jane", OS: "linux", Arch: "arm64"}
	want := map[string]string{"host.name": "box", "user.name": "jane", "user.home": "/home/jane", "os": "linux", "arch": "arm64"}
	for name := range templateSamples {
		got, ok := tv.Lookup(name)
		if !ok || got != want[name] {
			t.Errorf("Lookup(%q) = %q, %v; want %q", name, got, ok, want[name])
		}
	}
	if _, ok := tv.Lookup("user.shell"); ok {
		t.Error("Lookup(user.shell) found a value")
	}
}

func TestCheckEnvValue(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"", "code --wait", "a\tb", "é"} {
		if err := CheckEnvValue(ok); err != nil {
			t.Errorf("CheckEnvValue(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"a\nb", "a\rb", "a\x1bb", "a" + string(rune(0x202e)) + "b", "a" + string(rune(0x200b)) + "b", "\x00"} {
		err := CheckEnvValue(bad)
		if !errors.Is(err, ErrUnsafeValue) {
			t.Errorf("CheckEnvValue(%q) = %v, want ErrUnsafeValue", bad, err)
		}
	}
}
