//go:build darwin || linux

package orochi_test

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

// panicWriter is a Writer of the host that panics when armed.
type panicWriter struct{ armed bool }

func (w *panicWriter) Write(p []byte) (int, error) {
	if w.armed {
		w.armed = false
		var none *panicWriter
		none.armed = true
	}
	return len(p), nil
}

// TestInternalErrorHostPanic checks that the panics of the host's Go code go on, in
// each place where orochi calls it, and that they do not end the interpreter: only
// those of orochi's own code are its InternalError.
func TestInternalErrorHostPanic(t *testing.T) {
	var it *orochi.Interpreter
	pointer := func() { *(*int)(nil) = 1 }
	module := orochi.NewModule("host", orochi.Members{
		"value":   orochi.Func("value", func(*orochi.Thread, orochi.Args) (orochi.Object, error) { panic("mine") }),
		"pointer": orochi.Func("pointer", func(*orochi.Thread, orochi.Args) (orochi.Object, error) { pointer(); return orochi.None, nil }),
		"library": orochi.Func("library", func(*orochi.Thread, orochi.Args) (orochi.Object, error) {
			binary.BigEndian.Uint32(nil)
			return orochi.None, nil
		}),
		"reflect": orochi.FuncOf("reflect", func(int) int { pointer(); return 0 }),
		"misuse":  orochi.Func("misuse", func(th *orochi.Thread, args orochi.Args) (orochi.Object, error) { return args.Arg(9), nil }),
		"nested": orochi.Func("nested", func(th *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			th.Detach(func() {
				it.Run(context.Background(), func(*orochi.Thread) error { pointer(); return nil })
			})
			return orochi.None, nil
		}),
		"called": orochi.Func("called", func(th *orochi.Thread, args orochi.Args) (orochi.Object, error) { return th.Call(args.Arg(0)) }),
		"work":   orochi.AsyncFuncOf("work", func(context.Context) error { pointer(); return nil }),
	})
	stdout := &panicWriter{}
	it, err := orochi.New(orochi.Options{Stdlib: stdlib.FS, Modules: []*orochi.Module{module}, Stdout: stdout})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := it.Close(); err != nil {
			t.Error(err)
		}
	}()
	for _, tt := range []struct{ code, want string }{
		{"", "nil pointer"}, // in the function of a Run
		{"host.value()", "mine"},
		{"host.pointer()", "nil pointer"},
		{"host.library()", "index out of range"},
		{"host.reflect(1)", "nil pointer"},
		{"host.misuse()", "argument index out of range"},
		{"host.nested()", "nil pointer"},
		{"host.called(host.pointer)", "nil pointer"},
		{"host.called(host.nested)", "nil pointer"},
		{"list(map(host.called, [host.called(lambda: host.value)]))", "mine"},
		{"async def f(): await host.work()\nasyncio.run(f())", "nil pointer"},
		{"import sys; sys.stdout.buffer.raw.write(b'x')", "nil pointer"},
	} {
		stdout.armed = strings.Contains(tt.code, "write")
		var err error
		r := func() (r any) {
			defer func() { r = recover() }()
			if tt.code == "" {
				err = it.Run(context.Background(), func(*orochi.Thread) error { pointer(); return nil })
			} else {
				err = it.Exec(context.Background(), "import asyncio, host\n"+tt.code)
			}
			return nil
		}()
		if !strings.Contains(fmt.Sprint(r), tt.want) {
			t.Errorf("%s: panic %v, error %v, want a panic with %q", tt.code, r, err, tt.want)
		}
		if e, _ := r.(error); strings.Contains(tt.want, "nil pointer") && !errors.As(e, new(runtime.Error)) {
			t.Errorf("%s: the panic became a %T", tt.code, r)
		}
		if err := it.Exec(context.Background(), "x = 1"); err != nil {
			t.Fatalf("after the panic of %s: %v", tt.code, err)
		}
	}
}
