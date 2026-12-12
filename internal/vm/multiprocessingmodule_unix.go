//go:build darwin || linux

// The _multiprocessing module (Modules/_multiprocessing/multiprocessing.c
// of CPython 3.14.6, with Modules/_multiprocessing/clinic/multiprocessing.c.h).
// Its semaphore type is in multiprocessing_semaphore_unix.go
// (Modules/_multiprocessing/semaphore.c).
//
// orochi:
//   - Windows's closesocket, recv and send are absent with Windows.
//   - Py_mod_multiple_interpreters and Py_mod_gil have no counterpart.

package vm

// _PyMp_SetError raises Type for a multiprocessing error number.
func _PyMp_SetError(ts *ThreadState, Type *TypeObject, num int) Value {
	switch num {
	case MP_STANDARD_ERROR, MP_SOCKET_ERROR:
		if Type == nil {
			Type = PyExc_OSError
		}
		PyErr_SetFromErrno(ts, Type, ts.errno)
	case MP_MEMORY_ERROR:
		PyErr_NoMemory(ts)
	case MP_EXCEPTION_HAS_BEEN_SET:
	default:
		PyErr_Format(ts, PyExc_RuntimeError, "unknown error number %d", num)
	}
	return NULL
}

const (
	MP_STANDARD_ERROR               = -1
	MP_SOCKET_ERROR                 = -2
	MP_MEMORY_ERROR                 = -3
	MP_EXCEPTION_HAS_BEEN_SET       = -4
	multiprocessing_RECURSIVE_MUTEX = 0
	multiprocessing_SEMAPHORE       = 1
)

// multiprocessing_sem_unlink_impl is the implementation of
// _multiprocessing.sem_unlink.
func multiprocessing_sem_unlink_impl(ts *ThreadState, module Value, nameobj Value) Value {
	if !PyUnicode_Check(nameobj) {
		_PyArg_BadArgument(ts, "sem_unlink", "argument", "str", nameobj)
		return NULL
	}
	name, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(nameobj))
	if !ok {
		return NULL
	}
	if strlen(name) != len(name) {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}
	if errno := multiprocessingSemUnlink(name); errno != 0 {
		ts.errno = errno
		return _PyMp_SetError(ts, nil, MP_STANDARD_ERROR)
	}
	return Py_None
}

// multiprocessing_sem_unlink is the clinic wrapper of sem_unlink (METH_O).
func multiprocessing_sem_unlink(ts *ThreadState, module Value, arg Value) Value {
	return multiprocessing_sem_unlink_impl(ts, module, arg)
}

const multiprocessing_sem_unlink__doc__ = "sem_unlink(name, /)\n" +
	"--\n" +
	"\n"

var multiprocessing_methods = []PyMethodDef{
	{MlName: "sem_unlink", MlMeth: methO(multiprocessing_sem_unlink), MlFlags: METH_O, MlDoc: multiprocessing_sem_unlink__doc__},
}

// multiprocessing_exec is the Py_mod_exec slot of _multiprocessing.
func multiprocessing_exec(ts *ThreadState, module Value) int {
	if !_PyType_IsReady(&multiprocessingSemLockType) && PyType_Ready(ts, &multiprocessingSemLockType) < 0 {
		return -1
	}
	if PyDict_SetItemString(ts, multiprocessingSemLockType.TpDict.value(),
		"SEM_VALUE_MAX", PyLong_FromLong(int64(multiprocessingSEM_VALUE_MAX))) < 0 {
		return -1
	}
	if rc := PyModule_AddType(ts, module, &multiprocessingSemLockType); rc < 0 {
		return rc
	}

	/* The configuration macros of multiprocessing.c, as configure defines
	   them on the platform. */
	flags := PyDict_New()
	if flags.IsNULL() {
		return -1
	}
	for _, flag := range multiprocessingConfigureFlags {
		if PyDict_SetItemString(ts, flags, flag.name, PyLong_FromLong(flag.value)) < 0 {
			return -1
		}
	}
	return PyModule_Add(ts, module, "flags", flags)
}

type multiprocessingConfigureFlag struct {
	name  string
	value int64
}

var multiprocessingmodule = PyModuleDef{
	MName:    "_multiprocessing",
	MDoc:     "Multiprocessing support module",
	MMethods: multiprocessing_methods,
	MExec:    multiprocessing_exec,
}

// PyInit__multiprocessing makes the _multiprocessing module.
func PyInit__multiprocessing(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &multiprocessingmodule)
}

func init() {
	PyImport_AppendInittab("_multiprocessing", PyInit__multiprocessing)
}
