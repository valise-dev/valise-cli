package manifest

import (
	"fmt"
	"maps"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// idPattern is the format of tool and environment package ids.
var idPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// emailPattern is a deliberately basic "x@y" check. Control characters are
// excluded too, although noControl already rejects them.
var emailPattern = regexp.MustCompile(`^[^@\s\p{Cc}]+@[^@\s\p{Cc}]+$`)

const (
	minPort        = 1
	maxPort        = 65535
	maxNameLen     = 64
	maxGitNameLen  = 100
	maxServiceLen  = 64
	maxDNSServers  = 3
	sshPort        = 22
	anySource      = "any"
	sshLockoutText = "incoming traffic is denied and port 22/tcp is not allowed; you may lose SSH access"
	noZoneText     = `zones like "%eth0" are not allowed`
)

// Validate checks the semantic rules of schema v1 and returns every issue
// found, in a deterministic order. Checks against the tool catalog (whether a
// tool id exists, whether it supports "lts", version prefixes or a service,
// whether it installs on this platform) live in package catalogcheck, which
// tomlfile runs after Validate when the caller passes it.
//
// When the manifest declares a schema newer than SupportedSchema, only that
// issue is returned: the rest of the file cannot be interpreted.
func (m Manifest) Validate() Issues {
	v := &validator{}
	if m.Valise == nil {
		v.errorf("", "missing section [valise]")
	} else {
		if !v.schema(m.Valise.Schema) {
			return v.issues
		}
		v.valise(*m.Valise)
	}
	if m.Envs != nil {
		v.envs(*m.Envs)
	}
	v.tools(m.Tools)
	if m.Shell != nil && m.Shell.Default != nil {
		oneOf(v, "shell.default", *m.Shell.Default, ShellBash, ShellZsh, ShellFish)
	}
	if m.Git != nil {
		v.git(*m.Git)
	}
	v.folders(m.Folders)
	v.envVars(m.EnvVars)
	if m.Dotfiles != nil {
		v.dotfiles(*m.Dotfiles)
	}
	if m.Ports != nil {
		v.ports(*m.Ports)
	}
	if m.Firewall != nil {
		v.firewall(*m.Firewall)
	}
	if m.Network != nil {
		v.network(*m.Network)
	}
	if m.Hooks != nil {
		v.hooks(*m.Hooks)
	}
	return v.issues
}

type validator struct {
	issues Issues
}

func (v *validator) errorf(path, format string, args ...any) {
	v.issues = append(v.issues, Issue{Severity: Error, Path: path, Message: fmt.Sprintf(format, args...)})
}

// schema reports schema issues and returns false when validation must stop.
func (v *validator) schema(s *int64) bool {
	switch {
	case s == nil:
		v.errorf("valise", "missing required key schema")
	case *s > SupportedSchema:
		v.errorf("valise.schema", "valise.toml uses schema %d; this valise supports up to %d. Upgrade valise.", *s, SupportedSchema)
		return false
	case *s < 1:
		v.errorf("valise.schema", "invalid schema %d; use %d", *s, SupportedSchema)
	}
	return true
}

func (v *validator) valise(s Valise) {
	if s.Type != nil {
		oneOf(v, "valise.type", *s.Type, EnvDev, EnvServer)
	}
	if s.Name != nil {
		v.freeText("valise.name", *s.Name, 1, maxNameLen)
	}
}

func (v *validator) envs(e Envs) {
	seen := map[string]int{}
	for i, id := range e.Include {
		p := index("envs.include", i)
		if !v.noControl(p, "value", id) {
			continue
		}
		if !idPattern.MatchString(id) {
			v.errorf(p, "invalid environment id %q; use lowercase letters, digits and single hyphens", id)
			continue
		}
		if first, dup := seen[id]; dup {
			v.errorf(p, "duplicate environment id %q (already at %s)", id, index("envs.include", first))
			continue
		}
		seen[id] = i
	}
}

func (v *validator) tools(tools map[string]Tool) {
	for _, id := range slices.Sorted(maps.Keys(tools)) {
		t := tools[id]
		p := child("tools", id)
		if v.noControl(p, "name", id) && !idPattern.MatchString(id) {
			v.errorf(p, "invalid tool id %q; use lowercase letters, digits and single hyphens", id)
		}
		vp := p
		if t.LongForm {
			vp = child(p, "version")
		}
		if t.Version == nil || v.noControl(vp, "value", *t.Version) {
			if _, err := t.ResolvedVersion(); err != nil {
				v.errorf(vp, "%s", err)
			}
		}
		seen := map[Platform]bool{}
		for i, pl := range t.Platforms {
			pp := index(child(p, "platforms"), i)
			if !oneOf(v, pp, pl, PlatformLinux, PlatformDarwin) {
				continue
			}
			if seen[pl] {
				v.errorf(pp, "duplicate platform %q", pl)
			}
			seen[pl] = true
		}
	}
}

func (v *validator) git(g Git) {
	if g.Name != nil {
		v.freeText("git.name", *g.Name, 1, maxGitNameLen)
	}
	if e := g.Email; e != nil && v.noControl("git.email", "value", *e) &&
		v.checkMarkers("git.email", *e, plainText) && !emailPattern.MatchString(*e) {
		v.errorf("git.email", "invalid email %q", *e)
	}
	if b := g.DefaultBranch; b != nil && v.noControl("git.default_branch", "value", *b) &&
		v.checkMarkers("git.default_branch", *b, plainText) && !isBranchName(*b) {
		v.errorf("git.default_branch", "invalid branch name %q", *b)
	}
}

func (v *validator) folders(folders map[string]string) {
	for _, name := range slices.Sorted(maps.Keys(folders)) {
		p := child("folders", name)
		v.noControl(p, "name", name)
		v.folder(p, folders[name])
	}
}

func (v *validator) folder(p, raw string) {
	if !v.noControl(p, "value", raw) || !v.checkMarkers(p, raw, templatedText) {
		return
	}
	dir := expandSamples(raw)
	switch {
	case !strings.HasPrefix(dir, "/") && dir != "~" && !strings.HasPrefix(dir, "~/"):
		v.errorf(p, "%q must be an absolute path or start with ~", raw)
	case slices.Contains(strings.Split(dir, "/"), ".."):
		v.errorf(p, "%q must not contain \"..\"", raw)
	case strings.HasPrefix(dir, "/"):
		sys, exact := SystemDir(path.Clean(dir))
		switch {
		case sys == "":
		case exact:
			v.errorf(p, "%q is a system directory; folders cannot be system paths", raw)
		default:
			v.errorf(p, "%q is inside a system directory (%s); folders cannot be system paths", raw, sys)
		}
	}
}

// envVars checks [env_vars]. Values may hold shell metacharacters on purpose
// (EDITOR = "code --wait"), so they are not restricted beyond the characters
// of isUnsafe: whatever writes them to a shell rc file MUST quote each value
// as one literal word, with shellquote.Quote for bash and zsh (export
// NAME='value') and shellquote.QuoteFish for fish (set -gx NAME 'value'),
// and never interpolate it raw.
func (v *validator) envVars(vars map[string]string) {
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		p := child("env_vars", name)
		if v.noControl(p, "name", name) && !EnvNamePattern.MatchString(name) {
			v.errorf(p, "invalid variable name %q; use uppercase letters, digits and underscores, not starting with a digit", name)
		}
		value := vars[name]
		if !v.noControlFunc(p, "value", value, isEnvValueControl) {
			continue
		}
		v.checkMarkers(p, value, envVarValue)
	}
}

func (v *validator) dotfiles(d Dotfiles) {
	if d.Source == nil {
		v.errorf("dotfiles", "missing required key source")
	} else if src := *d.Source; v.noControl("dotfiles.source", "value", src) && v.checkMarkers("dotfiles.source", src, plainText) {
		switch {
		case strings.TrimSpace(src) == "":
			v.errorf("dotfiles.source", "must not be empty")
		case strings.HasPrefix(strings.TrimSpace(src), "-"):
			v.errorf("dotfiles.source", "source must not start with \"-\"")
		case strings.Contains(src, "::"):
			v.errorf("dotfiles.source", "unsupported source %q; git transport syntax (\"::\") is not allowed", src)
		case strings.Contains(src, "://") && !strings.HasPrefix(src, "https://"):
			v.errorf("dotfiles.source", "unsupported URL %q; use a path, an https:// URL or a git@ address", src)
		}
	}
	if d.Mode != nil {
		oneOf(v, "dotfiles.mode", *d.Mode, DotfilesSymlink, DotfilesCopy)
	}
}

func (v *validator) ports(ps Ports) {
	seen := map[string]int{}
	for i, l := range ps.Listen {
		p := index("ports.listen", i)
		portOK := false
		if l.Port == nil {
			v.errorf(p, "missing required key port")
		} else {
			portOK = v.port(child(p, "port"), *l.Port)
		}
		protoOK := l.Protocol == nil || oneOf(v, child(p, "protocol"), *l.Protocol, ProtocolTCP, ProtocolUDP)
		if l.Service != nil {
			v.freeText(child(p, "service"), *l.Service, 1, maxServiceLen)
		}
		if l.Bind != nil {
			v.ipAddress(child(p, "bind"), *l.Bind)
		}
		if !portOK || !protoOK {
			continue
		}
		key := fmt.Sprintf("%d/%s", *l.Port, l.EffectiveProtocol())
		if first, dup := seen[key]; dup {
			v.errorf(p, "duplicate port %s (already at %s)", key, index("ports.listen", first))
			continue
		}
		seen[key] = i
	}
}

func (v *validator) firewall(f Firewall) {
	switch {
	case f.Tool == nil:
		v.errorf("firewall", "missing required key tool")
	case *f.Tool != FirewallUFW:
		v.errorf("firewall.tool", "unsupported firewall tool %q; valise supports only %q", *f.Tool, FirewallUFW)
	}
	if f.DefaultIncoming != nil {
		oneOf(v, "firewall.default_incoming", *f.DefaultIncoming, ActionAllow, ActionDeny)
	}
	sshAllowed := false
	for i, r := range f.Rules {
		p := index("firewall.rules", i)
		if r.Action == nil {
			v.errorf(p, "missing required key action")
		} else {
			oneOf(v, child(p, "action"), *r.Action, ActionAllow, ActionDeny)
		}
		if r.Port == nil {
			v.errorf(p, "missing required key port")
		} else {
			v.port(child(p, "port"), *r.Port)
		}
		if r.Protocol != nil {
			oneOf(v, child(p, "protocol"), *r.Protocol, ProtocolTCP, ProtocolUDP)
		}
		if r.From != nil {
			v.source(child(p, "from"), *r.From)
		}
		if c := r.Comment; c != nil && v.noControl(child(p, "comment"), "value", *c) {
			v.checkMarkers(child(p, "comment"), *c, plainText)
		}
		if r.Action != nil && *r.Action == ActionAllow && r.Port != nil && *r.Port == sshPort && r.EffectiveProtocol() == ProtocolTCP {
			sshAllowed = true
		}
	}
	if f.EffectiveDefaultIncoming() == ActionDeny && !sshAllowed {
		v.issues = append(v.issues, Issue{Severity: Warning, Path: "firewall", Message: sshLockoutText})
	}
}

func (v *validator) network(n Network) {
	if len(n.DNS) > maxDNSServers {
		v.errorf("network.dns", "at most %d DNS servers are allowed, got %d", maxDNSServers, len(n.DNS))
	}
	for i, ip := range n.DNS {
		v.ipAddress(index("network.dns", i), ip)
	}
	if h := n.Hostname; h != nil && v.noControl("network.hostname", "value", *h) &&
		v.checkMarkers("network.hostname", *h, templatedText) && !isHostname(expandSamples(*h)) {
		v.errorf("network.hostname", "invalid host name %q", *h)
	}
	for i, e := range n.Hosts {
		p := index("network.hosts", i)
		if e.IP == nil {
			v.errorf(p, "missing required key ip")
		} else {
			v.ipAddress(child(p, "ip"), *e.IP)
		}
		if len(e.Names) == 0 {
			v.errorf(child(p, "names"), "must list at least one host name")
		}
		for j, name := range e.Names {
			np := index(child(p, "names"), j)
			if v.noControl(np, "value", name) && !isHostname(name) {
				v.errorf(np, "invalid host name %q", name)
			}
		}
	}
}

func (v *validator) hooks(h Hooks) {
	for i, cmd := range h.PostUnpack {
		p := index("hooks.post_unpack", i)
		// Hooks are shown literally before the user approves them: a control
		// or invisible character could hide or rewrite the command on the
		// terminal.
		if !v.noControlFunc(p, "value", cmd, isHookUnsafe) {
			continue
		}
		if strings.TrimSpace(cmd) == "" {
			v.errorf(p, "command must not be empty")
			continue
		}
		// Hooks are passed literally: {{ }} is not a template there (for
		// example docker --format '{{.Names}}'), but secrets stay forbidden.
		v.checkSecrets(p, cmd, false)
	}
}

// port checks the 1-65535 range.
func (v *validator) port(p string, n int64) bool {
	if n < minPort || n > maxPort {
		v.errorf(p, "%d is out of range (%d-%d)", n, minPort, maxPort)
		return false
	}
	return true
}

// freeText checks a display-only string: its length in characters and the
// absence of control characters, templates and secret markers.
func (v *validator) freeText(p, s string, minLen, maxLen int) {
	if !v.noControl(p, "value", s) {
		return
	}
	if n := utf8.RuneCountInString(s); n < minLen || n > maxLen {
		v.errorf(p, "must be between %d and %d characters long, got %d", minLen, maxLen, n)
		return
	}
	v.checkMarkers(p, s, plainText)
}

// oneOf checks that value is one of the allowed values.
func oneOf[T ~string](v *validator, p string, value T, allowed ...T) bool {
	if slices.Contains(allowed, value) {
		return true
	}
	quoted := make([]string, len(allowed))
	for i, a := range allowed {
		quoted[i] = fmt.Sprintf("%q", string(a))
	}
	last := len(quoted) - 1
	choices := quoted[last]
	if last > 0 {
		choices = strings.Join(quoted[:last], ", ") + " or " + quoted[last]
	}
	v.errorf(p, "invalid value %q; use %s", string(value), choices)
	return false
}

// noControl reports the first unsafe character of s (see isUnsafe), the
// value or the name (what) of the field at p, and returns false if there is
// one. Every user-provided string goes through it: such characters could
// rewrite or reorder the text on the terminal when the manifest is shown
// (check, plan, the hooks confirmation) or break the files valise writes
// (shell rc, git config, /etc/hosts, firewall rules). The message names the
// character without echoing it.
func (v *validator) noControl(p, what, s string) bool {
	return v.noControlFunc(p, what, s, isUnsafe)
}

// noControlFunc is noControl with the forbidden characters given by
// forbidden.
func (v *validator) noControlFunc(p, what, s string, forbidden func(rune) bool) bool {
	i := strings.IndexFunc(s, forbidden)
	if i < 0 {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	v.errorf(p, "%s must not contain line breaks, control, bidirectional or invisible characters (found %U)", what, r)
	return false
}

// zeroWidthJoiner (U+200D) joins emoji sequences such as a technologist
// (woman + ZWJ + laptop), so free text may use it; hooks may not.
const zeroWidthJoiner = 0x200d

// isUnsafe reports the characters no manifest string may contain, because
// they make the text shown differ from the text stored: control characters
// (C0, DEL, C1), the Unicode line and paragraph separators (U+2028, U+2029),
// the bidirectional controls (U+061C, U+200E, U+200F, U+202A-U+202E,
// U+2066-U+2069) and the other invisible format characters (category Cf:
// zero-width space, BOM, soft hyphen, tag characters...), except the
// zero-width joiner.
func isUnsafe(r rune) bool {
	return unicode.IsControl(r) ||
		unicode.In(r, unicode.Zl, unicode.Zp, unicode.Bidi_Control) ||
		(unicode.Is(unicode.Cf, r) && r != zeroWidthJoiner)
}

// isHookUnsafe is isUnsafe for hook commands, which also reject the
// zero-width joiner: what the user approves must be exactly what runs.
func isHookUnsafe(r rune) bool {
	return isUnsafe(r) || unicode.Is(unicode.Cf, r)
}

// isEnvValueControl reports the characters forbidden in env_vars values:
// those of isUnsafe but tab (schema section 3.7), so that a value cannot add
// lines to the shell rc file.
func isEnvValueControl(r rune) bool {
	return r != '\t' && isUnsafe(r)
}

// ipAddress checks that s, the field at p, is an IP address without zone.
func (v *validator) ipAddress(p, s string) {
	if !v.noControl(p, "value", s) {
		return
	}
	switch {
	case hasZone(s):
		v.errorf(p, "invalid IP address %q; %s", s, noZoneText)
	case !isIP(s):
		v.errorf(p, "invalid IP address %q", s)
	}
}

// source checks a firewall rule source: "any", an IP address or a CIDR range.
func (v *validator) source(p, s string) {
	if !v.noControl(p, "value", s) || s == anySource {
		return
	}
	switch {
	case hasZone(s):
		v.errorf(p, "invalid source %q; %s", s, noZoneText)
	case !isIP(s) && !isCIDR(s):
		v.errorf(p, "invalid source %q; use \"any\", an IP address or a CIDR range", s)
	}
}

// hasZone reports an IPv6 zone ("fe80::1%eth0"). Zones are rejected: an
// interface name means nothing on another machine, and netip accepts any
// text after "%", which would otherwise reach /etc/hosts or the firewall
// rules as written.
func hasZone(s string) bool {
	return strings.Contains(s, "%")
}

// isIP reports an IP address without zone.
func isIP(s string) bool {
	addr, err := netip.ParseAddr(s)
	return err == nil && addr.Zone() == ""
}

// isCIDR reports a CIDR range; netip already rejects zones in prefixes.
func isCIDR(s string) bool {
	_, err := netip.ParsePrefix(s)
	return err == nil
}
