package catalog

import (
	"maps"
	"slices"
)

// Env is an environment package: the tools suggested for one kind of
// project, such as Node.js, in groups the user picks from.
type Env struct {
	ID          string
	Title       string
	Description string
	// Groups are listed in the order of the catalog file.
	Groups []Group
}

// Group is a set of alternative tools of an environment package, such as
// its runtime or its databases.
type Group struct {
	Name string
	// Pick tells how many items the user may choose.
	Pick Pick
	// Items are the tools offered, in the order of the catalog file.
	Items []EnvItem
}

// Pick tells how many items of a group the user may choose.
type Pick string

// Group choices.
const (
	// PickOne is a single choice: exactly one item is the default.
	PickOne Pick = "one"
	// PickAny is a multiple choice: any number of items, including none,
	// may be the default.
	PickAny Pick = "any"
)

// EnvItem is a tool offered by a group.
type EnvItem struct {
	// ID is the id of a tool of the catalog.
	ID string
	// Default is true when the item is selected unless the user changes it.
	Default bool
	// Note is a short reason to pick the item, or empty.
	Note string
}

// Env returns the environment package with the given id.
func (c *Catalog) Env(id string) (Env, bool) {
	e, ok := c.Envs[id]
	return e, ok
}

// EnvIDs returns the ids of every environment package, sorted.
func (c *Catalog) EnvIDs() []string {
	return slices.Sorted(maps.Keys(c.Envs))
}
