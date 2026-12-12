//go:build darwin || linux

// The _posixshmem module (Modules/_multiprocessing/posixshmem.c of
// CPython 3.14.6, with Modules/_multiprocessing/clinic/posixshmem.c.h):
// POSIX shm_open and shm_unlink.
//
// orochi: Py_mod_multiple_interpreters and Py_mod_gil have no counterpart.
// The platform files say how the C library/kernel operation is reached.

package vm

// posixshmem_shm_open_impl is the implementation of _posixshmem.shm_open.
func posixshmem_shm_open_impl(ts *ThreadState, module Value, path Value, flags int, mode int) Value {
	if !PyUnicode_Check(path) {
		_PyArg_BadArgument(ts, "shm_open", "argument 'path'", "str", path)
		return NULL
	}
	name, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(path))
	if !ok {
		return NULL
	}
	forbidden := strlen(name) != len(name)
	if forbidden {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}

	var fd int
	var errno int
	asyncErr := 0
	for {
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		fd, errno = posixshmemShmOpen(name, flags, mode)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		if !(fd < 0 && errno == EINTR) {
			break
		}
		if asyncErr = PyErr_CheckSignals(ts); asyncErr != 0 {
			break
		}
	}
	if fd < 0 {
		if asyncErr == 0 {
			PyErr_SetFromErrnoWithFilenameObject(ts, PyExc_OSError, errno, path)
		}
		return NULL
	}
	return PyLong_FromLong(int64(fd))
}

var posixshmem_shm_open_parser = _PyArg_Parser{
	keywords: []string{"path", "flags", "mode"},
	fname:    "shm_open",
}

// posixshmem_shm_open is the clinic wrapper of shm_open.
func posixshmem_shm_open(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var argsbuf [3]Value
	nargs := builtinNargs(args, kwnames)
	noptargs := len(args) - 2
	mode := 0o777

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &posixshmem_shm_open_parser,
		/*minpos*/ 2 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	flags := PyLong_AsInt(ts, args[1])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if noptargs != 0 && !args[2].IsNULL() {
		mode = PyLong_AsInt(ts, args[2])
		if mode == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	return posixshmem_shm_open_impl(ts, module, args[0], flags, mode)
}

const posixshmem_shm_open__doc__ = "shm_open(path, flags, mode=0o777)\n\n" +
	"Open a shared memory object.  Returns a file descriptor (integer)."

// posixshmem_shm_unlink_impl is the implementation of
// _posixshmem.shm_unlink.
func posixshmem_shm_unlink_impl(ts *ThreadState, module Value, path Value) Value {
	if !PyUnicode_Check(path) {
		_PyArg_BadArgument(ts, "shm_unlink", "argument", "str", path)
		return NULL
	}
	name, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(path))
	if !ok {
		return NULL
	}
	if strlen(name) != len(name) {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}

	var rv int
	var errno int
	asyncErr := 0
	for {
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		rv, errno = posixshmemShmUnlink(name)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		if !(rv < 0 && errno == EINTR) {
			break
		}
		if asyncErr = PyErr_CheckSignals(ts); asyncErr != 0 {
			break
		}
	}
	if rv < 0 {
		if asyncErr == 0 {
			PyErr_SetFromErrnoWithFilenameObject(ts, PyExc_OSError, errno, path)
		}
		return NULL
	}
	return Py_None
}

// posixshmem_shm_unlink is the clinic wrapper of shm_unlink (METH_O).
func posixshmem_shm_unlink(ts *ThreadState, module Value, path Value) Value {
	return posixshmem_shm_unlink_impl(ts, module, path)
}

const posixshmem_shm_unlink__doc__ = "shm_unlink(path, /)\n" +
	"--\n" +
	"\n" +
	"Remove a shared memory object (similar to unlink()).\n" +
	"\n" +
	"Remove a shared memory object name, and, once all processes have\n" +
	"unmapped the object, de-allocates and destroys the contents of the\n" +
	"associated memory region."

var posixshmem_methods = []PyMethodDef{
	{MlName: "shm_open", MlMeth: methFastcallKw(posixshmem_shm_open), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: posixshmem_shm_open__doc__},
	{MlName: "shm_unlink", MlMeth: methO(posixshmem_shm_unlink), MlFlags: METH_O, MlDoc: posixshmem_shm_unlink__doc__},
}

var posixshmemmodule = PyModuleDef{
	MName:    "_posixshmem",
	MDoc:     "POSIX shared memory module",
	MMethods: posixshmem_methods,
}

// PyInit__posixshmem makes the _posixshmem module.
func PyInit__posixshmem(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &posixshmemmodule)
}

func init() {
	PyImport_AppendInittab("_posixshmem", PyInit__posixshmem)
}
