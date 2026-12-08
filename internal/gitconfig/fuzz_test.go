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

// FuzzSet checks that what Set returns sets the values given, keeps
// every other variable, and is not changed by a second Set.
func FuzzSet(f *testing.F) {
	for _, seed := range []string{
		"", "[user]\n\tname = Old\n", "[user]\r\nname = J\r\n", "[user] name = J", "[core]\n\tx = 1",
		"\xef\xbb\xbf[user]\n", "[0]A=\r", "[user \"w\"]\nname = W\n[user]\n# c\n", "[include]\npath = x\n[user]\nemail = e\n",
	} {
		f.Add([]byte(seed), "Jane \"J\" Doe; #1", "main")
	}
	f.Fuzz(func(t *testing.T, data []byte, name, branch string) {
		before, err := Parse(data)
		if err != nil {
			return
		}
		edits := []Edit{{Section: "user", Key: "name", Value: name}, {Section: "init", Key: "defaultBranch", Value: branch}}
		out, err := Set(data, edits)
		if err != nil {
			return
		}
		after, err := Parse(out)
		if err != nil {
			t.Fatalf("Parse(Set()) = %v", err)
		}
		if v, _ := after.Get("user", "", "name"); v != name {
			t.Errorf("user.name = %q, want %q", v, name)
		}
		if v, _ := after.Get("init", "", "defaultbranch"); v != branch {
			t.Errorf("init.defaultBranch = %q, want %q", v, branch)
		}
		edited := func(e Entry) bool {
			return e.Subsection == "" && ((e.Section == "user" && e.Key == "name") || (e.Section == "init" && e.Key == "defaultbranch"))
		}
		var kept []Entry
		for _, e := range after.Entries {
			if !edited(e) {
				kept = append(kept, e)
			}
		}
		var want []Entry
		for _, e := range before.Entries {
			if !edited(e) {
				want = append(want, e)
			}
		}
		if len(kept) != len(want) {
			t.Fatalf("%d other entries after Set, want %d", len(kept), len(want))
		}
		for i := range want {
			// The last line of the file gets a line end when it had none.
			got, was := string(out[kept[i].Start:kept[i].End]), string(data[want[i].Start:want[i].End])
			sameBytes := got == was || (want[i].End == len(data) && (got == was+"\n" || got == was+"\r\n"))
			if kept[i].Section != want[i].Section || kept[i].Key != want[i].Key || kept[i].Value != want[i].Value || !sameBytes {
				t.Errorf("entry %d changed: %+v, was %+v", i, kept[i], want[i])
			}
		}
		again, err := Set(out, edits)
		if err != nil || string(again) != string(out) {
			t.Errorf("Set again = %q, %v; want %q", again, err, out)
		}
	})
}
