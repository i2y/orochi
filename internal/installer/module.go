package installer

import (
	"context"
	"encoding/json"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/vm"
)

// The built-in module _orochi_install is the Go half of orochi.install and
// orochi.sync. The
// orochi command imports this package, which adds the module to the table
// of built-in modules; an embedding of the Go API, which does not import
// it, has no installer.
func init() {
	vm.PyImport_AppendInittab("_orochi_install", initModule)
}

const moduleDoc = "The Go part of orochi.install: fetching and installing the packages of a\n" +
	"pylock.toml file. Its functions take and return JSON; orochi.install is\n" +
	"the interface."

func initModule(ts *vm.ThreadState) vm.Value {
	def := &vm.PyModuleDef{
		MName: "_orochi_install",
		MDoc:  moduleDoc,
		MMethods: []vm.PyMethodDef{
			{MlName: "run", MlMeth: run, MlFlags: vm.METH_O,
				MlDoc: "run(request_json, /)\n--\n\nFetch the archives of the request and install its wheels; return the result as JSON."},
			{MlName: "plan_downloads", MlMeth: planDownloads, MlFlags: vm.METH_O,
				MlDoc: "plan_downloads(request_json, /)\n--\n\nCheck the cache for the archives of the request; return, as JSON, the directory of each download to make."},
			{MlName: "find_installed", MlMeth: findInstalled, MlFlags: vm.METH_O,
				MlDoc: "find_installed(request_json, /)\n--\n\nReturn, as JSON, the distributions of the given directories with the given names."},
			{MlName: "remove_others", MlMeth: removeOthers, MlFlags: vm.METH_O,
				MlDoc: "remove_others(request_json, /)\n--\n\nRemove the distributions of the environment whose names are not in the request's keep; return those removed as JSON."},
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

// jsonArg returns the str argument arg, or "" with a TypeError set.
func jsonArg(ts *vm.ThreadState, arg vm.Value) (string, bool) {
	s, ok := vm.PyUnicode_AsGoString(arg)
	if !ok {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "the argument must be a str of JSON")
		return "", false
	}
	return s, true
}

func jsonResult(ts *vm.ThreadState, v any) vm.Value {
	b, err := json.Marshal(v)
	if err != nil {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, err.Error())
		return vm.NULL
	}
	return vm.PyUnicode_FromString(string(b))
}

func findInstalled(ts *vm.ThreadState, self, arg vm.Value) vm.Value {
	if vm.SandboxRefuses(ts) {
		// The installer reads and writes files and the network itself.
		return vm.NULL
	}
	s, ok := jsonArg(ts, arg)
	if !ok {
		return vm.NULL
	}
	var req struct {
		Dirs  []string `json:"dirs"`
		Names []string `json:"names"`
	}
	if err := json.Unmarshal([]byte(s), &req); err != nil {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, err.Error())
		return vm.NULL
	}
	found, err := FindInstalled(req.Dirs, req.Names)
	if err != nil {
		return jsonResult(ts, map[string]any{"error": err.Error()})
	}
	return jsonResult(ts, map[string]any{"found": found})
}

func removeOthers(ts *vm.ThreadState, self, arg vm.Value) vm.Value {
	if vm.SandboxRefuses(ts) {
		// The installer reads and writes files and the network itself.
		return vm.NULL
	}
	s, ok := jsonArg(ts, arg)
	if !ok {
		return vm.NULL
	}
	var req struct {
		Request
		Keep   []string `json:"keep"`
		DryRun bool     `json:"dry_run"`
	}
	if err := json.Unmarshal([]byte(s), &req); err != nil {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, err.Error())
		return vm.NULL
	}
	save := vm.PyEval_SaveThread(ts)
	res := RemoveOthers(&req.Request, req.Keep, req.DryRun)
	vm.PyEval_RestoreThread(save)
	return jsonResult(ts, res)
}

func planDownloads(ts *vm.ThreadState, self, arg vm.Value) vm.Value {
	if vm.SandboxRefuses(ts) {
		// The installer reads and writes files and the network itself.
		return vm.NULL
	}
	s, ok := jsonArg(ts, arg)
	if !ok {
		return vm.NULL
	}
	var req struct {
		Request
		TmpDownloads string `json:"tmp_downloads"`
	}
	if err := json.Unmarshal([]byte(s), &req); err != nil {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, err.Error())
		return vm.NULL
	}
	save := vm.PyEval_SaveThread(ts)
	plan := PlanDownloads(&req.Request, req.TmpDownloads)
	vm.PyEval_RestoreThread(save)
	return jsonResult(ts, plan)
}

func run(ts *vm.ThreadState, self, arg vm.Value) vm.Value {
	if vm.SandboxRefuses(ts) {
		// The installer reads and writes files and the network itself.
		return vm.NULL
	}
	s, ok := jsonArg(ts, arg)
	if !ok {
		return vm.NULL
	}
	var req Request
	if err := json.Unmarshal([]byte(s), &req); err != nil {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, err.Error())
		return vm.NULL
	}
	c := &vmCompiler{ts: ts, pc: vm.NewPycCompiler(ts)}
	res := Run(context.Background(), &req, c, &vmGIL{ts: ts})
	return jsonResult(ts, res)
}

// vmCompiler compiles with orochi's parser and compiler (vm.PycCompiler).
type vmCompiler struct {
	ts *vm.ThreadState
	pc *vm.PycCompiler
}

func (c *vmCompiler) CompileNoGIL(source []byte, filename string) (any, error) {
	code, err := c.pc.CompileNoGIL(source, filename)
	if err != nil {
		return nil, err
	}
	return code, nil
}

func (c *vmCompiler) Finish(code any, source []byte, filename string) ([]byte, error) {
	if bc, ok := code.(*bytecode.Code); ok && bc != nil {
		return c.pc.Marshal(c.ts, bc, filename)
	}
	return c.pc.CompileGIL(c.ts, source, filename)
}

func (c *vmCompiler) PycHeader(source []byte, mtime, size int64, checkedHash bool) []byte {
	if checkedHash {
		return vm.CheckedHashPycHeader(source)
	}
	return vm.TimestampPycHeader(mtime, size)
}

// vmGIL releases and takes back the GIL of the calling thread.
type vmGIL struct{ ts *vm.ThreadState }

func (g *vmGIL) Release() { vm.PyEval_SaveThread(g.ts) }
func (g *vmGIL) Acquire() { vm.PyEval_RestoreThread(g.ts) }
