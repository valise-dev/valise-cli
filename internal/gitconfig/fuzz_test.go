package gitconfig

import "testing"

// FuzzParse checks that Parse never panics nor hangs, and that what it
// accepts can be queried.
func FuzzParse(f *testing.F) {
	for _, seed := range []string{
		"[user]\n\tname = Jane Doe\n", "[User]\nNAME = Jane\n", "# c\n; c\n[user] # c\nname = J # t\n",
		"[user]\nname = \"J # ; D\"\n", `[user]` + "\n" + `name = "a\"b\\c\td"` + "\n", "[user]\nname = a \\\n  b\n",
		"[user]\r\nname = J\r\n", "\xef\xbb\xbf[user]\nname = J\n", "[user] name = J\n", "[user]\nname\n",
		"[remote \"origin\"]\nurl = https://example.com/a.git\n", "[remote \"a\\\"b\"]\nurl = x\n", "[remote.Origin]\nurl = x\n",
		"[include]\npath = x\n", "[includeIf \"gitdir:~/w/\"]\npath = w\n", "name = x\n", "[user\n", "[]\n",
		"[user]\nname = \"J\n", "[user]\nname = a\\qb\n", "[user]\nname = a\\", "[user]\n=x\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		cfg, err := Parse(data)
		if err != nil {
			return
		}
		for _, e := range cfg.Entries {
			if v, ok := cfg.Get(e.Section, e.Subsection, e.Key); !ok && !e.Implicit && v != "" {
				t.Errorf("Get(%q, %q, %q) = %q, %v", e.Section, e.Subsection, e.Key, v, ok)
			}
		}
	})
}
