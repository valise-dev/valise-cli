package catalog

import (
	"slices"
	"strings"
)

// Template variables of repository sources.
const (
	// CodenameVar in a suite is replaced by the release codename, such as
	// "trixie".
	CodenameVar = "{codename}"
	// DistroVar in a URI is replaced by the distribution the codename
	// belongs to: "debian" or "ubuntu".
	DistroVar = "{distro}"
)

// distroOfCodename maps the release codenames that {distro} can resolve to
// their distribution. A repository whose URIs use {distro} may only list
// these codenames.
var distroOfCodename = map[string]string{
	"bullseye": "debian",
	"bookworm": "debian",
	"trixie":   "debian",
	"focal":    "ubuntu",
	"jammy":    "ubuntu",
	"noble":    "ubuntu",
}

// Repo is a third-party apt repository. Adding one gives a new software
// source root permissions, so its key is pinned by fingerprint.
type Repo struct {
	ID       string
	Name     string
	Homepage string
	Key      RepoKey
	Source   RepoSource
}

// RepoKey is the signing key of a repository.
//
// Contract for unpack: the downloaded file is trusted only through the key
// whose primary fingerprint equals Fingerprint exactly. Only that key is
// exported to the repository keyring; any other key in the downloaded file
// (for example an expired one shipped alongside it) is discarded. If no key
// matches, nothing is installed.
type RepoKey struct {
	// URL is the https URL the key is downloaded from.
	URL string
	// Fingerprint is the expected fingerprint of the key: 40 uppercase hex
	// digits.
	Fingerprint string
}

// RepoSource is the deb822 source of a repository.
type RepoSource struct {
	// URIs are https URLs. They may contain {distro} and {major}.
	URIs []string
	// Suite is a fixed suite such as "stable", or a template with
	// {codename} such as "{codename}-pgdg".
	Suite         string
	Components    []string
	Architectures []string
	// Codenames lists the releases the repository publishes. Required when
	// Suite or URIs depend on the codename; otherwise empty means any.
	Codenames []string
}

// MajorSpecific reports whether the repository serves a single major
// version per URI (its URIs contain {major}), as NodeSource does.
func (r Repo) MajorSpecific() bool {
	return slices.ContainsFunc(r.Source.URIs, func(u string) bool { return strings.Contains(u, MajorVar) })
}

// Supports reports whether the repository publishes packages for the
// release codename. A repository without codenames supports any release.
func (r Repo) Supports(codename string) bool {
	if len(r.Source.Codenames) == 0 {
		return !r.dependsOnCodename()
	}
	return slices.Contains(r.Source.Codenames, codename)
}

// Suite returns the suite for the release codename, such as "trixie-pgdg".
// It returns false when the repository does not publish that release.
func (r Repo) Suite(codename string) (string, bool) {
	if !r.Supports(codename) {
		return "", false
	}
	return strings.ReplaceAll(r.Source.Suite, CodenameVar, codename), true
}

// URIs returns the URIs for the release codename and major version (only
// used by major-specific repositories). It returns false when the
// repository does not publish that release, or major is required and is not
// a number.
func (r Repo) URIs(codename, major string) ([]string, bool) {
	if !r.Supports(codename) {
		return nil, false
	}
	if r.MajorSpecific() && !majorPattern.MatchString(major) {
		return nil, false
	}
	out := make([]string, len(r.Source.URIs))
	for i, u := range r.Source.URIs {
		u = strings.ReplaceAll(u, MajorVar, major)
		out[i] = strings.ReplaceAll(u, DistroVar, distroOfCodename[codename])
	}
	return out, true
}

// dependsOnCodename reports whether the suite or the URIs need a codename.
func (r Repo) dependsOnCodename() bool {
	return strings.Contains(r.Source.Suite, CodenameVar) ||
		slices.ContainsFunc(r.Source.URIs, func(u string) bool { return strings.Contains(u, DistroVar) })
}
