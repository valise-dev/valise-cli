package tomlfile

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

const docsPath = "../../../docs/valise-toml.md"

// TestDocsListEveryKey checks that docs/valise-toml.md has a heading for
// each section and names each key of the schema in it.
func TestDocsListEveryKey(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(docsPath)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	for table, keys := range allowedKeys {
		if table == "" {
			for _, section := range keys {
				if !strings.Contains(doc, "\n## `["+section+"]`\n") {
					t.Errorf("no heading for [%s]", section)
				}
			}
			continue
		}
		section, _, _ := strings.Cut(table, ".")
		_, text, _ := strings.Cut(doc, "\n## `["+section+"]`\n")
		text, _, _ = strings.Cut(text, "\n## ")
		for _, key := range keys {
			if !strings.Contains(text, "`"+key+"`") {
				t.Errorf("[%s] does not describe %s.%s", section, table, key)
			}
		}
	}
}

// TestDocsExamplesAreValid decodes each TOML example of
// docs/valise-toml.md on its own.
func TestDocsExamplesAreValid(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(docsPath)
	if err != nil {
		t.Fatal(err)
	}
	examples := regexp.MustCompile("(?s)```toml\n(.*?)```").FindAllStringSubmatch(string(data), -1)
	if len(examples) == 0 {
		t.Fatal("no examples found")
	}
	for _, m := range examples {
		example := m[1]
		if !strings.Contains(example, "[valise]") {
			example = "[valise]\nschema = 1\n\n" + example
		}
		if _, diags := Decode("example.toml", []byte(example)); len(diags) > 0 {
			t.Errorf("example has problems: %v\n%s", diags, example)
		}
	}
}
