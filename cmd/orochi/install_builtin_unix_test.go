//go:build (darwin || linux) && !orochi_nopydantic

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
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
import tempfile
with tempfile.TemporaryDirectory() as tmp:
    os.mkdir(tmp + '/pydantic_core-0.1.dist-info')
    with open(tmp + '/pydantic_core-0.1.dist-info/METADATA', 'w') as f:
        f.write('Name: pydantic_core\nVersion: 0.1\n')
    sys.path.append(tmp)
    M.MetadataPathFinder.invalidate_caches()
    print(names(path=[stdlib]), names(path=[tmp]), M.version('pydantic_core'))
`)
	want := strings.ReplaceAll(`[('pydantic_core', 'V')] [('pydantic_core', 'V')] [] [] [('pydantic_core', 'V')] []
[('pydantic_core', 'V')] 1
orochi-packages/pydantic_core-V.dist-info orochi None None True
[] [('pydantic_core', '0.1')] 0.1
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

// TestPipBuiltInPackage checks that pip takes pydantic-core, which is a part
// of the executable, for an installed package outside of the environment, with
// an index of small wheels in a folder and an sdist that cannot be built.
func TestPipBuiltInPackage(t *testing.T) {
	version := builtInVersion(t)
	dir := t.TempDir()
	index, venv := filepath.Join(dir, "index"), filepath.Join(dir, "venv")
	if err := os.Mkdir(index, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(index, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, w := range []testWheel{
		{name: "app", version: "1.0", tag: "py3-none-any", metadata: "Requires-Dist: model>=1\n"},
		{name: "model", version: "1.0", tag: "py3-none-any", metadata: "Requires-Dist: pydantic-core==" + version + "\n"},
		{name: "model", version: "2.0", tag: "py3-none-any", metadata: "Requires-Dist: pydantic-core==999.0\n"},
		{name: "typing_extensions", version: "999.0", tag: "py3-none-any"},
	} {
		write(w.filename(), w.bytes(t))
	}
	// Of the other version there is an sdist, which pip would build.
	write("pydantic_core-999.0.tar.gz", brokenSdist(t))

	if out, ok := runPython(t, os.Args[0], nil, "-I", "-m", "venv", venv); !ok {
		t.Fatalf("venv: %s", out)
	}
	env := []string{"PIP_NO_INDEX=1", "PIP_FIND_LINKS=" + index, "PIP_NO_CACHE_DIR=1", "PIP_DISABLE_PIP_VERSION_CHECK=1", "PIP_CONFIG_FILE=" + os.DevNull, "HOME=" + dir}
	for _, c := range []struct {
		args, want string
		ok         bool
	}{
		{"install model==1.0", "Successfully installed model-1.0 typing_extensions-999.0", true},
		{"install --only-binary pydantic-core app", "Successfully installed app-1.0", true},
		{"install -U app model", "the sdist was built", false},
		{"install -U --only-binary pydantic-core app model", "Requirement already satisfied: model", true},
		{"install pydantic-core==" + version, "orochi-packages (" + version + ")", true},
		{"freeze", "pydantic_core==" + version, true},
		{"check", "No broken requirements found.", true},
		{"show pydantic-core", "Required-by: model", true},
		{"uninstall -y pydantic-core", "outside environment", true},
		{"uninstall -y app model", "Successfully uninstalled model-1.0", true},
	} {
		out, ok := runPython(t, filepath.Join(venv, "bin", "python"), env, append([]string{"-m", "pip"}, strings.Fields(c.args)...)...)
		if ok != c.ok || !strings.Contains(strings.ReplaceAll(out, "typing-extensions", "typing_extensions"), c.want) {
			t.Errorf("pip %s: ok=%v, want %q in\n%s", c.args, ok, c.want, out)
		}
	}
	if out, ok := runPython(t, filepath.Join(venv, "bin", "python"), env, "-m", "pip", "list", "--local"); !ok || strings.Contains(out, "pydantic_core") {
		t.Errorf("pip list --local: ok=%v\n%s", ok, out)
	}
}

// brokenSdist returns an sdist whose build backend says "the sdist was built"
// and fails.
func brokenSdist(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range [][2]string{
		{"PKG-INFO", "Metadata-Version: 2.1\nName: pydantic_core\nVersion: 999.0\n"},
		{"pyproject.toml", "[build-system]\nrequires = []\nbuild-backend = \"backend\"\nbackend-path = [\".\"]\n"},
		{"backend.py", "raise SystemExit('the sdist was built')\n"},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: "pydantic_core-999.0/" + f[0], Mode: 0o644, Size: int64(len(f[1]))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f[1])); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}
