package manifest

import (
	"errors"
	"testing"
)

func TestParseVersion(t *testing.T) {
	tests := []struct {
		in   string
		want Version
	}{
		{"latest", Version{Kind: VersionLatest}},
		{"lts", Version{Kind: VersionLTS}},
		{"system", Version{Kind: VersionSystem}},
		{"22", Version{Kind: VersionPrefix, Prefix: "22"}},
		{"22.11", Version{Kind: VersionPrefix, Prefix: "22.11"}},
		{"22.11.0", Version{Kind: VersionPrefix, Prefix: "22.11.0"}},
		{"0", Version{Kind: VersionPrefix, Prefix: "0"}},
		{"16.0", Version{Kind: VersionPrefix, Prefix: "16.0"}},
		{"16.0.10", Version{Kind: VersionPrefix, Prefix: "16.0.10"}},
	}
	for _, tt := range tests {
		got, err := ParseVersion(tt.in)
		if err != nil {
			t.Errorf("ParseVersion(%q) error: %v", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("ParseVersion(%q) = %+v, want %+v", tt.in, got, tt.want)
		}
		if got.String() != tt.in {
			t.Errorf("ParseVersion(%q).String() = %q", tt.in, got.String())
		}
	}
}

func TestParseVersionInvalid(t *testing.T) {
	for _, in := range []string{
		"", "22.x", "22.*", ">=22", "^22", "~22", "22 - 23", "v22", "22.", ".22",
		"22..1", "22.11.0.1", "LATEST", " 22", "22-beta", "lts-iron",
		"016", "16.04", "16.4.01", "00",
	} {
		_, err := ParseVersion(in)
		var ive *InvalidVersionError
		if !errors.As(err, &ive) || ive.Value != in {
			t.Errorf("ParseVersion(%q) error = %v, want *InvalidVersionError", in, err)
		}
	}
}

func TestInvalidVersionErrorMessage(t *testing.T) {
	_, err := ParseVersion("22.x")
	want := `invalid version "22.x"; use "latest", "lts", "system" or a number like "22" or "22.11"`
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

func TestToolResolvedVersion(t *testing.T) {
	v, err := Tool{}.ResolvedVersion()
	if err != nil || v.Kind != VersionLatest {
		t.Fatalf("ResolvedVersion() of a tool without version = %+v, %v; want latest", v, err)
	}
	v, err = Tool{Version: ptr("16")}.ResolvedVersion()
	if err != nil || v.Prefix != "16" {
		t.Fatalf("ResolvedVersion() = %+v, %v; want prefix 16", v, err)
	}
}
