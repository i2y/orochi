//go:build (darwin || linux) && !orochi_nopydantic

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// builtInVersion returns the version of pydantic_core in the executable.
func builtInVersion(t *testing.T) string {
	t.Helper()
	out, ok := runPython(t, os.Args[0], nil, "-c", "from importlib.metadata import version; print(version('pydantic-core'))")
	if !ok {
		t.Fatal(out)
	}
	return strings.TrimSpace(out)
}

// TestBuiltInDistribution checks importlib.metadata's answers about
// pydantic_core, which no directory holds: a search of given directories finds
// it with that of the standard library only, and _path is what pip shows.
func TestBuiltInDistribution(t *testing.T) {
	version := builtInVersion(t)
	out, ok := runPython(t, os.Args[0], nil, "-c", `
import os, sys
from importlib import metadata as M
stdlib = os.path.dirname(os.__file__)
def names(**kw): return [(d.name, d.version) for d in M.distributions(**kw) if d.name == 'pydantic_core']
print(names(path=[stdlib]), names(path=['/nowhere', stdlib]), names(path=[]), names(path=['/nowhere']), names(path=[stdlib], name='Pydantic.Core'), names(path=[stdlib], name='pydantic'))
print(names(), [names(path=[p]) for p in sys.path].count(names()))
d = M.distribution('PYDANTIC-core')
print(os.path.relpath(d._path, stdlib), d.read_text('INSTALLER').strip(), d.read_text('RECORD'), d.files, 'typing-extensions' in d.requires[0])
`)
	want := strings.ReplaceAll(`[('pydantic_core', 'V')] [('pydantic_core', 'V')] [] [] [('pydantic_core', 'V')] []
[('pydantic_core', 'V')] 1
orochi-packages/pydantic_core-V.dist-info orochi None None True
`, "V", version)
	if !ok || out != want {
		t.Errorf("got\n%swant\n%s", out, want)
	}
}

// TestInstallBuiltInPackage checks lock files with pydantic-core, which is a
// part of the executable: its version counts as installed, although no file
// of the lock fits, another version is an error that names the one that is
// there, and a marker that is false leaves the package out.
func TestInstallBuiltInPackage(t *testing.T) {
	e := newInstallEnv(t)
	version := builtInVersion(t)
	target := filepath.Join(e.dir, "target")
	pure := e.wheelPackage("pure", "1.0", "", testWheel{name: "pure", version: "1.0", tag: "py3-none-any", files: []wheelFile{{name: "pure.py", data: "\n"}}})
	core := func(version, marker, files string) string {
		s := fmt.Sprintf("name = \"pydantic-core\"\nversion = %q\n", version)
		if marker != "" {
			s += fmt.Sprintf("marker = %q\n", marker)
		}
		entry := func(name string) string { return e.add(name, []byte(name)) }
		if strings.Contains(files, "w") {
			s += "wheels = [" + entry("pydantic_core-"+version+"-cp314-cp314-win32.whl") + "]\n"
		}
		if strings.Contains(files, "s") {
			s += "sdist = " + entry("pydantic_core-"+version+".tar.gz") + "\n"
		}
		return s
	}
	for _, c := range []struct {
		name, version, marker, files, want string
		ok                                 bool
	}{
		{"wheels", version, "", "w", "= pydantic-core " + version + " (already installed)", true},
		{"sdist", version, "", "s", "= pydantic-core " + version + " (already installed)", true},
		{"both", version, "sys_platform != 'win32'", "ws", "= pydantic-core " + version + " (already installed)", true},
		{"other", "1.0", "", "ws", "lock pydantic-core==" + version, false},
		{"marker", "1.0", "sys_platform == 'win32'", "ws", "Would install 1 packages; 0 already installed", true},
	} {
		lock := e.lock("pylock."+c.name+".toml", "", core(c.version, c.marker, c.files), pure)
		out, ok := e.run("--target", target, "--dry-run", lock)
		if ok != c.ok || !strings.Contains(out, c.want) || c.ok && !strings.Contains(out, "+ pure 1.0") {
			t.Errorf("%s: ok=%v, output %q, want %q", c.name, ok, out, c.want)
		}
	}
	out, ok := e.run("--target", target, e.lock("pylock.toml", "", core(version, "", "ws"), pure))
	if !ok || !strings.Contains(out, "1 already installed") || !exists(filepath.Join(target, "pure.py")) || exists(filepath.Join(target, "pydantic_core")) {
		t.Errorf("install: ok=%v, output %q, files %v", ok, out, listTree(t, target))
	}
	out, ok = e.run("--target", target, e.lock("pylock.core.toml", "", core(version, "", "ws")))
	if !ok || !strings.Contains(out, "Nothing to install: 1 packages are already installed") {
		t.Errorf("pydantic-core alone: ok=%v, output %q", ok, out)
	}
}
