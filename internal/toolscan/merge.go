package toolscan

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/valise-dev/valise-cli/internal/manifest"
)

// Merge keeps one detection per tool from found: the one of the highest
// priority (Source.Class: the mise configuration, then version managers,
// then manual installs, then loose programs), the first one among equals.
// The others become notes of the one kept ("also found via pyenv (3.11)"),
// and so does the Problem of a detection of a tool that is kept from
// another source. tools are sorted by name; uncaptured holds, in the order
// of found, the detections with a Problem whose tool is not kept, such as
// the npm and pipx globals. found is not modified.
func Merge(found []Detection) (tools, uncaptured []Detection) {
	order := slices.Clone(found)
	slices.SortStableFunc(order, func(a, b Detection) int { return cmp.Compare(a.Source.Class(), b.Source.Class()) })

	kept := map[string]int{}
	for _, d := range order {
		if d.Problem != "" {
			continue
		}
		if i, ok := kept[d.Tool]; ok {
			tools[i].Notes = append(tools[i].Notes, fmt.Sprintf("also found via %s (%s)", d.Source, d.Version))
			continue
		}
		d.Notes = slices.Clone(d.Notes)
		kept[d.Tool] = len(tools)
		tools = append(tools, d)
	}
	for _, d := range found {
		if d.Problem == "" {
			continue
		}
		if i, ok := kept[d.Tool]; ok && manifest.CheckMiseTool(d.Tool) == nil {
			tools[i].Notes = append(tools[i].Notes, fmt.Sprintf("%s: %s", d.Source, d.Problem))
			continue
		}
		uncaptured = append(uncaptured, d)
	}
	slices.SortStableFunc(tools, func(a, b Detection) int { return strings.Compare(a.Tool, b.Tool) })
	return tools, uncaptured
}
