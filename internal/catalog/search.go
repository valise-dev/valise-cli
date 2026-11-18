package catalog

import (
	"slices"
	"strings"
)

// Categories returns every tool category, in the order they are listed to
// users. The slice is a copy; changing it does not change the catalog.
func Categories() []Category {
	return slices.Clone(categories)
}

// Valid reports whether c is one of the tool categories.
func (c Category) Valid() bool {
	return slices.Contains(categories, c)
}

// Query selects tools of the catalog. The zero Query selects every tool.
type Query struct {
	// Text, without surrounding spaces, must appear in the tool id, name,
	// description or category, ignoring case. Empty matches every tool.
	Text string
	// Category, if not empty, keeps only the tools of that category.
	Category Category
}

// matches reports whether t is selected by q, whose text is already
// trimmed and lowercased.
func (q Query) matches(t Tool) bool {
	if q.Category != "" && t.Category != q.Category {
		return false
	}
	if q.Text == "" {
		return true
	}
	return slices.ContainsFunc([]string{t.ID, t.Name, t.Description, string(t.Category)}, func(field string) bool {
		return strings.Contains(strings.ToLower(field), q.Text)
	})
}

// Search returns the tools selected by q, sorted by id. It returns an empty
// slice when nothing matches.
func (c *Catalog) Search(q Query) []Tool {
	q.Text = strings.ToLower(strings.TrimSpace(q.Text))
	found := []Tool{}
	for _, id := range c.ToolIDs() {
		if t := c.Tools[id]; q.matches(t) {
			found = append(found, t)
		}
	}
	return found
}
