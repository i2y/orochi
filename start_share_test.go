package orochi

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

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
