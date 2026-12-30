// Package starter builds the first valise.toml of a user from the
// environment packages of the catalog, for valise init. It is pure: it
// knows neither the machine nor the file system.
package starter

import (
	"fmt"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/suggest"
)

// baseGroup is the group of baseTools, offered whatever the environments.
const baseGroup = "Base"

// baseTools are the tools every environment starts with.
var baseTools = []string{"git"}

// Choice is a tool offered for the file.
type Choice struct {
	// ID is the id of the tool in the catalog.
	ID string
	// Group is the name of the group that offers it, such as "Databases".
	Group string
	// Default is true when the tool is selected unless the user changes it.
	Default bool
	// Note is a short reason to pick the tool, or empty.
	Note string
}

// UnknownEnvError reports an environment package that is not in the
// catalog.
type UnknownEnvError struct {
	ID string
	// Suggestion is the closest id, or empty.
	Suggestion string
}

func (e *UnknownEnvError) Error() string {
	msg := fmt.Sprintf("unknown environment package %q", e.ID)
	if e.Suggestion != "" {
		msg += fmt.Sprintf("; did you mean %q?", e.Suggestion)
	}
	return msg
}

// Choices returns the tools the environment packages envIDs offer: the
// base tools first, then those of each package in the order given. A tool
// offered twice is listed once, where it appears first, and is a default
// when any of the packages makes it one. The error is an
// *UnknownEnvError.
func Choices(c *catalog.Catalog, envIDs []string) ([]Choice, error) {
	var choices []Choice
	add := func(choice Choice) {
		i := slices.IndexFunc(choices, func(o Choice) bool { return o.ID == choice.ID })
		if i < 0 {
			choices = append(choices, choice)
			return
		}
		choices[i].Default = choices[i].Default || choice.Default
		if choices[i].Note == "" {
			choices[i].Note = choice.Note
		}
	}
	for _, id := range baseTools {
		if _, ok := c.Tool(id); ok {
			add(Choice{ID: id, Group: baseGroup, Default: true})
		}
	}
	for _, id := range envIDs {
		env, ok := c.Env(id)
		if !ok {
			closest, _ := suggest.Closest(id, c.EnvIDs())
			return nil, &UnknownEnvError{ID: id, Suggestion: closest}
		}
		for _, group := range env.Groups {
			for _, item := range group.Items {
				add(Choice{ID: item.ID, Group: group.Name, Default: item.Default, Note: item.Note})
			}
		}
	}
	return choices, nil
}

// AllChoices returns every tool of the catalog, grouped by category, for a
// file that starts from no environment package: the base tools first, the
// only defaults, then the rest sorted by category and id.
func AllChoices(c *catalog.Catalog) []Choice {
	var base, rest []Choice
	for _, id := range c.ToolIDs() {
		t, _ := c.Tool(id)
		if slices.Contains(baseTools, id) {
			base = append(base, Choice{ID: id, Group: baseGroup, Default: true})
		} else {
			rest = append(rest, Choice{ID: id, Group: categoryName(t.Category)})
		}
	}
	slices.SortStableFunc(rest, func(a, b Choice) int { return strings.Compare(a.Group, b.Group) })
	return append(base, rest...)
}

// categoryName is the category as the name of a group: "Web server".
func categoryName(category catalog.Category) string {
	name := strings.ReplaceAll(string(category), "-", " ")
	if name == "" {
		return name
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

// Manifest returns the manifest with the tools toolIDs, each with the
// default version of the catalog, and envIDs, without repeats, as its
// [envs].
func Manifest(c *catalog.Catalog, envIDs, toolIDs []string) *manifest.Manifest {
	schema := int64(manifest.SupportedSchema)
	m := &manifest.Manifest{
		Valise: &manifest.Valise{Schema: &schema},
		Tools:  make(map[string]manifest.Tool, len(toolIDs)),
	}
	var include []string
	for _, id := range envIDs {
		if !slices.Contains(include, id) {
			include = append(include, id)
		}
	}
	if len(include) > 0 {
		m.Envs = &manifest.Envs{Include: include}
	}
	for _, id := range toolIDs {
		version := string(catalog.DefaultLatest)
		if t, ok := c.Tool(id); ok && t.Versions.Default != "" {
			version = string(t.Versions.Default)
		}
		m.Tools[id] = manifest.Tool{Version: &version}
	}
	return m
}
