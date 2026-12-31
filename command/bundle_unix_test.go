//go:build darwin || linux

package command

// The tests of orochi.bundle. Those of orochi-compile's executables run for
// orochi.bundle too (cmd/orochi-compile/bundle_test.go): here is what only
// orochi.bundle has, and its errors. The test binary is the orochi command, and
// an executable is a copy of it with a program in it.

import (
	"bufio"
	"bytes"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
)

// A bundleTest is a directory with programs, and the environment of the
// commands that the test runs there.
type bundleTest struct {
	dir string // the current directory
	bin string // of the executables
	env []string
}

func newBundleTest(t *testing.T, files map[string]string) *bundleTest {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &bundleTest{dir: filepath.Join(root, "app"), bin: filepath.Join(root, "bin")}
	b.env = []string{"PATH=/usr/bin:/bin", "HOME=" + filepath.Join(root, "home"), "PYTHONDONTWRITEBYTECODE=1"}
	writeFiles(t, b.dir, files)
	for _, dir := range []string{b.dir, b.bin} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

// run runs exe, or the orochi command for "", in b.dir.
func (b *bundleTest) run(t *testing.T, exe string, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	env := b.env
	if exe == "" {
		exe, env = os.Args[0], append([]string{"OROCHI_TEST_MAIN=1"}, env...)
	}
	cmd := cpytest.Child(t, exe, args...)
	cmd.Dir, cmd.Env = b.dir, env
	return runCommand(t, cmd)
}

// bundle makes the executable name with orochi.bundle and returns its path and
// what orochi.bundle writes.
func (b *bundleTest) bundle(t *testing.T, name string, args ...string) (app, log string) {
	t.Helper()
	app = filepath.Join(b.bin, name)
	stdout, stderr, status := b.run(t, "", append([]string{"-m", "orochi.bundle", "-o", app}, args...)...)
	if status != 0 || stdout != "" {
		t.Fatalf("orochi.bundle %q: status %d, %q\n%s", args, status, stdout, stderr)
	}
	return app, stderr
}

// same runs the executable of program, the words behind the options of
// orochi.bundle, with args, and the command with both, and checks that they
// print the same and end with status. It returns the output.
func (b *bundleTest) same(t *testing.T, app string, program, args []string, status int) (stdout, stderr string) {
	t.Helper()
	gotOut, gotErr, got := b.run(t, app, args...)
	wantOut, wantErr, want := b.run(t, "", append(append([]string(nil), program...), args...)...)
	// The program's files are below the executable's path.
	gotOut, gotErr = strings.ReplaceAll(gotOut, app, b.dir), strings.ReplaceAll(gotErr, app, b.dir)
	what := filepath.Base(app) + " " + strings.Join(args, " ")
	checkOutput(t, what+": stdout", gotOut, wantOut)
	checkOutput(t, what+": stderr", gotErr, wantErr)
	if got != want || got != status {
		t.Errorf("%s: status %d, that of the command is %d, want %d", what, got, want, status)
	}
	return gotOut, gotErr
}

const bundleScript = `
import sys, fastgeo, helper
print(sys.argv[1:], __name__, __spec__, helper.WHERE, fastgeo.area(2, 3), sys.stdin.read())
if "fail" in sys.argv:
    helper.fail()
sys.exit(len(sys.argv))
`

// TestBundleArguments checks the arguments that orochi.bundle takes for the
// program, and that nothing in the command line of the executable is an option.
func TestBundleArguments(t *testing.T) {
	t.Parallel()
	b := newBundleTest(t, map[string]string{
		"tool.py":       bundleScript,
		"helper.py":     "WHERE = __name__\ndef fail():\n    raise ValueError('in the helper')\n",
		"no-suffix":     "import sys, helper\nprint('no suffix', sys.argv[1:], helper.WHERE)\n",
		"starts.py":     "import subprocess, sys\nif 'child' not in sys.argv:\n    print(subprocess.run([sys.executable, __file__, 'child'], capture_output=True, text=True).stdout, end='')\nprint(sys.argv[1:], flush=True)\n",
		"other/main.py": "import sys\nprint(sys.argv[1:], sys.path[0])\n",
	})
	if err := os.Symlink(filepath.Join(b.dir, "other", "main.py"), filepath.Join(b.dir, "link.py")); err != nil {
		t.Fatal(err)
	}
	program := []string{"tool.py", "a b", "", "--port", "-o", "x", "é"}
	app, log := b.bundle(t, "tool", program...)
	if want := "orochi.bundle: embedded 5 .py files under " + b.dir + ","; !strings.Contains(log, want) || !strings.Contains(log, "orochi.bundle: wrote "+app+", ") {
		t.Errorf("orochi.bundle wrote %q, want %q", log, want)
	}
	b.same(t, app, program, nil, 7)
	b.same(t, app, program, []string{"-m", "json", "--help", "c d"}, 11)
	b.same(t, app, program, []string{"-c", "1", "fail"}, 1)

	app, _ = b.bundle(t, "plain", "--", "no-suffix")
	b.same(t, app, []string{"no-suffix"}, []string{"-V"}, 0)

	// A process that the program starts with the path of its script gets the
	// arguments that it is given.
	app, _ = b.bundle(t, "starts", "starts.py", "first")
	if out, _ := b.same(t, app, []string{"starts.py", "first"}, []string{"second"}, 0); out != "['child']\n['first', 'second']\n" {
		t.Errorf("a program that starts itself prints %q", out)
	}

	// sys.path[0] is the directory of the file that a link names.
	app, log = b.bundle(t, "link", "link.py")
	if out, _, _ := b.run(t, app, "x"); out != "['x'] "+app+"\n" || !strings.Contains(log, " 1 .py files under "+filepath.Join(b.dir, "other")) {
		t.Errorf("the program of a link prints %q\n%s", out, log)
	}
}

// TestBundleModule checks the programs of -m: a module, a package, a namespace
// package, a module of a folder of packages, and one of the library.
func TestBundleModule(t *testing.T) {
	t.Parallel()
	show := `
import sys
print(sys.argv[1:], sys.argv[0].endswith(%q), __name__, __package__, __spec__.name, __file__.endswith(%q))
from . import part
if __name__ == '__main__':
    if 'fail' in sys.argv: part.fail()
    import multiprocessing
    with multiprocessing.get_context('spawn').Pool(1) as pool:
        print(pool.map(part.twice, [1, 2]))
        # The processes do not run a module __main__ again.
        if not __spec__.name.endswith('__main__'): print(pool.map(own, [3]))
        # The end of the with statement terminates the process, maybe before it has
        # written what it printed.
        pool.close()
        pool.join()
`
	own := "\ndef own(x): return x, own.__module__\n"
	files := map[string]string{
		"pkg/__init__.py":    "import sys\nprint(sys.argv[0])\n",
		"pkg/part.py":        "def twice(x): return 2 * x\ndef fail():\n    raise ValueError('in a part')\n",
		"pkg/tool.py":        own + strings.ReplaceAll(show, "%q", "'tool.py'"),
		"pkg/__main__.py":    own + strings.ReplaceAll(show, "%q", "'__main__.py'"),
		"space/__main__.py":  "import sys\nprint('space', sys.argv[1:], __package__)\n",
		"site/kit/tool.py":   "import sys\nprint('kit', sys.argv[1:], __spec__.name)\n",
		"data.json":          `{"a": [1, 2]}`,
		"site/kit-1.pth":     "/nowhere\n",
		"site/links/none.py": "",
	}
	b := newBundleTest(t, files)
	for _, tc := range []struct {
		name    string
		options []string
		program []string
		args    []string
		status  int
		out     string
	}{
		{"tool", nil, []string{"-m", "pkg.tool", "--x"}, []string{"y"}, 0, "[2, 4]\n[(3, '__mp_main__')]"},
		{"tool", nil, nil, []string{"fail"}, 1, ""},
		{"pkg", nil, []string{"-m", "pkg"}, []string{"-m", "a"}, 0, "[2, 4]"},
		{"space", nil, []string{"-mspace", "1"}, nil, 0, "space ['1'] space"},
		{"json", nil, []string{"-m", "json.tool", "--compact"}, []string{filepath.Join(b.dir, "data.json")}, 0, `{"a":[1,2]}`},
	} {
		app := filepath.Join(b.bin, tc.name)
		if tc.program != nil {
			b.bundle(t, tc.name, append(tc.options, tc.program...)...)
		} else {
			tc.program = []string{"-m", "pkg.tool", "--x"}
		}
		if out, _ := b.same(t, app, tc.program, tc.args, tc.status); !strings.Contains(out, tc.out) {
			t.Errorf("%s: %q, want %q in it", tc.name, out, tc.out)
		}
	}
	app, _ := b.bundle(t, "kit", "--path", "site", "-m", "kit.tool")
	if out, errOut, _ := b.run(t, app, "a"); out != "kit ['a'] kit.tool\n" {
		t.Errorf("a module of --path: %q %q", out, errOut)
	}
}

// TestBundleEnvironment checks that the packages of a virtual environment go
// into the executable, and that orochi.bundle names what it leaves out.
func TestBundleEnvironment(t *testing.T) {
	t.Parallel()
	b := newBundleTest(t, map[string]string{
		"app.py":                      "import dep, more, sys\nprint(dep.X, more.Y, [p.rpartition('/')[2] for p in sys.path[-2:]])\n",
		"env/pyvenv.cfg":              "home = " + filepath.Dir(os.Args[0]) + "\ninclude-system-site-packages = false\n",
		"env/extra.py":                "",
		"more/more.py":                "Y = 2\n",
		"other/unused.py":             "",
		"env/lib/python3.15/x/y.py":   "",
		"env/lib/python3.15/README":   "",
		"env/bin/activate_this.py":    "",
		"env/lib/python3.15/z.pth":    "",
		"env/lib/python3.15/.keep.py": "",
	})
	site := filepath.Join(b.dir, "env", "lib", "python3.15", "site-packages")
	writeFiles(t, site, map[string]string{
		"dep/__init__.py":                 "X = 1\n",
		"dep/speed.so":                    "machine code",
		"dep-1.dist-info/METADATA":        "Metadata-Version: 2.1\nName: dep\nVersion: 1\n",
		"_virtualenv.pth":                 "import _virtualenv\n",
		"_virtualenv.py":                  "",
		"distutils-precedence.pth":        "",
		"pip/__init__.py":                 "",
		"pip-26.0.dist-info/METADATA":     "",
		"dep/__pycache__/x.315.pyc":       "",
		"dep-1.dist-info/direct_url.json": "{}",
	})
	python := filepath.Join(b.dir, "env", "bin", "python")
	if err := os.Symlink(os.Args[0], python); err != nil {
		t.Fatal(err)
	}
	b.env = append(b.env, "OROCHI_TEST_MAIN=1", "PYTHONPATH="+filepath.Join(b.dir, "other"))
	app := filepath.Join(b.bin, "app")
	_, log, status := b.run(t, python, "-m", "orochi.bundle", "--path", "more", "--path", site, "-o", app, "app.py")
	want := "orochi.bundle: embedded 2 .py files under " + b.dir + ", 90 bytes\n" +
		"orochi.bundle: embedded 3 files of packages under " + site + ", 49 bytes\n" +
		"orochi.bundle: left out 1 extension modules, which orochi cannot load; an import of one raises ModuleNotFoundError: dep/speed.so\n" +
		"orochi.bundle: embedded 1 files of packages under " + filepath.Join(b.dir, "more") + ", 6 bytes\n"
	rest, ok := strings.CutPrefix(log, want)
	other := filepath.Join(b.dir, "other")
	if left := "bytes\norochi.bundle: the modules of " + other + ", which is on sys.path, are not in the executable: --path " + other + " puts them in\n"; status != 0 || !ok || !strings.HasPrefix(rest, "orochi.bundle: wrote "+app+", ") || !strings.HasSuffix(rest, left) {
		t.Errorf("status %d, orochi.bundle wrote\n%s\nwant\n%s", status, log, want)
	}
	if err := os.RemoveAll(b.dir); err != nil {
		t.Fatal(err)
	}
	b.dir = b.bin
	if out, errOut, status := b.run(t, app); out != "1 2 ['.site-packages', '.site-packages-2']\n" || errOut != "" || status != 0 {
		t.Errorf("status %d, %q, %q", status, out, errOut)
	}
}

// TestBundleFile checks the file that orochi.bundle writes: its mode, that two
// have the same bytes, that a program that runs goes on when its file is
// written again, and that an error changes nothing.
func TestBundleFile(t *testing.T) {
	b := newBundleTest(t, map[string]string{
		"app.py":   "import sys\nprint('first', flush=True)\nsys.stdin.read()\nimport later\nprint(later.X)\n",
		"later.py": "X = 'of the first'\n", "bad.py": "print(1)\nx = = 2\n",
	})
	old := syscall.Umask(0o027)
	defer syscall.Umask(old)
	app, _ := b.bundle(t, "app", "app.py")
	other, _ := b.bundle(t, "other", "-q", "app.py")
	first, err := os.ReadFile(app)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := os.ReadFile(other); err != nil || !bytes.Equal(first, second) {
		t.Errorf("two executables of a program are not equal (%v)", err)
	}
	if info, err := os.Stat(app); err != nil || info.Mode() != 0o750 {
		t.Errorf("the mode is %v (%v), want 0750", info.Mode(), err)
	}

	cmd := cpytest.Child(t, app)
	cmd.Env = b.env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	out := bufio.NewReader(stdout)
	if line, err := out.ReadString('\n'); line != "first\n" {
		t.Fatalf("%q, %v", line, err)
	}
	writeFiles(t, b.dir, map[string]string{"app.py": "import later\nprint('second', later.X)\n", "later.py": "X = 'of the second'\n"})
	b.bundle(t, "app", "app.py")
	stdin.Close()
	if rest, err := io.ReadAll(out); string(rest) != "of the first\n" || err != nil {
		t.Errorf("the program that ran prints %q (%v)", rest, err)
	}
	if err := cmd.Wait(); err != nil {
		t.Error(err)
	}
	if out, _, _ := b.run(t, app); out != "second of the second\n" {
		t.Errorf("the new program prints %q", out)
	}

	now, err := os.ReadFile(app)
	if err != nil {
		t.Fatal(err)
	}
	if _, errOut, status := b.run(t, "", "-m", "orochi.bundle", "-o", app, "--data", "missing", "app.py"); status != 1 {
		t.Errorf("status %d, %q", status, errOut)
	}
	if after, err := os.ReadFile(app); err != nil || !bytes.Equal(now, after) {
		t.Errorf("an error changed the file (%v)", err)
	}
	if names, err := filepath.Glob(filepath.Join(b.bin, ".*")); len(names) != 0 || err != nil {
		t.Errorf("files are left: %q (%v)", names, err)
	}

	// A script that does not compile is the program's own error.
	app, _ = b.bundle(t, "bad", "bad.py")
	if _, errOut := b.same(t, app, []string{"bad.py"}, nil, 1); !strings.Contains(errOut, "SyntaxError") {
		t.Errorf("a script that does not compile: %q", errOut)
	}
}

// showCommand builds a small program that has a place for a Python program as
// the orochi command has, and prints what is in it.
func showCommand(t *testing.T, goos, goarch string, flags ...string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "show")
	cmd := exec.Command("go", append(append([]string{"build", "-buildvcs=false", "-o", file}, flags...), "../internal/embedprog/testdata/show")...)
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build for %s/%s: %v\n%s", goos, goarch, err, out)
	}
	return file
}

// TestBundleRuntime checks --runtime with programs for each system in place of
// the orochi command, and its errors.
func TestBundleRuntime(t *testing.T) {
	t.Parallel()
	b := newBundleTest(t, map[string]string{"app.py": "import sqlite3, orochi.serve\n", "text": "text\n", "server.py": "import sqlite3\n"})
	for _, target := range []string{"darwin/arm64", "darwin/amd64", "linux/arm64", "linux/amd64"} {
		goos, goarch, _ := strings.Cut(target, "/")
		show := showCommand(t, goos, goarch)
		name := goos + "-" + goarch
		app, log := b.bundle(t, name, "--runtime", show, "--allow-read", "in", "app.py", "1")
		own := goos == runtime.GOOS && goarch == runtime.GOARCH
		if want := "orochi.bundle: wrote " + app + " for " + target + ", "; strings.Contains(log, want) == own {
			t.Errorf("%s: %q", target, log)
		}
		if !own {
			continue
		}
		if out, _, _ := b.run(t, app); !strings.HasPrefix(out, `app.py  ["1"] [] &{Read:[in] `) {
			t.Errorf("the program in the runtime: %q", out)
		}
		if _, errOut, status := b.run(t, "", "-m", "orochi.bundle", "--runtime", app, "-o", "x", "app.py"); status != 1 || !strings.Contains(errOut, "there is a program in it already") {
			t.Errorf("a runtime with a program: status %d, %q", status, errOut)
		}
		if _, errOut, status := b.run(t, "", "-m", "orochi.bundle", "--runtime", show, "-o", show, "app.py"); status != 1 || !strings.Contains(errOut, "this is the orochi command ") {
			t.Errorf("-o names the runtime: status %d, %q", status, errOut)
		}
		data, err := os.ReadFile(show)
		if err != nil {
			t.Fatal(err)
		}
		const mod = "mod\tgithub.com/i2y/orochi\t"
		if !bytes.Contains(data, []byte(mod+"(devel)")) {
			t.Fatal("the build information of the program is another one")
		}
		old := filepath.Join(b.dir, "old")
		if err := os.WriteFile(old, bytes.ReplaceAll(data, []byte(mod+"(devel)"), []byte(mod+"v0.22.0")), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, errOut, status := b.run(t, "", "-m", "orochi.bundle", "--runtime", old, "-o", "x", "app.py"); status != 1 || !strings.Contains(errOut, "it is orochi v0.22.0, and this command is orochi (devel), ") {
			t.Errorf("a runtime of another version: status %d, %q", status, errOut)
		}
	}

	without := showCommand(t, runtime.GOOS, runtime.GOARCH, "-tags=orochi_nosqlite,orochi_noserve")
	_, log := b.bundle(t, "without", "--runtime", without, "app.py")
	for _, want := range []string{
		"orochi.bundle: the program uses sqlite3, which this orochi command was built without (the build tag orochi_nosqlite): its import will fail\n",
		"orochi.bundle: the program uses orochi.serve, which this orochi command was built without (the build tag orochi_noserve): its import will fail\n",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("orochi.bundle wrote %q, want %q", log, want)
		}
	}
	windows := showCommand(t, "windows", "amd64")
	for _, tc := range []struct{ file, args, want string }{
		{"missing", "app.py", "no such file or directory"},
		{"text", "app.py", "this is no orochi command"},
		{".", "app.py", "not a regular file"},
		{"/bin/ls", "app.py", "this is no orochi command"},
		{windows, "app.py", "it is one for windows/amd64, and a program can be put into those for darwin/amd64, darwin/arm64, linux/amd64, linux/arm64"},
		{without, "-m orochi.serve server:app", "it was built without orochi.serve (the build tag orochi_noserve)"},
	} {
		_, errOut, status := b.run(t, "", append([]string{"-m", "orochi.bundle", "-o", "x", "--runtime", tc.file}, strings.Fields(tc.args)...)...)
		if status != 1 || !strings.HasPrefix(errOut, "orochi.bundle: ") || !strings.Contains(errOut, "error: --runtime "+tc.file+": ") || !strings.Contains(errOut, tc.want) {
			t.Errorf("--runtime %s: status %d, %q, want %q", tc.file, status, errOut, tc.want)
		}
	}
}

// TestBundleFIFO checks that orochi.bundle waits for no writer of a FIFO that
// is in the place of a file.
func TestBundleFIFO(t *testing.T) {
	t.Parallel()
	b := newBundleTest(t, map[string]string{"app.py": "print('runs')\n", "site/mod.py": "", "data/text": ""})
	for _, name := range []string{"fifo", "pipe.py", "site/pipe.py", "data/pipe"} {
		if err := syscall.Mkfifo(filepath.Join(b.dir, name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ args, want string }{
		{"--runtime fifo app.py", "--runtime fifo: not a regular file"},
		{"fifo", "fifo is not a regular file"},
		{"pipe.py", "pipe.py is not a regular file"},
		{"-m pipe", "-m pipe: there is no such module"},
		{"--data fifo app.py", "--data fifo: " + filepath.Join(b.dir, "fifo") + " is not a regular file"},
		{"--data data app.py", "--data data: " + filepath.Join(b.dir, "data/pipe") + " is not a regular file"},
		{"--path fifo app.py", "--path fifo: "},
	} {
		_, errOut, status := b.run(t, "", append([]string{"-m", "orochi.bundle", "-o", "x"}, strings.Fields(tc.args)...)...)
		if status != 1 || !strings.Contains(errOut, "orochi.bundle: error: "+tc.want) {
			t.Errorf("%s: status %d, %q, want %q", tc.args, status, errOut, tc.want)
		}
	}
	app, _ := b.bundle(t, "app", "--path", "site", "app.py")
	if out, errOut, status := b.run(t, app); out != "runs\n" || status != 0 {
		t.Errorf("status %d, %q, %q", status, out, errOut)
	}
}

// refusedSources are sources that are refused before they are parsed, and one
// with an encoding of its own. TestRefusedSources of cmd/orochi-compile imports
// more of them.
var refusedSources = map[string]string{
	"null":     "x = 1\x00\n",
	"nowhere":  "# coding: nowhere\nx = 1\n",
	"notutf8":  "x = 1\ny = '\xff'\n",
	"bomlatin": "\xef\xbb\xbf# coding: latin-1\nx = 1\n",
	"utf16":    "\xff\xfex\x00 \x00=\x00 \x001\x00\n\x00",
	"latin":    "# coding: latin-1\nx = '\xe9'\n",
}

// loaderFrames are the lines of a traceback for the code that loads a module:
// the files of an executable have a loader of their own.
var loaderFrames = regexp.MustCompile(`(?m)^  File "<(frozen|embedded) .*\n`)

// TestBundleRefusedSources runs each source as the script and as the module of
// an executable: it ends as it does with the command.
func TestBundleRefusedSources(t *testing.T) {
	t.Parallel()
	b := newBundleTest(t, nil)
	for name, source := range refusedSources {
		writeFiles(t, b.dir, map[string]string{name + ".py": source})
	}
	for name := range refusedSources {
		for _, program := range [][]string{{name + ".py"}, {"-m", name}} {
			wantOut, wantErr, want := b.run(t, "", program...)
			if fine := name == "latin"; (want == 0) != fine {
				t.Errorf("the command ends %q with status %d", program, want)
			}
			app, _ := b.bundle(t, "app", program...)
			gotOut, gotErr, got := b.run(t, app)
			gotErr = strings.ReplaceAll(gotErr, app, b.dir)
			if program[0] == "-m" {
				gotErr, wantErr = loaderFrames.ReplaceAllString(gotErr, ""), loaderFrames.ReplaceAllString(wantErr, "")
			}
			if gotOut != wantOut || gotErr != wantErr || got != want {
				t.Errorf("%q: status %d, %q, %q, want %d, %q, %q", program, got, gotOut, gotErr, want, wantOut, wantErr)
			}
		}
	}
}

// TestBundleErrors checks the errors of the command line, and that an
// executable whose program is damaged says so.
func TestBundleErrors(t *testing.T) {
	t.Parallel()
	b := newBundleTest(t, map[string]string{
		"app.py": "print('runs')\n", "pkg/__init__.py": "", "pkg/mod.py": "", "dir/x": "", "app.zip": "PK\x03\x04....",
		"env/pyvenv.cfg": "", "env/lib/python3.15/site-packages/x.py": "", "links/some.pth": "/nowhere\n", "links/y.py": "",
	})
	if err := os.Symlink(os.Args[0], filepath.Join(b.dir, "python")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args, want string
		status     int
	}{
		{"", "give the program: SCRIPT or -m MODULE", 2},
		{"-o x", "give the program: SCRIPT or -m MODULE", 2},
		{"-o x -m", "argument -m: expected one argument", 2},
		{"app.py -o x", "give -o FILE, in front of SCRIPT: what follows that are arguments of the program", 2},
		{"-m pkg.mod -o x", "give -o FILE, in front of -m MODULE", 2},
		{"--unknown -o x app.py", "unrecognized arguments: --unknown", 2},
		{"-o x -", "a program from standard input", 2},
		{"-o", "argument -o/--output: expected one argument", 2},
		{"--confine all -o x app.py", "invalid choice: 'all'", 2},
		{"-o x missing.py", "can't open file missing.py: no such file or directory", 1},
		{"-o x dir", "dir is a directory: give the script in it, dir/__main__.py, or a module with -m", 1},
		{"-o x app.zip", "app.zip is an archive, not a script", 1},
		{"-o dir app.py", "-o dir: this is a directory", 1},
		{"-o dir/ app.py", "-o dir/: give a file, not a directory", 1},
		{"-o no/x app.py", "no such file or directory", 1},
		{"-o app.py app.py", "-o app.py: this is a file of the program", 1},
		{"-o pkg/mod.py app.py", "-o pkg/mod.py: this is a file of the program", 1},
		{"-o python app.py", "-o python: this is the orochi command ", 1},
		{"-o x -m missing", "-m missing: there is no such module in the current directory " + b.dir + ", in the packages or in the standard library", 1},
		{"-o x --path links -m missing", "(the links some.pth of " + filepath.Join(b.dir, "links") + " are not followed: give the folder that has the module with --path)", 1},
		{"-o x -m pkg", "-m pkg: this is a package without a module __main__, which cannot be run", 1},
		{"-o x -m ..pkg", "-m ..pkg: this is no name of a module", 1},
		{"-o x -m sys", "-m sys: there is no such module", 1},
		{"-o x --path env app.py", "--path env: this is a virtual environment: give its folder of packages, env/lib/python3.15/site-packages", 1},
		{"-o x --path none app.py", "--path none: ", 1},
		{"-o x --data none app.py", "--data none: ", 1},
		{"-o x --data " + b.dir + " app.py", "this is the program's root", 1},
		{"-o x --allow-net a:b:c app.py", "--allow-net a:b:c: ", 1},
		{"-o x --allow-env A=B app.py", "--allow-env A=B: this is no name of a variable", 1},
	} {
		stdout, stderr, status := b.run(t, "", append([]string{"-m", "orochi.bundle"}, strings.Fields(tc.args)...)...)
		if status != tc.status || stdout != "" || !strings.Contains(stderr, tc.want) || strings.Contains(stderr, "Traceback") {
			t.Errorf("orochi.bundle %s: status %d, %q, want %q", tc.args, status, stderr, tc.want)
		}
		if _, err := os.Lstat(filepath.Join(b.dir, "x")); err == nil {
			t.Fatalf("orochi.bundle %s: there is a file", tc.args)
		}
	}
	if out, _, status := b.run(t, "", "app.py"); out != "runs\n" || status != 0 {
		t.Errorf("app.py has changed: %q", out)
	}

	// The command does not run in a sandbox, and neither does its Go code.
	if _, stderr, status := b.run(t, "", "--sandbox", "-m", "orochi.bundle", "-o", "x", "app.py"); status != 2 || !strings.Contains(stderr, "-m orochi.bundle does not run in the sandbox") {
		t.Errorf("in the sandbox: status %d, %q", status, stderr)
	}
	code := "import _orochi_bundle\ntry:\n    _orochi_bundle.run('{}')\nexcept PermissionError as e:\n    print('refused')\n"
	if out, stderr, status := b.run(t, "", "--sandbox", "--confine", "none", "-c", code); out != "refused\n" || status != 0 {
		t.Errorf("_orochi_bundle.run in the sandbox: status %d, %q, %q", status, out, stderr)
	}
}

// TestBundleServe makes an executable of orochi.serve with an application, as
// python -m orochi.bundle -o server -m orochi.serve main:app, and asks it.
func TestBundleServe(t *testing.T) {
	t.Parallel()
	b := newBundleTest(t, map[string]string{"main.py": `
import os, sys
async def app(scope, receive, send):
    if scope["type"] == "http":
        body = repr((__name__, os.path.basename(__file__), sys.argv[1:])).encode()
        await send({"type": "http.response.start", "status": 200, "headers": []})
        await send({"type": "http.response.body", "body": body})
`})
	for _, sandbox := range []string{"", "--confine=none"} {
		args := []string{"-m", "orochi.serve", "main:app", "--port", "0"}
		if sandbox != "" {
			args = append([]string{sandbox, "--allow-net", "127.0.0.1"}, args...)
		}
		app, _ := b.bundle(t, "server", args...)
		cmd := cpytest.Child(t, app, "--interpreters", "2")
		cmd.Dir, cmd.Env = b.bin, b.env
		stderr, err := cmd.StderrPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		line, _ := bufio.NewReader(stderr).ReadString('\n')
		m := regexp.MustCompile(`at (http://\S+) `).FindStringSubmatch(line)
		if m == nil {
			cmd.Process.Kill()
			t.Fatalf("no server: %q", line)
		}
		client := http.Client{Timeout: time.Minute}
		r, err := client.Get(m[1])
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(r.Body)
		r.Body.Close()
		if want := `('main', 'main.py', ['main:app', '--port', '0', '--interpreters', '2'])`; err != nil || string(body) != want {
			t.Errorf("the server answers %q (%v), want %q", body, err, want)
		}
		cmd.Process.Signal(syscall.SIGINT)
		if err := cmd.Wait(); err != nil {
			t.Errorf("the server ends with %v", err)
		}
	}
}
