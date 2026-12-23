package tomlfile

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestAllowedKeysMatchDTO checks that allowedKeys lists exactly the toml
// tags of the DTOs, so a field added to one is not forgotten in the other.
func TestAllowedKeysMatchDTO(t *testing.T) {
	fromTags := map[string][]string{}
	collectTags(reflect.TypeFor[fileDTO](), "", fromTags)

	for _, table := range slices.Sorted(maps.Keys(fromTags)) {
		if got, want := sortedCopy(allowedKeys[table]), sortedCopy(fromTags[table]); !slices.Equal(got, want) {
			t.Errorf("allowedKeys[%q] = %v, DTO tags = %v", table, got, want)
		}
	}
	for table := range allowedKeys {
		if _, ok := fromTags[table]; !ok {
			t.Errorf("allowedKeys[%q] has no matching DTO", table)
		}
	}
}

// collectTags records the toml tags of every struct reachable from typ,
// keyed by table path as in allowedKeys.
func collectTags(typ reflect.Type, path string, out map[string][]string) {
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice {
		typ = typ.Elem()
	}
	switch {
	case typ == reflect.TypeFor[toolDTO]():
		collectTags(reflect.TypeFor[toolTableDTO](), path, out)
	case typ.Kind() == reflect.Map:
		if slices.Contains(freeFormTables, path) {
			return
		}
		collectTags(typ.Elem(), path+"."+toolsAnyID, out)
	case typ.Kind() == reflect.Struct:
		for f := range typ.Fields() {
			name, _, _ := strings.Cut(f.Tag.Get("toml"), ",")
			if name == "" {
				continue
			}
			out[path] = append(out[path], name)
			child := name
			if path != "" {
				child = path + "." + name
			}
			collectTags(f.Type, child, out)
		}
	}
}

func sortedCopy(s []string) []string {
	return slices.Sorted(slices.Values(s))
}

func TestFirstUnknown(t *testing.T) {
	tests := []struct {
		segs []string
		want int
		ok   bool
	}{
		{[]string{"valise", "schema"}, 0, false},
		{[]string{"valise", "nme"}, 1, true},
		{[]string{"tols", "git"}, 0, true},
		{[]string{"tools", "anything", "version"}, 0, false},
		{[]string{"tools", "pg", "servce"}, 2, true},
		{[]string{"folders", "any", "thing"}, 0, false},
		{[]string{"mise", "tools", "node"}, 0, false},
		{[]string{"mise", "tols"}, 1, true},
		{[]string{"mise", "tools", "node", "version"}, 0, false}, // below a free-form value: a type error
		{[]string{"firewall", "rules[3]", "acton"}, 2, true},
		{[]string{"valise", "name", "deep"}, 0, false}, // below a value: type error
	}
	for _, tt := range tests {
		got, ok := firstUnknown(tt.segs)
		if got != tt.want || ok != tt.ok {
			t.Errorf("firstUnknown(%v) = %d, %v; want %d, %v", tt.segs, got, ok, tt.want, tt.ok)
		}
	}
}
