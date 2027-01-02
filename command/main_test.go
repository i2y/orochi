package command

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/embedprog"
	"github.com/i2y/orochi/internal/runtimefds"
	"github.com/i2y/orochi/stdlib"
)

// testCounter is the value of the Counter instances of the module fastgeo.
type testCounter struct{ n int64 }

var counterClass = orochi.NewClass(orochi.ClassDef[*testCounter]{
	Name:  "Counter",
	Owned: true,
	New: func(t *orochi.Thread, args orochi.Args) (*testCounter, error) {
		return &testCounter{}, nil
	},
	Methods: map[string]orochi.Method[*testCounter]{
		"add": func(t *orochi.Thread, c *testCounter, args orochi.Args) (orochi.Object, error) {
			c.n++
			return t.NewInt(c.n), nil
		},
	},
})

// testCounts has a number for each interpreter.
var testCounts = orochi.NewPerInterpreter(func(*orochi.Thread) (*int64, error) { return new(int64), nil })

// testModules are the extension modules of the command that the test binary
// runs as.
var testModules = []*orochi.Module{
	orochi.NewModule("fastgeo", orochi.Members{
		"area":    orochi.FuncOf("area", func(w, h int64) int64 { return w * h }),
		"Counter": counterClass,
		"lookup": orochi.Func("lookup", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			return t.Item(args.Arg(0), args.Arg(1))
		}),
		// slurp reads a file in Go code, which orochi's sandbox does not check.
		"slurp": orochi.FuncOf("slurp", func(path string) (string, error) {
			data, err := os.ReadFile(path)
			return string(data), err
		}),
		// read reads a file as the code of the interpreter may.
		"read": orochi.Func("read", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			var path string
			if err := args.Unpack("read", &path); err != nil {
				return orochi.Object{}, err
			}
			f, err := t.Permissions().Open(path)
			if err != nil {
				return orochi.Object{}, err
			}
			defer f.Close()
			data, err := io.ReadAll(f)
			if err != nil {
				return orochi.Object{}, err
			}
			return t.FromGo(string(data))
		}),
		"may_read": orochi.Func("may_read", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			var path string
			if err := args.Unpack("may_read", &path); err != nil {
				return orochi.Object{}, err
			}
			return t.FromGo(t.Permissions().MayRead(path) == nil)
		}),
		"count": orochi.Func("count", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			n, err := testCounts.Get(t)
			if err != nil {
				return orochi.Object{}, err
			}
			*n++
			return t.NewInt(*n), nil
		}),
		// inner runs code in an interpreter of its own and returns its output.
		"inner": orochi.FuncOf("inner", func(ctx context.Context, code string) (string, error) {
			var out strings.Builder
			interp, err := orochi.New(orochi.Options{Stdlib: stdlib.FS, Stdout: &out, Stderr: &out})
			if err != nil {
				return "", err
			}
			err = interp.Run(ctx, func(t *orochi.Thread) error { return t.Exec(code) })
			// Close writes what the code has left in the buffer of its stdout.
			err = errors.Join(err, interp.Close())
			return out.String(), err
		}),
		"crash": orochi.Func("crash", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			panic("fastgeo crashed")
		}),
	}),
	orochi.NewModule("geo._native", orochi.Members{"name": "native"}),
	orochi.NewModule("maps._native", orochi.Members{
		"tiles": orochi.FuncOf("tiles", func(zoom int64) int64 { return 1 << (2 * zoom) }),
	}).WithFiles(fstest.MapFS{
		"maps/__init__.py":              {Data: []byte("from ._native import tiles\n")},
		"maps/__main__.py":              {Data: []byte("import sys, maps\nprint('tiles', maps.tiles(int(sys.argv[1])))\n")},
		"maps-0.3.0.dist-info/METADATA": {Data: []byte("Metadata-Version: 2.1\nName: maps\nVersion: 0.3.0\n")},
	}, "."),
}

// The test binary runs as the command with testModules when OROCHI_TEST_MAIN
// is 1, or when an Executor starts it as its child process, or when
// orochi.bundle has put a program into a copy of it, and with two modules of one
// name when OROCHI_TEST_MAIN is "twice".
func TestMain(m *testing.M) {
	bundled, err := embedprog.Own()
	switch {
	case bundled != nil || err != nil:
		Main(testModules...)
	case os.Getenv("OROCHI_TEST_MAIN") == "1" || os.Getenv("OROCHI_EXECUTOR_CHILD") == "1":
		Main(testModules...)
	case os.Getenv("OROCHI_TEST_MAIN") == "twice":
		Main(testModules[0], testModules[0])
	}
	runtimefds.Free()
	os.Exit(m.Run())
}
