package userconf

import "strings"

// riskyGroup is a set of variable names that change how programs run, or
// where their code and trust come from, and why.
type riskyGroup struct {
	reason   string
	names    []string
	prefixes []string
}

// riskyGroups is the one table of the variables unpack writes only after
// a separate confirmation, or with --allow-risky-env without a terminal.
// Names are matched ignoring case, so that the lower case proxy names
// (http_proxy) count too. EDITOR, VISUAL, PAGER and MANPAGER also run
// programs, but they are what the user expects to set and they are not
// here.
var riskyGroups = []riskyGroup{
	{
		reason:   "loads code into every program that starts",
		prefixes: []string{"LD_", "DYLD_"},
	},
	{
		reason:   "adds git configuration, which can run commands",
		prefixes: []string{"GIT_CONFIG"},
	},
	{
		reason: "changes how the shell starts or runs commands",
		names: []string{
			"BASH_ENV", "ENV", "PROMPT_COMMAND", "PS0", "PS1", "PS2", "PS3", "PS4", "IFS", "SHELLOPTS", "BASHOPTS",
			"BASH_XTRACEFD", "BASH_LOADABLES_PATH", "ZDOTDIR", "FPATH", "CDPATH",
			"PROMPT", "PROMPT2", "PROMPT3", "PROMPT4", "RPROMPT", "RPS1", "RPS2", "SPROMPT",
		},
	},
	{
		reason: "changes which programs run, or where your home and temporary files are",
		names:  []string{"PATH", "HOME", "SHELL", "TMPDIR"},
	},
	{
		reason: "loads code or options into a language runtime",
		names: []string{
			"NODE_OPTIONS", "NODE_PATH", "PYTHONSTARTUP", "PYTHONPATH", "PYTHONHOME", "PERL5OPT", "PERL5LIB", "PERLLIB",
			"RUBYOPT", "RUBYLIB", "JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS", "JDK_JAVA_OPTIONS", "GOFLAGS",
			"GCONV_PATH", "PYTHONWARNINGS", "PYTHONUSERBASE", "NODE_REPL_EXTERNAL_MODULE", "LUA_INIT", "RUSTC_WRAPPER",
		},
	},
	{
		reason: "changes where every program loads its locale data or messages from",
		// PATH_LOCALE is the LOCPATH of macOS and the BSDs.
		names: []string{"LOCPATH", "NLSPATH", "PATH_LOCALE"},
	},
	{
		reason: "runs a program for git, ssh or sudo, or reaches your ssh keys",
		names: []string{
			"GIT_SSH", "GIT_SSH_COMMAND", "GIT_EXEC_PATH", "GIT_PROXY_COMMAND", "GIT_ASKPASS", "GIT_TEMPLATE_DIR",
			"SSH_ASKPASS", "SUDO_ASKPASS", "SSH_AUTH_SOCK",
			"GIT_EXTERNAL_DIFF", "GIT_PAGER", "GIT_EDITOR", "GIT_SEQUENCE_EDITOR",
		},
	},
	{
		reason:   "changes where mise reads its configuration and installs tools, or what it runs",
		prefixes: []string{"MISE_"},
	},
	{
		reason: "runs a program when less opens a file",
		names:  []string{"LESSOPEN", "LESSCLOSE"},
	},
	{
		reason: "sends network traffic through a proxy, or changes which TLS certificates are trusted",
		names: []string{
			"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR", "CURL_CA_BUNDLE",
			"REQUESTS_CA_BUNDLE", "NODE_EXTRA_CA_CERTS", "NODE_TLS_REJECT_UNAUTHORIZED", "GIT_SSL_NO_VERIFY",
			"GIT_SSL_CAINFO", "GIT_SSL_CAPATH",
		},
	},
	{
		reason: "changes where packages and modules are downloaded from, or how they are verified",
		names: []string{
			"GOPROXY", "GOSUMDB", "GONOSUMDB", "GONOSUMCHECK", "GOINSECURE", "GOTOOLCHAIN",
			"PIP_INDEX_URL", "PIP_EXTRA_INDEX_URL", "PIP_TRUSTED_HOST", "PIP_CONFIG_FILE", "UV_INDEX_URL",
		},
		prefixes: []string{"NPM_CONFIG_"},
	},
}

// RiskyReason returns why the variable name is risky to set from a
// shared file, or "" when it is not.
func RiskyReason(name string) string {
	up := strings.ToUpper(name)
	for _, g := range riskyGroups {
		for _, n := range g.names {
			if up == n {
				return g.reason
			}
		}
		for _, p := range g.prefixes {
			if strings.HasPrefix(up, p) {
				return g.reason
			}
		}
	}
	return ""
}
