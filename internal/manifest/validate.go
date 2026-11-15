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

// emailPattern is a deliberately basic "x@y" check.
var emailPattern = regexp.MustCompile(`^[^@\s]+@[^@\s]+$`)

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
)

// Validate checks the semantic rules of schema v1 and returns every issue
// found, in a deterministic order. Catalog checks (whether a tool id exists,
// whether it supports "lts" or a service) are out of scope.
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
		if !idPattern.MatchString(id) {
			v.errorf(p, "invalid tool id %q; use lowercase letters, digits and single hyphens", id)
		}
		if _, err := t.ResolvedVersion(); err != nil {
			vp := p
			if t.LongForm {
				vp = child(p, "version")
			}
			v.errorf(vp, "%s", err)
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
	if g.Email != nil && v.checkMarkers("git.email", *g.Email, plainText) && !emailPattern.MatchString(*g.Email) {
		v.errorf("git.email", "invalid email %q", *g.Email)
	}
	if b := g.DefaultBranch; b != nil && v.checkMarkers("git.default_branch", *b, plainText) && !isBranchName(*b) {
		v.errorf("git.default_branch", "invalid branch name %q", *b)
	}
}

func (v *validator) folders(folders map[string]string) {
	for _, name := range slices.Sorted(maps.Keys(folders)) {
		v.folder(child("folders", name), folders[name])
	}
}

func (v *validator) folder(p, raw string) {
	if !v.checkMarkers(p, raw, templatedText) {
		return
	}
	dir := expandSamples(raw)
	switch {
	case !strings.HasPrefix(dir, "/") && dir != "~" && !strings.HasPrefix(dir, "~/"):
		v.errorf(p, "%q must be an absolute path or start with ~", raw)
	case slices.Contains(strings.Split(dir, "/"), ".."):
		v.errorf(p, "%q must not contain \"..\"", raw)
	case strings.HasPrefix(dir, "/"):
		sys, exact := systemDir(path.Clean(dir))
		switch {
		case sys == "":
		case exact:
			v.errorf(p, "%q is a system directory; folders cannot be system paths", raw)
		default:
			v.errorf(p, "%q is inside a system directory (%s); folders cannot be system paths", raw, sys)
		}
	}
}

func (v *validator) envVars(vars map[string]string) {
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		p := child("env_vars", name)
		if !envNamePattern.MatchString(name) {
			v.errorf(p, "invalid variable name %q; use uppercase letters, digits and underscores, not starting with a digit", name)
		}
		value := vars[name]
		if strings.ContainsFunc(value, isForbiddenControl) {
			v.errorf(p, "value must not contain line breaks or control characters")
			continue
		}
		v.checkMarkers(p, value, envVarValue)
	}
}

func (v *validator) dotfiles(d Dotfiles) {
	if d.Source == nil {
		v.errorf("dotfiles", "missing required key source")
	} else if src := *d.Source; v.checkMarkers("dotfiles.source", src, plainText) {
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
		if l.Bind != nil && !isIP(*l.Bind) {
			v.errorf(child(p, "bind"), "invalid IP address %q", *l.Bind)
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
		if r.From != nil && *r.From != anySource && !isIP(*r.From) && !isCIDR(*r.From) {
			v.errorf(child(p, "from"), "invalid source %q; use \"any\", an IP address or a CIDR range", *r.From)
		}
		if r.Comment != nil {
			v.checkMarkers(child(p, "comment"), *r.Comment, plainText)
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
		if !isIP(ip) {
			v.errorf(index("network.dns", i), "invalid IP address %q", ip)
		}
	}
	if h := n.Hostname; h != nil && v.checkMarkers("network.hostname", *h, templatedText) && !isHostname(expandSamples(*h)) {
		v.errorf("network.hostname", "invalid host name %q", *h)
	}
	for i, e := range n.Hosts {
		p := index("network.hosts", i)
		if e.IP == nil {
			v.errorf(p, "missing required key ip")
		} else if !isIP(*e.IP) {
			v.errorf(child(p, "ip"), "invalid IP address %q", *e.IP)
		}
		if len(e.Names) == 0 {
			v.errorf(child(p, "names"), "must list at least one host name")
		}
		for j, name := range e.Names {
			if !isHostname(name) {
				v.errorf(index(child(p, "names"), j), "invalid host name %q", name)
			}
		}
	}
}

func (v *validator) hooks(h Hooks) {
	for i, cmd := range h.PostUnpack {
		p := index("hooks.post_unpack", i)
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
// absence of templates and secret markers.
func (v *validator) freeText(p, s string, minLen, maxLen int) {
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

// isForbiddenControl reports line breaks and control characters other than
// tab, which could inject commands into the shell rc file.
func isForbiddenControl(r rune) bool {
	return r != '\t' && unicode.IsControl(r)
}

func isIP(s string) bool {
	_, err := netip.ParseAddr(s)
	return err == nil
}

func isCIDR(s string) bool {
	_, err := netip.ParsePrefix(s)
	return err == nil
}
