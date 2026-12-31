//go:build darwin || linux

package main

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/stdlibzip"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// TestDataFiles checks what the arguments of -data name, and those that are
// refused.
func TestDataFiles(t *testing.T) {
	dir := tempDir(t)
	root := filepath.Join(dir, "app")
	writeTree(t, root, map[string]string{
		"main.py":                      "",
		"templates/index.html":         "index",
		"templates/a/b.html":           "b",
		"templates/helper.py":          "x = 1",
		"templates/.hidden":            "h",
		"templates/.DS_Store":          "",
		"templates/__pycache__/x.pyc":  "",
		"static/one.css":               "1",
		"static/two.css":               "22",
		"static/logo.png":              "png",
		"static/[x].css":               "3",
		"secret.env":                   "password",
		".site-packages/data/file.txt": "",
	})
	writeTree(t, dir, map[string]string{"outside.txt": "", "app2/x.txt": ""})
	for link, target := range map[string]string{
		"inside": "static", "out.txt": filepath.Join(dir, "outside.txt"), "outdir/x": filepath.Join(dir, "app2"), "loop/again": filepath.Join(root, "loop"), "gone/x": "missing",
	} {
		link = filepath.Join(root, link)
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	embedded := []stdlibzip.File{{Name: "main.py"}, {Name: "templates/helper.py"}}
	for _, tc := range []struct{ args, want string }{
		{"templates", "templates/.hidden templates/a/b.html templates/index.html"},
		{"templates/index.html templates", "templates/index.html templates/.hidden templates/a/b.html"},
		{"static/*.css", "static/[x].css static/one.css static/two.css"},
		{"static/[x].css", "static/[x].css"},
		{"static/[lo]*", "static/logo.png static/one.css"},
		{"inside", "inside/[x].css inside/logo.png inside/one.css inside/two.css"},
		{"main.py", ""},
		{"static/*.gif", "error: no file matches the pattern"},
		{"static/missing.css", "error: no such file or directory"},
		{"static/[", "error: syntax error in pattern"},
		{".", "error: this is the program's root"},
		{"../outside.txt", "error: is outside the program's root"},
		{"../app2", "error: is outside the program's root"},
		{"../*", "error: "},
		{"out.txt", "error: leads out of the program's root, to " + filepath.Join(dir, "outside.txt")},
		{"outdir", "error: leads out of the program's root"},
		{"loop", "error: leads to a folder that it is in"},
		{"gone", "error: no such file or directory"},
		{"fifo", "error: is not a regular file"},
		{"secret.env", "error: is the binary that -o writes"},
		{".site-packages", "error: the directory .site-packages of the binary is for the packages of -path"},
	} {
		var args []string
		for arg := range strings.FieldsSeq(tc.args) {
			args = append(args, root+"/"+arg)
		}
		files, size, err := collector(nil).Data(t.Context(), args, root, filepath.Join(root, "secret.env"), embedded)
		if text, ok := strings.CutPrefix(tc.want, "error: "); ok {
			if err == nil || !strings.Contains(err.Error(), text) {
				t.Errorf("-data %s: the error %v, want %q", tc.args, err, text)
			}
			continue
		}
		if err != nil {
			t.Errorf("-data %s: %v", tc.args, err)
			continue
		}
		var names []string
		sum := 0
		for _, f := range files {
			names = append(names, f.Name)
			sum += len(f.Data)
		}
		if got := strings.Join(names, " "); got != tc.want || size != sum {
			t.Errorf("-data %s: %q, %d bytes, want %q, %d bytes", tc.args, got, size, tc.want, sum)
		}
	}
}

// dataTree are the files beside the script of dataProgram.
var dataTree = map[string]string{
	"templates/index.html":     "<p>\u00e9t\u00e9</p>\nsecond line\n",
	"templates/parts/item.txt": "item\n",
	"static/empty":             "",
	"static/big.bin":           strings.Repeat("0123456789abcdef", 20000),
	"scripts/plugin.py":        "import os\nNAME = os.path.basename(__file__)\ndef fail():\n    raise ValueError(NAME)  # here\n",
}

// dataProgram works with the files beside it, through every function that
// takes a path or gives a descriptor. It must print the same beside a folder
// and in a binary, but for the lines that start with @, which are about what
// only a binary refuses.
const dataProgram = `
import errno, filecmp, glob, hashlib, io, importlib.util, linecache, mmap, os, pathlib, shutil, stat, sys, tempfile, tokenize, traceback
import zipfile

BASE = pathlib.Path(__file__).parent
B = str(BASE)

def show(name, f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
    except OSError as e:
        r = type(e).__name__, errno.errorcode.get(e.errno), e.filename
    except Exception as e:
        r = type(e).__name__, str(e)
    print(name, str(r).replace(B, '<base>') if not isinstance(r, bytes) or len(r) < 80 else (len(r), hashlib.md5(r).hexdigest()))

def st(path, follow_symlinks=True):
    s = os.stat(path, follow_symlinks=follow_symlinks)
    return stat.filemode(s.st_mode), s.st_size if stat.S_ISREG(s.st_mode) else None, s.st_uid == os.getuid(), s.st_mtime, s.st_mtime_ns

T, S = BASE / 'templates', BASE / 'static'
PATHS = [T, T / 'index.html', T / 'parts', T / 'parts' / 'item.txt', S / 'empty', S / 'big.bin', T / 'missing', T / 'missing' / 'x', T / 'index.html' / 'x',
         f'{T}/', f'{T}//parts/./item.txt', f'{T}/../static/empty', f'{T}/index.html/', f'{T}/index.html/..', f'{T}/missing/../index.html', os.fsencode(T / 'index.html'), BASE / 'main.py']
for p in PATHS:
    name = os.fsdecode(p).replace(B, '<base>')
    show(f'stat {name}', st, p)
    show(f'lstat {name}', st, p, follow_symlinks=False)
    show(f'open {name}', lambda: open(p, 'rb').read())
    show(f'os.open {name}', lambda: os.path.isdir(p) or os.close(os.open(p, os.O_RDONLY)))
    show(f'listdir {name}', lambda: sorted(os.listdir(p)))
    show(f'readlink {name}', os.readlink, p)
    show(f'tests {name}', lambda: [f(p) for f in (os.path.exists, os.path.lexists, os.path.isfile, os.path.isdir, os.path.islink, os.path.ismount)])
    show(f'access {name}', lambda: [os.access(p, m) for m in (os.F_OK, os.R_OK)])
    show(f'realpath {name}', lambda: os.fsdecode(os.path.realpath(p)).replace(os.path.realpath(B), '<base>'))
    show(f'getsize {name}', lambda: os.path.isdir(p) or os.path.getsize(p))

show('walk', lambda: sorted((d.replace(B, ''), sorted(ds), sorted(fs)) for d, ds, fs in os.walk(T)))
show('scandir', lambda: sorted((e.name, e.path.replace(B, ''), e.is_file(), e.is_dir(), e.is_symlink(), e.stat().st_mtime, e.inode() == e.stat().st_ino == os.stat(e.path).st_ino) for e in os.scandir(S)))
show('scandir bytes', lambda: sorted(e.name for e in os.scandir(os.fsencode(T))))
show('root', lambda: (sorted(os.listdir(B)), sorted(e.name for e in os.scandir(B)), sorted(os.fsdecode(d).replace(B, '') for d, _, _ in os.walk(BASE)), sorted(p.name for p in BASE.glob('*/*.html'))))
show('glob', lambda: sorted(p.replace(B, '') for p in glob.glob(f'{B}/*/**/*', recursive=True) if 'pycache' not in p))
show('pathlib', lambda: (sorted(p.name for p in T.iterdir()), sorted(p.name for p in T.rglob('*.*')), (T / 'index.html').read_text('utf-8'), (T / 'index.html').resolve().name, T.is_dir()))
show('samefile', lambda: (os.path.samefile(T / 'index.html', f'{T}/parts/../index.html'), os.path.samefile(T / 'index.html', S / 'empty')))
show('filecmp', lambda: filecmp.cmp(S / 'big.bin', S / 'big.bin', shallow=False))

with open(S / 'big.bin', 'rb') as f, open(S / 'big.bin', 'rb') as g:
    s = os.fstat(f.fileno())
    show('fstat', lambda: os.path.samestat(s, os.stat(S / 'big.bin')) and s.st_mtime_ns == os.stat(f.fileno()).st_mtime_ns)
    f.seek(100)
    show('positions', lambda: (f.read(8), g.read(4), f.tell(), g.tell(), os.pread(f.fileno(), 4, 16), f.seek(-4, 2), f.read()))
    with mmap.mmap(f.fileno(), 0, access=mmap.ACCESS_READ) as m:
        show('mmap', lambda: (len(m), m[16:20], m.find(b'f01')))
    show('write', lambda: os.write(f.fileno(), b'x'))
    fd = os.dup(f.fileno())
    d = os.fstat(fd)
    show('dup', lambda: (d.st_size, d.st_mtime, stat.filemode(d.st_mode)))
    os.close(fd)
with open(T / 'index.html', encoding='utf-8') as f:
    show('lines', lambda: (f.readline(), f.readlines(), f.name))
with io.open_code(str(BASE / 'scripts/plugin.py')) as f:
    show('open_code', f.readline)
show('FileIO', lambda: io.FileIO(S / 'big.bin').readall())
show('opener', lambda: open(S / 'empty', opener=lambda p, flags: os.open(p, flags)).read())

with tempfile.TemporaryDirectory() as tmp:
    out = os.path.join(tmp, 'out')
    for copy in shutil.copyfile, shutil.copy, shutil.copy2:
        show(copy.__name__, lambda: (copy(S / 'big.bin', out), filecmp.cmp(out, S / 'big.bin', shallow=False), stat.filemode(os.stat(out).st_mode))[1:])
    show('mtime of copy2', lambda: os.stat(out).st_mtime == os.stat(S / 'big.bin').st_mtime)
    show('copytree', lambda: (shutil.copytree(T, os.path.join(tmp, 'tree')), sorted(os.listdir(os.path.join(tmp, 'tree'))))[1])
    show('changed', lambda: open(os.path.join(tmp, 'tree', 'index.html'), 'a').write('x'))
    show('Path.copy', lambda: (S / 'big.bin').copy(os.path.join(tmp, 'copy')).stat().st_size)
    r, w = os.pipe()
    with open(T / 'parts/item.txt', 'rb') as f, open(out, 'wb') as g:
        if sys.platform == 'linux':
            show('sendfile', lambda: os.sendfile(g.fileno(), f.fileno(), 1, 3))
            show('xattr', lambda: os.listxattr(T / 'index.html'))
    import socket
    a, b = socket.socketpair()
    with a, b, open(T / 'parts/item.txt', 'rb') as f:
        show('socket.sendfile', lambda: (a.sendfile(f), b.recv(100)))
    zipfile.ZipFile(out, 'w').write(T / 'index.html', 'i')
    show('zip', lambda: (zipfile.ZipFile(out).read('i'), zipfile.ZipFile(out).getinfo('i').date_time[0]))

import subprocess
with open(T / 'index.html') as f:
    show('child', lambda: subprocess.run(['/bin/cat'], stdin=f, capture_output=True).stdout)

spec = importlib.util.spec_from_file_location('plugin', BASE / 'scripts/plugin.py')
plugin = importlib.util.module_from_spec(spec)
sys.dont_write_bytecode = True
spec.loader.exec_module(plugin)
show('plugin', plugin.fail)
try:
    plugin.fail()
except ValueError:
    print(traceback.format_exc().replace(B, '<base>'))
show('linecache', lambda: (linecache.getline(str(BASE / 'scripts/plugin.py'), 4), tokenize.open(BASE / 'scripts/plugin.py').readline()))
import runpy
show('run_path', lambda: runpy.run_path(str(BASE / 'scripts/plugin.py'))['NAME'])
events = []
sys.addaudithook(lambda name, args: events.append((name, os.fsdecode(args[0]).replace(B, ''))) if name in ('open', 'os.listdir', 'os.scandir') and events is not None else None)
open(T / 'index.html').close(); os.listdir(T); os.scandir(T).close()
show('audit', lambda: events)
events = None

# What only a binary refuses.
def refused(name, f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
    except OSError as e:
        r = errno.errorcode[e.errno]
    print('@' + name, r)
if B == sys.executable:
    for mode in 'w', 'a', 'x', 'r+', 'w+b':
        refused('open ' + mode, open, T / 'index.html', mode)
    for mode in 'w', 'a', 'x':
        refused('new ' + mode, open, T / 'new', mode)
    refused('new in a missing directory', open, T / 'missing/new', 'w')
    refused('write a directory', open, T, 'w')
    refused('access', lambda: [os.access(p, m) for p in (T, T / 'index.html') for m in (os.W_OK, os.X_OK)])
    refused('O_DIRECTORY', os.open, T, os.O_RDONLY | os.O_DIRECTORY)
    refused('os.open', os.open, T, os.O_RDONLY)
    refused('chdir', os.chdir, T)
    refused('unlink', os.unlink, T / 'index.html')
    refused('mkdir', os.mkdir, T / 'new')
    refused('makedirs', os.makedirs, T / 'parts', exist_ok=True)
    refused('execv', os.execv, S / 'empty', ['x'])
    refused('parent', os.stat, f'{T}/../../x')
    if hasattr(os, 'O_EVTONLY'):
        refused('O_EVTONLY', os.open, T / 'index.html', os.O_EVTONLY)
`

// refusedInBinary is what dataProgram prints with @.
const refusedInBinary = `open w EROFS
open a EROFS
open x EEXIST
open r+ EROFS
open w+b EROFS
new w EROFS
new a EROFS
new x EROFS
new in a missing directory ENOENT
write a directory EISDIR
access [False, True, False, False]
O_DIRECTORY ENOTDIR
os.open EISDIR
chdir ENOTDIR
unlink ENOTDIR
mkdir ENOTDIR
makedirs None
execv ENOTDIR
parent ENOTDIR
`

// withTimes sets the times of the files below dir, a whole second.
func withTimes(t *testing.T, dir string) {
	t.Helper()
	at := time.Unix(1700000001, 0)
	err := filepath.WalkDir(dir, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, at, at)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// runMain runs main.py in dir with orochi, and returns what it prints.
func runMain(t *testing.T, dir string, env ...string) string {
	t.Helper()
	r := runChild(t, dir, os.Args[0], os.Args[0], []string{filepath.Join(dir, "main.py")}, append(env, asOrochi+"=1", "PYTHONDONTWRITEBYTECODE=1")...)
	if r.stderr != "" || r.status != "exit status 0" {
		t.Fatalf("orochi main.py: %s\n%s\n%s", r.status, r.stdout, r.stderr)
	}
	return r.stdout
}

// TestProgramFiles runs dataProgram beside a folder, and in this process with
// its files in a zip, as a binary has them.
func TestProgramFiles(t *testing.T) {
	dir := tempDir(t)
	writeTree(t, dir, dataTree)
	writeTree(t, dir, map[string]string{"main.py": dataProgram})
	withTimes(t, dir)
	want := runMain(t, dir)

	for _, stored := range []bool{true, false} {
		at := time.Unix(1700000001, 0)
		files := []stdlibzip.File{{Name: "main.py", Data: []byte(dataProgram), ModTime: at}}
		for name, data := range dataTree {
			files = append(files, stdlibzip.File{Name: name, Data: []byte(data), ModTime: at, Stored: stored})
		}
		var b bytes.Buffer
		if err := stdlibzip.Write(t.Context(), &b, files); err != nil {
			t.Fatal(err)
		}
		fsys, err := stdlib.OpenZip(b.String())
		if err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		status := vm.AOTMain([]string{os.Args[0]}, strings.NewReader(""), &stdout, &stderr, stdlib.FS, "", fsys, "main.py", nil)
		if status != 0 || stderr.Len() != 0 {
			t.Fatalf("exit status %d\n%s\n%s", status, stdout.String(), stderr.String())
		}
		var got, refused strings.Builder
		for line := range strings.Lines(stdout.String()) {
			if rest, ok := strings.CutPrefix(line, "@"); ok {
				refused.WriteString(rest)
			} else {
				got.WriteString(line)
			}
		}
		if got.String() != want {
			t.Errorf("stored %v: the files in the binary answer in another way than those of a folder: %s", stored, lineDiff(got.String(), want))
		}
		wantRefused := refusedInBinary
		if runtime.GOOS == "darwin" {
			wantRefused += "O_EVTONLY ENOTDIR\n"
		}
		if refused.String() != wantRefused {
			t.Errorf("stored %v: %s", stored, lineDiff(refused.String(), wantRefused))
		}
	}
}

// binaryDataProgram reads the files beside it and those of a package in the
// interpreters and processes that it starts.
const binaryDataProgram = `
import os, sys
if 'PACKAGES' in os.environ:
    sys.path += os.environ['PACKAGES'].split(os.pathsep)
from pathlib import Path

def seen():
    import hashlib, importlib.resources, os, pages
    from pathlib import Path
    here = Path(__file__).parent
    data = []
    for base in here / 'templates', here / 'static', Path(pages.__file__).parent / 'html':
        for d, _, names in sorted(os.walk(base)):
            if d.endswith('__pycache__'):
                continue  # the binary has the bytecode of the Python files
            for name in sorted(names):
                p = os.path.join(d, name)
                s = os.stat(p)
                with open(p, 'rb') as f:
                    same = os.path.samestat(os.fstat(f.fileno()), s)
                    data.append((name, s.st_mtime, same, hashlib.md5(f.read()).hexdigest()))
    inodes = [os.stat(here / 'templates' / n).st_ino for n in ('index.html', 'parts')]
    html = importlib.resources.files('pages') / 'html'
    with importlib.resources.as_file(html / 'page.html') as f:
        return data, inodes, sorted(p.name for p in html.iterdir()), (html / 'page.html').read_text(), f.read_text()

def worker(q):
    q.put(seen())

if __name__ == '__main__':
    from concurrent import interpreters
    from concurrent.futures import InterpreterPoolExecutor
    import multiprocessing
    first = seen()
    print(first[0], first[2:])
    q = multiprocessing.get_context('spawn').Queue()
    ps = [multiprocessing.get_context('spawn').Process(target=worker, args=(q,)) for _ in range(2)]
    for p in ps: p.start()
    print([q.get() == first for p in ps])
    for p in ps: p.join()
    print([p.exitcode for p in ps])
    import threading
    results, interps = interpreters.create_queue(), []
    code = f'import sys; sys.path[:] = {sys.path}; import main; q.put([main.seen() for _ in range(20)])'
    def run():
        i = interpreters.create()
        i.prepare_main(q=results)
        i.exec(code)
        interps.append(i)
    ts = [threading.Thread(target=run) for _ in range(3)]
    for t in ts: t.start()
    for t in ts: t.join()
    for _ in ts:
        r = results.get()
        print(len(r), next((x for x in r if x != first), None))
    for i in interps: i.close()
`

// TestData builds a binary with -data and a package that has files, and
// compares what it reads with what orochi main.py reads.
func TestData(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	root := tempDir(t)
	src, site := filepath.Join(root, "src"), filepath.Join(root, "site")
	writeTree(t, src, dataTree)
	// The executable of orochi.bundle is a copy of this test, which has the
	// strings of the source: a random one is only in the file.
	secret := rand.Text()
	writeTree(t, src, map[string]string{"main.py": binaryDataProgram, secret + ".env": "password=" + secret})
	writeTree(t, site, map[string]string{"pages/__init__.py": "", "pages/html/page.html": "a page\n", "pages/html/js/x.js": "x()\n"})
	withTimes(t, root)
	want := runMain(t, src, "PACKAGES="+site)

	app := func(b builder) string { return filepath.Join(root, "app-"+b.name) }
	testBuilders(t, func(t *testing.T, b builder) {
		log := b.build(t, app(b), "-path", site, "-data", filepath.Join(src, "templates"), "-data", filepath.Join(src, "static", "*"), "-data", filepath.Join(src, "scripts"), filepath.Join(src, "main.py"))
		if want := "embedded 4 data files, "; !strings.Contains(log, want) {
			t.Errorf("%s did not write %q:\n%s", b.name, want, log)
		}
		// Neither the name nor the content of the file with the password is in
		// the binary, as no -data names it.
		checkNoPaths(t, app(b), root, secret)
	})
	if err := os.RemoveAll(src); err != nil {
		t.Fatal(err)
	}
	testBuilders(t, func(t *testing.T, b builder) { testData(t, app(b), root, want) })
}

// testData runs the binary app of TestData, which must print want.
func testData(t *testing.T, app, root, want string) {
	// By its path, and by a symbolic link.
	link := app + "-link"
	if err := os.Symlink(app, link); err != nil {
		t.Fatal(err)
	}
	for _, exe := range []string{app, link} {
		out, err := func() ([]byte, error) {
			cmd := cpytest.Child(t, exe)
			cmd.Dir, cmd.Env = root, childEnv()
			return cmd.CombinedOutput()
		}()
		if err != nil || string(out) != want {
			t.Errorf("%s: %v: %s", exe, err, lineDiff(string(out), want))
		}
	}
	// No temporary file stays.
	left, _ := filepath.Glob(filepath.Join(os.TempDir(), "orochi-*"))
	if slices.ContainsFunc(left, func(name string) bool {
		info, err := os.Stat(name)
		return err == nil && info.Mode().IsRegular() && info.Size() == int64(len(dataTree["static/big.bin"]))
	}) {
		t.Errorf("a temporary file is left: %q", left)
	}
}
