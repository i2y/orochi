package version

import (
	"runtime/debug"
	"testing"
)

func TestFindAndDescribe(t *testing.T) {
	dep := func(m debug.Module) *debug.BuildInfo {
		return &debug.BuildInfo{
			Main: debug.Module{Path: "example.com/app", Version: "(devel)"},
			Deps: []*debug.Module{{Path: "example.com/other", Version: "v1.2.3"}, &m},
		}
	}
	cases := []struct {
		name string
		info *debug.BuildInfo
		want string
	}{
		{"no build information", nil, "(unknown)"},
		{"not a dependency", &debug.BuildInfo{Main: debug.Module{Path: "example.com/app"}}, "(unknown)"},
		{"the module's own command", &debug.BuildInfo{Main: debug.Module{Path: Module, Version: "v0.9.1"}}, "v0.9.1"},
		{"a build without version control information", &debug.BuildInfo{Main: debug.Module{Path: Module, Version: "(devel)"}}, "(devel)"},
		{"a commit with changes", &debug.BuildInfo{Main: debug.Module{Path: Module, Version: "v0.9.2-0.20261219120000-0123456789ab+dirty"}}, "v0.9.2-0.20261219120000-0123456789ab+dirty"},
		{"a dependency", dep(debug.Module{Path: Module, Version: "v0.9.1"}), "v0.9.1"},
		{"replaced by a module", dep(debug.Module{Path: Module, Version: "v0.9.1", Replace: &debug.Module{Path: "example.com/fork", Version: "v0.9.2"}}), "v0.9.1 replaced by example.com/fork v0.9.2"},
		{"replaced by a directory", dep(debug.Module{Path: Module, Version: "v0.9.1", Replace: &debug.Module{Path: "/home/someone/src/orochi"}}), "v0.9.1 replaced by a directory"},
	}
	for _, c := range cases {
		if got := Describe(Find(c.info)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// TestString checks the version of the test binary, whose main module is
// orochi's.
func TestString(t *testing.T) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		t.Fatal("no build information")
	}
	if got, want := String(), Describe(Find(info)); got != want || got == "(unknown)" || got == "" {
		t.Errorf("String() = %q, Describe(Find(info)) = %q", got, want)
	}
}
