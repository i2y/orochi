//go:build (darwin || linux) && !orochi_nosqlite

package orochi_test

import (
	"context"
	"testing"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// TestGuardHostOfRun: a server ends the interpreter in which code of the host's panics. A
// panic in SQLite's C code, which can leave memory of the whole process in doubt, is not
// one of the host's, also when it has gone through a Run.
func TestGuardHostOfRun(t *testing.T) {
	interp, err := orochi.New(orochi.Options{Stdlib: stdlib.FS})
	if err != nil {
		t.Fatal(err)
	}
	defer interp.Close()
	tls := libc.NewTLS()
	defer tls.Close()
	run := func(f func()) (panicked, raised any) {
		defer func() { raised = recover() }()
		_, panicked, _ = vm.PyRuntime_GuardHost(func() {
			interp.Run(context.Background(), func(*orochi.Thread) error { f(); return nil })
		})
		return panicked, nil
	}
	if panicked, raised := run(func() { panic("mine") }); panicked != "mine" || raised != nil {
		t.Errorf("the host's: returned %v, raised %v", panicked, raised)
	}
	var m map[string]int
	if panicked, raised := run(func() { m["x"] = 1 }); panicked == nil || raised != nil {
		t.Errorf("the host's mistake: returned %v, raised %v", panicked, raised)
	}
	if panicked, raised := run(func() { sqlite3.Xsqlite3_value_int(tls, 0) }); panicked != nil || raised == nil {
		t.Errorf("SQLite's: returned %v, raised %v", panicked, raised)
	}
}
