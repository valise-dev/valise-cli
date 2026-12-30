package starter

import (
	"errors"
	"slices"
	"testing"

	"github.com/valise-dev/valise-cli/internal/catalog"
)

func testCatalog() *catalog.Catalog {
	tool := func(id string, v catalog.DefaultVersion) catalog.Tool {
		return catalog.Tool{ID: id, Versions: catalog.Versions{Default: v}}
	}
	return &catalog.Catalog{
		Tools: map[string]catalog.Tool{
			"git":    tool("git", catalog.DefaultLatest),
			"node":   tool("node", catalog.DefaultLatest),
			"python": tool("python", catalog.DefaultSystem),
			"redis":  tool("redis", catalog.DefaultLatest),
		},
		Envs: map[string]catalog.Env{
			"node": {ID: "node", Groups: []catalog.Group{
				{Name: "Runtime", Pick: catalog.PickOne, Items: []catalog.EnvItem{{ID: "node", Default: true}}},
				{Name: "Databases", Pick: catalog.PickAny, Items: []catalog.EnvItem{{ID: "redis"}}},
			}},
			"python": {ID: "python", Groups: []catalog.Group{
				{Name: "Runtime", Pick: catalog.PickOne, Items: []catalog.EnvItem{{ID: "python", Default: true}}},
				{Name: "Storage", Pick: catalog.PickAny, Items: []catalog.EnvItem{{ID: "redis", Default: true, Note: "cache"}}},
			}},
		},
	}
}

func TestChoices(t *testing.T) {
	t.Parallel()
	git := Choice{ID: "git", Group: "Base", Default: true}
	node := Choice{ID: "node", Group: "Runtime", Default: true}
	tests := []struct {
		name string
		envs []string
		want []Choice
	}{
		{"no environment", nil, []Choice{git}},
		{"one", []string{"node"}, []Choice{git, node, {ID: "redis", Group: "Databases"}}},
		{"shared tool is merged", []string{"node", "python"}, []Choice{
			git, node, {ID: "redis", Group: "Databases", Default: true, Note: "cache"},
			{ID: "python", Group: "Runtime", Default: true},
		}},
		{"repeated", []string{"node", "node"}, []Choice{git, node, {ID: "redis", Group: "Databases"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := Choices(testCatalog(), tt.envs)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Choices(%v) = %+v, want %+v", tt.envs, got, tt.want)
			}
		})
	}
}

func TestChoicesUnknownEnv(t *testing.T) {
	t.Parallel()
	for id, suggestion := range map[string]string{"nod": "node", "zzzzzz": ""} {
		_, err := Choices(testCatalog(), []string{id})
		var unknown *UnknownEnvError
		if !errors.As(err, &unknown) || unknown.ID != id || unknown.Suggestion != suggestion {
			t.Errorf("Choices(%q) error = %v, want an UnknownEnvError suggesting %q", id, err, suggestion)
		}
	}
}

func TestManifest(t *testing.T) {
	t.Parallel()
	m := Manifest(testCatalog(), []string{"node", "python", "node"}, []string{"node", "python"})
	if got, want := m.Envs.Include, []string{"node", "python"}; !slices.Equal(got, want) {
		t.Errorf("envs = %v, want %v", got, want)
	}
	if len(m.Tools) != 2 || *m.Tools["node"].Version != "latest" || *m.Tools["python"].Version != "system" {
		t.Errorf("tools = %+v, want node latest and python system", m.Tools)
	}
	if issues := m.Validate(); len(issues) > 0 {
		t.Errorf("Validate() = %v, want no issues", issues)
	}
	if m := Manifest(testCatalog(), nil, []string{"git"}); m.Envs != nil {
		t.Errorf("envs = %v, want none", m.Envs)
	}
}

func TestAllChoices(t *testing.T) {
	t.Parallel()
	c := testCatalog()
	for id, category := range map[string]catalog.Category{"node": "runtime", "python": "runtime", "redis": "database"} {
		tool := c.Tools[id]
		tool.Category = category
		c.Tools[id] = tool
	}
	want := []Choice{
		{ID: "git", Group: "Base", Default: true},
		{ID: "redis", Group: "Database"},
		{ID: "node", Group: "Runtime"},
		{ID: "python", Group: "Runtime"},
	}
	if got := AllChoices(c); !slices.Equal(got, want) {
		t.Errorf("AllChoices() = %+v, want %+v", got, want)
	}
}
