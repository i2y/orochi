//go:build (darwin || linux) && !orochi_nocryptography

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSyncWithoutCffi checks when orochi.sync leaves cffi out, which cannot run
// on orochi: only when nothing but cryptography needs it, whose built-in
// version does not. orochi.install, whose lock file does not say what needs a
// package, never does.
func TestSyncWithoutCffi(t *testing.T) {
	e := newSyncEnv(t, plainProject)
	compiled := func(name, version string) string {
		file := name + "-" + version + "-cp315-cp315-win_amd64.whl"
		return fmt.Sprintf("name = %q\nversion = %q\nwheels = [%s]\nsdist = %s\n", name, version, e.add(file, []byte(file)), e.add(name+"-"+version+".tar.gz", []byte(name)))
	}
	cffi, cryptography, user := compiled("cffi", "2.1.1"), compiled("cryptography", "46.0.3"), e.pure("user", "1.0")
	const (
		note     = "orochi.sync: left out cffi 2.1.1: only cryptography needs it, and the one of orochi does not\n"
		fails    = "no wheel of the lock file installs on this interpreter for: cffi 2.1.1."
		app      = "[[package]]\nname = \"app\"\nsource = { virtual = \".\" }\ndependencies = [{ name = \"cryptography\" }, { name = \"user\" }]\n"
		original = "[[package]]\nname = \"cryptography\"\ndependencies = [{ name = \"cffi\", marker = \"platform_python_implementation != 'PyPy'\" }]\n"
		needs    = "[[package]]\nname = \"user\"\n"
	)
	for _, c := range []struct {
		name, uvLock string
		packages     []string
		leftOut      bool
	}{
		{"cryptography alone", app + original + needs, []string{cffi, cryptography, user}, true},
		{"another package", app + original + needs + "dependencies = [{ name = \"cffi\" }]\n", []string{cffi, cryptography, user}, false},
		{"another package on Windows", app + original + needs + "dependencies = [{ name = \"cffi\", marker = \"os_name == 'nt'\" }]\n", []string{cffi, cryptography, user}, true},
		{"an extra of another package", app + original + needs + "[package.optional-dependencies]\nx = [{ name = \"cffi\" }]\n", []string{cffi, cryptography, user}, false},
		{"extras that exclude each other", app + original + needs + "dependencies = [{ name = \"cffi\", marker = \"extra == 'extra-3-app-x'\" }]\n", []string{cffi, cryptography, user}, false},
		{"a package that is not installed", app + original + needs + "dependencies = [{ name = \"cffi\" }]\n", []string{cffi, cryptography}, true},
		{"the project", app + "[package.dev-dependencies]\ndev = [{ name = \"cffi\" }]\n" + original, []string{cffi, cryptography, user}, false},
		{"no cryptography", app + original + needs, []string{cffi, user}, false},
		{"no uv.lock", "", []string{cffi, cryptography, user}, false},
	} {
		e.write("project/uv.lock", c.uvLock)
		if c.uvLock == "" {
			os.Remove(filepath.Join(e.project, "uv.lock"))
		}
		lock := e.lock("pylock.toml", "", c.packages...)
		out, ok := e.sync(nil)
		if ok != c.leftOut || strings.Contains(out, note) != c.leftOut || strings.Contains(out, fails) == c.leftOut {
			t.Errorf("%s: ok=%v, %s", c.name, ok, out)
		}
		if want := map[bool]string{true: "user-1.0"}[len(c.packages) == 3]; c.leftOut && e.installed() != want {
			t.Errorf("%s: installed %q, want %q", c.name, e.installed(), want)
		}
		if out, ok := e.run("--dry-run", "--target", e.dir+"/target", lock); ok || !strings.Contains(out, fails) {
			t.Errorf("%s: orochi.install: ok=%v, %s", c.name, ok, out)
		}
	}
}
