package machinecheck

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/valise-dev/valise-cli/internal/manifest"
	"github.com/valise-dev/valise-cli/internal/plan"
)

// fakeMiseFiles answers from maps of files and directories by absolute
// path; anything else does not exist.
type fakeMiseFiles struct {
	files   map[string]string
	dirs    map[string][]string
	errs    map[string]error
	visited *[]string
}

func (f fakeMiseFiles) ReadFile(file string) ([]byte, bool, error) {
	f.visit(file)
	if err := f.errs[file]; err != nil {
		return nil, false, err
	}
	data, ok := f.files[file]
	return []byte(data), ok, nil
}

func (f fakeMiseFiles) ReadDirNames(dir string) ([]string, bool, error) {
	f.visit(dir)
	if err := f.errs[dir]; err != nil {
		return nil, false, err
	}
	names, ok := f.dirs[dir]
	return names, ok, nil
}

func (f fakeMiseFiles) visit(p string) {
	if f.visited != nil {
		*f.visited = append(*f.visited, p)
	}
}

var misePaths = MisePaths{Config: "/home/me/.config/mise/config.toml", DataDir: "/home/me/.local/share/mise"}

func miseExpected(kv ...string) Expected {
	tools := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		tools[kv[i]] = kv[i+1]
	}
	return Expected{Mise: manifest.Mise{Tools: tools}.Entries()}
}

func TestExpectMise(t *testing.T) {
	t.Parallel()
	m := &manifest.Manifest{
		Mise:  &manifest.Mise{Tools: map[string]string{"pnpm": "latest", "node": "lts", "npm:prettier": "3"}},
		Shell: &manifest.Shell{},
	}
	p, _ := plan.Build(m, testCatalog(), trixie, plan.Facts{Systemd: true})
	got := Expect(m, testCatalog(), p)
	want := []manifest.MiseTool{{Name: "node", Version: "lts"}, {Name: "pnpm", Version: "latest"}}
	if !reflect.DeepEqual(got.Mise, want) {
		t.Errorf("Expect().Mise = %+v, want %+v", got.Mise, want)
	}
	if !slices.Equal(got.NotCompared, []string{"shell"}) {
		t.Errorf("Expect().NotCompared = %q, want only shell", got.NotCompared)
	}
}

func TestCompareMise(t *testing.T) {
	t.Parallel()
	const config = "[tools]\nnode = \"lts\"\npnpm = \"9\"\nopentofu = \"latest\"\nruby = { os = [\"linux\"] }\n"
	installs := func(tool string) string { return misePaths.DataDir + "/installs/" + tool }
	files := fakeMiseFiles{
		files: map[string]string{misePaths.Config: config},
		dirs: map[string][]string{
			installs("node"):     {".mise.backend", "22.11.0", "lts"},
			installs("pnpm"):     {"10.2.0", "latest"},
			installs("opentofu"): {"1.9.0"},
			installs("ruby"):     {"3.4.1"},
			installs("go"):       {"1.26.0"},
			installs("bun"):      {},
		},
	}
	e := miseExpected("node", "lts", "pnpm", "latest", "opentofu", "1.9", "ruby", "3", "go", "1.27", "bun", "latest", "deno", "2")
	got := Compare(e, State{Mise: InspectMise(e, misePaths, files)})
	want := []MiseResult{
		{Tool: manifest.MiseTool{Name: "bun", Version: "latest"}, Status: MiseMissing},
		{Tool: manifest.MiseTool{Name: "deno", Version: "2"}, Status: MiseMissing},
		{Tool: manifest.MiseTool{Name: "go", Version: "1.27"}, Status: MiseMissing},
		{Tool: manifest.MiseTool{Name: "node", Version: "lts"}, Status: MiseOK, Installed: "22.11.0", InConfig: true, Configured: "lts"},
		{Tool: manifest.MiseTool{Name: "opentofu", Version: "1.9"}, Status: MiseNotInConfig, Installed: "1.9.0", InConfig: true, Configured: "latest"},
		{Tool: manifest.MiseTool{Name: "pnpm", Version: "latest"}, Status: MiseNotInConfig, Installed: "10.2.0", InConfig: true, Configured: "9"},
		{Tool: manifest.MiseTool{Name: "ruby", Version: "3"}, Status: MiseNotInConfig, Installed: "3.4.1", InConfig: true},
	}
	if !reflect.DeepEqual(got.Mise, want) {
		t.Errorf("Compare().Mise =\n%+v\nwant\n%+v", got.Mise, want)
	}
	if n := got.MiseDifferences(); n != 6 {
		t.Errorf("MiseDifferences() = %d, want 6", n)
	}
	if got.Failed() || got.MisePaths != misePaths {
		t.Errorf("Failed() = %v, MisePaths = %+v", got.Failed(), got.MisePaths)
	}
}

func TestCompareMiseConfigMissing(t *testing.T) {
	t.Parallel()
	files := fakeMiseFiles{dirs: map[string][]string{misePaths.DataDir + "/installs/node": {"22.11.0"}}}
	e := miseExpected("node", "22")
	got := Compare(e, State{Mise: InspectMise(e, misePaths, files)})
	want := []MiseResult{{Tool: manifest.MiseTool{Name: "node", Version: "22"}, Status: MiseNotInConfig, Installed: "22.11.0"}}
	if !reflect.DeepEqual(got.Mise, want) || got.Failed() {
		t.Errorf("Compare().Mise = %+v, Failed() = %v; want %+v", got.Mise, got.Failed(), want)
	}
}

func TestCompareMiseErrors(t *testing.T) {
	t.Parallel()
	errDenied := errors.New("permission denied")
	installsNode := misePaths.DataDir + "/installs/node"
	tests := []struct {
		name    string
		paths   MisePaths
		files   MiseFiles
		wantErr bool // Report.MiseErr set
		wantOne error
	}{
		{"no home", MisePaths{}, fakeMiseFiles{}, true, nil},
		{"no files", misePaths, nil, true, nil},
		{"config unreadable", misePaths, fakeMiseFiles{errs: map[string]error{misePaths.Config: errDenied}}, true, nil},
		{"config invalid", misePaths, fakeMiseFiles{files: map[string]string{misePaths.Config: "tools = 1\n"}}, true, nil},
		{"installs unreadable", misePaths, fakeMiseFiles{errs: map[string]error{installsNode: errDenied}}, false, errDenied},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := miseExpected("node", "22", "pnpm", "latest")
			got := Compare(e, State{Mise: InspectMise(e, tt.paths, tt.files)})
			if (got.MiseErr != nil) != tt.wantErr || !got.Failed() {
				t.Fatalf("MiseErr = %v, Failed() = %v; want error %v and failed", got.MiseErr, got.Failed(), tt.wantErr)
			}
			if got.Mise[0].Status != MiseUnknown {
				t.Errorf("node status = %v, want MiseUnknown", got.Mise[0].Status)
			}
			if tt.wantOne != nil {
				if !errors.Is(got.Mise[0].Err, tt.wantOne) || got.Mise[1].Status != MiseMissing {
					t.Errorf("Mise = %+v; want node unknown with its error and pnpm missing", got.Mise)
				}
			}
			if got.MiseDifferences() != 0 && tt.wantErr {
				t.Errorf("MiseDifferences() = %d, want 0 when nothing could be compared", got.MiseDifferences())
			}
		})
	}
}

func TestInspectMiseWithoutMise(t *testing.T) {
	t.Parallel()
	var visited []string
	s := InspectMise(Expected{}, misePaths, fakeMiseFiles{visited: &visited})
	if len(visited) != 0 || s.Err != nil {
		t.Errorf("InspectMise without [mise] read %q, error %v", visited, s.Err)
	}
	if r := Compare(Expected{}, State{Mise: s}); r.Mise != nil || r.Failed() {
		t.Errorf("Compare() = %+v", r)
	}
}

func TestCompareManagedByMise(t *testing.T) {
	t.Parallel()
	shims := misePaths.DataDir + "/shims/"
	node := Tool{ID: "node", Package: plan.Query{Name: "nodejs-26"}, Requested: "lts (26)", Prefix: "26", Command: "node"}
	opentofu := Tool{ID: "opentofu", Package: plan.Query{Name: "tofu"}, Requested: "latest", Command: "tofu"}
	ripgrep := Tool{ID: "ripgrep", Package: plan.Query{Name: "ripgrep"}, Requested: "latest", Command: "rg"}
	tests := []struct {
		name string
		tool Tool
		path string
		mise []string
		want ToolStatus
	}{
		{"shim of a declared tool", node, shims + "node", []string{"node", "lts"}, ManagedByMise},
		{"install of a declared tool", node, misePaths.DataDir + "/installs/node/22.11.0/bin/node", []string{"node", "22"}, ManagedByMise},
		{"declared by command", opentofu, shims + "tofu", []string{"tofu", "latest"}, ManagedByMise},
		{"declared by id with another command", opentofu, shims + "tofu", []string{"opentofu", "latest"}, ManagedByMise},
		{"not declared", ripgrep, shims + "rg", []string{"node", "lts"}, NotManaged},
		{"declared but found elsewhere", node, "/usr/local/bin/node", []string{"node", "lts"}, NotManaged},
		{"data dir prefix is not enough", node, misePaths.DataDir + "-old/shims/node", []string{"node", "lts"}, NotManaged},
		{"dot-dot out of the data dir", node, shims + "../../../bin/node", []string{"node", "lts"}, NotManaged},
		{"no [mise]", node, shims + "node", nil, NotManaged},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := miseExpected(tt.mise...)
			e.Tools = []Tool{tt.tool}
			s := State{Commands: map[string]string{tt.tool.Command: tt.path}, Mise: MiseState{Paths: misePaths}}
			got := Compare(e, s).Tools[0]
			if got.Status != tt.want || got.CommandPath != tt.path {
				t.Errorf("status = %v (%q), want %v", got.Status, got.CommandPath, tt.want)
			}
			if tools, _ := (Report{Tools: []ToolResult{got}}).Differences(); tools != 0 {
				t.Errorf("Differences() = %d, want 0", tools)
			}
		})
	}
}

func TestCompareFoundVia(t *testing.T) {
	t.Parallel()
	nvm := FoundVia{Source: "nvm", Path: "/home/u/.nvm/alias/default"}
	node := Tool{ID: "node", Package: plan.Query{Name: "nodejs"}, Requested: "22", Prefix: "22", Command: "node"}
	e := miseExpected("node", "22", "python", "3.12")
	e.Tools = []Tool{node}
	files := fakeMiseFiles{files: map[string]string{misePaths.Config: "[tools]\n"}}
	manualNode := FoundVia{Source: Manual, Path: "/usr/local/include/node/node_version.h"}
	via := map[string][]Install{
		"node":   {{Via: nvm, Dirs: []string{"/home/u/.nvm"}}, {Via: manualNode, Dirs: []string{"/usr/local/bin/node"}}},
		"python": {{Via: FoundVia{Source: Manual, Path: "/usr/local/bin/python3"}, Dirs: []string{"/usr/local/bin/python3"}}},
	}

	t.Run("in PATH", func(t *testing.T) {
		t.Parallel()
		s := State{Installed: map[plan.Query]string{}, Commands: map[string]string{"node": "/home/u/.nvm/versions/node/v22.11.0/bin/node"},
			FoundVia: via, Mise: InspectMise(e, misePaths, files)}
		r := Compare(e, s)
		got := r.Tools[0]
		if got.Status != FoundElsewhere || got.Via != nvm || got.CommandPath != s.Commands["node"] {
			t.Errorf("tool = %+v, want FoundElsewhere via nvm", got)
		}
		if tools, _ := r.Differences(); tools != 0 {
			t.Errorf("Differences() = %d, want 0: found elsewhere is a warning", tools)
		}
		wantMise := []MiseResult{
			{Tool: manifest.MiseTool{Name: "node", Version: "22"}, Status: MiseMissing, Via: nvm},
			{Tool: manifest.MiseTool{Name: "python", Version: "3.12"}, Status: MiseMissing, Via: via["python"][0].Via},
		}
		if !reflect.DeepEqual(r.Mise, wantMise) || r.MiseDifferences() != 2 {
			t.Errorf("Mise = %+v (%d differences), want %+v: still missing", r.Mise, r.MiseDifferences(), wantMise)
		}
	})
	t.Run("not in PATH", func(t *testing.T) {
		t.Parallel()
		got := Compare(Expected{Tools: []Tool{node}}, State{Installed: map[plan.Query]string{}, FoundVia: via}).Tools[0]
		if got.Status != Missing || got.Via != nvm {
			t.Errorf("tool = %+v, want Missing via nvm", got)
		}
	})
	t.Run("in PATH from another install", func(t *testing.T) {
		t.Parallel()
		s := State{Installed: map[plan.Query]string{}, Commands: map[string]string{"node": "/usr/local/bin/node"}, FoundVia: via}
		got := Compare(Expected{Tools: []Tool{node}}, s).Tools[0]
		if got.Status != FoundElsewhere || got.Via != manualNode {
			t.Errorf("tool = %+v, want FoundElsewhere installed by hand, not via nvm", got)
		}
	})
	t.Run("in PATH outside every install", func(t *testing.T) {
		t.Parallel()
		nvmOnly := map[string][]Install{"node": via["node"][:1]}
		for _, cmd := range []string{"/usr/local/bin/node", "/home/u/.nvm-other/bin/node", "bin/node"} {
			s := State{Installed: map[plan.Query]string{}, Commands: map[string]string{"node": cmd}, FoundVia: nvmOnly}
			got := Compare(Expected{Tools: []Tool{node}}, s).Tools[0]
			if got.Status != NotManaged || got.Via.Found() {
				t.Errorf("%s: tool = %+v, want NotManaged: the node in PATH is not the one of nvm", cmd, got)
			}
		}
	})
	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		s := State{Installed: map[plan.Query]string{}, Commands: map[string]string{"node": "/opt/node/bin/node"}, FoundVia: map[string][]Install{"go": via["node"]}}
		got := Compare(Expected{Tools: []Tool{node}}, s).Tools[0]
		if got.Status != NotManaged || got.Via.Found() {
			t.Errorf("tool = %+v, want NotManaged", got)
		}
	})
}
