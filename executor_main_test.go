package orochi

import (
	"os"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// TestMain makes the test binary a child process of the Executors that the
// tests start with the ChildProcess backend (Command: os.Args[0]).
func TestMain(m *testing.M) {
	ChildMain(stdlib.FS, geoModules...)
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
