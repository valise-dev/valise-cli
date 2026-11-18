package suggest

import "testing"

func TestClosest(t *testing.T) {
	t.Parallel()
	candidates := []string{"tools", "service", "default_branch"}
	tests := []struct {
		name string
		want string
		ok   bool
	}{
		{"tols", "tools", true},
		{"servce", "service", true},
		{"defalt_branch", "default_branch", true},
		{"tools", "tools", true},
		{"zzzzzz", "", false},
	}
	for _, tt := range tests {
		got, ok := Closest(tt.name, candidates)
		if got != tt.want || ok != tt.ok {
			t.Errorf("Closest(%q) = %q, %v; want %q, %v", tt.name, got, ok, tt.want, tt.ok)
		}
	}
}

func TestClosestTies(t *testing.T) {
	t.Parallel()
	if got, _ := Closest("ab", []string{"aa", "bb"}); got != "aa" {
		t.Errorf("Closest(ab) = %q, want the first candidate at the same distance, %q", got, "aa")
	}
	if got, ok := Closest("x", nil); ok || got != "" {
		t.Errorf("Closest(x, nil) = %q, %v; want no suggestion", got, ok)
	}
}

func TestLevenshtein(t *testing.T) {
	t.Parallel()
	tests := []struct {
		a, b string
		want int
	}{
		{"", "", 0},
		{"node", "node", 0},
		{"nodejs", "node", 2},
		{"kitten", "sitting", 3},
		{"", "abc", 3},
		{"ñandú", "nandu", 2},
	}
	for _, tt := range tests {
		if got := levenshtein(tt.a, tt.b); got != tt.want {
			t.Errorf("levenshtein(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}
