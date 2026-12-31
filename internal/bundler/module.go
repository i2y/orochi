package bundler

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/i2y/orochi/internal/progsandbox"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/internal/workers"
)

// The built-in module _orochi_bundle is the Go half of orochi.bundle. The
// orochi command imports this package, which adds the module to the table of
// built-in modules.
func init() {
	vm.PyImport_AppendInittab("_orochi_bundle", initModule)
}

func initModule(ts *vm.ThreadState) vm.Value {
	return vm.PyModule_FromDef(ts, &vm.PyModuleDef{
		MName: "_orochi_bundle",
		MDoc:  "The Go part of orochi.bundle, which is the interface.",
		MMethods: []vm.PyMethodDef{
			{MlName: "run", MlMeth: run, MlFlags: vm.METH_O,
				MlDoc: "run(request_json, /)\n--\n\nBuild the executable of the request; return the lines for the user, and the error, as JSON."},
			{MlName: "check_host", MlMeth: checkHost, MlFlags: vm.METH_O,
				MlDoc: "check_host(value, /)\n--\n\nReturn what is wrong with a value of --allow-net, or None."},
			{MlName: "check_variable", MlMeth: checkVariable, MlFlags: vm.METH_O,
				MlDoc: "check_variable(value, /)\n--\n\nReturn what is wrong with a value of --allow-env, or None."},
		},
		// The module has no state, and its functions share none.
		MSlots: []vm.PyModuleDef_Slot{
			{Slot: vm.Py_mod_multiple_interpreters, Value: vm.Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
			{Slot: vm.Py_mod_gil, Value: vm.Py_MOD_GIL_NOT_USED},
		},
	})
}

// strArg returns the str argument arg, or false with a TypeError set.
func strArg(ts *vm.ThreadState, arg vm.Value) (string, bool) {
	s, ok := vm.PyUnicode_AsGoString(arg)
	if !ok {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "the argument must be a str")
	}
	return s, ok
}

// build is Run. A test replaces it.
var build = Run

func run(ts *vm.ThreadState, self, arg vm.Value) vm.Value {
	if vm.SandboxRefuses(ts) {
		// The bundler reads and writes files itself.
		return vm.NULL
	}
	s, ok := strArg(ts, arg)
	if !ok {
		return vm.NULL
	}
	var req Request
	if err := json.Unmarshal([]byte(s), &req); err != nil {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, err.Error())
		return vm.NULL
	}
	var log strings.Builder
	err, ok := runInterruptible(ts, func(ctx context.Context) error { return build(ctx, &req, &log) })
	if !ok {
		return vm.NULL
	}
	result := struct {
		Log   string `json:"log"`
		Error string `json:"error,omitempty"`
	}{Log: log.String()}
	if err != nil {
		result.Error = err.Error()
	}
	b, err := json.Marshal(result)
	if err != nil {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, err.Error())
		return vm.NULL
	}
	return vm.PyUnicode_FromString(string(b))
}

// runInterruptible calls f in a goroutine and waits for it, without the GIL, as
// time.sleep waits: the handler of a signal runs at once. When it raises an
// exception, as that of SIGINT does, the context of f ends, and once f has
// returned the result is false, with the exception set. A panic of f goes on in
// the caller.
func runInterruptible(ts *vm.ThreadState, f func(context.Context) error) (err error, ok bool) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var g workers.Group
	// Also when the thread ends in the wait, with its interpreter.
	defer func() {
		cancel()
		g.Wait()
	}()
	g.Go(func() {
		defer close(done)
		err = f(ctx)
	})
	for vm.PyThread_WaitChan(ts, done, nil, nil) != vm.WaitReady {
		if vm.PyErr_CheckSignals(ts) != 0 {
			save := vm.PyEval_SaveThread(ts)
			cancel()
			<-done
			vm.PyEval_RestoreThread(save)
			return nil, false
		}
	}
	return err, true
}

func checkHost(ts *vm.ThreadState, self, arg vm.Value) vm.Value {
	return check(ts, arg, progsandbox.CheckHost)
}

func checkVariable(ts *vm.ThreadState, self, arg vm.Value) vm.Value {
	return check(ts, arg, progsandbox.CheckVariable)
}

func check(ts *vm.ThreadState, arg vm.Value, of func(string) error) vm.Value {
	s, ok := strArg(ts, arg)
	if !ok {
		return vm.NULL
	}
	if err := of(s); err != nil {
		return vm.PyUnicode_FromString(err.Error())
	}
	return vm.Py_None
}
