// Package serve is the web server of the orochi command (python -m
// orochi.serve) and of compiled programs: the built-in module
// _orochi_serve, the Go half of the module orochi.serve.
//
// The server has an http.Server and an App of package asgi or wsgi, whose
// interpreters have the configuration of the one that calls it, and share its
// sandbox (vm.PyConfig_Another). That one waits in Server.run, where its main thread
// handles the signals: the handlers are Python's (orochi.serve).
package serve

import (
	"encoding/json"
	"errors"
	"runtime"
	"syscall"

	"github.com/i2y/orochi/internal/vm"
)

func init() {
	vm.PyImport_AppendInittab("_orochi_serve", initModule)

	serverType = vm.TypeObject{
		TpName:      "_orochi_serve.Server",
		TpBasicsize: 64,
		TpGetattro:  vm.PyObject_GenericGetAttr,
		TpFlags:     vm.Py_TPFLAGS_DEFAULT | vm.Py_TPFLAGS_HAVE_GC | vm.Py_TPFLAGS_DISALLOW_INSTANTIATION,
		TpMethods: []vm.PyMethodDef{
			{MlName: "run", MlMeth: vm.MethNoargs(serverRun), MlFlags: vm.METH_NOARGS,
				MlDoc: "run($self, /)\n--\n\nServe until stop(); return the text of a start that failed, or None."},
			{MlName: "stop", MlMeth: vm.MethO(serverStop), MlFlags: vm.METH_O,
				MlDoc: "stop($self, force, /)\n--\n\nEnd run(), once the requests have ended, or, with force, at once."},
		},
	}
	vm.SetLayout(&serverType, vm.NewHostLayout[server](host{}))
	vm.RegisterStaticType(&serverType)
}

// host marks the layout of the type: gc.get_referents does not look for
// Python objects in the connections.
type host struct{}

var serverType vm.TypeObject

func initModule(ts *vm.ThreadState) vm.Value {
	def := &vm.PyModuleDef{
		MName: "_orochi_serve",
		MDoc:  "The Go part of orochi.serve, which is the interface.",
		MMethods: []vm.PyMethodDef{
			{MlName: "listen", MlMeth: vm.MethFastcall(listen), MlFlags: vm.METH_FASTCALL,
				MlDoc: "listen(options, app, path, argv, environ, /)\n--\n\n" +
					"Return a server that listens. options is JSON; app is the application, or None for that of the options."},
		},
		// The module has no state, and its functions share none: it
		// supports interpreters with a GIL of their own.
		MSlots: []vm.PyModuleDef_Slot{
			{Slot: vm.Py_mod_multiple_interpreters, Value: vm.Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
			{Slot: vm.Py_mod_gil, Value: vm.Py_MOD_GIL_NOT_USED},
		},
	}
	return vm.PyModule_FromDef(ts, def)
}

func listen(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	if !vm.SandboxServes(ts) {
		return vm.NULL
	}
	if len(args) != 5 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "listen() takes 5 arguments")
		return vm.NULL
	}
	if vm.PyInterpreterState_IsEmbedded(ts) {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,
			"orochi.serve does not run in the interpreters of a server (is the call of run() below `if __name__ == \"__main__\":`?) "+
				"or of a Go program, which has the Go packages asgi and wsgi for that")
		return vm.NULL
	}
	text, ok := vm.PyUnicode_AsGoString(args[0])
	if !ok {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "the options must be a str of JSON")
		return vm.NULL
	}
	s := newServer()
	if err := json.Unmarshal([]byte(text), &s.opt); err != nil {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, err.Error())
		return vm.NULL
	}
	if s.opt.Interpreters == 0 {
		s.opt.Interpreters = runtime.GOMAXPROCS(0)
	}
	if vm.Is(args[1], vm.Py_None) {
		var environ []string
		if !vm.PyList_Check(args[4]) {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError, "the environment must be a list")
			return vm.NULL
		}
		for _, item := range vm.PySequence_Fast_ITEMS(args[4]) {
			if !vm.PyBytes_Check(item) {
				vm.PyErr_SetString(ts, vm.PyExc_TypeError, "the items of the environment must be bytes")
				return vm.NULL
			}
			environ = append(environ, vm.PyBytes_AS_STRING(item))
		}
		if s.newConfig = vm.PyConfig_Another(ts, args[2], args[3], environ); s.newConfig == nil {
			return vm.NULL
		}
	} else {
		s.object = args[1]
	}
	if err := s.listen(ts); err != nil {
		return raiseGoError(ts, err)
	}
	return vm.ValueOf(s)
}

// errRaised is the error of a function that has raised its exception.
var errRaised = errors.New("an exception is set")

// raiseGoError raises OSError for err, with its errno and its file or
// address, or ValueError.
func raiseGoError(ts *vm.ThreadState, err error) vm.Value {
	if err == errRaised {
		return vm.NULL
	}
	var at *errorAt
	var errno syscall.Errno
	if errors.As(err, &at) && vm.SandboxRaise(ts, err, at.name) {
		return vm.NULL
	}
	if errors.As(err, &errno) {
		name := ""
		if errors.As(err, &at) {
			name = at.name
		}
		return vm.PyErr_SetFromErrnoWithFilename(ts, vm.PyExc_OSError, int(errno), name)
	}
	class := vm.PyExc_ValueError
	if errors.As(err, &at) && at.network {
		class = vm.PyExc_OSError
	}
	vm.PyErr_SetString(ts, class, err.Error())
	return vm.NULL
}

func serverRun(ts *vm.ThreadState, self vm.Value) vm.Value {
	return vm.ObjectOf[server](self).run(ts)
}

func serverStop(ts *vm.ThreadState, self, force vm.Value) vm.Value {
	b := vm.PyObject_IsTrue(ts, force)
	if b < 0 {
		return vm.NULL
	}
	vm.ObjectOf[server](self).stop(b != 0)
	return vm.Py_None
}
