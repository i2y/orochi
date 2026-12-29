//go:build darwin || linux

// The semaphore type of _multiprocessing
// (Modules/_multiprocessing/semaphore.c of CPython 3.15.3, with
// Modules/_multiprocessing/clinic/semaphore.c.h).
//
// orochi: the platform files provide the semaphore operations. darwin
// uses libSystem's POSIX named semaphores. linux implements the same
// cross-process counting semantics in an eight-byte counter file protected
// by flock(2), because glibc implements POSIX semaphores in libc rather
// than as system calls; its namespace is therefore visible only through
// SemLock/sem_unlink rather than to other POSIX semaphore users. The object
// has no reference-count deallocation; a Go cleanup closes its handle when
// the collector finds it unreachable.
package vm

import (
	"os"
	"runtime"
	"time"
	"unsafe"
)

// multiprocessingSEM_VALUE_MAX is SEM_VALUE_MAX of the platform.
const multiprocessingSEM_VALUE_MAX = multiprocessingSEM_VALUE_MAX_platform

// SemLockObject is CPython's SemLockObject. handle is the descriptor of
// a platform semaphore handle (orochi).
type SemLockObject struct {
	Object
	handle   uintptr
	lastTid  uint64
	count    int
	maxvalue int
	kind     int
	name     Value
}

func castSemLock(obj *Object) *SemLockObject { return (*SemLockObject)(unsafe.Pointer(obj)) }

// multiprocessingSemlock_ISMINE is C's ISMINE macro.
func multiprocessingSemlock_ISMINE(ts *ThreadState, self *SemLockObject) bool {
	return self.count > 0 && PyThread_get_thread_ident(ts) == self.lastTid
}

// multiprocessingSemlock_acquire_impl is the implementation of
// SemLock.acquire.
func multiprocessingSemlock_acquire_impl(ts *ThreadState, self *SemLockObject, blocking int, timeout_obj Value) Value {
	if self.kind == multiprocessing_RECURSIVE_MUTEX && multiprocessingSemlock_ISMINE(ts, self) {
		self.count++
		return Py_True
	}

	useDeadline := !Is(timeout_obj, Py_None)
	var timeout float64
	if useDeadline {
		timeout = PyFloat_AsDouble(ts, timeout_obj)
		if timeout == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if timeout < 0 {
			timeout = 0
		}
	}
	deadline := time.Now().Add(time.Duration(timeout * float64(time.Second)))

	acquired, errno := multiprocessingSemTryAcquire(ts, self.handle)
	if errno == 0 && !acquired && blocking != 0 {
		e := eintr_start(ts)
		save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		delay := time.Millisecond
		for {
			acquired, errno = multiprocessingSemTryAcquire(ts, self.handle)
			if acquired || errno != 0 {
				break
			}
			if useDeadline && !time.Now().Before(deadline) {
				break
			}
			sleep := delay
			if useDeadline {
				remaining := time.Until(deadline)
				if remaining <= 0 {
					break
				}
				if remaining < sleep {
					sleep = remaining
				}
			}
			time.Sleep(sleep)
			if delay < 10*time.Millisecond {
				delay *= 2
			}
			if e.interrupted() || run_has_ended(ts) {
				PyEval_RestoreThread(save)
				if PyErr_CheckSignals(ts) != 0 {
					return NULL
				}
				e = eintr_start(ts)
				PyEval_SaveThread(ts)
			}
		}
		PyEval_RestoreThread(save) // Py_END_ALLOW_THREADS
	}

	if errno != 0 {
		ts.errno = errno
		return _PyMp_SetError(ts, nil, MP_STANDARD_ERROR)
	}
	if !acquired {
		return Py_False
	}
	self.count++
	self.lastTid = PyThread_get_thread_ident(ts)
	return Py_True
}

var multiprocessingSemlock_acquire_parser = _PyArg_Parser{
	keywords: []string{"block", "timeout"},
	fname:    "acquire",
}

// multiprocessingSemlock_acquire is the clinic wrapper of SemLock.acquire.
func multiprocessingSemlock_acquire(ts *ThreadState, selfValue Value, args []Value, kwnames *TupleObject) Value {
	var argsbuf [2]Value
	nargs := builtinNargs(args, kwnames)
	noptargs := len(args)
	blocking := 1
	timeout_obj := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &multiprocessingSemlock_acquire_parser,
		/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if noptargs != 0 && !args[0].IsNULL() {
		blocking = PyObject_IsTrue(ts, args[0])
		if blocking < 0 {
			return NULL
		}
		noptargs--
	}
	if noptargs != 0 && !args[1].IsNULL() {
		timeout_obj = args[1]
	}
	return multiprocessingSemlock_acquire_impl(ts, castSemLock(selfValue.O), blocking, timeout_obj)
}

// multiprocessingSemlock_release_impl is the implementation of
// SemLock.release.
func multiprocessingSemlock_release_impl(ts *ThreadState, self *SemLockObject) Value {
	if self.kind == multiprocessing_RECURSIVE_MUTEX {
		if !multiprocessingSemlock_ISMINE(ts, self) {
			PyErr_SetString(ts, PyExc_AssertionError, "attempt to "+
				"release recursive lock not owned "+
				"by thread")
			return NULL
		}
		if self.count > 1 {
			self.count--
			return Py_None
		}
	} else {
		tooMany := false
		if multiprocessingBrokenSemGetvalue {
			// HAVE_BROKEN_SEM_GETVALUE: only the maxvalue == 1 case
			// is checked, by trying to take the semaphore and undoing
			// that take when it succeeds.
			if self.maxvalue == 1 {
				acquired, errno := multiprocessingSemTryAcquire(ts, self.handle)
				if errno != 0 {
					ts.errno = errno
					return PyErr_SetFromErrno(ts, PyExc_OSError, errno)
				}
				if acquired {
					_ = multiprocessingSemRelease(ts, self.handle, -1)
					tooMany = true
				}
			}
		} else {
			value, errno := multiprocessingSemValue(ts, self.handle)
			if errno != 0 {
				ts.errno = errno
				return PyErr_SetFromErrno(ts, PyExc_OSError, errno)
			}
			/* This check is not an absolute guarantee that the semaphore
			   does not rise above maxvalue. */
			tooMany = value >= int64(self.maxvalue)
		}
		if tooMany {
			PyErr_SetString(ts, PyExc_ValueError, "semaphore or lock "+
				"released too many times")
			return NULL
		}
	}

	if errno := multiprocessingSemRelease(ts, self.handle, -1); errno != 0 {
		ts.errno = errno
		return PyErr_SetFromErrno(ts, PyExc_OSError, errno)
	}
	self.count--
	return Py_None
}

// multiprocessingSemlock_release is SemLock.release (METH_NOARGS).
func multiprocessingSemlock_release(ts *ThreadState, self Value) Value {
	return multiprocessingSemlock_release_impl(ts, castSemLock(self.O))
}

// multiprocessingNewSemLockObject is newsemlockobject.
func multiprocessingNewSemLockObject(ts *ThreadState, typ *TypeObject, handle uintptr, kind int, maxvalue int, name Value) Value {
	selfv := PyType_GenericAlloc(ts, typ, 0)
	if selfv.IsNULL() {
		return NULL
	}
	self := castSemLock(selfv.O)
	self.handle = handle
	self.kind = kind
	self.count = 0
	self.lastTid = 0
	self.maxvalue = maxvalue
	self.name = name

	// orochi: semlock_dealloc's SEM_CLOSE. The descriptor number is the
	// cleanup argument, so the cleanup does not keep the object reachable.
	runtime.AddCleanup(self, guarded_cleanup(ts, func(handle uintptr) {
		multiprocessingSemCloseHandle(handle)
	}), handle)
	return selfv
}

var multiprocessingSemlock_new_parser = _PyArg_Parser{
	keywords: []string{"kind", "value", "maxvalue", "name", "unlink"},
	fname:    "SemLock",
}

// multiprocessingSemlock_new is _multiprocessing.SemLock.__new__.
func multiprocessingSemlock_new(ts *ThreadState, typ *TypeObject, argsTuple *TupleObject, kwargs *DictObject) Value {
	var argsbuf [5]Value
	nargs := len(argsTuple.ObItem)
	fastargs := _PyArg_UnpackKeywords(ts, argsTuple.ObItem, nargs, kwargs, nil, &multiprocessingSemlock_new_parser,
		/*minpos*/ 5 /*maxpos*/, 5 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		return NULL
	}
	kind := PyLong_AsInt(ts, fastargs[0])
	if kind == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	value := PyLong_AsInt(ts, fastargs[1])
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	maxvalue := PyLong_AsInt(ts, fastargs[2])
	if maxvalue == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if !PyUnicode_Check(fastargs[3]) {
		_PyArg_BadArgument(ts, "SemLock", "argument 'name'", "str", fastargs[3])
		return NULL
	}
	name, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(fastargs[3]))
	if !ok {
		return NULL
	}
	if strlen(name) != len(name) {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}
	unlink := PyObject_IsTrue(ts, fastargs[4])
	if unlink < 0 {
		return NULL
	}

	if kind != multiprocessing_RECURSIVE_MUTEX && kind != multiprocessing_SEMAPHORE {
		PyErr_SetString(ts, PyExc_ValueError, "unrecognized kind")
		return NULL
	}
	if sandboxDeniesExec(ts, fastargs[3]) {
		// orochi: named semaphores are the system's, shared with other
		// processes (sandbox.go).
		return NULL
	}

	fd, errno := multiprocessingSemOpen(name, true, int64(value))
	if errno != 0 {
		if sb := ts.interp.sandbox; sb != nil && errno == EACCES && runtime.GOOS == "linux" {
			// The confinement by the system refused the file (multiprocessingSemPath).
			sb.note(SandboxRefusedWrite, os.TempDir())
		}
		ts.errno = errno
		return _PyMp_SetError(ts, nil, MP_STANDARD_ERROR)
	}
	storedName := fastargs[3]
	if unlink != 0 {
		storedName = NULL
		if errno = multiprocessingSemUnlink(name); errno != 0 {
			multiprocessingSemCloseHandle(fd)
			ts.errno = errno
			return _PyMp_SetError(ts, nil, MP_STANDARD_ERROR)
		}
	}
	return multiprocessingNewSemLockObject(ts, typ, fd, kind, maxvalue, storedName)
}

// multiprocessingSemlock_rebuild is SemLock._rebuild.
func multiprocessingSemlock_rebuild(ts *ThreadState, cls Value, args []Value) Value {
	if len(args) != 4 {
		PyErr_Format(ts, PyExc_TypeError, "_rebuild() takes exactly 4 arguments (%d given)", len(args))
		return NULL
	}
	if sandboxDeniesExec(ts, NULL) {
		// orochi: a semaphore of another process, by its name or its
		// handle (on darwin a pointer, which the code could forge)
		// (sandbox.go).
		return NULL
	}
	// The handle is validated as the C converter validates it, though a
	// named Unix semaphore is reopened by name and this handle is unused.
	handle := PyLong_AsLongLong(ts, args[0])
	if handle == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	kind := PyLong_AsInt(ts, args[1])
	if kind == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	maxvalue := PyLong_AsInt(ts, args[2])
	if maxvalue == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}

	fd := uintptr(handle)
	storedName := NULL
	if !Is(args[3], Py_None) {
		if !PyUnicode_Check(args[3]) {
			_PyArg_BadArgument(ts, "_rebuild", "argument 4", "str or None", args[3])
			return NULL
		}
		name, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(args[3]))
		if !ok {
			return NULL
		}
		if strlen(name) != len(name) {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			return NULL
		}
		var errno int
		fd, errno = multiprocessingSemOpen(name, false, 0)
		if errno != 0 {
			ts.errno = errno
			return _PyMp_SetError(ts, nil, MP_STANDARD_ERROR)
		}
		storedName = args[3]
	}

	return multiprocessingNewSemLockObject(ts, asType(cls), fd, kind, maxvalue, storedName)
}

func multiprocessingSemlock_count(ts *ThreadState, self Value) Value {
	return PyLong_FromLong(int64(castSemLock(self.O).count))
}

func multiprocessingSemlock_is_mine(ts *ThreadState, self Value) Value {
	return PyBool_FromLong(multiprocessingSemlock_ISMINE(ts, castSemLock(self.O)))
}

func multiprocessingSemlock_get_value(ts *ThreadState, self Value) Value {
	if multiprocessingBrokenSemGetvalue {
		PyErr_SetNone(ts, PyExc_NotImplementedError)
		return NULL
	}
	value, errno := multiprocessingSemValue(ts, castSemLock(self.O).handle)
	if errno != 0 {
		ts.errno = errno
		return _PyMp_SetError(ts, nil, MP_STANDARD_ERROR)
	}
	if value < 0 {
		value = 0
	}
	return PyLong_FromLong(value)
}

func multiprocessingSemlock_is_zero(ts *ThreadState, self Value) Value {
	handle := castSemLock(self.O).handle
	if multiprocessingBrokenSemGetvalue {
		acquired, errno := multiprocessingSemTryAcquire(ts, handle)
		if errno != 0 {
			ts.errno = errno
			return _PyMp_SetError(ts, nil, MP_STANDARD_ERROR)
		}
		if !acquired {
			return Py_True
		}
		if errno = multiprocessingSemRelease(ts, handle, -1); errno != 0 {
			ts.errno = errno
			return _PyMp_SetError(ts, nil, MP_STANDARD_ERROR)
		}
		return Py_False
	}
	value, errno := multiprocessingSemValue(ts, handle)
	if errno != 0 {
		ts.errno = errno
		return _PyMp_SetError(ts, nil, MP_STANDARD_ERROR)
	}
	return PyBool_FromLong(value == 0)
}

func multiprocessingSemlock_after_fork(ts *ThreadState, self Value) Value {
	castSemLock(self.O).count = 0
	return Py_None
}

func multiprocessingSemlock_enter(ts *ThreadState, self Value) Value {
	return multiprocessingSemlock_acquire_impl(ts, castSemLock(self.O), 1, Py_None)
}

func multiprocessingSemlock_exit(ts *ThreadState, self Value, args []Value) Value {
	if len(args) > 3 {
		PyErr_Format(ts, PyExc_TypeError, "__exit__() takes at most 3 arguments (%d given)", len(args))
		return NULL
	}
	return multiprocessingSemlock_release_impl(ts, castSemLock(self.O))
}

var multiprocessingSemlock_methods = []PyMethodDef{
	{MlName: "acquire", MlMeth: methFastcallKw(multiprocessingSemlock_acquire), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "acquire($self, /, block=True, timeout=None)\n--\n\nAcquire the semaphore/lock."},
	{MlName: "release", MlMeth: methNoargs(multiprocessingSemlock_release), MlFlags: METH_NOARGS, MlDoc: "release($self, /)\n--\n\nRelease the semaphore/lock."},
	{MlName: "__enter__", MlMeth: methNoargs(multiprocessingSemlock_enter), MlFlags: METH_NOARGS, MlDoc: "__enter__($self, /)\n--\n\nEnter the semaphore/lock."},
	{MlName: "__exit__", MlMeth: methFastcall(multiprocessingSemlock_exit), MlFlags: METH_FASTCALL, MlDoc: "__exit__($self, exc_type=None, exc_value=None, exc_tb=None, /)\n--\n\nExit the semaphore/lock."},
	{MlName: "_count", MlMeth: methNoargs(multiprocessingSemlock_count), MlFlags: METH_NOARGS, MlDoc: "_count($self, /)\n--\n\nNum of `acquire()`s minus num of `release()`s for this process."},
	{MlName: "_is_mine", MlMeth: methNoargs(multiprocessingSemlock_is_mine), MlFlags: METH_NOARGS, MlDoc: "_is_mine($self, /)\n--\n\nWhether the lock is owned by this thread."},
	{MlName: "_get_value", MlMeth: methNoargs(multiprocessingSemlock_get_value), MlFlags: METH_NOARGS, MlDoc: "_get_value($self, /)\n--\n\nGet the value of the semaphore."},
	{MlName: "_is_zero", MlMeth: methNoargs(multiprocessingSemlock_is_zero), MlFlags: METH_NOARGS, MlDoc: "_is_zero($self, /)\n--\n\nReturn whether semaphore has value zero."},
	{MlName: "_rebuild", MlMeth: methFastcall(multiprocessingSemlock_rebuild), MlFlags: METH_FASTCALL | METH_CLASS, MlDoc: "_rebuild($type, handle, kind, maxvalue, name, /)\n--\n\n"},
	{MlName: "_after_fork", MlMeth: methNoargs(multiprocessingSemlock_after_fork), MlFlags: METH_NOARGS, MlDoc: "_after_fork($self, /)\n--\n\nRezero the net acquisition count after fork()."},
}

func multiprocessingIntMember(name string, field func(*SemLockObject) *int) PyMemberDef {
	return readonlyMember(PyMemberDef{
		Name:     name,
		EmptyDoc: true,
		Get: func(ts *ThreadState, obj Value) Value {
			return PyLong_FromLong(int64(*field(castSemLock(obj.O))))
		},
	})
}

var multiprocessingSemlock_members = []PyMemberDef{
	readonlyMember(PyMemberDef{
		Name:     "handle",
		EmptyDoc: true,
		Get: func(ts *ThreadState, obj Value) Value {
			return PyLong_FromLong(int64(castSemLock(obj.O).handle))
		},
	}),
	multiprocessingIntMember("kind", func(o *SemLockObject) *int { return &o.kind }),
	multiprocessingIntMember("maxvalue", func(o *SemLockObject) *int { return &o.maxvalue }),
	readonlyMember(objectMember("name", func(o *SemLockObject) *Value { return &o.name }, "")),
}

func init() {
	multiprocessingSemlock_members[3].EmptyDoc = true
}

// multiprocessingSemLockType is _PyMp_SemLockType_spec.
var multiprocessingSemLockType = TypeObject{
	TpName:      "_multiprocessing.SemLock",
	specSlots:   true,
	TpBasicsize: 56, // sizeof(SemLockObject)
	TpGetattro:  PyObject_GenericGetAttr,
	TpSetattro:  PyObject_GenericSetAttr,
	TpMethods:   multiprocessingSemlock_methods,
	TpMembers:   multiprocessingSemlock_members,
	TpNew:       multiprocessingSemlock_new,
	TpDoc:       "Semaphore/Mutex type",
	TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
		Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
	layout: layoutOf[SemLockObject](0),
}

func init() {
	registerStaticType(&multiprocessingSemLockType)
	registerStaticTypeInit(multiprocessing_init_type_dict)
}

// multiprocessing_init_type_dict adds SEM_VALUE_MAX to the dict of SemLock,
// which _multiprocessing_exec does in C. orochi: the type is static and the
// interpreters copy its dict, which is filled in once, when the static
// types are ready.
func multiprocessing_init_type_dict(ts *ThreadState) int {
	return PyDict_SetItemString(ts, _PyType_GetDict(ts, &multiprocessingSemLockType).value(),
		"SEM_VALUE_MAX", PyLong_FromLong(int64(multiprocessingSEM_VALUE_MAX)))
}
