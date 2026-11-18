package catalog

import (
	"slices"
	"strings"
	"testing"
)

func TestCatalogEnv(t *testing.T) {
	t.Parallel()
	c := &Catalog{Envs: map[string]Env{"python": {ID: "python"}, "go": {ID: "go"}, "node": {ID: "node"}}}
	if got, want := c.EnvIDs(), []string{"go", "node", "python"}; !slices.Equal(got, want) {
		t.Errorf("EnvIDs() = %q, want %q", got, want)
	}
	if env, ok := c.Env("node"); !ok || env.ID != "node" {
		t.Errorf("Env(node) = %v, %v; want node, true", env, ok)
	}
	if _, ok := c.Env("nodejs"); ok {
		t.Error("Env(nodejs) found, want missing")
	}
	if got := (&Catalog{}).EnvIDs(); len(got) != 0 {
		t.Errorf("EnvIDs() of a catalog without envs = %q, want empty", got)
	}
}

// envTools returns valid tool files for the ids, to be referenced by
// environment packages.
func envTools(ids ...string) []ToolFile {
	files := make([]ToolFile, len(ids))
	for i, id := range ids {
		files[i] = ToolFile{File: "tools/" + id + ".toml", Tool: Tool{
			ID: id, Name: id, Description: "A tool", Category: CategoryUtility,
			Versions: Versions{Default: DefaultLatest},
			APT:      &APTPackage{Package: id, Latest: LatestFromDistro},
		}}
	}
	return files
}

// validEnv returns a valid environment package that uses the tools of
// envTools("node", "postgresql", "redis").
func validEnv() Env {
	return Env{
		ID:          "node",
		Title:       "Node.js",
		Description: "JavaScript on the server",
		Groups: []Group{
			{Name: "Runtime", Pick: PickOne, Items: []EnvItem{{ID: "node", Default: true}}},
			{Name: "Databases", Pick: PickAny, Items: []EnvItem{
				{ID: "postgresql", Default: true, Note: "relational"},
				{ID: "redis", Default: true},
			}},
		},
	}
}

func TestBuildEnv(t *testing.T) {
	t.Parallel()
	const file = "envs/node.toml"
	tests := []struct {
		name string
		edit func(e *Env)
		want []string // problem paths and messages as "path: message"; nil means valid
	}{
		{"valid", func(*Env) {}, nil},
		{"pick any without defaults", func(e *Env) {
			e.Groups[1].Items[0].Default = false
			e.Groups[1].Items[1].Default = false
		}, nil},
		{"missing id", func(e *Env) { e.ID = "" },
			[]string{"env.id: is required"}},
		{"invalid id", func(e *Env) { e.ID = "Node_JS" },
			[]string{`env.id: invalid id "Node_JS"; use lowercase letters and digits separated by single hyphens`}},
		{"id differs from file name", func(e *Env) { e.ID = "nodejs" },
			[]string{`env.id: must match the file name "node", got "nodejs"`}},
		{"missing title", func(e *Env) { e.Title = "" },
			[]string{"env.title: is required"}},
		{"missing description", func(e *Env) { e.Description = "" },
			[]string{"env.description: is required"}},
		{"no groups", func(e *Env) { e.Groups = nil },
			[]string{"missing section [[group]]; declare at least one"}},
		{"missing group name", func(e *Env) { e.Groups[1].Name = "" },
			[]string{"group[1].name: is required"}},
		{"duplicate group name", func(e *Env) { e.Groups[1].Name = "Runtime" },
			[]string{`group[1].name: duplicate value "Runtime"`}},
		{"missing pick", func(e *Env) { e.Groups[1].Pick = "" },
			[]string{"group[1].pick: is required"}},
		{"unknown pick", func(e *Env) { e.Groups[1].Pick = "many" },
			[]string{`group[1].pick: invalid value "many"; use "one" or "any"`}},
		{"no items", func(e *Env) { e.Groups[1].Items = nil },
			[]string{"group[1].items: must not be empty"}},
		{"missing item id", func(e *Env) { e.Groups[1].Items[0].ID = "" },
			[]string{"group[1].items[0].id: is required"}},
		{"invalid item id", func(e *Env) { e.Groups[1].Items[0].ID = "Postgre SQL" },
			[]string{`group[1].items[0].id: invalid id "Postgre SQL"; use lowercase letters and digits separated by single hyphens`}},
		{"unknown tool", func(e *Env) { e.Groups[0].Items[0].ID = "pnpm" },
			[]string{`group[0].items[0].id: unknown tool "pnpm"; add tools/pnpm.toml`}},
		{"duplicate item", func(e *Env) { e.Groups[1].Items[1].ID = "postgresql" },
			[]string{`group[1].items[1].id: duplicate value "postgresql"`}},
		{"same tool in two groups", func(e *Env) { e.Groups[1].Items[1].ID = "node" }, nil},
		{"long note", func(e *Env) { e.Groups[1].Items[0].Note = strings.Repeat("a", 81) },
			[]string{"group[1].items[0].note: must be at most 80 characters long, got 81"}},
		{"pick one without default", func(e *Env) { e.Groups[0].Items[0].Default = false },
			[]string{`group[0].items: pick "one" needs exactly one item with default = true, got 0`}},
		{"pick one with two defaults", func(e *Env) { e.Groups[1].Pick = PickOne },
			[]string{`group[1].items: pick "one" needs exactly one item with default = true, got 2`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := validEnv()
			tt.edit(&env)
			c, problems := Build(Files{
				Tools: envTools("node", "postgresql", "redis"),
				Envs:  []EnvFile{{File: file, Env: env}},
			})
			var got []string
			for _, p := range problems {
				got = append(got, strings.TrimPrefix(p.Error(), file+": "))
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("Build() problems\n got: %q\nwant: %q", got, tt.want)
			}
			if tt.want == nil {
				if _, ok := c.Env("node"); !ok {
					t.Error("env node is not registered")
				}
			}
		})
	}
}

func TestBuildEnvRegistersOnlyMatchingIDs(t *testing.T) {
	t.Parallel()
	env := validEnv()
	_, problems := Build(Files{
		Tools: envTools("node", "postgresql", "redis"),
		Envs:  []EnvFile{{File: "envs/node.toml", Env: env}, {File: "envs/node2.toml", Env: env}},
	})
	want := Problems{{File: "envs/node2.toml", Path: "env.id", Message: `must match the file name "node2", got "node"`}}
	if !slices.Equal(problems, want) {
		t.Errorf("Build() problems = %v, want %v", problems, want)
	}
}

func TestBuildEnvAfterTools(t *testing.T) {
	t.Parallel()
	tools := envTools("node", "postgresql", "redis")
	tools[0].File = "tools/nodejs.toml" // node is reported and left out
	_, problems := Build(Files{Tools: tools, Envs: []EnvFile{{File: "envs/node.toml", Env: validEnv()}}})
	want := Problems{
		{File: "tools/nodejs.toml", Path: "tool.id", Message: `must match the file name "nodejs", got "node"`},
		{File: "envs/node.toml", Path: "group[0].items[0].id", Message: `unknown tool "node"; add tools/node.toml`},
	}
	if !slices.Equal(problems, want) {
		t.Errorf("Build() problems = %v, want %v", problems, want)
	}
}
