// Package secrets tells whether a string looks like a secret: a private
// key, a token of a known service, a password in a URL or a long random
// token. valise pack runs it on every value it is about to write, and
// leaves out those with a finding.
//
// It is a heuristic: it catches the usual credentials, not every one, and
// it reports only the kind of what it found, never the text itself, so
// that a finding can be shown without leaking the secret.
package secrets

import (
	"math"
	"regexp"
	"strings"
)

// Kind is the kind of secret found.
type Kind string

// Kinds of secrets.
const (
	PrivateKey  Kind = "private key"
	AWSKey      Kind = "AWS access key"
	GitHubToken Kind = "GitHub token"
	GitLabToken Kind = "GitLab token"
	SlackToken  Kind = "Slack token"
	GoogleKey   Kind = "Google API key"
	StripeKey   Kind = "Stripe key"
	JWT         Kind = "JSON Web Token"
	URLPassword Kind = "password in a URL"
	HexToken    Kind = "hexadecimal token"
	RandomToken Kind = "random token"
)

// patterns are the secrets known by their shape, in the order they are
// reported.
var patterns = []struct {
	kind Kind
	re   *regexp.Regexp
}{
	{PrivateKey, regexp.MustCompile(`-----BEGIN[ A-Z0-9]*PRIVATE KEY(?: BLOCK)?-----`)},
	{AWSKey, regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`)},
	{GitHubToken, regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,})`)},
	{GitLabToken, regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`)},
	{SlackToken, regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`)},
	{GoogleKey, regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`)},
	{StripeKey, regexp.MustCompile(`\b[rs]k_live_[0-9A-Za-z]{16,}`)},
	{JWT, regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}`)},
	// scheme://user:password@ — a user alone, as in ssh://git@host, is no
	// password.
	{URLPassword, regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^/?#@\s:]*:[^?#@\s]+@`)},
	// 32 hexadecimal digits or more, in one case: API keys and hashes.
	{HexToken, regexp.MustCompile(`\b(?:[0-9a-f]{32,}|[0-9A-F]{32,})\b`)},
}

// Finding is a secret found in a string: only its kind.
type Finding struct {
	Kind Kind
}

// Scan returns what looks like a secret in s, at most one finding per
// kind, in a fixed order. A string without findings returns nil.
func Scan(s string) []Finding {
	var found []Finding
	for _, p := range patterns {
		if p.re.MatchString(s) {
			found = append(found, Finding{Kind: p.kind})
		}
	}
	if len(found) == 0 && hasRandomToken(s) {
		found = append(found, Finding{Kind: RandomToken})
	}
	return found
}

// StripUserinfo returns the URL u without its user information, the
// "user:password@" after the scheme, and whether there was one. The
// authority is the text after "scheme://" up to the first "/", "?" or
// "#"; when it holds "@", everything up to its last "@" is removed. The
// host is never changed otherwise. A string without "://" is returned as
// it is: git@host:path has a user, not a credential.
func StripUserinfo(u string) (string, bool) {
	scheme, rest, ok := strings.Cut(u, "://")
	if !ok {
		return u, false
	}
	at := strings.LastIndexByte(rest[:authorityEnd(rest)], '@')
	if at < 0 {
		return u, false
	}
	return scheme + "://" + rest[at+1:], true
}

// AmbiguousUserinfo reports whether the URL u has an "@" after its
// authority and before any "?" or "#", while its authority has none: it
// may be a password with an unescaped "/" (https://u:pa/ss@host/...),
// which StripUserinfo cannot remove without guessing the host.
func AmbiguousUserinfo(u string) bool {
	_, rest, ok := strings.Cut(u, "://")
	if !ok {
		return false
	}
	end := authorityEnd(rest)
	if strings.Contains(rest[:end], "@") {
		return false
	}
	path := rest[end:]
	if q := strings.IndexAny(path, "?#"); q >= 0 {
		path = path[:q]
	}
	return strings.Contains(path, "@")
}

// authorityEnd returns the end of the authority of rest, the URL after
// "scheme://": the first "/", "?" or "#", or its end.
func authorityEnd(rest string) int {
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		return end
	}
	return len(rest)
}

// Random tokens are runs of tokenChars at least minTokenLen long that
// mix upper case letters, lower case letters and digits, switch between
// those classes often, as random characters do and words do not, and
// whose Shannon entropy is at least minEntropyRatio of the highest a run
// of their length can have. Names, email addresses, branch names, version
// strings and URLs split into short runs, lack the mix or are made of
// words, whose letters keep their case for several characters.
const (
	minTokenLen = 20
	// minSwitchRatio is the share of adjacent letters and digits of a
	// different class. Random base62 characters switch about 62% of the
	// time; CamelCase words and numbered names about 25%.
	minSwitchRatio  = 0.4
	minEntropyRatio = 0.8
	// minLowerTokenLen and minLowerSwitchRatio are minTokenLen and
	// minSwitchRatio for runs of lower case letters and digits only.
	minLowerTokenLen    = 32
	minLowerSwitchRatio = 0.25
	// maxSymbols bounds the highest entropy: a run longer than the 64
	// symbols of base64 cannot have more than 6 bits per character.
	maxSymbols = 64
)

// isTokenChar reports whether c is a character of base64 or base64url.
func isTokenChar(c byte) bool {
	return classOf(c) != other || c == '+' || c == '/' || c == '=' || c == '_' || c == '-'
}

// class is the class of a character for the switch ratio.
type class int

const (
	other class = iota
	upper
	lower
	digit
)

func classOf(c byte) class {
	switch {
	case c >= 'A' && c <= 'Z':
		return upper
	case c >= 'a' && c <= 'z':
		return lower
	case c >= '0' && c <= '9':
		return digit
	}
	return other
}

// hasRandomToken reports whether s holds a run of tokenChars that looks
// random.
func hasRandomToken(s string) bool {
	start := 0
	for i := 0; i <= len(s); i++ {
		if i < len(s) && isTokenChar(s[i]) {
			continue
		}
		if run := s[start:i]; looksRandom(run) {
			return true
		}
		start = i + 1
	}
	return false
}

// looksRandom reports whether run, a run of tokenChars, looks random.
func looksRandom(run string) bool {
	if len(run) < minTokenLen {
		return false
	}
	minSwitches := minSwitchRatio
	if !mixed(run) {
		// Lower case letters and digits alone, as many API keys are: only
		// longer runs, which switch less often (10 of 36 characters are
		// digits).
		if len(run) < minLowerTokenLen || !lowerAndDigits(run) {
			return false
		}
		minSwitches = minLowerSwitchRatio
	}
	pairs, switches := 0, 0
	for i := 1; i < len(run); i++ {
		a, b := classOf(run[i-1]), classOf(run[i])
		if a == other || b == other {
			continue
		}
		pairs++
		if a != b {
			switches++
		}
	}
	if pairs < minTokenLen/2 || float64(switches) < minSwitches*float64(pairs) {
		return false
	}
	return entropy(run) >= minEntropyRatio*math.Log2(float64(min(len(run), maxSymbols)))
}

// mixed reports whether run has an upper case letter, a lower case letter
// and a digit.
func mixed(run string) bool {
	var seen [digit + 1]bool
	for i := range len(run) {
		seen[classOf(run[i])] = true
	}
	return seen[upper] && seen[lower] && seen[digit]
}

// lowerAndDigits reports whether run has only lower case letters and
// digits, with at least one of each.
func lowerAndDigits(run string) bool {
	var seen [digit + 1]bool
	for i := range len(run) {
		seen[classOf(run[i])] = true
	}
	return seen[lower] && seen[digit] && !seen[upper] && !seen[other]
}

// entropy is the Shannon entropy of the bytes of s, in bits per byte.
func entropy(s string) float64 {
	var counts [256]int
	for i := range len(s) {
		counts[s[i]]++
	}
	var h float64
	n := float64(len(s))
	for _, c := range counts {
		if c > 0 {
			p := float64(c) / n
			h -= p * math.Log2(p)
		}
	}
	return h
}
