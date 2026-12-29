// The configuration of another interpreter for the program that one runs:
// orochi's own, for the server of the command (orochi.serve), whose
// interpreters each import the application.

package vm

// PyConfig_Another returns a function that makes the configuration of
// another interpreter for the program of ts: with the options, the
// environment (a venv too), the standard library and the sandbox of the
// interpreter of ts, but without what that one runs and its handlers of
// signals. path is the sys.path of the new interpreter, to which site adds
// what it does not have yet, argv its sys.argv, two lists of str, and environ
// its environment. It returns nil with an exception set.
//
// The function can be called without the GIL, and each of its results is
// for one interpreter.
func PyConfig_Another(ts *ThreadState, path, argv Value, environ []string) func() (*PyConfig, PyStatus) {
	base := new(PyConfig)
	if status := _PyConfig_Copy(base, _Py_GetConfig(ts)); _PyStatus_EXCEPTION(status) {
		PyErr_SetString(ts, PyExc_RuntimeError, status.ErrMsg)
		return nil
	}
	var ok bool
	if base.ModuleSearchPaths, ok = configStrings(ts, path); !ok {
		return nil
	}
	base.ModuleSearchPathsSet = 1
	if base.Argv, ok = configStrings(ts, argv); !ok {
		return nil
	}
	base.ParseArgv = 0
	base.Environ = append([]string{}, environ...) // not nil, which is the process's
	base.RunCommand, base.RunModule, base.RunFilename = nil, nil, nil
	base.SysPath0 = nil
	base.SkipSourceFirstLine = 0
	base.Inspect, base.Interactive = 0, 0
	// The process has them already.
	base.InstallSignalHandlers = 0
	base.Faulthandler = 0
	base.PathconfigWarnings = 0
	base.InitMain = 1
	base.Embedded = 1
	// It is shared and not made anew from its entries: code that has run since
	// can have moved what they name.
	base.SandboxShared = base.Sandbox != nil
	// A mistake of orochi's ends that interpreter and not the process, as with
	// one that a Go program makes. The runtime below is made with it.
	base.EndOnFault = true
	base.runtime = nil
	preconfig, extensions := _Py_GetConfig(ts).runtime.preconfig, _Py_GetConfig(ts).runtime.extensions
	return func() (*PyConfig, PyStatus) {
		config := new(PyConfig)
		if status := _PyConfig_Copy(config, base); _PyStatus_EXCEPTION(status) {
			return nil, status
		}
		runtime, status := _PyRuntime_Initialize(config)
		if _PyStatus_EXCEPTION(status) {
			return nil, status
		}
		runtime.extensions = extensions
		// Its modes are those of ts, which can come from the command line
		// (-X utf8).
		pre := preconfig
		if status := Py_PreInitialize(runtime, &pre); _PyStatus_EXCEPTION(status) {
			return nil, status
		}
		return config, _PyStatus_OK()
	}
}

// configStrings returns the strs of the list v as a PyConfig holds them,
// without items that are none, and false with an exception when v is no
// list.
func configStrings(ts *ThreadState, v Value) ([]string, bool) {
	if !PyList_Check(v) {
		PyErr_Format(ts, PyExc_TypeError, "a list is required, not %T", v)
		return nil, false
	}
	items := asList(v).ObItem
	strs := make([]string, 0, len(items))
	for _, item := range items {
		if PyUnicode_Check(item) {
			strs = append(strs, PyUnicode_AsUTF8(asStr(item)))
		}
	}
	return strs, true
}

// PyInterpreterState_IsEmbedded reports whether a Go program made the
// interpreter of ts, and not the command or the start of a compiled program.
func PyInterpreterState_IsEmbedded(ts *ThreadState) bool {
	return _Py_GetConfig(ts).Embedded != 0
}
