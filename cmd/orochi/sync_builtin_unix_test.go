//go:build (darwin || linux) && !orochi_nopydantic

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// TestSyncWithUV syncs a project with the real uv, which locks with a CPython
// and, where it finds none, with orochi.
func TestSyncWithUV(t *testing.T) {
	version := builtInVersion(t)
	for _, c := range []string{"cpython", "none"} {
		t.Run(c, func(t *testing.T) {
			e := newSyncEnv(t, "")
			one := func(name, version, metadata string) testWheel {
				return testWheel{name: name, version: version, tag: "py3-none-any", metadata: metadata, files: []wheelFile{{name: name + ".py"}}}
			}
			e.realUV(one("aa", "1.0", "Requires-Dist: never; implementation_name == 'cpython'\n"), one("never", "1.0", ""), one("tool", "1.0", ""),
				one("model", "1.0", "Requires-Dist: pydantic-core=="+version+"\n"), one("model", "2.0", "Requires-Dist: pydantic-core==999.0\n"),
				one("pydantic_core", version, ""), one("pydantic_core", "999.0", ""))
			// The directories in which uv looks for a CPython.
			path := "PATH=" + filepath.Join(e.dir, "bin")
			if c == "cpython" {
				python := cpytest.Path(t)
				if err := os.Symlink(python, filepath.Join(e.dir, "bin", "python3")); err != nil {
					t.Fatal(err)
				}
			}
			e.env = append(e.env, path)
			text := func(dependencies, more string) string {
				return "[project]\nname = \"app\"\nversion = \"0.1\"\nrequires-python = \">=3.11\"\ndependencies = [" + dependencies + "]\n[dependency-groups]\ndev = [\"tool\"]\n" + e.uvTable() + more
			}
			quiet := func(out string) {
				t.Helper()
				if strings.Contains(out, "Unknown implementation") != (c == "none" && strings.Contains(out, "Failed to validate")) ||
					strings.Contains(out, "uv finds no CPython") != (c == "none") {
					t.Errorf("output: %s", out)
				}
			}
			e.write("project/pyproject.toml", text(`"aa"`, ""))
			quiet(e.mustSync(nil, "Installed 2 packages"))
			quiet(e.mustSync(nil, "Nothing to do"))
			if got := e.installed(); got != "aa-1.0 tool-1.0" {
				t.Errorf("installed: %s", got)
			}
			lock := readFile(t, filepath.Join(e.project, "uv.lock"))
			e.mustSync([]string{"--frozen", "--no-dev"}, "  - tool 1.0")

			// A dry run and --locked write no uv.lock.
			e.write("project/pyproject.toml", text(`"aa", "model"`, ""))
			for _, option := range []string{"--dry-run", "--locked"} {
				if out, ok := e.sync(nil, option); ok || readFile(t, filepath.Join(e.project, "uv.lock")) != lock {
					t.Errorf("%s: ok=%v, %s", option, ok, out)
				}
			}
			// The line of the message repairs the lock file.
			out, ok := e.sync(nil)
			_, line, _ := strings.Cut(out, "in the table [tool.uv] of pyproject.toml: ")
			if ok || !strings.HasPrefix(line, "constraint-dependencies = [\"pydantic-core=="+version+"\"]") {
				t.Fatalf("another pydantic-core: ok=%v, %s", ok, out)
			}
			e.write("project/pyproject.toml", text(`"aa", "model"`, line))
			e.mustSync(nil, "Installed")
			if got := e.installed(); got != "aa-1.0 model-1.0 tool-1.0" {
				t.Errorf("installed: %s", got)
			}
		})
	}
}
