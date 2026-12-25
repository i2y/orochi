package orochi

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/i2y/orochi/internal/ownlib"
	"github.com/i2y/orochi/stdlib"
)

// hostLibrary is a library of a host: the embedded one with another module
// encodings, of which it has no bytecode.
type hostLibrary struct {
	fs.FS
	own fstest.MapFS
}

func (l hostLibrary) Open(name string) (fs.File, error) {
	if _, ok := l.own[name]; ok {
		return l.own.Open(name)
	}
	if strings.HasPrefix(name, "encodings/__pycache__/__init__.") {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return l.FS.Open(name)
}

// TestStartOfAHostLibrary: the names in a library of the host, whose bytecode the
// start of an interpreter has read, are not among the strs that an interpreter
// with the embedded library begins with.
func TestStartOfAHostLibrary(t *testing.T) {
	source, err := fs.ReadFile(stdlib.FS, "encodings/__init__.py")
	if err != nil {
		t.Fatal(err)
	}
	const name = "quaint_name_of_a_host_library"
	library := hostLibrary{stdlib.FS, fstest.MapFS{"encodings/__init__.py": {
		Data: append(source, "\ndef "+name+"(): pass\n"...),
	}}}
	cache := t.TempDir()
	for i, test := range []struct {
		opts Options
		want string
	}{
		{Options{Stdlib: library, StdlibCacheDir: cache}, "False True"},
		{Options{Stdlib: library, StdlibCacheDir: cache}, "False True"},
		{Options{Stdlib: stdlib.FS}, "True False"},
	} {
		var out strings.Builder
		test.opts.Stdout = &out
		interp, err := New(test.opts)
		if err != nil {
			t.Fatal(err)
		}
		err = interp.Exec(t.Context(), `
import encodings, sys
s = "_".join(["quaint", "name", "of", "a", "host", "library"])
print(sys.intern(s) is s, hasattr(encodings, s), flush=True)
`)
		if got := strings.TrimSpace(out.String()); err != nil || got != test.want {
			t.Errorf("interpreter %d: %q (%v), want %q", i, got, err, test.want)
		}
		if err := interp.Close(); err != nil {
			t.Error(err)
		}
	}
}

// ownedLibrary is a library that says whether it is part of the executable, as no
// type of another module can.
type ownedLibrary struct {
	fs.FS
	own bool
}

func (l ownedLibrary) OwnLibrary(ownlib.Key) bool { return l.own }

// TestLibraryBytecode: an interpreter reads the bytecode of the library that is part
// of the executable without the checks of marshal.loads, as the command does, and
// leaves that of every other library to marshal.loads.
func TestLibraryBytecode(t *testing.T) {
	run := func(library fs.FS, src string) string {
		var out strings.Builder
		interp, err := New(Options{Stdlib: library, Stdout: &out})
		if err != nil {
			t.Fatal(err)
		}
		defer interp.Close()
		if err := interp.Exec(t.Context(), src); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	code := run(stdlib.FS, `
import marshal, sys
sys.stdout.buffer.write(marshal.dumps(compile("x = 1", "x.py", "exec")))
sys.stdout.flush()
`)
	const name = "probe/__pycache__/x.orochi-315.pyc"
	library := hostLibrary{stdlib.FS, fstest.MapFS{name: {Data: []byte(strings.Repeat("\x00", 16) + code)}}}
	for _, test := range []struct {
		library fs.FS
		want    string
	}{
		{ownedLibrary{library, true}, "code"},
		{ownedLibrary{library, false}, "NoneType"},
		{library, "NoneType"},
	} {
		got := run(test.library, `
import encodings
g = type(encodings.__spec__.loader).get_code.__globals__
name = "`+name+`"
print(type(g["_embedded_code"](name, g["_embedded_read"](name))).__name__, flush=True)
`)
		if strings.TrimSpace(got) != test.want {
			t.Errorf("%T: _embedded_code gives a %s, want a %s", test.library, strings.TrimSpace(got), test.want)
		}
	}
}

// TestStartOfAHostModule: the names of a host module, of its members and of what
// New was given besides are not among the strs that the next interpreters begin
// with.
func TestStartOfAHostModule(t *testing.T) {
	module := NewModule("quaint_module", Members{"quaint_member": 1})
	for i, test := range []struct {
		opts Options
		want string
	}{
		{Options{Stdlib: stdlib.FS, Modules: []*Module{module}, Args: []string{"quaint_argument"}, Env: []string{"quaint_variable=1"}}, "1 True False"},
		{Options{Stdlib: stdlib.FS}, "None True True True True"},
		{Options{Stdlib: stdlib.FS}, "None True True True True"},
	} {
		var out strings.Builder
		test.opts.Stdout = &out
		interp, err := New(test.opts)
		if err != nil {
			t.Fatal(err)
		}
		err = interp.Exec(t.Context(), `
import sys
def own(name):
    s = "_".join(["quaint", name])
    return sys.intern(s) is s
host = "_".join(["quaint", "module"])
if host in sys.builtin_module_names or len(sys.argv) and sys.argv[0].endswith("argument"):
    module = __import__(host)
    print(getattr(module, "_".join(["quaint", "member"])), own("module"), own("member"), flush=True)
else:
    print(None, own("module"), own("member"), own("argument"), own("variable"), flush=True)
`)
		if got := strings.TrimSpace(out.String()); err != nil || got != test.want {
			t.Errorf("interpreter %d: %q (%v), want %q", i, got, err, test.want)
		}
		if err := interp.Close(); err != nil {
			t.Error(err)
		}
	}
}
