// Package manifest models the valise.toml manifest (schema v1) and its
// semantic validation rules.
//
// The package is pure domain code: it does not know about TOML or the file
// system. Adapters such as manifest/tomlfile build a Manifest from a file and
// call Validate.
//
// Optional scalar fields are pointers so that "absent" and "present but
// empty" can be told apart; sections that are optional as a whole are pointers
// too, so rules that apply only when a section exists (for example the
// required dotfiles.source) can be checked.
package manifest

// SupportedSchema is the highest valise.toml schema version this valise
// understands.
const SupportedSchema = 1

// EnvType is the kind of environment a manifest describes.
type EnvType string

// Environment types.
const (
	EnvDev    EnvType = "dev"
	EnvServer EnvType = "server"
)

// DefaultEnvType is used when [valise] type is absent.
const DefaultEnvType = EnvDev

// Platform is an operating system a tool can be restricted to.
type Platform string

// Supported platforms.
const (
	PlatformLinux  Platform = "linux"
	PlatformDarwin Platform = "darwin"
)

// ShellName is a login shell valise can set as the default.
type ShellName string

// Supported shells.
const (
	ShellBash ShellName = "bash"
	ShellZsh  ShellName = "zsh"
	ShellFish ShellName = "fish"
)

// DotfilesMode is how dotfiles are installed.
type DotfilesMode string

// Dotfiles modes.
const (
	DotfilesSymlink DotfilesMode = "symlink"
	DotfilesCopy    DotfilesMode = "copy"
)

// DefaultDotfilesMode is used when [dotfiles] mode is absent.
const DefaultDotfilesMode = DotfilesSymlink

// Protocol is a transport protocol for ports and firewall rules.
type Protocol string

// Supported protocols.
const (
	ProtocolTCP Protocol = "tcp"
	ProtocolUDP Protocol = "udp"
)

// DefaultProtocol is used when a protocol is absent.
const DefaultProtocol = ProtocolTCP

// Action is a firewall decision, used both by rules and default policies.
type Action string

// Firewall actions.
const (
	ActionAllow Action = "allow"
	ActionDeny  Action = "deny"
)

// DefaultIncoming is the firewall policy used when default_incoming is absent.
const DefaultIncoming = ActionDeny

// FirewallUFW is the only firewall tool supported by schema v1.
const FirewallUFW = "ufw"

// Manifest is the content of a valise.toml file.
type Manifest struct {
	// Valise is nil when the mandatory [valise] section is missing.
	Valise *Valise
	Envs   *Envs
	Tools  map[string]Tool
	// Mise is nil when the [mise] section is absent.
	Mise    *Mise
	Shell   *Shell
	Git     *Git
	Folders map[string]string
	// EnvVars maps variable names to raw values, which may contain shell
	// metacharacters ("code --wait", "$HOME"). A shell rc writer MUST quote
	// each value for the target shell (Shell.Default) and never interpolate
	// it unquoted: export NAME=<shellquote.Quote(value)> for bash and zsh,
	// set -gx NAME <shellquote.QuoteFish(value)> for fish.
	EnvVars  map[string]string
	Dotfiles *Dotfiles
	Ports    *Ports
	Firewall *Firewall
	Network  *Network
	Hooks    *Hooks
}

// Valise is the mandatory [valise] section with the file metadata.
type Valise struct {
	Schema *int64
	Type   *EnvType
	Name   *string
}

// EffectiveType returns the environment type, applying the default.
func (v Valise) EffectiveType() EnvType {
	if v.Type == nil {
		return DefaultEnvType
	}
	return *v.Type
}

// Envs records the catalog environment packages the file was created from.
// It is informational only.
type Envs struct {
	Include []string
}

// Tool is an entry of [tools]. Version keeps the raw value as written; use
// ResolvedVersion to interpret it.
type Tool struct {
	Version   *string
	Service   bool
	Platforms []Platform
	// LongForm is true when the tool was written as a table
	// ([tools.<id>] or an inline table) instead of a version string.
	LongForm bool
}

// ResolvedVersion parses the tool version, defaulting to "latest".
func (t Tool) ResolvedVersion() (Version, error) {
	if t.Version == nil {
		return Version{Kind: VersionLatest}, nil
	}
	return ParseVersion(*t.Version)
}

// Shell is the [shell] section.
type Shell struct {
	Default *ShellName
}

// Git is the [git] section. Its fields are fixed on purpose so that a
// manifest cannot set arbitrary git configuration such as credentials.
type Git struct {
	Name          *string
	Email         *string
	DefaultBranch *string
}

// Dotfiles is the [dotfiles] section.
type Dotfiles struct {
	Source *string
	Mode   *DotfilesMode
}

// EffectiveMode returns the dotfiles mode, applying the default.
func (d Dotfiles) EffectiveMode() DotfilesMode {
	if d.Mode == nil {
		return DefaultDotfilesMode
	}
	return *d.Mode
}

// Ports is the [ports] section: the ports expected to be listening.
type Ports struct {
	Listen []Listen
}

// Listen is an expected listening port.
type Listen struct {
	Port     *int64
	Protocol *Protocol
	Service  *string
	Bind     *string
}

// EffectiveProtocol returns the protocol, applying the default.
func (l Listen) EffectiveProtocol() Protocol {
	return protocolOrDefault(l.Protocol)
}

// Firewall is the [firewall] section.
type Firewall struct {
	Tool            *string
	DefaultIncoming *Action
	Rules           []FirewallRule
}

// EffectiveDefaultIncoming returns the incoming policy, applying the default.
func (f Firewall) EffectiveDefaultIncoming() Action {
	if f.DefaultIncoming == nil {
		return DefaultIncoming
	}
	return *f.DefaultIncoming
}

// FirewallRule is one entry of firewall.rules.
type FirewallRule struct {
	Action   *Action
	Port     *int64
	Protocol *Protocol
	From     *string
	Comment  *string
}

// EffectiveProtocol returns the protocol, applying the default.
func (r FirewallRule) EffectiveProtocol() Protocol {
	return protocolOrDefault(r.Protocol)
}

// Network is the [network] section.
type Network struct {
	DNS      []string
	Hostname *string
	Hosts    []HostEntry
}

// HostEntry is an extra /etc/hosts line.
type HostEntry struct {
	IP    *string
	Names []string
}

// Hooks is the [hooks] section: commands run at the end of unpack.
type Hooks struct {
	PostUnpack []string
}

func protocolOrDefault(p *Protocol) Protocol {
	if p == nil {
		return DefaultProtocol
	}
	return *p
}
