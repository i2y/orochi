//go:build (darwin || linux) && !orochi_nogreenlet

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGreenletDistribution checks that greenlet, which no directory holds, is an
// installed distribution, and that its module works.
func TestGreenletDistribution(t *testing.T) {
	out, ok := runPython(t, os.Args[0], nil, "-c", `
import os
from importlib import metadata as M
d = M.distribution('greenlet')
print(d.name, d.version, d.read_text('INSTALLER').strip(), d.read_text('RECORD'), d.read_text('licenses/LICENSE') is not None)
print(os.path.relpath(d._path, os.path.dirname(os.__file__)))
import greenlet
print(greenlet.__version__ == d.version, greenlet.greenlet(lambda x: x + 1).switch(1))
`)
	want := "greenlet 3.5.6 orochi None True\norochi-greenlet/greenlet-3.5.6.dist-info\nTrue 2\n"
	if !ok || out != want {
		t.Errorf("got\n%swant\n%s", out, want)
	}
}

// TestInstallAnyGreenlet checks lock files with greenlet, which is a part of the
// executable: it takes the place of every version, and a line says so for
// another one. (TestInstallBuiltInPackage has pydantic-core, whose version has to
// be the right one.)
func TestInstallAnyGreenlet(t *testing.T) {
	e := newInstallEnv(t)
	target := filepath.Join(e.dir, "target")
	pure := e.wheelPackage("pure", "1.0", "", testWheel{name: "pure", version: "1.0", tag: "py3-none-any", files: []wheelFile{{name: "pure.py", data: "\n"}}})
	lock := func(version string) string {
		name := "greenlet-" + version + "-cp314-cp314-win_amd64.whl"
		return e.lock("pylock.v"+strings.ReplaceAll(version, ".", "")+".toml", "",
			fmt.Sprintf("name = \"greenlet\"\nversion = %q\nwheels = [%s]\n", version, e.add(name, []byte(name))), pure)
	}
	const note = "the lock file has greenlet %s; greenlet 3.5.6, which is a part of orochi, takes its place\n"
	for _, version := range []string{"3.2.4", "3.5.6", "4.0"} {
		says := fmt.Sprintf(note, version)
		for _, args := range [][]string{{"--dry-run"}, {"--dry-run", "-q"}, {}} {
			out, ok := e.run(append(append([]string{"--target", target}, args...), lock(version))...)
			want := version != "3.5.6" && len(args) < 2
			if !ok || strings.Contains(out, "greenlet "+version+";") != want || want && strings.Count(out, says) != 1 {
				t.Errorf("%s %q: ok=%v, output %q", version, args, ok, out)
			}
			if len(args) == 1 && !strings.Contains(out, "= greenlet 3.5.6 (already installed)") {
				t.Errorf("%s: the plan %q", version, out)
			}
		}
	}
	if !exists(filepath.Join(target, "pure.py")) || exists(filepath.Join(target, "greenlet")) {
		t.Errorf("files %v", listTree(t, target))
	}
}

// TestPipGreenlet checks what pip says about greenlet, which it takes for an
// installed package outside of the environment: a requirement that 3.5.6 fits is
// satisfied, and an exact other version is one that pip cannot find.
func TestPipGreenlet(t *testing.T) {
	dir := t.TempDir()
	index, venv := filepath.Join(dir, "index"), filepath.Join(dir, "venv")
	if err := os.Mkdir(index, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, w := range []testWheel{
		{name: "app", version: "1.0", tag: "py3-none-any", metadata: "Requires-Dist: greenlet>=1\n"},
		{name: "pins", version: "1.0", tag: "py3-none-any", metadata: "Requires-Dist: greenlet==3.2.4\n"},
	} {
		if err := os.WriteFile(filepath.Join(index, w.filename()), w.bytes(t), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, ok := runPython(t, os.Args[0], nil, "-I", "-m", "venv", venv); !ok {
		t.Fatalf("venv: %s", out)
	}
	env := []string{"PIP_NO_INDEX=1", "PIP_FIND_LINKS=" + index, "PIP_NO_CACHE_DIR=1", "PIP_DISABLE_PIP_VERSION_CHECK=1", "PIP_CONFIG_FILE=" + os.DevNull, "HOME=" + dir}
	for _, c := range []struct {
		args, want string
		ok         bool
	}{
		{"install app", "Successfully installed app-1.0", true},
		{"install greenlet", "orochi-greenlet (3.5.6)", true},
		{"install greenlet==3.2.4", "No matching distribution found for greenlet==3.2.4", false},
		{"install pins", "No matching distribution found for greenlet==3.2.4", false},
	} {
		out, ok := runPython(t, filepath.Join(venv, "bin", "python"), env, append([]string{"-m", "pip"}, strings.Fields(c.args)...)...)
		if ok != c.ok || !strings.Contains(out, c.want) {
			t.Errorf("pip %s: ok=%v, want %q in\n%s", c.args, ok, c.want, out)
		}
	}
}

// TestGreenletSignals checks that a signal ends the blocking calls of the
// greenlet that the main thread runs, whose handler runs in that greenlet, and
// that SystemExit in a greenlet ends the program. The output is that of CPython
// 3.15.3 with greenlet 3.5.6.
func TestGreenletSignals(t *testing.T) {
	out, ok := runPython(t, os.Args[0], nil, "-c", `
import os, select, signal, sys, threading, time
import greenlet
class Stop(Exception): pass
def handler(sig, frame):
    print('handler', greenlet.getcurrent() is current, end=' ')
    raise Stop
signal.signal(signal.SIGALRM, handler)
def waits(name, f, *args):
    global current
    current = greenlet.getcurrent()
    signal.setitimer(signal.ITIMER_REAL, 0.02)
    try:
        f(*args)
    except Stop:
        print(name)
def loops():
    while True: pass
r, w = os.pipe()
for args in ('sleep', time.sleep, 60), ('select', select.select, [r], [], [], 60), ('event', threading.Event().wait, 60), ('read', os.read, r, 1), ('loop', loops):
    greenlet.greenlet(waits).switch(*args)
def interrupted():
    signal.raise_signal(signal.SIGINT)
    loops()
g = greenlet.greenlet(interrupted)
try:
    g.switch()
except KeyboardInterrupt:
    print('KeyboardInterrupt', g.dead)
sys.stdout.flush()
greenlet.greenlet(lambda: sys.exit(0)).switch()
print('never')
`)
	want := `handler True sleep
handler True select
handler True event
handler True read
handler True loop
KeyboardInterrupt True
`
	if !ok || out != want {
		t.Errorf("got\n%swant\n%s", out, want)
	}
}
