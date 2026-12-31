package main

import (
	"os"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/embedprog"
	"github.com/i2y/orochi/internal/runtimefds"
	"github.com/i2y/orochi/internal/vm"
)

// The test binary runs as the command when OROCHI_TEST_MAIN is set, or when an
// Executor starts it as its child process (OROCHI_EXECUTOR_CHILD), so the tests
// can start the command as a child process, and when orochi.bundle has put a
// program into a copy of it.
func TestMain(m *testing.M) {
	if p, err := embedprog.Own(); p != nil || err != nil || os.Getenv("OROCHI_TEST_MAIN") == "1" || os.Getenv("OROCHI_EXECUTOR_CHILD") == "1" {
		main()
		return
	}
	runtimefds.Free()
	os.Exit(m.Run())
}

// The test binary, and so the child processes that it runs, have a built-in
// module _stuck whose function wait does not return: code that no interrupt
// reaches.
func init() {
	vm.PyImport_AppendInittab("_stuck", func(ts *vm.ThreadState) vm.Value {
		return vm.PyModule_FromDef(ts, &vm.PyModuleDef{
			MName: "_stuck",
			MMethods: []vm.PyMethodDef{{MlName: "wait", MlMeth: func(*vm.ThreadState, vm.Value, []vm.Value) vm.Value {
				time.Sleep(time.Hour)
				return vm.Py_None
			}, MlFlags: vm.METH_FASTCALL}},
		})
	})
}

func runCommand(t *testing.T, args ...string) error {
	t.Helper()
	cmd := cpytest.Child(t, os.Args[0], args...)
	cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1")
	return cmd.Run()
}
