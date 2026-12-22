//go:build darwin || linux

// The _posixshmem module (Modules/_multiprocessing/posixshmem.c of
// CPython 3.14.6, with Modules/_multiprocessing/clinic/posixshmem.c.h):
// POSIX shm_open and shm_unlink.
//
// orochi: the platform files say how the C library/kernel operation is
// reached.

package vm

// posixshmem_shm_open_impl is the implementation of _posixshmem.shm_open:
// the file descriptor, or -1 with an exception.
func posixshmem_shm_open_impl(ts *ThreadState, module Value, path Value, flags int, mode int) int {
	name, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(path))
	if !ok {
		return -1
	}
	if strlen(name) != len(name) {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return -1
	}
	if ts.interp.sandbox != nil {
		// orochi: shared memory objects are the system's (sandbox.go).
		sandboxRaise(ts, errSandboxForbidden, path)
		return -1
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
		return -1
	}
	return fd
}

// posixshmem_shm_open is the clinic wrapper of shm_open (METH_VARARGS |
// METH_KEYWORDS, which CPython 3.14.6 parses with PyArg_ParseTupleAndKeywords).
func posixshmem_shm_open(ts *ThreadState, module Value, args *TupleObject, kwargs *DictObject) Value {
	var path Value
	var flags int
	mode := 511

	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs, "Ui|i:shm_open",
		[]string{"path", "flags", "mode"}, &path, &flags, &mode) {
		return NULL
	}
	_return_value := posixshmem_shm_open_impl(ts, module, path, flags, mode)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLong(int64(_return_value))
}

const posixshmem_shm_open__doc__ = "shm_open($module, /, path, flags, mode=511)\n" +
	"--\n" +
	"\n" +
	"Open a shared memory object.  Returns a file descriptor (integer)."

// posixshmem_shm_unlink_impl is the implementation of
// _posixshmem.shm_unlink.
func posixshmem_shm_unlink_impl(ts *ThreadState, module Value, path Value) Value {
	if !PyUnicode_Check(path) {
		PyErr_Format(ts, PyExc_TypeError, "shm_unlink() argument must be str, not %T", path)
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
	if ts.interp.sandbox != nil {
		// orochi: shared memory objects are the system's (sandbox.go).
		return sandboxRaise(ts, errSandboxForbidden, path)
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

const posixshmem_shm_unlink__doc__ = "shm_unlink($module, path, /)\n" +
	"--\n" +
	"\n" +
	"Remove a shared memory object (similar to unlink()).\n" +
	"\n" +
	"Remove a shared memory object name, and, once all processes have\n" +
	"unmapped the object, de-allocates and destroys the contents of the\n" +
	"associated memory region."

var posixshmem_methods = []PyMethodDef{
	{MlName: "shm_open", MlMeth: methVarargsKw(posixshmem_shm_open), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: posixshmem_shm_open__doc__},
	{MlName: "shm_unlink", MlMeth: methO(posixshmem_shm_unlink), MlFlags: METH_O, MlDoc: posixshmem_shm_unlink__doc__},
}

var posixshmemmodule = PyModuleDef{
	MName:    "_posixshmem",
	MDoc:     "POSIX shared memory module",
	MMethods: posixshmem_methods,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__posixshmem makes the _posixshmem module.
func PyInit__posixshmem(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &posixshmemmodule)
}

func init() {
	PyImport_AppendInittab("_posixshmem", PyInit__posixshmem)
}
