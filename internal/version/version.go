// Package version exposes build metadata injected at link time.
package version

// These values are overridden at build time with -ldflags "-X".
var (
	Version = "dev"
	Commit  = "none"
)

// String returns a human-readable version line.
func String() string {
	return "valise " + Version + " (" + Commit + ")"
}
