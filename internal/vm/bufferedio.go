//go:build darwin || linux

// Translates Modules/_io/bufferedio.c of CPython 3.15.3, with the argument
// parsing of Modules/_io/clinic/bufferedio.c.h before each function it
// parses for: _io._BufferedIOBase, BufferedReader, BufferedWriter,
// BufferedRWPair and BufferedRandom, and _PyIO_trap_eintr.
//
// orochi: how this differs from CPython:
//   - The types are static types (see iomodule.go's header).
//   - The lock of a buffered object (C's PyThread_type_lock) is a
//     bufferedLock, a PyMutex (lock.go): the locks of
//     Python/thread_pthread.h (PyThread_allocate_lock,
//     PyThread_acquire_lock, PyThread_acquire_lock_timed,
//     PyThread_release_lock, PyThread_free_lock) are not translated, so
//     bufferedAllocateLock, bufferedAcquireLock, bufferedAcquireLockTimed
//     and bufferedReleaseLock do what bufferedio.c asks of them. As C's
//     do, they keep the thread state attached while they wait:
//     _enter_buffered_busy detaches it around its wait
//     (Py_BEGIN_ALLOW_THREADS). PyThread_get_thread_ident takes the
//     thread state of the caller, as there is no current one.
//   - buffered_clear, buffered_dealloc, buffered_traverse,
//     bufferedrwpair_traverse, bufferedrwpair_clear and
//     bufferedrwpair_dealloc are left out, and with buffered_dealloc its
//     call of _PyIOBase_finalize: there is no reference counting or
//     deallocation (Go's collector frees objects). The call of
//     _PyIOBase_finalize is iobase_finalize, tp_finalize, which
//     finalize.go calls when Go finds the object unreachable and when the
//     interpreter exits, so a buffered object that is dropped while open
//     is flushed and closed at the next collection, not at once.
//   - The buffer is a []byte (nil for C's NULL) and C's pointers into it
//     are indexes. PyMem_Malloc of the buffer fails (MemoryError) past the
//     bound of orochi's allocations (allocTooLarge), as C's malloc fails.
//   - Where C makes a bytes object of n bytes that it fills and then
//     shrinks (PyBytes_FromStringAndSize(NULL, n) and _PyBytes_Resize),
//     the bytes are filled in a []byte (bufferedNewBytes) of which
//     bytesFromSlice makes the bytes object at the end: bytes objects are
//     immutable Go strings.
//   - C's errno is ts.errno.
//   - The macros CHECK_INITIALIZED and CHECK_CLOSED are
//     buffered_CHECK_INITIALIZED and buffered_CHECK_CLOSED (textio.c,
//     stringio.c and bytesio.c have macros of those names); they return
//     false where C's return from the caller. CHECK_INITIALIZED_INT is
//     buffered_CHECK_INITIALIZED too.

package vm

import (
	"bytes"
	"runtime"
	"sync"
	"unsafe"
)

/*
   An implementation of Buffered I/O as defined by PEP 3116 - "New I/O"

   Classes defined here: BufferedIOBase, BufferedReader, BufferedWriter,
   BufferedRandom.

   Written by Amaury Forgeot d'Arc and Antoine Pitrou
*/

/*[clinic input]
module _io
class _io._BufferedIOBase "PyObject *" "clinic_state()->PyBufferedIOBase_Type"
class _io._Buffered "buffered *" "clinic_state()->PyBufferedIOBase_Type"
class _io.BufferedReader "buffered *" "clinic_state()->PyBufferedReader_Type"
class _io.BufferedWriter "buffered *" "clinic_state()->PyBufferedWriter_Type"
class _io.BufferedRWPair "rwpair *" "clinic_state()->PyBufferedRWPair_Type"
class _io.BufferedRandom "buffered *" "clinic_state()->PyBufferedRandom_Type"
[clinic start generated code]*/

/*
 * BufferedIOBase class, inherits from IOBase.
 */

func _bufferediobase_readinto_generic(ts *ThreadState, self Value, buffer *Py_buffer, readinto1 bool) Value {
	var len int
	var data Value

	attr := _Py_ID.read.value()
	if readinto1 {
		attr = _Py_ID.read1.value()
	}
	// orochi: C's format "n" of _PyObject_CallMethod: one Py_ssize_t.
	data = PyObject_CallMethodObjArgs(ts, self, attr, PyLong_FromSsize_t(buffer.Len))
	if data.IsNULL() {
		return NULL
	}

	if !PyBytes_Check(data) {
		PyErr_SetString(ts, PyExc_TypeError, "read() should return bytes")
		return NULL
	}

	len = PyBytes_GET_SIZE(data)
	if len > buffer.Len {
		PyErr_Format(ts, PyExc_ValueError,
			"read() returned too much data: "+
				"%zd bytes requested, %zd returned",
			buffer.Len, len)
		return NULL
	}
	copy(buffer.Buf[:len], PyBytes_AS_STRING(data))

	return PyLong_FromSsize_t(len)
}

/*[clinic input]
@critical_section
_io._BufferedIOBase.readinto
    buffer: Py_buffer(accept={rwbuffer})
    /
[clinic start generated code]*/

func _io__BufferedIOBase_readinto(ts *ThreadState, self, arg Value) Value {
	var return_value Value
	var buffer Py_buffer

	if PyObject_GetBuffer(ts, arg, &buffer, PyBUF_WRITABLE) < 0 {
		_PyArg_BadArgument(ts, "readinto", "argument", "read-write bytes-like object", arg)
		goto exit
	}
	return_value = _io__BufferedIOBase_readinto_impl(ts, self, &buffer)

exit:
	/* Cleanup for buffer */
	if !buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &buffer)
	}

	return return_value
}

func _io__BufferedIOBase_readinto_impl(ts *ThreadState, self Value, buffer *Py_buffer) Value {
	return _bufferediobase_readinto_generic(ts, self, buffer, false)
}

/*[clinic input]
@critical_section
_io._BufferedIOBase.readinto1
    buffer: Py_buffer(accept={rwbuffer})
    /
[clinic start generated code]*/

func _io__BufferedIOBase_readinto1(ts *ThreadState, self, arg Value) Value {
	var return_value Value
	var buffer Py_buffer

	if PyObject_GetBuffer(ts, arg, &buffer, PyBUF_WRITABLE) < 0 {
		_PyArg_BadArgument(ts, "readinto1", "argument", "read-write bytes-like object", arg)
		goto exit
	}
	return_value = _io__BufferedIOBase_readinto1_impl(ts, self, &buffer)

exit:
	/* Cleanup for buffer */
	if !buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &buffer)
	}

	return return_value
}

func _io__BufferedIOBase_readinto1_impl(ts *ThreadState, self Value, buffer *Py_buffer) Value {
	return _bufferediobase_readinto_generic(ts, self, buffer, true)
}

func bufferediobase_unsupported(ts *ThreadState, state *_PyIO_State, message string) Value {
	PyErr_SetString(ts, asType(state.unsupportedOperation), message)
	return NULL
}

/*[clinic input]
_io._BufferedIOBase.detach

    cls: defining_class
    /

Disconnect this buffer from its underlying raw stream and return it.

After the raw stream has been detached, the buffer is in an unusable
state.
[clinic start generated code]*/

func _io__BufferedIOBase_detach(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	if nargs != 0 || (kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "detach() takes no arguments")
		return NULL
	}
	return _io__BufferedIOBase_detach_impl(ts, self, cls)
}

func _io__BufferedIOBase_detach_impl(ts *ThreadState, self Value, cls *TypeObject) Value {
	state := get_io_state_by_cls(ts, cls)
	return bufferediobase_unsupported(ts, state, "detach")
}

/*[clinic input]
_io._BufferedIOBase.read

    cls: defining_class
    size: int(unused=True) = -1
    /

Read and return up to n bytes.

If the size argument is omitted, None, or negative, read and
return all data until EOF.

If the size argument is positive, and the underlying raw stream is
not 'interactive', multiple raw reads may be issued to satisfy
the byte count (unless EOF is reached first).
However, for interactive raw streams (as well as sockets and pipes),
at most one raw read will be issued, and a short result does not
imply that EOF is imminent.

Return an empty bytes object on EOF.

Return None if the underlying raw stream was open in non-blocking
mode and no data is available at the moment.
[clinic start generated code]*/

var _io__BufferedIOBase_read_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "read",
}

func _io__BufferedIOBase_read(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	size := -1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io__BufferedIOBase_read_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional_posonly
	}
	size = PyLong_AsInt(ts, args[0])
	if size == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional_posonly:
	return _io__BufferedIOBase_read_impl(ts, self, cls, size)
}

func _io__BufferedIOBase_read_impl(ts *ThreadState, self Value, cls *TypeObject, size int) Value {
	state := get_io_state_by_cls(ts, cls)
	return bufferediobase_unsupported(ts, state, "read")
}

/*[clinic input]
_io._BufferedIOBase.read1

    cls: defining_class
    size: int(unused=True) = -1
    /

Read and return up to size bytes, with at most one read() call to the underlying raw stream.

Return an empty bytes object on EOF.
A short result does not imply that EOF is imminent.
[clinic start generated code]*/

var _io__BufferedIOBase_read1_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "read1",
}

func _io__BufferedIOBase_read1(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	size := -1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io__BufferedIOBase_read1_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional_posonly
	}
	size = PyLong_AsInt(ts, args[0])
	if size == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional_posonly:
	return _io__BufferedIOBase_read1_impl(ts, self, cls, size)
}

func _io__BufferedIOBase_read1_impl(ts *ThreadState, self Value, cls *TypeObject, size int) Value {
	state := get_io_state_by_cls(ts, cls)
	return bufferediobase_unsupported(ts, state, "read1")
}

/*[clinic input]
_io._BufferedIOBase.write

    cls: defining_class
    b: object(unused=True)
    /

Write buffer b to the IO stream.

Return the number of bytes written, which is always
the length of b in bytes.

Raise BlockingIOError if the buffer is full and the
underlying raw stream cannot accept more data at the moment.
[clinic start generated code]*/

var _io__BufferedIOBase_write_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "write",
}

func _io__BufferedIOBase_write(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var b Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io__BufferedIOBase_write_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	b = args[0]
	return _io__BufferedIOBase_write_impl(ts, self, cls, b)
}

func _io__BufferedIOBase_write_impl(ts *ThreadState, self Value, cls *TypeObject, b Value) Value {
	state := get_io_state_by_cls(ts, cls)
	return bufferediobase_unsupported(ts, state, "write")
}

// buffered is an instance of BufferedReader, BufferedWriter or
// BufferedRandom.
type buffered struct {
	Object

	raw        Value
	ok         int /* Initialized? */
	detached   int
	readable   int
	writable   int
	finalizing bool // C's char, a bool here for the Py_T_BOOL member _finalizing
	// orochi: leaked is set when a readinto() of the raw stream has kept
	// something that can write to memory of which a bytes object is to be made
	// (bufferedReadBytes).
	leaked bool

	/* True if this is a vanilla Buffered object (rather than a user derived
	   class) *and* the raw stream is a vanilla FileIO object. */
	fastClosedChecks int

	/* Absolute position inside the raw stream (-1 if unknown). */
	absPos Py_off_t

	/* A static buffer of size `buffer_size` */
	// orochi: hasBuffer is C's buffer != NULL, and bufferMem holds the
	// bytes, which bufferData allocates at their first use (see there).
	hasBuffer bool
	bufferMem []byte
	/* Current logical position in the buffer. */
	pos Py_off_t
	/* Position of the raw stream in the buffer. */
	rawPos Py_off_t

	/* Just after the last buffered byte in the buffer, or -1 if the buffer
	   isn't ready for reading. */
	readEnd Py_off_t

	/* Just after the last byte actually written */
	writePos Py_off_t
	/* Just after the last byte waiting to be written, or -1 if the buffer
	   isn't ready for writing. */
	writeEnd Py_off_t

	lock  *bufferedLock
	owner uint64 // C's volatile unsigned long owner
	// hostCall is that of the thread state when it took the lock (thread_unwind).
	hostCall uint32
	// greenlet is the one that has the lock, if the thread uses greenlets.
	greenlet *greenletState

	bufferSize int
	bufferMask int

	dict        *DictObject
	weakreflist *weakrefList

	// orochi: holders is what the search for dropped objects over the file
	// remembers (dropped.go).
	holders holderMark
}

func buffered_CAST(op Value) *buffered { return cast[buffered](op.O) }

// rawFile is 1 when the raw stream is a FileIO, whose methods run no Python
// code of their own, and 0 otherwise (ThreadState.rawFile).
func (self *buffered) rawFile() int {
	if self.raw.O != nil && self.raw.O.ObType == &PyFileIO_Type {
		return 1
	}
	return 0
}

// plainRaw returns the raw stream if it is a FileIO and the program has not
// set an attribute name of it, and else nil. The method of that name is then the
// function of FileIO, which needs no memoryview and leaves the program none of
// memory that is used again. The caller asks once for each call of the method: the
// keys of the raw stream's dict can be objects of the program that compare
// otherwise the next time. It returns -1 for an exception of such a key.
func (self *buffered) plainRaw(ts *ThreadState, name Value) (raw *fileio, err int) {
	if self.rawFile() == 0 {
		return nil, 0
	}
	raw = cast[fileio](self.raw.O)
	if raw.dict != nil {
		if set := PyDict_Contains(ts, valueOf(raw.dict), name); set != 0 {
			return nil, min(set, 0)
		}
	}
	return raw, 0
}

/*
   Implementation notes:

   * BufferedReader, BufferedWriter and BufferedRandom try to share most
     methods (this is helped by the members `readable` and `writable`, which
     are initialized in the respective constructors)
   * They also share a single buffer for reading and writing. This enables
     interleaved reads and writes without flushing. It also makes the logic
     a bit trickier to get right.
   * The absolute position of the raw stream is cached, if possible, in the
     `abs_pos` member. It must be updated every time an operation is done
     on the raw stream. If not sure, it can be reinitialized by calling
     _buffered_raw_tell(), which queries the raw stream (_buffered_raw_seek()
     also does it). To read it, use RAW_TELL().
   * Three helpers, _bufferedreader_raw_read, _bufferedwriter_raw_write and
     _bufferedwriter_flush_unlocked do a lot of useful housekeeping.

   NOTE: we should try to maintain block alignment of reads and writes to the
   raw stream (according to the buffer size), but for now it is only done
   in read() and friends.

*/

// bufferedLock is the lock of a buffered object, C's PyThread_type_lock: a
// lock that is not recursive and that any thread may release. orochi: a
// PyMutex (see the header).
type bufferedLock struct{ mu PyMutex }

// bufferedAllocateLock is PyThread_allocate_lock: a new lock, unlocked.
func bufferedAllocateLock() *bufferedLock { return &bufferedLock{} }

// bufferedAcquireLockTimed is PyThread_acquire_lock_timed(lock,
// microseconds, 0): it takes lock, waiting for it at most microseconds
// (forever when microseconds is negative), and returns PY_LOCK_ACQUIRED,
// or PY_LOCK_FAILURE when the time ran out. It waits with the thread state
// of the caller attached, as C's does.
func bufferedAcquireLockTimed(lock *bufferedLock, microseconds int64) PyLockStatus {
	var timeout PyTime_t // relative timeout
	if microseconds >= 0 {
		// bpo-41710: PyThread_acquire_lock_timed() cannot report timeout
		// overflow to the caller, so clamp the timeout to
		// [PyTime_MIN, PyTime_MAX].
		timeout = _PyTime_FromMicrosecondsClamp(microseconds)
	} else {
		timeout = -1
	}
	return _PyMutex_LockTimed(nil, &lock.mu, timeout, _Py_LOCK_DONT_DETACH)
}

// bufferedAcquireLock is PyThread_acquire_lock(lock, waitflag): it takes
// lock, waiting for it when waitflag is not 0, and returns 1, or 0 when
// waitflag is 0 and the lock is held.
func bufferedAcquireLock(lock *bufferedLock, waitflag int) int {
	var microseconds int64
	if waitflag != 0 {
		microseconds = -1
	}
	return int(bufferedAcquireLockTimed(lock, microseconds))
}

// bufferedReleaseLock is PyThread_release_lock.
func bufferedReleaseLock(lock *bufferedLock) { PyMutex_Unlock(&lock.mu) }

/* These macros protect the buffered object against concurrent operations. */

func _enter_buffered_busy(ts *ThreadState, self *buffered) int {
	var relax_locking bool
	var st PyLockStatus
	if self.owner == PyThread_get_thread_ident(ts) {
		PyErr_Format(ts, PyExc_RuntimeError,
			"reentrant call inside %R", valueOf(self))
		return 0
	}
	interp := ts.interp
	relax_locking = _Py_IsInterpreterFinalizing(interp)
	if ts.cancel != nil || interp.config.Embedded != 0 {
		// orochi: a thread that holds the lock for good, in a read that
		// never returns, does not keep the thread of a Run whose context is
		// done (cancel.go). In the process of a host, the end of the grace
		// period below is no fatal error, which would end the process.
		timeout := PyTime_t(-1)
		if relax_locking {
			timeout = 1e9
		}
		st = _PyMutex_LockTimed(ts, &self.lock.mu, timeout, _PY_LOCK_DETACH|_PY_LOCK_CANCEL)
		if st == PY_LOCK_FAILURE {
			PyErr_SetString(ts, PyExc_RuntimeError, "could not acquire lock for a buffered file "+
				"at interpreter shutdown, possibly due to daemon threads")
		}
		if st != PY_LOCK_ACQUIRED {
			return 0
		}
		return 1
	}
	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	if !relax_locking {
		st = PyLockStatus(bufferedAcquireLock(self.lock, 1))
	} else {
		/* When finalizing, we don't want a deadlock to happen with daemon
		 * threads abruptly shut down while they owned the lock.
		 * Therefore, only wait for a grace period (1 s.).
		 * Note that non-daemon threads have already exited here, so this
		 * shouldn't affect carefully written threaded I/O code.
		 */
		st = bufferedAcquireLockTimed(self.lock, 1e6)
	}
	PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	if relax_locking && st != PY_LOCK_ACQUIRED {
		ascii := PyObject_ASCII(ts, valueOf(self))
		s := "<ascii(self) failed>"
		if !ascii.IsNULL() {
			s = PyUnicode_AsUTF8(asStr(ascii))
		}
		// _Py_FatalErrorFormat(__func__, ...)
		Py_FatalError("_enter_buffered_busy: could not acquire lock for " + s +
			" at interpreter shutdown, possibly due to daemon threads")
	}
	return 1
}

// bufferedEnter is C's ENTER_BUFFERED.
func bufferedEnter(ts *ThreadState, self *buffered) bool {
	if bufferedAcquireLock(self.lock, 0) == 0 && _enter_buffered_busy(ts, self) == 0 {
		return false
	}
	self.owner, self.hostCall = PyThread_get_thread_ident(ts), ts.hostCall
	if ts.greenlets != nil {
		self.greenlet = ts.greenlets.running()
	}
	return true
}

// bufferedEnterInitialized takes the lock of self for an operation on its raw
// stream. orochi: C has checked before that self is initialized, but a
// detach() can come between that check and the lock, in another thread or in
// the "closed" property of the raw stream; the operation then crashes with
// the raw stream that is NULL. So this checks again, with the lock held.
func bufferedEnterInitialized(ts *ThreadState, self *buffered) bool {
	if !bufferedEnter(ts, self) {
		return false
	}
	if self.ok <= 0 {
		return bufferedEnterFailed(ts, self)
	}
	return true
}

// ENTER_BUFFERED is bufferedEnterInitialized for an operation that uses the
// buffer, which a close() frees. In C such an operation, when the close() of
// another thread comes before it, gets the ValueError of its raw stream,
// which it asks to read into NULL.
func ENTER_BUFFERED(ts *ThreadState, self *buffered) bool {
	if !bufferedEnter(ts, self) {
		return false
	}
	if self.ok <= 0 || !self.hasBuffer {
		return bufferedEnterFailed(ts, self)
	}
	return true
}

// bufferedEnterFailed releases the lock of self, which has no raw stream or
// no buffer, and raises the ValueError for it.
func bufferedEnterFailed(ts *ThreadState, self *buffered) bool {
	LEAVE_BUFFERED(self)
	if buffered_CHECK_INITIALIZED(ts, self) {
		PyErr_SetString(ts, PyExc_ValueError, "I/O operation on closed file.")
	}
	return false
}

func LEAVE_BUFFERED(self *buffered) {
	self.owner = 0
	if self.greenlet != nil {
		self.greenlet = nil
	}
	bufferedReleaseLock(self.lock)
}

// buffered_CHECK_INITIALIZED is C's CHECK_INITIALIZED and
// CHECK_INITIALIZED_INT.
func buffered_CHECK_INITIALIZED(ts *ThreadState, self *buffered) bool {
	if self.ok <= 0 {
		if self.detached != 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"raw stream has been detached")
		} else {
			PyErr_SetString(ts, PyExc_ValueError,
				"I/O operation on uninitialized object")
		}
		return false
	}
	return true
}

// readAhead returns n bytes of the buffer from the position, which READAHEAD
// says are there.
func (self *buffered) readAhead(n int) []byte {
	if n == 0 {
		// The position can lie outside of the buffer when it holds nothing.
		return nil
	}
	return self.bufferData()[self.pos : self.pos+Py_off_t(n)]
}

// bufferData is C's self->buffer up to the last byte that the buffer holds,
// or longer. CPython allocates bufferSize bytes in _buffered_init with
// PyMem_Malloc, whose pages the OS commits only once they are touched; Go
// clears a whole allocation and counts it at once, so each small file would
// cost its DEFAULT_BUFFER_SIZE. Here bufferRoom allocates what is needed.
// orochi: every access of the bytes goes through one of the two, with the
// lock of self held, or (as in C) from a fast path that runs only when the
// buffer holds data. It is nil when the buffer does not exist (C's NULL),
// after a close or a failed init, and when it has never held data.
func (self *buffered) bufferData() []byte { return self.bufferMem }

// firstBufferRoom is the least memory of a buffer that holds data.
const firstBufferRoom = 512

// bufferRoom returns the bytes of the buffer, at least the first n of its
// bufferSize, with what it holds: twice as many as before when it has to grow,
// and all of them from a quarter on.
func (self *buffered) bufferRoom(n int) []byte {
	if n > len(self.bufferMem) && self.hasBuffer {
		size := max(n, 2*len(self.bufferMem), firstBufferRoom)
		if size > self.bufferSize/4 {
			size = self.bufferSize
		}
		mem := make([]byte, size)
		copy(mem, self.bufferMem)
		self.bufferMem = mem
	}
	return self.bufferMem
}

// buffered_check_initialized is C's buffered_check_initialized: 0, or -1
// with an exception set.
func buffered_check_initialized(ts *ThreadState, self *buffered) int {
	if self.ok > 0 {
		return 0
	}
	if self.detached != 0 {
		PyErr_SetString(ts, PyExc_ValueError, "raw stream has been detached")
	} else {
		PyErr_SetString(ts, PyExc_ValueError,
			"I/O operation on uninitialized object")
	}
	return -1
}

func IS_CLOSED(ts *ThreadState, self *buffered) int {
	if !self.hasBuffer {
		return 1
	}
	if self.fastClosedChecks != 0 {
		return _PyFileIO_closed(self.raw)
	}
	return buffered_closed(ts, self)
}

// buffered_CHECK_CLOSED is C's CHECK_CLOSED.
func buffered_CHECK_CLOSED(ts *ThreadState, self *buffered, error_msg string) bool {
	// orochi: the finalizer of a dropped file, which a read runs, may have
	// detached self since the caller's CHECK_INITIALIZED.
	if self.ok <= 0 {
		return buffered_CHECK_INITIALIZED(ts, self)
	}
	closed := IS_CLOSED(ts, self)
	if closed < 0 {
		return false
	}
	// orochi: the "closed" property of the raw stream may have detached it,
	// where C crashes.
	if self.ok <= 0 {
		return buffered_CHECK_INITIALIZED(ts, self)
	}
	if closed != 0 && int(READAHEAD(self)) == 0 {
		PyErr_SetString(ts, PyExc_ValueError, error_msg)
		return false
	}
	return true
}

func VALID_READ_BUFFER(self *buffered) bool {
	return self.readable != 0 && self.readEnd != -1
}

func VALID_WRITE_BUFFER(self *buffered) bool {
	return self.writable != 0 && self.writeEnd != -1
}

func ADJUST_POSITION(self *buffered, _new_pos Py_off_t) {
	self.pos = _new_pos
	if VALID_READ_BUFFER(self) && self.readEnd < self.pos {
		self.readEnd = self.pos
	}
}

func READAHEAD(self *buffered) Py_off_t {
	if self.readable != 0 && VALID_READ_BUFFER(self) {
		return self.readEnd - self.pos
	}
	return 0
}

func RAW_OFFSET(self *buffered) Py_off_t {
	if (VALID_READ_BUFFER(self) || VALID_WRITE_BUFFER(self)) && self.rawPos >= 0 {
		return self.rawPos - self.pos
	}
	return 0
}

func RAW_TELL(ts *ThreadState, self *buffered) Py_off_t {
	if self.absPos != -1 {
		return self.absPos
	}
	return _buffered_raw_tell(ts, self)
}

func MINUS_LAST_BLOCK(self *buffered, size int) int {
	if self.bufferMask != 0 {
		return size &^ self.bufferMask
	}
	return self.bufferSize * (size / self.bufferSize)
}

/*[clinic input]
@critical_section
_io._Buffered.__sizeof__
[clinic start generated code]*/

func _io__Buffered___sizeof__(ts *ThreadState, self Value) Value {
	return _io__Buffered___sizeof___impl(ts, buffered_CAST(self))
}

func _io__Buffered___sizeof___impl(ts *ThreadState, self *buffered) Value {
	res := uint(self.ObType.TpBasicsize) // _PyObject_SIZE(Py_TYPE(self))
	// orochi: C counts the buffer whenever it exists, allocated or not
	// yet (see bufferData).
	if self.hasBuffer {
		res += uint(self.bufferSize)
	}
	return PyLong_FromSize_t(res)
}

/* Because this can call arbitrary code, it shouldn't be called when
   the refcount is 0 (that is, not directly from tp_dealloc unless
   the refcount has been temporarily re-incremented). */
/*[clinic input]
_io._Buffered._dealloc_warn

    source: object
    /

[clinic start generated code]*/

func _io__Buffered__dealloc_warn(ts *ThreadState, self, source Value) Value {
	return _io__Buffered__dealloc_warn_impl(ts, buffered_CAST(self), source)
}

func _io__Buffered__dealloc_warn_impl(ts *ThreadState, self *buffered, source Value) Value {
	if self.ok != 0 && !self.raw.IsNULL() {
		r := PyObject_CallMethodOneArg(ts, self.raw, _Py_ID._dealloc_warn.value(), source)
		if r.IsNULL() {
			PyErr_Clear(ts)
		}
	}
	return Py_None
}

/*
 * _BufferedIOMixin methods
 * This is not a class, just a collection of methods that will be reused
 * by BufferedReader and BufferedWriter
 */

/* Flush and close */
/*[clinic input]
@critical_section
_io._Buffered.flush as _io__Buffered_simple_flush
[clinic start generated code]*/

func _io__Buffered_simple_flush(ts *ThreadState, self Value) Value {
	return _io__Buffered_simple_flush_impl(ts, buffered_CAST(self))
}

func _io__Buffered_simple_flush_impl(ts *ThreadState, self *buffered) Value {
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	return PyObject_CallMethodNoArgs(ts, self.raw, _Py_ID.flush.value())
}

func buffered_closed(ts *ThreadState, self *buffered) int {
	var closed int
	var res Value
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return -1
	}
	res = held_getattr(ts, self.raw, _Py_ID.closed.value())
	if res.IsNULL() {
		return -1
	}
	closed = PyObject_IsTrue(ts, res)
	return closed
}

/*[clinic input]
@critical_section
@getter
_io._Buffered.closed
[clinic start generated code]*/

func _io__Buffered_closed_get(ts *ThreadState, self Value, context any) Value {
	return _io__Buffered_closed_get_impl(ts, buffered_CAST(self))
}

func _io__Buffered_closed_get_impl(ts *ThreadState, self *buffered) Value {
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	return held_getattr(ts, self.raw, _Py_ID.closed.value())
}

/*[clinic input]
@critical_section
_io._Buffered.close
[clinic start generated code]*/

func _io__Buffered_close(ts *ThreadState, self Value) Value {
	return _io__Buffered_close_impl(ts, buffered_CAST(self))
}

func _io__Buffered_close_impl(ts *ThreadState, self *buffered) Value {
	var rawFile int
	var res Value
	var r int
	var exc Value

	settleBeforeClose(ts, self) // orochi: dropped_files.go
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !bufferedEnterInitialized(ts, self) {
		return NULL
	}

	/* gh-138720: Use IS_CLOSED to match flush CHECK_CLOSED. */
	r = IS_CLOSED(ts, self)
	if r < 0 {
		goto end
	}
	if r > 0 {
		res = Py_None
		goto end
	}

	if self.finalizing {
		r := _io__Buffered__dealloc_warn_impl(ts, self, valueOf(self))
		if r.IsNULL() {
			PyErr_Clear(ts)
		}
	}
	/* flush() will most probably re-take the lock, so drop it first */
	LEAVE_BUFFERED(self)
	r = _PyFile_Flush(ts, valueOf(self))
	if !bufferedEnter(ts, self) {
		return NULL
	}
	if r < 0 {
		exc = PyErr_GetRaisedException(ts)
	}
	/* flush() ran without the lock and may have detached raw. */
	if buffered_check_initialized(ts, self) < 0 {
		_PyErr_ChainExceptions1(ts, exc)
		goto end
	}

	rawFile = self.rawFile() // orochi: dropped.go
	ts.rawFile += rawFile
	res = PyObject_CallMethodNoArgs(ts, self.raw, _Py_ID.close.value())
	ts.rawFile -= rawFile

	if self.hasBuffer {
		self.hasBuffer = false
		self.bufferMem = nil // PyMem_Free
	}

	if !exc.IsNULL() {
		_PyErr_ChainExceptions1(ts, exc)
		res = NULL
	}

	self.readEnd = 0
	self.pos = 0

end:
	LEAVE_BUFFERED(self)
	if !res.IsNULL() {
		finalizerRelease(valueOf(self), iobase_finalize)
	}
	return res
}

/*[clinic input]
@critical_section
_io._Buffered.detach
[clinic start generated code]*/

func _io__Buffered_detach(ts *ThreadState, self Value) Value {
	return _io__Buffered_detach_impl(ts, buffered_CAST(self))
}

func _io__Buffered_detach_impl(ts *ThreadState, self *buffered) Value {
	var raw Value
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if _PyFile_Flush(ts, valueOf(self)) < 0 {
		return NULL
	}
	/* Operations on raw hold the lock, so a reentrant detach() raises
	   instead of clearing self->raw under them. */
	if !bufferedEnterInitialized(ts, self) {
		return NULL
	}
	/* flush() may have detached raw. */
	if buffered_check_initialized(ts, self) < 0 {
		LEAVE_BUFFERED(self)
		return NULL
	}
	raw = self.raw
	self.raw = NULL
	self.detached = 1
	self.ok = 0
	LEAVE_BUFFERED(self)
	return raw
}

/* Inquiries */

/*[clinic input]
@critical_section
_io._Buffered.seekable
[clinic start generated code]*/

func _io__Buffered_seekable(ts *ThreadState, self Value) Value {
	return _io__Buffered_seekable_impl(ts, buffered_CAST(self))
}

func _io__Buffered_seekable_impl(ts *ThreadState, self *buffered) Value {
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	return PyObject_CallMethodNoArgs(ts, self.raw, _Py_ID.seekable.value())
}

/*[clinic input]
@critical_section
_io._Buffered.readable
[clinic start generated code]*/

func _io__Buffered_readable(ts *ThreadState, self Value) Value {
	return _io__Buffered_readable_impl(ts, buffered_CAST(self))
}

func _io__Buffered_readable_impl(ts *ThreadState, self *buffered) Value {
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	return PyObject_CallMethodNoArgs(ts, self.raw, _Py_ID.readable.value())
}

/*[clinic input]
@critical_section
_io._Buffered.writable
[clinic start generated code]*/

func _io__Buffered_writable(ts *ThreadState, self Value) Value {
	return _io__Buffered_writable_impl(ts, buffered_CAST(self))
}

func _io__Buffered_writable_impl(ts *ThreadState, self *buffered) Value {
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	return PyObject_CallMethodNoArgs(ts, self.raw, _Py_ID.writable.value())
}

/*[clinic input]
@critical_section
@getter
_io._Buffered.name
[clinic start generated code]*/

func _io__Buffered_name_get(ts *ThreadState, self Value, context any) Value {
	return _io__Buffered_name_get_impl(ts, buffered_CAST(self))
}

func _io__Buffered_name_get_impl(ts *ThreadState, self *buffered) Value {
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	return held_getattr(ts, self.raw, _Py_ID.name.value())
}

/*[clinic input]
@critical_section
@getter
_io._Buffered.mode
[clinic start generated code]*/

func _io__Buffered_mode_get(ts *ThreadState, self Value, context any) Value {
	return _io__Buffered_mode_get_impl(ts, buffered_CAST(self))
}

func _io__Buffered_mode_get_impl(ts *ThreadState, self *buffered) Value {
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	return held_getattr(ts, self.raw, _Py_ID.mode.value())
}

/* Lower-level APIs */

/*[clinic input]
@critical_section
_io._Buffered.fileno
[clinic start generated code]*/

func _io__Buffered_fileno(ts *ThreadState, self Value) Value {
	return _io__Buffered_fileno_impl(ts, buffered_CAST(self))
}

func _io__Buffered_fileno_impl(ts *ThreadState, self *buffered) Value {
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	return PyObject_CallMethodNoArgs(ts, self.raw, _Py_ID.fileno.value())
}

/*[clinic input]
@critical_section
_io._Buffered.isatty
[clinic start generated code]*/

func _io__Buffered_isatty(ts *ThreadState, self Value) Value {
	return _io__Buffered_isatty_impl(ts, buffered_CAST(self))
}

func _io__Buffered_isatty_impl(ts *ThreadState, self *buffered) Value {
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	return PyObject_CallMethodNoArgs(ts, self.raw, _Py_ID.isatty.value())
}

/*
 * Helpers
 */

/* Sets the current error to BlockingIOError */
func _set_BlockingIOError(ts *ThreadState, msg string, written int) {
	var err Value
	PyErr_Clear(ts)
	// orochi: C's format "isn" of PyObject_CallFunction: an int (errno),
	// a str and a Py_ssize_t.
	err = PyObject_CallFunctionObjArgs(ts, typeValue(PyExc_BlockingIOError),
		PyLong_FromLong(int64(int32(ts.errno))), PyUnicode_FromString(msg), PyLong_FromSsize_t(written))
	if !err.IsNULL() {
		PyErr_SetObject(ts, PyExc_BlockingIOError, err)
	}
}

// Returns the address of the `written` member if a BlockingIOError was
// raised, NULL otherwise. The error is always re-raised.
func _buffered_check_blocking_error(ts *ThreadState) *int {
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() || !PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_BlockingIOError)) {
		PyErr_SetRaisedException(ts, exc)
		return nil
	}
	err := cast[PyOSErrorObject](exc.O)
	/* TODO: sanity check (err->written >= 0) */
	PyErr_SetRaisedException(ts, exc)
	return &err.written
}

// buffered_CheckSignals is PyErr_CheckSignals with the lock of a buffered file
// held. The finalizers that Go has queued wait for the end of the lock: they
// may need it, or what another thread has that waits for it (dropped.go).
func buffered_CheckSignals(ts *ThreadState) int {
	ts.rawFile++
	defer func() { ts.rawFile-- }()
	return PyErr_CheckSignals(ts)
}

func _buffered_raw_tell(ts *ThreadState, self *buffered) Py_off_t {
	var n Py_off_t
	var res Value
	rawFile := self.rawFile() // orochi: dropped.go
	ts.rawFile += rawFile
	res = PyObject_CallMethodNoArgs(ts, self.raw, _Py_ID.tell.value())
	ts.rawFile -= rawFile
	if res.IsNULL() {
		return -1
	}
	n = PyNumber_AsOff_t(ts, res, PyExc_ValueError)
	if n < 0 {
		if PyErr_Occurred(ts) == nil {
			PyErr_Format(ts, PyExc_OSError,
				"Raw stream returned invalid position %"+PY_PRIdOFF,
				n)
		}
		return -1
	}
	self.absPos = n
	return n
}

func _buffered_raw_seek(ts *ThreadState, self *buffered, target Py_off_t, whence int) Py_off_t {
	var res, posobj, whenceobj Value
	var n Py_off_t

	posobj = PyLong_FromOff_t(target)
	whenceobj = PyLong_FromLong(int64(whence))
	rawFile := self.rawFile() // orochi: dropped.go
	ts.rawFile += rawFile
	res = PyObject_CallMethodObjArgs(ts, self.raw, _Py_ID.seek.value(),
		posobj, whenceobj)
	ts.rawFile -= rawFile
	if res.IsNULL() {
		return -1
	}
	n = PyNumber_AsOff_t(ts, res, PyExc_ValueError)
	if n < 0 {
		if PyErr_Occurred(ts) == nil {
			PyErr_Format(ts, PyExc_OSError,
				"Raw stream returned invalid position %"+PY_PRIdOFF,
				n)
		}
		return -1
	}
	self.absPos = n
	return n
}

// bufferedEnterInit takes the lock of self for an __init__, which releases it
// with LEAVE_BUFFERED. It returns false with an exception set when it is
// called inside an operation of self in the same thread.
//
// orochi: C's _buffered_init frees the lock of an earlier __init__ and
// allocates another one, without looking whether an operation holds it, which
// a method of the raw stream or another thread can cause. That operation then
// goes on with a buffer of another size, and aborts the process when it
// releases a lock that nobody holds; a thread that waits for the old lock
// never wakes up. Here an object keeps its lock for good, and __init__ is an
// operation like the others: it waits for the operation of another thread and
// raises the RuntimeError of a reentrant call in its own.
func bufferedEnterInit(ts *ThreadState, self *buffered) bool {
	if self.lock == nil {
		self.lock = bufferedAllocateLock()
	}
	return bufferedEnter(ts, self)
}

func _buffered_init(ts *ThreadState, self *buffered) int {
	var n int
	if self.bufferSize <= 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"buffer size must be strictly positive")
		return -1
	}
	// The buffer of an earlier __init__ goes (C's PyMem_Free), and
	// bufferData allocates the new one at its first use.
	self.bufferMem = nil
	// orochi: PyMem_Malloc fails past the bound of orochi's allocations
	// (see allocTooLarge), where C's malloc fails.
	if allocTooLarge(self.bufferSize) {
		self.hasBuffer = false
		PyErr_NoMemory(ts)
		return -1
	}
	self.hasBuffer = true
	// The object that opens the file for itself is a little older (dropped.go).
	near := ts.interp.fin.nearHolders(nearOld)
	self.holders = holderMark{seq: near, near: near}
	// The lock of the object: see bufferedEnterInit.
	/* Find out whether buffer_size is a power of 2 */
	/* XXX is this optimization useful? */
	for n = self.bufferSize - 1; n&1 != 0; n >>= 1 {
	}
	if n == 0 {
		self.bufferMask = self.bufferSize - 1
	} else {
		self.bufferMask = 0
	}
	if _buffered_raw_tell(ts, self) == -1 {
		PyErr_Clear(ts)
	}
	return 0
}

// Return 1 if an OSError with errno == EINTR is set (and then
// clears the error indicator), 0 otherwise.
// Should only be called when PyErr_Occurred() is true.
func _PyIO_trap_eintr(ts *ThreadState) int {
	if !PyErr_ExceptionMatches(ts, PyExc_OSError) {
		return 0
	}
	exc := PyErr_GetRaisedException(ts)
	env_err := cast[PyOSErrorObject](exc.O)
	if !env_err.myerrno.IsNULL() {
		// orochi: C's PyLong_AsLongAndOverflow calls __index__ for an
		// object that is not an int; orochi's takes an int, so that is
		// done first here. The long becomes C's int.
		var myerrno int
		v := env_err.myerrno
		if !PyLong_Check(v) {
			v = _PyNumber_Index(ts, v)
		}
		if v.IsNULL() {
			myerrno = -1
		} else {
			l, _ := PyLong_AsLongAndOverflow(v)
			myerrno = int(int32(l))
		}
		PyErr_Clear(ts)
		if myerrno == EINTR {
			return 1
		}
	}
	/* This silences any error set by PyObject_RichCompareBool() */
	PyErr_SetRaisedException(ts, exc)
	return 0
}

/*
 * Shared methods and wrappers
 */

func buffered_flush_and_rewind_unlocked(ts *ThreadState, self *buffered) Value {
	var res Value

	res = _bufferedwriter_flush_unlocked(ts, self)
	if res.IsNULL() {
		return NULL
	}

	if self.readable != 0 {
		/* Rewind the raw stream so that its position corresponds to
		   the current logical position. */
		var n Py_off_t
		n = _buffered_raw_seek(ts, self, -RAW_OFFSET(self), 1)
		_bufferedreader_reset_buf(self)
		if n == -1 {
			return NULL
		}
	}
	return Py_None
}

/*[clinic input]
@critical_section
_io._Buffered.flush
[clinic start generated code]*/

func _io__Buffered_flush(ts *ThreadState, self Value) Value {
	return _io__Buffered_flush_impl(ts, buffered_CAST(self))
}

func _io__Buffered_flush_impl(ts *ThreadState, self *buffered) Value {
	var res Value

	settleHolders(ts, self) // orochi: dropped_files.go
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !buffered_CHECK_CLOSED(ts, self, "flush of closed file") {
		return NULL
	}

	if !ENTER_BUFFERED(ts, self) {
		return NULL
	}
	res = buffered_flush_and_rewind_unlocked(ts, self)
	LEAVE_BUFFERED(self)

	return res
}

/*[clinic input]
@critical_section
_io._Buffered.peek
    size: Py_ssize_t = 0
    /

[clinic start generated code]*/

func _io__Buffered_peek(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	size := 0

	if !_PyArg_CheckPositional(ts, "peek", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		size = ival
	}
skip_optional:
	return _io__Buffered_peek_impl(ts, buffered_CAST(self), size)
}

func _io__Buffered_peek_impl(ts *ThreadState, self *buffered, size int) Value {
	var res Value

	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !buffered_CHECK_CLOSED(ts, self, "peek of closed file") {
		return NULL
	}
	if READAHEAD(self) <= 0 && !settleBufferedRead(ts, self, "peek of closed file") { // orochi: dropped_files.go
		return NULL
	}

	if !ENTER_BUFFERED(ts, self) {
		return NULL
	}

	if self.writable != 0 {
		res = buffered_flush_and_rewind_unlocked(ts, self)
		if res.IsNULL() {
			goto end
		}
		res = NULL
	}
	res = _bufferedreader_peek_unlocked(ts, self)

end:
	LEAVE_BUFFERED(self)
	return res
}

/*[clinic input]
@critical_section
_io._Buffered.read
    size as n: Py_ssize_t(accept={int, NoneType}) = -1
    /
[clinic start generated code]*/

func _io__Buffered_read(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	n := -1

	if !_PyArg_CheckPositional(ts, "read", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	if _Py_convert_optional_to_ssize_t(ts, args[0], &n) == 0 {
		return NULL
	}
skip_optional:
	return _io__Buffered_read_impl(ts, buffered_CAST(self), n)
}

func _io__Buffered_read_impl(ts *ThreadState, self *buffered, n int) Value {
	var res Value

	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if n < -1 {
		PyErr_SetString(ts, PyExc_ValueError,
			"read length must be non-negative or -1")
		return NULL
	}

	if !buffered_CHECK_CLOSED(ts, self, "read of closed file") {
		return NULL
	}

	if n == -1 {
		/* The number of bytes is unspecified, read until the end of stream */
		if !settleBufferedRead(ts, self, "read of closed file") { // orochi: dropped_files.go
			return NULL
		}
		if !ENTER_BUFFERED(ts, self) {
			return NULL
		}
		res = _bufferedreader_read_all(ts, self)
	} else {
		res = _bufferedreader_read_fast(ts, self, n)
		if !Is(res, Py_None) {
			return res
		}
		if !settleBufferedRead(ts, self, "read of closed file") { // orochi: dropped_files.go
			return NULL
		}
		if !ENTER_BUFFERED(ts, self) {
			return NULL
		}
		res = _bufferedreader_read_generic(ts, self, n)
	}

	LEAVE_BUFFERED(self)
	return res
}

// bufferedNewBytes returns the bytes of the bytes object of size bytes
// that C makes with PyBytes_FromStringAndSize(NULL, size) to fill them
// (the caller makes the bytes object of them with bytesFromSlice), or nil
// with the error of _PyBytes_FromSize: OverflowError past PY_SSIZE_T_MAX
// minus PyBytesObject_SIZE (33 bytes on 64-bit platforms), and MemoryError
// past the bound of orochi's allocations (see allocTooLarge), where C's
// PyObject_Malloc fails.
func bufferedNewBytes(ts *ThreadState, size int) []byte {
	if uint(size) > uint(maxSsize)-33 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"byte string is too large")
		return nil
	}
	if allocTooLarge(size) {
		PyErr_NoMemory(ts)
		return nil
	}
	return make([]byte, size)
}

/*[clinic input]
@critical_section
_io._Buffered.read1
    size as n: Py_ssize_t = -1
    /
[clinic start generated code]*/

func _io__Buffered_read1(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	n := -1

	if !_PyArg_CheckPositional(ts, "read1", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		n = ival
	}
skip_optional:
	return _io__Buffered_read1_impl(ts, buffered_CAST(self), n)
}

func _io__Buffered_read1_impl(ts *ThreadState, self *buffered, n int) Value {
	var have, r int
	var res []byte // C's bytes object res (see bufferedNewBytes)

	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if n < 0 {
		n = self.bufferSize
	}

	if !buffered_CHECK_CLOSED(ts, self, "read of closed file") {
		return NULL
	}

	if n == 0 {
		return PyBytes_FromStringAndSize("")
	}

	/* Return up to n bytes.  If at least one byte is buffered, we
	   only return buffered bytes.  Otherwise, we do one raw read. */

	have = int(READAHEAD(self))
	if have <= 0 {
		if !settleBufferedRead(ts, self, "read of closed file") { // orochi: dropped_files.go
			return NULL
		}
		have = int(READAHEAD(self))
	}
	if have > 0 {
		n = min(have, n)
		return _bufferedreader_read_fast(ts, self, n)
	}

	if !ENTER_BUFFERED(ts, self) {
		return NULL
	}
	/* Flush the write buffer if necessary */
	if self.writable != 0 {
		r := buffered_flush_and_rewind_unlocked(ts, self)
		if r.IsNULL() {
			LEAVE_BUFFERED(self)
			return NULL
		}
	}
	_bufferedreader_reset_buf(self)
	res = _bufferedreader_new_bytes(ts, self, n, 0)
	if res == nil {
		LEAVE_BUFFERED(self)
		return NULL
	}
	n = len(res) // see _bufferedreader_new_bytes
	self.leaked = false
	r = _bufferedreader_raw_read(ts, self, res, n, nil)
	if r == -1 {
		LEAVE_BUFFERED(self)
		return NULL
	}
	if r == -2 {
		r = 0
	}
	data := bufferedReadBytes(self, res, r) // _PyBytes_Resize(&res, r)
	LEAVE_BUFFERED(self)
	return data
}

func _buffered_readinto_generic(ts *ThreadState, self *buffered, buffer *Py_buffer, readinto1 bool) Value {
	var n, written, remaining int
	var res Value

	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !buffered_CHECK_CLOSED(ts, self, "readinto of closed file") {
		return NULL
	}

	n = int(READAHEAD(self))
	if n < buffer.Len {
		if !settleBufferedRead(ts, self, "readinto of closed file") { // orochi: dropped_files.go
			return NULL
		}
		n = int(READAHEAD(self))
	}
	if n > 0 {
		if n >= buffer.Len {
			copy(buffer.Buf[:buffer.Len], self.bufferData()[self.pos:])
			self.pos += Py_off_t(buffer.Len)
			return PyLong_FromSsize_t(buffer.Len)
		}
		copy(buffer.Buf[:n], self.bufferData()[self.pos:])
		self.pos += Py_off_t(n)
		written = n
	}

	if !ENTER_BUFFERED(ts, self) {
		return NULL
	}

	if self.writable != 0 {
		res = buffered_flush_and_rewind_unlocked(ts, self)
		if res.IsNULL() {
			goto end
		}
		res = NULL
	}

	_bufferedreader_reset_buf(self)
	self.pos = 0

	for remaining = buffer.Len - written; remaining > 0; written, remaining = written+n, remaining-n {
		/* If remaining bytes is larger than internal buffer size, copy
		 * directly into caller's buffer. */
		if remaining > self.bufferSize {
			n = _bufferedreader_raw_read(ts, self, buffer.Buf[written:],
				remaining, buffer)
		} else if !(readinto1 && written != 0) {
			/* In readinto1 mode, we do not want to fill the internal
			   buffer if we already have some data to return */
			n = _bufferedreader_fill_buffer(ts, self)
			if n > 0 {
				if n > remaining {
					n = remaining
				}
				copy(buffer.Buf[written:written+n],
					self.bufferData()[self.pos:])
				self.pos += Py_off_t(n)
				continue /* short circuit */
			}
		} else {
			n = 0
		}

		if n == 0 || (n == -2 && written > 0) {
			break
		}
		if n < 0 {
			if n == -2 {
				res = Py_None
			}
			goto end
		}

		/* At most one read in readinto1 mode */
		if readinto1 {
			written += n
			break
		}
	}
	res = PyLong_FromSsize_t(written)

end:
	LEAVE_BUFFERED(self)
	return res
}

/*[clinic input]
@critical_section
_io._Buffered.readinto
    buffer: Py_buffer(accept={rwbuffer})
    /
[clinic start generated code]*/

func _io__Buffered_readinto(ts *ThreadState, self, arg Value) Value {
	var return_value Value
	var buffer Py_buffer

	if PyObject_GetBuffer(ts, arg, &buffer, PyBUF_WRITABLE) < 0 {
		_PyArg_BadArgument(ts, "readinto", "argument", "read-write bytes-like object", arg)
		goto exit
	}
	return_value = _io__Buffered_readinto_impl(ts, buffered_CAST(self), &buffer)

exit:
	/* Cleanup for buffer */
	if !buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &buffer)
	}

	return return_value
}

func _io__Buffered_readinto_impl(ts *ThreadState, self *buffered, buffer *Py_buffer) Value {
	return _buffered_readinto_generic(ts, self, buffer, false)
}

/*[clinic input]
@critical_section
_io._Buffered.readinto1
    buffer: Py_buffer(accept={rwbuffer})
    /
[clinic start generated code]*/

func _io__Buffered_readinto1(ts *ThreadState, self, arg Value) Value {
	var return_value Value
	var buffer Py_buffer

	if PyObject_GetBuffer(ts, arg, &buffer, PyBUF_WRITABLE) < 0 {
		_PyArg_BadArgument(ts, "readinto1", "argument", "read-write bytes-like object", arg)
		goto exit
	}
	return_value = _io__Buffered_readinto1_impl(ts, buffered_CAST(self), &buffer)

exit:
	/* Cleanup for buffer */
	if !buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &buffer)
	}

	return return_value
}

func _io__Buffered_readinto1_impl(ts *ThreadState, self *buffered, buffer *Py_buffer) Value {
	return _buffered_readinto_generic(ts, self, buffer, true)
}

func _buffered_readline(ts *ThreadState, self *buffered, limit int) Value {
	var res Value
	var chunks Value
	var n int
	var start, s, end int // C's pointers into the buffer: indexes

	if !buffered_CHECK_CLOSED(ts, self, "readline of closed file") {
		return NULL
	}

	/* First, try to find a line in the buffer. This can run unlocked because
	   the calls to the C API are simple enough that they can't trigger
	   any thread switch. */
	n = int(READAHEAD(self))
	if limit >= 0 && n > limit {
		n = limit
	}
	start = int(self.pos)
	s = bytes.IndexByte(self.readAhead(n), '\n') // memchr
	if s >= 0 {
		s += start
		res = PyBytes_FromStringAndSize(string(self.bufferData()[start : s+1]))
		self.pos += Py_off_t(s - start + 1)
		goto end_unlocked
	}
	if n == limit {
		res = PyBytes_FromStringAndSize(string(self.readAhead(n)))
		self.pos += Py_off_t(n)
		goto end_unlocked
	}

	if !settleBufferedRead(ts, self, "readline of closed file") { // orochi: dropped_files.go
		goto end_unlocked
	}
	if !ENTER_BUFFERED(ts, self) {
		goto end_unlocked
	}
	// orochi: a finalizer that the look ran, or another thread while this one
	// waited for the lock, may have used the buffer. C, which has only the
	// threads, goes on with the old position and length, and returns
	// bytes that the other thread has read, or a line with a newline inside.
	// Here the search starts again, with the lock held.
	n = int(READAHEAD(self))
	if limit >= 0 && n > limit {
		n = limit
	}
	start = int(self.pos)
	s = bytes.IndexByte(self.readAhead(n), '\n')
	if s >= 0 {
		n = s + 1
	}
	if s >= 0 || n == limit {
		res = PyBytes_FromStringAndSize(string(self.readAhead(n)))
		self.pos += Py_off_t(n)
		goto end
	}

	/* Now we try to get some more from the raw stream */
	chunks = valueOf(PyList_New(0))
	if n > 0 {
		res = PyBytes_FromStringAndSize(string(self.readAhead(n)))
		if PyList_Append(ts, chunks, res) < 0 {
			res = NULL
			goto end
		}
		res = NULL
		self.pos += Py_off_t(n)
		if limit >= 0 {
			limit -= n
		}
	}
	if self.writable != 0 {
		r := buffered_flush_and_rewind_unlocked(ts, self)
		if r.IsNULL() {
			goto end
		}
	}

	for {
		_bufferedreader_reset_buf(self)
		n = _bufferedreader_fill_buffer(ts, self)
		if n == -1 {
			goto end
		}
		if n <= 0 {
			break
		}
		if limit >= 0 && n > limit {
			n = limit
		}
		start = 0
		end = start + n
		s = start
		buf := self.bufferData()
		for s < end {
			c := buf[s]
			s++
			if c == '\n' {
				res = PyBytes_FromStringAndSize(string(self.bufferData()[start:s]))
				self.pos = Py_off_t(s - start)
				goto found
			}
		}
		res = PyBytes_FromStringAndSize(string(self.bufferData()[start : start+n]))
		if n == limit {
			self.pos = Py_off_t(n)
			break
		}
		if PyList_Append(ts, chunks, res) < 0 {
			res = NULL
			goto end
		}
		res = NULL
		if limit >= 0 {
			limit -= n
		}
	}
found:
	if !res.IsNULL() && PyList_Append(ts, chunks, res) < 0 {
		res = NULL
		goto end
	}
	res = PyBytes_Join(ts, valueOf(emptyBytes), chunks)

end:
	LEAVE_BUFFERED(self)
end_unlocked:
	return res
}

/*[clinic input]
@critical_section
_io._Buffered.readline
    size: Py_ssize_t(accept={int, NoneType}) = -1
    /
[clinic start generated code]*/

func _io__Buffered_readline(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	size := -1

	if !_PyArg_CheckPositional(ts, "readline", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	if _Py_convert_optional_to_ssize_t(ts, args[0], &size) == 0 {
		return NULL
	}
skip_optional:
	return _io__Buffered_readline_impl(ts, buffered_CAST(self), size)
}

func _io__Buffered_readline_impl(ts *ThreadState, self *buffered, size int) Value {
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	return _buffered_readline(ts, self, size)
}

/*[clinic input]
@critical_section
_io._Buffered.tell
[clinic start generated code]*/

func _io__Buffered_tell(ts *ThreadState, self Value) Value {
	return _io__Buffered_tell_impl(ts, buffered_CAST(self))
}

func _io__Buffered_tell_impl(ts *ThreadState, self *buffered) Value {
	var pos Py_off_t

	settleHolders(ts, self) // orochi: dropped_files.go
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	pos = _buffered_raw_tell(ts, self)
	if pos == -1 {
		return NULL
	}
	pos -= RAW_OFFSET(self)

	// GH-95782
	if pos < 0 {
		pos = 0
	}

	return PyLong_FromOff_t(pos)
}

// bufferedSEEK_HOLE and bufferedSEEK_DATA are the whence values SEEK_HOLE
// and SEEK_DATA of <unistd.h>, or -1 where the platform has none (C's
// #ifdef SEEK_HOLE and #ifdef SEEK_DATA). orochi: golang.org/x/sys/unix
// has them only for Unix platforms, and this file builds for all, so
// GOOS chooses them: darwin's are 3 and 4, those of Linux and FreeBSD 4
// and 3.
var bufferedSEEK_HOLE, bufferedSEEK_DATA = func() (int, int) {
	switch runtime.GOOS {
	case "darwin", "ios":
		return 3, 4
	case "linux", "android", "freebsd":
		return 4, 3
	}
	return -1, -1
}()

/*[clinic input]
@critical_section
_io._Buffered.seek
    target as targetobj: object
    whence: int = 0
    /
[clinic start generated code]*/

func _io__Buffered_seek(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	var targetobj Value
	whence := 0

	if !_PyArg_CheckPositional(ts, "seek", nargs, 1, 2) {
		return NULL
	}
	targetobj = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	whence = PyLong_AsInt(ts, args[1])
	if whence == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional:
	return _io__Buffered_seek_impl(ts, buffered_CAST(self), targetobj, whence)
}

func _io__Buffered_seek_impl(ts *ThreadState, self *buffered, targetobj Value, whence int) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	var target, n Py_off_t
	var res Value
	var state *_PyIO_State

	settleHolders(ts, self) // orochi: dropped_files.go
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}

	/* Do some error checking instead of trusting OS 'seek()'
	** error detection, just in case.
	 */
	if (whence < 0 || whence > 2) &&
		(bufferedSEEK_HOLE < 0 || whence != bufferedSEEK_HOLE) &&
		(bufferedSEEK_DATA < 0 || whence != bufferedSEEK_DATA) {
		PyErr_Format(ts, PyExc_ValueError,
			"whence value %d unsupported", whence)
		return NULL
	}

	if !buffered_CHECK_CLOSED(ts, self, "seek of closed file") {
		return NULL
	}

	state = find_io_state_by_def(ts, self.ObType)
	if _PyIOBase_check_seekable(ts, state, self.raw, Py_True).IsNULL() {
		return NULL
	}

	target = PyNumber_AsOff_t(ts, targetobj, PyExc_ValueError)
	if target == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if !buffered_CHECK_INITIALIZED(ts, self) {
		// orochi: seekable() of the raw stream or __index__ of the argument
		// has detached the raw stream, where C crashes.
		return NULL
	}

	/* SEEK_SET and SEEK_CUR are special because we could seek inside the
	   buffer. Other whence values must be managed without this optimization.
	   Some Operating Systems can provide additional values, like
	   SEEK_HOLE/SEEK_DATA. */
	if ((whence == 0) || (whence == 1)) && self.readable != 0 {
		var current, avail Py_off_t
		/* Check if seeking leaves us inside the current buffer,
		   so as to return quickly if possible. Also, we needn't take the
		   lock in this fast path.
		   Don't know how to do that when whence == 2, though. */
		/* NOTE: RAW_TELL() can release the GIL but the object is in a stable
		   state at this point. */
		current = RAW_TELL(ts, self)
		avail = READAHEAD(self)
		if avail > 0 && self.ok > 0 {
			var offset Py_off_t
			if whence == 0 {
				offset = target - (current - RAW_OFFSET(self))
			} else {
				offset = target
			}
			if offset >= -self.pos && offset <= avail {
				self.pos += offset

				// GH-95782
				if current-avail+offset < 0 {
					return PyLong_FromOff_t(0)
				}

				return PyLong_FromOff_t(current - avail + offset)
			}
		}
	}

	if !ENTER_BUFFERED(ts, self) {
		return NULL
	}

	/* Fallback: invoke raw seek() method and clear buffer */
	if self.writable != 0 {
		res = _bufferedwriter_flush_unlocked(ts, self)
		if res.IsNULL() {
			goto end
		}
		res = NULL
	}

	/* TODO: align on block boundary and read buffer if needed? */
	if whence == 1 {
		target -= RAW_OFFSET(self)
	}
	n = _buffered_raw_seek(ts, self, target, whence)
	if n == -1 {
		goto end
	}
	self.rawPos = -1
	res = PyLong_FromOff_t(n)
	if !res.IsNULL() && self.readable != 0 {
		_bufferedreader_reset_buf(self)
	}

end:
	LEAVE_BUFFERED(self)
	return res
}

/*[clinic input]
@critical_section
_io._Buffered.truncate
    cls: defining_class
    pos: object = None
    /
[clinic start generated code]*/

var _io__Buffered_truncate_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "truncate",
}

func _io__Buffered_truncate(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	pos := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io__Buffered_truncate_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional_posonly
	}
	pos = args[0]
skip_optional_posonly:
	return _io__Buffered_truncate_impl(ts, buffered_CAST(self), cls, pos)
}

func _io__Buffered_truncate_impl(ts *ThreadState, self *buffered, cls *TypeObject, pos Value) Value {
	var res Value
	var rawFile int

	settleHolders(ts, self) // orochi: dropped_files.go
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}
	if !buffered_CHECK_CLOSED(ts, self, "truncate of closed file") {
		return NULL
	}
	if self.writable == 0 {
		state := get_io_state_by_cls(ts, cls)
		return bufferediobase_unsupported(ts, state, "truncate")
	}
	if !ENTER_BUFFERED(ts, self) {
		return NULL
	}

	res = buffered_flush_and_rewind_unlocked(ts, self)
	if res.IsNULL() {
		goto end
	}
	res = NULL

	rawFile = self.rawFile() // orochi: dropped.go
	ts.rawFile += rawFile
	res = PyObject_CallMethodOneArg(ts, self.raw, _Py_ID.truncate.value(), pos)
	ts.rawFile -= rawFile
	if res.IsNULL() {
		goto end
	}
	/* Reset cached position */
	if _buffered_raw_tell(ts, self) == -1 {
		PyErr_Clear(ts)
	}

end:
	LEAVE_BUFFERED(self)
	return res
}

func buffered_iternext(ts *ThreadState, op Value) Value {
	self := buffered_CAST(op)
	var line Value
	var tp *TypeObject

	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}

	state := find_io_state_by_def(ts, Py_TYPE(op))
	tp = Py_TYPE(op)
	if tp == state.PyBufferedReader_Type ||
		tp == state.PyBufferedRandom_Type {
		/* Skip method call overhead for speed */
		line = _buffered_readline(ts, self, -1)
	} else {
		line = PyObject_CallMethodNoArgs(ts, op,
			_Py_ID.readline.value())
		if !line.IsNULL() && !PyBytes_Check(line) {
			PyErr_Format(ts, PyExc_OSError,
				"readline() should have returned a bytes object, "+
					"not '%.200s'", Py_TYPE(line).TpName)
			return NULL
		}
	}

	if line.IsNULL() {
		return NULL
	}

	if PyBytes_GET_SIZE(line) == 0 {
		/* Reached EOF or would have blocked */
		return NULL
	}

	return line
}

func buffered_repr(ts *ThreadState, op Value) Value {
	var nameobj, res Value

	if PyObject_GetOptionalAttr(ts, op, _Py_ID.name.value(), &nameobj) < 0 {
		if !PyErr_ExceptionMatches(ts, PyExc_ValueError) {
			return NULL
		}
		/* Ignore ValueError raised if the underlying stream was detached */
		PyErr_Clear(ts)
	}
	if nameobj.IsNULL() {
		res = PyUnicode_FromFormat(ts, "<%s>", Py_TYPE(op).TpName)
	} else {
		status := Py_ReprEnter(ts, op)
		res = NULL
		if status == 0 {
			res = PyUnicode_FromFormat(ts, "<%s name=%R>",
				Py_TYPE(op).TpName, nameobj)
			Py_ReprLeave(ts, op)
		} else if status > 0 {
			PyErr_Format(ts, PyExc_RuntimeError,
				"reentrant call inside %s.__repr__",
				Py_TYPE(op).TpName)
		}
	}
	return res
}

/*
 * class BufferedReader
 */

func _bufferedreader_reset_buf(self *buffered) {
	self.readEnd = -1
}

/*[clinic input]
_io.BufferedReader.__init__
    raw: object
    buffer_size: Py_ssize_t(c_default="DEFAULT_BUFFER_SIZE") = DEFAULT_BUFFER_SIZE

Create a new buffered reader using the given readable raw IO object.
[clinic start generated code]*/

var _io_BufferedReader___init___parser = _PyArg_Parser{
	keywords: []string{"raw", "buffer_size"},
	fname:    "BufferedReader",
}

func _io_BufferedReader___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1
	var argsbuf [2]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 1
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var raw Value
	buffer_size := DEFAULT_BUFFER_SIZE

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &_io_BufferedReader___init___parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	raw = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, fastargs[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		buffer_size = ival
	}
skip_optional_pos:
	return_value = _io_BufferedReader___init___impl(ts, buffered_CAST(self), raw, buffer_size)

exit:
	return return_value
}

func _io_BufferedReader___init___impl(ts *ThreadState, self *buffered, raw Value, buffer_size int) int {
	if !bufferedEnterInit(ts, self) {
		return -1
	}
	defer LEAVE_BUFFERED(self)

	self.ok = 0
	self.detached = 0

	state := find_io_state_by_def(ts, self.ObType)
	if _PyIOBase_check_readable(ts, state, raw, Py_True).IsNULL() {
		return -1
	}

	self.raw = raw
	self.bufferSize = buffer_size
	self.readable = 1
	self.writable = 0

	if _buffered_init(ts, self) < 0 {
		return -1
	}
	_bufferedreader_reset_buf(self)
	// orochi: C leaves the position of an earlier __init__, which can lie
	// behind the end of the new buffer.
	self.pos = 0

	self.fastClosedChecks = 0
	if self.ObType == state.PyBufferedReader_Type &&
		Py_IS_TYPE(raw, state.PyFileIO_Type) {
		self.fastClosedChecks = 1
	}

	self.ok = 1
	return 0
}

// _bufferedreader_call_readinto is the call of the method readinto in C's
// _bufferedreader_raw_read.
//
// orochi: owner is the buffer of the program that start is a part of, nil for the
// memory of a bytes object to be made, or &ownBuffer for the buffer of self,
// which nothing else ever uses: a view of that may be kept, as in C.
func _bufferedreader_call_readinto(ts *ThreadState, self *buffered, start []byte, owner *Py_buffer) Value {
	var memobj, res Value
	if owner == &ownBuffer {
		memobj = memoryview_lend(ts, nil, start, 0)
	} else {
		memobj = memoryview_lend(ts, owner, start, 0)
	}
	if memobj.IsNULL() {
		return NULL
	}
	/* NOTE: PyErr_SetFromErrno() calls PyErr_CheckSignals() when EINTR
	   occurs so we needn't do it ourselves.
	   We then retry reading, ignoring the signal if no handler has
	   raised (see issue #10956).
	*/
	rawFile := self.rawFile() // orochi: dropped.go
	ts.rawFile += rawFile
	for {
		res = PyObject_CallMethodOneArg(ts, self.raw, _Py_ID.readinto.value(), memobj)
		if !(res.IsNULL() && _PyIO_trap_eintr(ts) != 0) {
			break
		}
	}
	ts.rawFile -= rawFile
	if owner != &ownBuffer && !memoryview_lend_end(ts, memobj) && owner == nil {
		self.leaked = true
	}
	return res
}

// ownBuffer stands for the owner of the memory of a buffered object
// (_bufferedreader_call_readinto).
var ownBuffer Py_buffer

// bufferedReadBytes returns the bytes object of the first n bytes of mem, which
// _bufferedreader_raw_read has filled since self.leaked was cleared: of the
// memory itself, unless something can still write to it.
func bufferedReadBytes(self *buffered, mem []byte, n int) Value {
	if self.leaked {
		return bytesCopy(mem[:n])
	}
	return bytesFromPart(mem, n)
}

func _bufferedreader_raw_read(ts *ThreadState, self *buffered, start []byte, len int, owner *Py_buffer) int {
	raw, err := _bufferedreader_plain_raw(ts, self)
	if err != 0 {
		return -1
	}
	return _bufferedreader_read_from(ts, self, raw, start, len, owner)
}

// _bufferedreader_plain_raw is plainRaw before a call of readinto.
func _bufferedreader_plain_raw(ts *ThreadState, self *buffered) (raw *fileio, err int) {
	// orochi: a readinto that is a builtin function can go on without end, and
	// the loops that call this function have no other check.
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return nil, -1
	}
	return self.plainRaw(ts, _Py_ID.readinto.value())
}

// _bufferedreader_read_from is the rest of _bufferedreader_raw_read. The program
// gets a memoryview of start only when raw is nil.
func _bufferedreader_read_from(ts *ThreadState, self *buffered, raw *fileio, start []byte, len int, owner *Py_buffer) int {
	var res Value
	var n int
	if raw != nil {
		buf := Py_buffer{Buf: start[:len], Len: len}
		ts.rawFile++ // orochi: dropped.go
		for {
			res = _io_FileIO_readinto_impl(ts, raw, raw.ObType, &buf)
			if !(res.IsNULL() && _PyIO_trap_eintr(ts) != 0) {
				break
			}
		}
		ts.rawFile--
	} else {
		res = _bufferedreader_call_readinto(ts, self, start[:len], owner)
	}
	if res.IsNULL() {
		return -1
	}
	if Is(res, Py_None) {
		/* Non-blocking stream would have blocked. Special return code! */
		return -2
	}
	n = PyNumber_AsSsize_t(ts, res, PyExc_ValueError)

	if n == -1 && PyErr_Occurred(ts) != nil {
		_PyErr_FormatFromCause(ts,
			PyExc_OSError,
			"raw readinto() failed",
		)
		return -1
	}

	if n < 0 || n > len {
		PyErr_Format(ts, PyExc_OSError,
			"raw readinto() returned invalid length %zd "+
				"(should have been between 0 and %zd)", n, len)
		return -1
	}
	if n > 0 && self.absPos != -1 {
		self.absPos += Py_off_t(n)
	}
	return n
}

// readMemory has the memory into which _bufferedreader_fill_buffer reads, and
// from which it copies what it got. All interpreters of the process read through
// it, so nothing but a read of the system from a regular file, which has ended
// when the call returns, however it ends, may get it.
var readMemory = sync.Pool{New: func() any { return new([DEFAULT_BUFFER_SIZE]byte) }}

func _bufferedreader_fill_buffer(ts *ThreadState, self *buffered) int {
	var start, len, n int
	if VALID_READ_BUFFER(self) {
		start = int(self.readEnd)
	} else {
		start = 0
	}
	len = self.bufferSize - start
	raw, err := _bufferedreader_plain_raw(ts, self)
	if err != 0 {
		return -1
	}
	if raw != nil && raw.regular() && self.bufferSize > cap(self.bufferMem) && len <= DEFAULT_BUFFER_SIZE {
		// orochi: most files are shorter than a buffer.
		mem := readMemory.Get().(*[DEFAULT_BUFFER_SIZE]byte)
		n = _bufferedreader_read_from(ts, self, raw, mem[:], len, &ownBuffer)
		if n > 0 {
			copy(self.bufferRoom(start + n)[start:], mem[:n])
		}
		readMemory.Put(mem)
	} else {
		n = _bufferedreader_read_from(ts, self, raw, self.bufferRoom(self.bufferSize)[start:], len, &ownBuffer)
	}
	if n <= 0 {
		return n
	}
	self.readEnd = Py_off_t(start + n)
	self.rawPos = Py_off_t(start + n)
	return n
}

func _bufferedreader_read_all(ts *ThreadState, self *buffered) Value {
	var current_size int
	var res, data, tmp, chunks, readall Value

	/* First copy what we have in the current buffer. */
	current_size = int(READAHEAD(self))
	if current_size != 0 {
		data = PyBytes_FromStringAndSize(
			string(self.bufferData()[self.pos : self.pos+Py_off_t(current_size)]))
		self.pos += Py_off_t(current_size)
	}
	/* We're going past the buffer's bounds, flush it */
	if self.writable != 0 {
		tmp = buffered_flush_and_rewind_unlocked(ts, self)
		if tmp.IsNULL() {
			goto cleanup
		}
		tmp = NULL
	}
	_bufferedreader_reset_buf(self)

	if PyObject_GetOptionalAttr(ts, self.raw, _Py_ID.readall.value(), &readall) < 0 {
		goto cleanup
	}
	if !readall.IsNULL() {
		rawFile := self.rawFile() // orochi: dropped.go
		ts.rawFile += rawFile
		tmp = _PyObject_CallNoArgs(ts, readall)
		ts.rawFile -= rawFile
		if tmp.IsNULL() {
			goto cleanup
		}
		if !Is(tmp, Py_None) && !PyBytes_Check(tmp) {
			PyErr_SetString(ts, PyExc_TypeError, "readall() should return bytes")
			goto cleanup
		}
		if current_size == 0 {
			res = tmp
		} else {
			if !Is(tmp, Py_None) {
				// orochi: PyBytes_Concat(&data, tmp) is bytes_concat
				// (C resizes a bytes object of one reference in place,
				// which makes the same bytes).
				data = bytes_concat(ts, data, tmp)
			}
			res = data
		}
		goto cleanup
	}

	chunks = valueOf(PyList_New(0))

	for {
		if !data.IsNULL() {
			if PyList_Append(ts, chunks, data) < 0 {
				goto cleanup
			}
			data = NULL
		}

		// orochi: as in RawIOBase.readall.
		if _PyIter_CheckBounds(ts, 1) != 0 {
			goto cleanup
		}
		/* Read until EOF or until read() would block. */
		data = PyObject_CallMethodNoArgs(ts, self.raw, _Py_ID.read.value())
		if data.IsNULL() {
			goto cleanup
		}
		if !Is(data, Py_None) && !PyBytes_Check(data) {
			PyErr_SetString(ts, PyExc_TypeError, "read() should return bytes")
			goto cleanup
		}
		if Is(data, Py_None) || PyBytes_GET_SIZE(data) == 0 {
			if current_size == 0 {
				res = data
				goto cleanup
			} else {
				tmp = PyBytes_Join(ts, valueOf(emptyBytes), chunks)
				res = tmp
				goto cleanup
			}
		}
		current_size += PyBytes_GET_SIZE(data)
		if self.absPos != -1 {
			self.absPos += Py_off_t(PyBytes_GET_SIZE(data))
		}
	}
cleanup:
	/* res is either NULL or a borrowed ref */
	return res
}

// Read n bytes from the buffer if it can, otherwise return None.
// This function is simple enough that it can run unlocked.
func _bufferedreader_read_fast(ts *ThreadState, self *buffered, n int) Value {
	var current_size int

	current_size = int(READAHEAD(self))
	if n <= current_size {
		/* Fast path: the data to read is fully buffered. */
		res := PyBytes_FromStringAndSize(string(self.readAhead(n)))
		self.pos += Py_off_t(n)
		return res
	}
	return Py_None
}

/* Generic read function: read from the stream until enough bytes are read,
 * or until an EOF occurs or until read() would block.
 */
func _bufferedreader_read_generic(ts *ThreadState, self *buffered, n int) Value {
	var res []byte // C's bytes object res (see bufferedNewBytes)
	var current_size, remaining, written int
	var out []byte

	current_size = int(READAHEAD(self))
	if n <= current_size {
		return _bufferedreader_read_fast(ts, self, n)
	}

	// orochi: the memory for what a large n finds in the file, which grows
	// when there is more (see read_size).
	res = _bufferedreader_new_bytes(ts, self, n, current_size)
	if res == nil {
		goto error
	}
	self.leaked = false
	out = res
	remaining = n
	written = 0
	if current_size > 0 {
		copy(out[:current_size], self.bufferData()[self.pos:])
		remaining -= current_size
		written += current_size
		self.pos += Py_off_t(current_size)
	}
	/* Flush the write buffer if necessary */
	if self.writable != 0 {
		r := buffered_flush_and_rewind_unlocked(ts, self)
		if r.IsNULL() {
			goto error
		}
	}
	_bufferedreader_reset_buf(self)
	for remaining > 0 {
		/* We want to read a whole block at the end into buffer.
		   If we had readv() we could do this in one pass. */
		r := MINUS_LAST_BLOCK(self, remaining)
		if r == 0 {
			break
		}
		if len(out) < n {
			if written == len(out) {
				if out = growBytes(ts, out, n); out == nil {
					goto error
				}
				res = out
			}
			r = min(r, len(out)-written)
		}
		r = _bufferedreader_raw_read(ts, self, out[written:], r, nil)
		if r == -1 {
			goto error
		}
		if r == 0 || r == -2 {
			/* EOF occurred or read() would block. */
			if r == 0 || written > 0 {
				return bufferedReadBytes(self, res, written) // _PyBytes_Resize(&res, written)
			}
			return Py_None
		}
		remaining -= r
		written += r
	}
	if len(out) < n {
		out = bufferedNewBytes(ts, n)
		if out == nil {
			goto error
		}
		copy(out, res[:written])
		res = out
	}
	self.pos = 0
	self.rawPos = 0
	self.readEnd = 0
	/* NOTE: when the read is satisfied, we avoid issuing any additional
	   reads, which could block indefinitely (e.g. on a socket).
	   See issue #9550. */
	for remaining > 0 && self.readEnd < Py_off_t(self.bufferSize) {
		r := _bufferedreader_fill_buffer(ts, self)
		if r == -1 {
			goto error
		}
		if r == 0 || r == -2 {
			/* EOF occurred or read() would block. */
			if r == 0 || written > 0 {
				return bufferedReadBytes(self, res, written) // _PyBytes_Resize(&res, written)
			}
			return Py_None
		}
		if remaining > r {
			copy(out[written:written+r], self.bufferData()[self.pos:])
			written += r
			self.pos += Py_off_t(r)
			remaining -= r
		} else if remaining > 0 {
			copy(out[written:written+remaining], self.bufferData()[self.pos:])
			written += remaining
			self.pos += Py_off_t(remaining)
			remaining = 0
		}
		if remaining == 0 {
			break
		}
	}

	return bufferedReadBytes(self, res, len(res))

error:
	return NULL
}

// _bufferedreader_new_bytes is C's PyBytesWriter_Create(n) for a read of n
// bytes, of which the buffer holds current_size: the memory, or nil with an
// exception set.
//
// orochi: for a large n of an exact FileIO, whose read makes one read of the
// system, it is what that read can return (read_size), so that such a read
// succeeds where bufferedNewBytes would not allocate n bytes. But a size
// that is no size of a bytes object raises OverflowError, and one that no
// address space holds raises MemoryError, as C's malloc fails for it.
func _bufferedreader_new_bytes(ts *ThreadState, self *buffered, n, current_size int) []byte {
	if n > read_size_first && uint64(n) < 1<<46 && self.fastClosedChecks != 0 {
		if raw := PyFileIO_CAST(self.raw); raw.fd >= 0 {
			n = min(n, current_size+read_size(raw.fd, n))
		}
	}
	return bufferedNewBytes(ts, n)
}

// growBytes returns more memory for the bytes b, at most size, or nil with
// MemoryError.
func growBytes(ts *ThreadState, b []byte, size int) []byte {
	grown := bufferedNewBytes(ts, min(size, max(2*len(b), read_size_first)))
	if grown == nil {
		return nil
	}
	copy(grown, b)
	return grown
}

func _bufferedreader_peek_unlocked(ts *ThreadState, self *buffered) Value {
	var have, r int

	have = int(READAHEAD(self))
	/* Constraints:
	   1. we don't want to advance the file position.
	   2. we don't want to lose block alignment, so we can't shift the buffer
	      to make some place.
	   Therefore, we either return `have` bytes (if > 0), or a full buffer.
	*/
	if have > 0 {
		return PyBytes_FromStringAndSize(string(self.bufferData()[self.pos : self.pos+Py_off_t(have)]))
	}

	/* Fill the buffer from the raw stream, and copy it to the result. */
	_bufferedreader_reset_buf(self)
	r = _bufferedreader_fill_buffer(ts, self)
	if r == -1 {
		return NULL
	}
	if r == -2 {
		r = 0
	}
	self.pos = 0
	return PyBytes_FromStringAndSize(string(self.bufferData()[:r]))
}

/*
 * class BufferedWriter
 */
func _bufferedwriter_reset_buf(self *buffered) {
	self.writePos = 0
	self.writeEnd = -1
}

/*[clinic input]
_io.BufferedWriter.__init__
    raw: object
    buffer_size: Py_ssize_t(c_default="DEFAULT_BUFFER_SIZE") = DEFAULT_BUFFER_SIZE

A buffer for a writeable sequential RawIO object.

The constructor creates a BufferedWriter for the given writeable raw
stream. If the buffer_size is not given, it defaults to
DEFAULT_BUFFER_SIZE.
[clinic start generated code]*/

var _io_BufferedWriter___init___parser = _PyArg_Parser{
	keywords: []string{"raw", "buffer_size"},
	fname:    "BufferedWriter",
}

func _io_BufferedWriter___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1
	var argsbuf [2]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 1
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var raw Value
	buffer_size := DEFAULT_BUFFER_SIZE

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &_io_BufferedWriter___init___parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	raw = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, fastargs[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		buffer_size = ival
	}
skip_optional_pos:
	return_value = _io_BufferedWriter___init___impl(ts, buffered_CAST(self), raw, buffer_size)

exit:
	return return_value
}

func _io_BufferedWriter___init___impl(ts *ThreadState, self *buffered, raw Value, buffer_size int) int {
	if !bufferedEnterInit(ts, self) {
		return -1
	}
	defer LEAVE_BUFFERED(self)

	self.ok = 0
	self.detached = 0

	state := find_io_state_by_def(ts, self.ObType)
	if _PyIOBase_check_writable(ts, state, raw, Py_True).IsNULL() {
		return -1
	}

	self.raw = raw
	self.readable = 0
	self.writable = 1

	self.bufferSize = buffer_size
	if _buffered_init(ts, self) < 0 {
		return -1
	}
	_bufferedwriter_reset_buf(self)
	self.pos = 0

	self.fastClosedChecks = 0
	if self.ObType == state.PyBufferedWriter_Type &&
		Py_IS_TYPE(raw, state.PyFileIO_Type) {
		self.fastClosedChecks = 1
	}

	fileWriterBuffered(self) // orochi: dropped_files.go
	self.ok = 1
	return 0
}

// _bufferedwriter_call_write is the call of the method write in C's
// _bufferedwriter_raw_write, and the errno after it.
//
// orochi: owner is the buffer of the program that start is a part of, or nil for
// the buffer of self. The memory of a bytes or a bytearray stays, and nothing
// writes to it through the view, so a view of these may be kept, as in C; that of
// another object, such as a mapping, may not.
func _bufferedwriter_call_write(ts *ThreadState, self *buffered, start []byte, owner *Py_buffer) (res Value, errnum int) {
	var memobj Value
	if owner != nil && (owner.Obj.IsNULL() || PyBytes_CheckExact(owner.Obj) || PyByteArray_CheckExact(owner.Obj)) {
		owner = nil
	}
	memobj = memoryview_lend(ts, owner, start, 1)
	if memobj.IsNULL() {
		return NULL, 0
	}
	/* NOTE: PyErr_SetFromErrno() calls PyErr_CheckSignals() when EINTR
	   occurs so we needn't do it ourselves.
	   We then retry writing, ignoring the signal if no handler has
	   raised (see issue #10956).
	*/
	rawFile := self.rawFile() // orochi: dropped.go
	ts.rawFile += rawFile
	for {
		ts.errno = 0
		res = PyObject_CallMethodOneArg(ts, self.raw, _Py_ID.write.value(), memobj)
		errnum = ts.errno
		if !(res.IsNULL() && _PyIO_trap_eintr(ts) != 0) {
			break
		}
	}
	ts.rawFile -= rawFile
	if owner != nil {
		memoryview_lend_end(ts, memobj)
	}
	return res, errnum
}

func _bufferedwriter_raw_write(ts *ThreadState, self *buffered, start []byte, len int, owner *Py_buffer) int {
	var res Value
	var n int
	var errnum int
	raw, err := self.plainRaw(ts, _Py_ID.write.value())
	if err != 0 {
		return -1
	}
	if raw != nil {
		buf := Py_buffer{Buf: start[:len], Len: len, Readonly: 1}
		ts.rawFile++ // orochi: dropped.go
		for {
			ts.errno = 0
			res = _io_FileIO_write_impl(ts, raw, raw.ObType, &buf)
			errnum = ts.errno
			if !(res.IsNULL() && _PyIO_trap_eintr(ts) != 0) {
				break
			}
		}
		ts.rawFile--
	} else {
		res, errnum = _bufferedwriter_call_write(ts, self, start[:len], owner)
	}
	if res.IsNULL() {
		return -1
	}
	if Is(res, Py_None) {
		/* Non-blocking stream would have blocked. Special return code!
		   Being paranoid we reset errno in case it is changed by code
		   triggered by a decref.  errno is used by _set_BlockingIOError(). */
		ts.errno = errnum
		return -2
	}
	n = PyNumber_AsSsize_t(ts, res, PyExc_ValueError)
	if n < 0 || n > len {
		PyErr_Format(ts, PyExc_OSError,
			"raw write() returned invalid length %zd "+
				"(should have been between 0 and %zd)", n, len)
		return -1
	}
	if n > 0 && self.absPos != -1 {
		self.absPos += Py_off_t(n)
	}
	return n
}

func _bufferedwriter_flush_unlocked(ts *ThreadState, self *buffered) Value {
	var n, rewind Py_off_t

	if !VALID_WRITE_BUFFER(self) || self.writePos == self.writeEnd {
		goto end
	}
	/* First, rewind */
	rewind = RAW_OFFSET(self) + (self.pos - self.writePos)
	if rewind != 0 {
		n = _buffered_raw_seek(ts, self, -rewind, 1)
		if n < 0 {
			goto error
		}
		self.rawPos -= rewind
	}
	for self.writePos < self.writeEnd {
		n = Py_off_t(_bufferedwriter_raw_write(ts, self,
			self.bufferData()[self.writePos:],
			int(self.writeEnd-self.writePos), nil))
		if n == -1 {
			goto error
		} else if n == -2 {
			_set_BlockingIOError(ts, "write could not complete without blocking",
				0)
			goto error
		}
		self.writePos += n
		self.rawPos = self.writePos
		/* Partial writes can return successfully when interrupted by a
		   signal (see write(2)).  We must run signal handlers before
		   blocking another time, possibly indefinitely. */
		if buffered_CheckSignals(ts) < 0 {
			goto error
		}
	}

end:
	/* This ensures that after return from this function,
	   VALID_WRITE_BUFFER(self) returns false.

	   This is a required condition because when a tell() is called
	   after flushing and if VALID_READ_BUFFER(self) is false, we need
	   VALID_WRITE_BUFFER(self) to be false to have
	   RAW_OFFSET(self) == 0.

	   Issue: https://bugs.python.org/issue32228 */
	_bufferedwriter_reset_buf(self)
	return Py_None

error:
	return NULL
}

/*[clinic input]
@critical_section
_io.BufferedWriter.write
    buffer: Py_buffer
    /
[clinic start generated code]*/

func _io_BufferedWriter_write(ts *ThreadState, self, arg Value) Value {
	if PyBytes_CheckExact(arg) { // orochi: a view that no slot sees is not an allocation
		data := asBytes(arg).obSval
		view := Py_buffer{Obj: arg, Buf: ucsSlice[uint8](data), Len: len(data), Readonly: 1, Itemsize: 1, Ndim: 1}
		return _io_BufferedWriter_write_impl(ts, buffered_CAST(self), &view)
	}
	var return_value Value
	var buffer Py_buffer

	if PyObject_GetBuffer(ts, arg, &buffer, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	return_value = _io_BufferedWriter_write_impl(ts, buffered_CAST(self), &buffer)

exit:
	/* Cleanup for buffer */
	if !buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &buffer)
	}

	return return_value
}

func _io_BufferedWriter_write_impl(ts *ThreadState, self *buffered, buffer *Py_buffer) Value {
	var res Value
	var written, avail, remaining int
	var offset Py_off_t
	var w *int
	var r int

	settleHolders(ts, self) // orochi: dropped_files.go
	if !buffered_CHECK_INITIALIZED(ts, self) {
		return NULL
	}

	if !bufferedEnterInitialized(ts, self) {
		return NULL
	}

	/* Issue #31976: Check for closed file after acquiring the lock. Another
	   thread could be holding the lock while closing the file. */
	r = IS_CLOSED(ts, self)
	if r < 0 {
		goto error
	}
	if r > 0 || !self.hasBuffer {
		// orochi: close() freed the buffer, but the raw stream may say that
		// it is not closed. C writes to NULL then.
		PyErr_SetString(ts, PyExc_ValueError, "write to closed file")
		goto error
	}

	/* Fast path: the data to write can be fully buffered. */
	if !VALID_READ_BUFFER(self) && !VALID_WRITE_BUFFER(self) {
		self.pos = 0
		self.rawPos = 0
	}
	avail = int(Py_off_t(self.bufferSize) - self.pos)
	if buffer.Len <= avail && buffer.Len < self.bufferSize {
		copy(self.bufferRoom(int(self.pos) + buffer.Len)[self.pos:], buffer.Buf[:buffer.Len])
		if !VALID_WRITE_BUFFER(self) || self.writePos > self.pos {
			self.writePos = self.pos
		}
		ADJUST_POSITION(self, self.pos+Py_off_t(buffer.Len))
		if self.pos > self.writeEnd {
			self.writeEnd = self.pos
		}
		written = buffer.Len
		goto end
	}

	/* First write the current buffer */
	res = _bufferedwriter_flush_unlocked(ts, self)
	if res.IsNULL() {
		w = _buffered_check_blocking_error(ts)
		if w == nil {
			goto error
		}
		if self.readable != 0 {
			_bufferedreader_reset_buf(self)
		}
		/* Make some place by shifting the buffer. */
		copy(self.bufferData(), self.bufferData()[self.writePos:self.writeEnd]) // memmove
		self.writeEnd -= self.writePos
		self.rawPos -= self.writePos
		self.writePos = 0
		// orochi: C subtracts writePos, which is the same unless a seek()
		// inside the data read ahead has moved the position away from the
		// written bytes; it is then outside of the buffer, and C writes
		// there.
		self.pos = self.writeEnd
		avail = int(Py_off_t(self.bufferSize) - self.writeEnd)
		if buffer.Len <= avail {
			/* Everything can be buffered */
			PyErr_Clear(ts)
			copy(self.bufferRoom(int(self.writeEnd) + buffer.Len)[self.writeEnd:], buffer.Buf[:buffer.Len])
			self.writeEnd += Py_off_t(buffer.Len)
			self.pos += Py_off_t(buffer.Len)
			written = buffer.Len
			goto end
		}
		/* Buffer as much as possible. */
		copy(self.bufferRoom(self.bufferSize)[self.writeEnd:], buffer.Buf[:avail])
		self.writeEnd += Py_off_t(avail)
		self.pos += Py_off_t(avail)
		/* XXX Modifying the existing exception e using the pointer w
		   will change e.characters_written but not e.args[2].
		   Therefore we just replace with a new error. */
		_set_BlockingIOError(ts, "write could not complete without blocking",
			avail)
		goto error
	}
	res = NULL

	/* Adjust the raw stream position if it is away from the logical stream
	   position. This happens if the read buffer has been filled but not
	   modified (and therefore _bufferedwriter_flush_unlocked() didn't rewind
	   the raw stream by itself).
	   Fixes issue #6629.
	*/
	offset = RAW_OFFSET(self)
	if offset != 0 {
		if _buffered_raw_seek(ts, self, -offset, 1) < 0 {
			goto error
		}
		self.rawPos -= offset
	}

	/* Then write buf itself. At this point the buffer has been emptied. */
	remaining = buffer.Len
	written = 0
	for remaining >= self.bufferSize {
		n := _bufferedwriter_raw_write(ts,
			self, buffer.Buf[written:], buffer.Len-written, buffer)
		if n == -1 {
			goto error
		} else if n == -2 {
			/* Write failed because raw file is non-blocking */
			if remaining > self.bufferSize {
				/* Can't buffer everything, still buffer as much as possible */
				copy(self.bufferRoom(self.bufferSize),
					buffer.Buf[written:written+self.bufferSize])
				self.rawPos = 0
				ADJUST_POSITION(self, Py_off_t(self.bufferSize))
				self.writeEnd = Py_off_t(self.bufferSize)
				written += self.bufferSize
				_set_BlockingIOError(ts, "write could not complete without "+
					"blocking", written)
				goto error
			}
			PyErr_Clear(ts)
			break
		}
		written += n
		remaining -= n
		/* Partial writes can return successfully when interrupted by a
		   signal (see write(2)).  We must run signal handlers before
		   blocking another time, possibly indefinitely. */
		if buffered_CheckSignals(ts) < 0 {
			goto error
		}
	}
	if self.readable != 0 {
		_bufferedreader_reset_buf(self)
	}
	if remaining > 0 {
		copy(self.bufferRoom(remaining), buffer.Buf[written:written+remaining])
		written += remaining
	}
	self.writePos = 0
	/* TODO: sanity check (remaining >= 0) */
	self.writeEnd = Py_off_t(remaining)
	ADJUST_POSITION(self, Py_off_t(remaining))
	self.rawPos = 0

end:
	res = PyLong_FromSsize_t(written)

error:
	LEAVE_BUFFERED(self)
	return res
}

/*
 * BufferedRWPair
 */

/* XXX The usefulness of this (compared to having two separate IO objects) is
 * questionable.
 */

// rwpair is an instance of BufferedRWPair.
type rwpair struct {
	Object
	reader      Value // C's buffered *reader
	writer      Value // C's buffered *writer
	dict        *DictObject
	weakreflist *weakrefList
}

func rwpair_CAST(op Value) *rwpair { return cast[rwpair](op.O) }

/*[clinic input]
_io.BufferedRWPair.__init__
    reader: object
    writer: object
    buffer_size: Py_ssize_t(c_default="DEFAULT_BUFFER_SIZE") = DEFAULT_BUFFER_SIZE
    /

A buffered reader and writer object together.

A buffered reader object and buffered writer object put together to
form a sequential IO object that can read and write. This is typically
used with a socket or two-way pipe.

reader and writer are RawIOBase objects that are readable and
writeable respectively. If the buffer_size is omitted it defaults to
DEFAULT_BUFFER_SIZE.
[clinic start generated code]*/

func _io_BufferedRWPair___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1
	base_tp := find_io_state_by_def(ts, Py_TYPE(self)).PyBufferedRWPair_Type // clinic_state()
	var reader, writer Value
	buffer_size := DEFAULT_BUFFER_SIZE

	if (Py_IS_TYPE(self, base_tp) ||
		isFunc(Py_TYPE(self).TpNew, base_tp.TpNew)) &&
		!_PyArg_NoKeywords(ts, "BufferedRWPair", kwargs) {
		goto exit
	}
	if !_PyArg_CheckPositional(ts, "BufferedRWPair", PyTuple_GET_SIZE(args), 2, 3) {
		goto exit
	}
	reader = args.ObItem[0]
	writer = args.ObItem[1]
	if PyTuple_GET_SIZE(args) < 3 {
		goto skip_optional
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args.ObItem[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		buffer_size = ival
	}
skip_optional:
	return_value = _io_BufferedRWPair___init___impl(ts, rwpair_CAST(self), reader, writer, buffer_size)

exit:
	return return_value
}

func _io_BufferedRWPair___init___impl(ts *ThreadState, self *rwpair, reader, writer Value, buffer_size int) int {
	state := find_io_state_by_def(ts, self.ObType)
	if _PyIOBase_check_readable(ts, state, reader, Py_True).IsNULL() {
		return -1
	}
	if _PyIOBase_check_writable(ts, state, writer, Py_True).IsNULL() {
		return -1
	}

	// orochi: C's format "On" of PyObject_CallFunction: the object and a
	// Py_ssize_t.
	new_reader := PyObject_CallFunctionObjArgs(ts,
		typeValue(state.PyBufferedReader_Type),
		reader, PyLong_FromSsize_t(buffer_size))
	if new_reader.IsNULL() {
		return -1
	}

	new_writer := PyObject_CallFunctionObjArgs(ts,
		typeValue(state.PyBufferedWriter_Type),
		writer, PyLong_FromSsize_t(buffer_size))
	if new_writer.IsNULL() {
		return -1
	}

	/* Release a previous writer before a previous reader, see
	   bufferedrwpair_clear(). */
	self.writer = new_writer
	self.reader = new_reader
	// orochi: one collection finds a dropped writer and reader together, and
	// runs the older one's finalizer first: the reader's would close a shared
	// raw stream before the writer flushes.
	finalizerSwap(ts, new_writer, new_reader)
	return 0
}

func _forward_call(ts *ThreadState, self Value, name Value, args Value) Value {
	var func_, ret Value
	if self.IsNULL() {
		PyErr_SetString(ts, PyExc_ValueError,
			"I/O operation on uninitialized object")
		return NULL
	}

	// orochi: a BufferedRWPair can be made to hold itself. C has no check
	// here and runs out of its stack.
	if _Py_EnterRecursiveCall(ts, " while calling a Python object") != 0 {
		return NULL
	}
	func_ = PyObject_GetAttr(ts, self, name)
	if func_.IsNULL() {
		_Py_LeaveRecursiveCall(ts)
		PyErr_SetObject(ts, PyExc_AttributeError, name)
		return NULL
	}

	ret = PyObject_CallObject(ts, func_, args)
	_Py_LeaveRecursiveCall(ts)
	return ret
}

func bufferedrwpair_read(ts *ThreadState, op Value, args *TupleObject) Value {
	self := rwpair_CAST(op)
	return _forward_call(ts, self.reader, _Py_ID.read.value(), valueOf(args))
}

func bufferedrwpair_peek(ts *ThreadState, op Value, args *TupleObject) Value {
	self := rwpair_CAST(op)
	return _forward_call(ts, self.reader, _Py_ID.peek.value(), valueOf(args))
}

func bufferedrwpair_read1(ts *ThreadState, op Value, args *TupleObject) Value {
	self := rwpair_CAST(op)
	return _forward_call(ts, self.reader, _Py_ID.read1.value(), valueOf(args))
}

func bufferedrwpair_readinto(ts *ThreadState, op Value, args *TupleObject) Value {
	self := rwpair_CAST(op)
	return _forward_call(ts, self.reader, _Py_ID.readinto.value(), valueOf(args))
}

func bufferedrwpair_readinto1(ts *ThreadState, op Value, args *TupleObject) Value {
	self := rwpair_CAST(op)
	return _forward_call(ts, self.reader, _Py_ID.readinto1.value(), valueOf(args))
}

func bufferedrwpair_write(ts *ThreadState, op Value, args *TupleObject) Value {
	self := rwpair_CAST(op)
	return _forward_call(ts, self.writer, _Py_ID.write.value(), valueOf(args))
}

func bufferedrwpair_flush(ts *ThreadState, op Value) Value {
	self := rwpair_CAST(op)
	return _forward_call(ts, self.writer, _Py_ID.flush.value(), NULL)
}

func bufferedrwpair_readable(ts *ThreadState, op Value) Value {
	self := rwpair_CAST(op)
	return _forward_call(ts, self.reader, _Py_ID.readable.value(), NULL)
}

func bufferedrwpair_writable(ts *ThreadState, op Value) Value {
	self := rwpair_CAST(op)
	return _forward_call(ts, self.writer, _Py_ID.writable.value(), NULL)
}

func bufferedrwpair_close(ts *ThreadState, op Value) Value {
	self := rwpair_CAST(op)
	var exc Value
	ret := _forward_call(ts, self.writer, _Py_ID.close.value(), NULL)
	if ret.IsNULL() {
		exc = PyErr_GetRaisedException(ts)
	}
	ret = _forward_call(ts, self.reader, _Py_ID.close.value(), NULL)
	if !exc.IsNULL() {
		_PyErr_ChainExceptions1(ts, exc)
		ret = NULL
	}
	return ret
}

func bufferedrwpair_isatty(ts *ThreadState, op Value) Value {
	self := rwpair_CAST(op)
	ret := _forward_call(ts, self.writer, _Py_ID.isatty.value(), NULL)

	if !Is(ret, Py_False) {
		/* either True or exception */
		return ret
	}

	return _forward_call(ts, self.reader, _Py_ID.isatty.value(), NULL)
}

func bufferedrwpair_closed_get(ts *ThreadState, op Value, _ any) Value {
	self := rwpair_CAST(op)
	if self.writer.IsNULL() {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"the BufferedRWPair object is being garbage-collected")
		return NULL
	}
	// orochi: see _forward_call.
	if _Py_EnterRecursiveCall(ts, " while calling a Python object") != 0 {
		return NULL
	}
	res := held_getattr(ts, self.writer, _Py_ID.closed.value())
	_Py_LeaveRecursiveCall(ts)
	return res
}

/*
 * BufferedRandom
 */

/*[clinic input]
_io.BufferedRandom.__init__
    raw: object
    buffer_size: Py_ssize_t(c_default="DEFAULT_BUFFER_SIZE") = DEFAULT_BUFFER_SIZE

A buffered interface to random access streams.

The constructor creates a reader and writer for a seekable stream,
raw, given in the first argument. If the buffer_size is omitted it
defaults to DEFAULT_BUFFER_SIZE.
[clinic start generated code]*/

var _io_BufferedRandom___init___parser = _PyArg_Parser{
	keywords: []string{"raw", "buffer_size"},
	fname:    "BufferedRandom",
}

func _io_BufferedRandom___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1
	var argsbuf [2]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 1
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var raw Value
	buffer_size := DEFAULT_BUFFER_SIZE

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &_io_BufferedRandom___init___parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	raw = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, fastargs[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		buffer_size = ival
	}
skip_optional_pos:
	return_value = _io_BufferedRandom___init___impl(ts, buffered_CAST(self), raw, buffer_size)

exit:
	return return_value
}

func _io_BufferedRandom___init___impl(ts *ThreadState, self *buffered, raw Value, buffer_size int) int {
	if !bufferedEnterInit(ts, self) {
		return -1
	}
	defer LEAVE_BUFFERED(self)

	self.ok = 0
	self.detached = 0

	state := find_io_state_by_def(ts, self.ObType)
	if _PyIOBase_check_seekable(ts, state, raw, Py_True).IsNULL() {
		return -1
	}
	if _PyIOBase_check_readable(ts, state, raw, Py_True).IsNULL() {
		return -1
	}
	if _PyIOBase_check_writable(ts, state, raw, Py_True).IsNULL() {
		return -1
	}

	self.raw = raw
	self.bufferSize = buffer_size
	self.readable = 1
	self.writable = 1

	if _buffered_init(ts, self) < 0 {
		return -1
	}
	_bufferedreader_reset_buf(self)
	_bufferedwriter_reset_buf(self)
	self.pos = 0

	self.fastClosedChecks = 0
	if self.ObType == state.PyBufferedRandom_Type &&
		Py_IS_TYPE(raw, state.PyFileIO_Type) {
		self.fastClosedChecks = 1
	}

	fileWriterBuffered(self) // orochi: dropped_files.go
	self.ok = 1
	return 0
}

var bufferediobase_methods = []PyMethodDef{
	{MlName: "detach", MlMeth: methMethod(_io__BufferedIOBase_detach), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io__BufferedIOBase_detach__doc__},
	{MlName: "read", MlMeth: methMethod(_io__BufferedIOBase_read), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io__BufferedIOBase_read__doc__},
	{MlName: "read1", MlMeth: methMethod(_io__BufferedIOBase_read1), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io__BufferedIOBase_read1__doc__},
	{MlName: "readinto", MlMeth: methO(_io__BufferedIOBase_readinto), MlFlags: METH_O, MlDoc: _io__BufferedIOBase_readinto__doc__},
	{MlName: "readinto1", MlMeth: methO(_io__BufferedIOBase_readinto1), MlFlags: METH_O, MlDoc: _io__BufferedIOBase_readinto1__doc__},
	{MlName: "write", MlMeth: methMethod(_io__BufferedIOBase_write), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io__BufferedIOBase_write__doc__},
}

// PyBufferedIOBase_Type is _io._BufferedIOBase (C's bufferediobase_spec).
var PyBufferedIOBase_Type TypeObject

var bufferedreader_methods = []PyMethodDef{
	/* BufferedIOMixin methods */
	{MlName: "detach", MlMeth: methNoargs(_io__Buffered_detach), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_detach__doc__},
	{MlName: "flush", MlMeth: methNoargs(_io__Buffered_simple_flush), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_simple_flush__doc__},
	{MlName: "close", MlMeth: methNoargs(_io__Buffered_close), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_close__doc__},
	{MlName: "seekable", MlMeth: methNoargs(_io__Buffered_seekable), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_seekable__doc__},
	{MlName: "readable", MlMeth: methNoargs(_io__Buffered_readable), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_readable__doc__},
	{MlName: "fileno", MlMeth: methNoargs(_io__Buffered_fileno), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_fileno__doc__},
	{MlName: "isatty", MlMeth: methNoargs(_io__Buffered_isatty), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_isatty__doc__},
	{MlName: "_dealloc_warn", MlMeth: methO(_io__Buffered__dealloc_warn), MlFlags: METH_O, MlDoc: _io__Buffered__dealloc_warn__doc__},

	{MlName: "read", MlMeth: methFastcall(_io__Buffered_read), MlFlags: METH_FASTCALL, MlDoc: _io__Buffered_read__doc__},
	{MlName: "peek", MlMeth: methFastcall(_io__Buffered_peek), MlFlags: METH_FASTCALL, MlDoc: _io__Buffered_peek__doc__},
	{MlName: "read1", MlMeth: methFastcall(_io__Buffered_read1), MlFlags: METH_FASTCALL, MlDoc: _io__Buffered_read1__doc__},
	{MlName: "readinto", MlMeth: methO(_io__Buffered_readinto), MlFlags: METH_O, MlDoc: _io__Buffered_readinto__doc__},
	{MlName: "readinto1", MlMeth: methO(_io__Buffered_readinto1), MlFlags: METH_O, MlDoc: _io__Buffered_readinto1__doc__},
	{MlName: "readline", MlMeth: methFastcall(_io__Buffered_readline), MlFlags: METH_FASTCALL, MlDoc: _io__Buffered_readline__doc__},
	{MlName: "seek", MlMeth: methFastcall(_io__Buffered_seek), MlFlags: METH_FASTCALL, MlDoc: _io__Buffered_seek__doc__},
	{MlName: "tell", MlMeth: methNoargs(_io__Buffered_tell), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_tell__doc__},
	{MlName: "truncate", MlMeth: methMethod(_io__Buffered_truncate), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io__Buffered_truncate__doc__},
	{MlName: "__sizeof__", MlMeth: methNoargs(_io__Buffered___sizeof__), MlFlags: METH_NOARGS, MlDoc: _io__Buffered___sizeof____doc__},

	{MlName: "__getstate__", MlMeth: methNoargs(_PyIOBase_cannot_pickle), MlFlags: METH_NOARGS},
}

// bufferedRawMember is the member raw of the buffered types (_Py_T_OBJECT,
// Py_READONLY).
var bufferedRawMember = readonlyMember(objectMember[buffered]("raw", func(o *buffered) *Value { return &o.raw }, ""))

// bufferedFinalizingMember is the member _finalizing of the buffered types
// (Py_T_BOOL).
var bufferedFinalizingMember = boolMember[buffered]("_finalizing", func(o *buffered) *bool { return &o.finalizing }, "")

// orochi: the members __weaklistoffset__ and __dictoffset__ of the
// buffered types are their tp_weaklistoffset and tp_dictoffset (see init),
// as PyType_FromMetaclass makes them.

var bufferedreader_members = []PyMemberDef{
	bufferedRawMember,
	bufferedFinalizingMember,
}

var bufferedreader_getset = []PyGetSetDef{
	{Name: "closed", Get: _io__Buffered_closed_get},
	{Name: "name", Get: _io__Buffered_name_get},
	{Name: "mode", Get: _io__Buffered_mode_get},
}

// PyBufferedReader_Type is _io.BufferedReader (C's bufferedreader_spec).
var PyBufferedReader_Type TypeObject

var bufferedwriter_methods = []PyMethodDef{
	/* BufferedIOMixin methods */
	{MlName: "close", MlMeth: methNoargs(_io__Buffered_close), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_close__doc__},
	{MlName: "detach", MlMeth: methNoargs(_io__Buffered_detach), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_detach__doc__},
	{MlName: "seekable", MlMeth: methNoargs(_io__Buffered_seekable), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_seekable__doc__},
	{MlName: "writable", MlMeth: methNoargs(_io__Buffered_writable), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_writable__doc__},
	{MlName: "fileno", MlMeth: methNoargs(_io__Buffered_fileno), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_fileno__doc__},
	{MlName: "isatty", MlMeth: methNoargs(_io__Buffered_isatty), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_isatty__doc__},
	{MlName: "_dealloc_warn", MlMeth: methO(_io__Buffered__dealloc_warn), MlFlags: METH_O, MlDoc: _io__Buffered__dealloc_warn__doc__},

	{MlName: "write", MlMeth: methO(_io_BufferedWriter_write), MlFlags: METH_O, MlDoc: _io_BufferedWriter_write__doc__},
	{MlName: "truncate", MlMeth: methMethod(_io__Buffered_truncate), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io__Buffered_truncate__doc__},
	{MlName: "flush", MlMeth: methNoargs(_io__Buffered_flush), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_flush__doc__},
	{MlName: "seek", MlMeth: methFastcall(_io__Buffered_seek), MlFlags: METH_FASTCALL, MlDoc: _io__Buffered_seek__doc__},
	{MlName: "tell", MlMeth: methNoargs(_io__Buffered_tell), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_tell__doc__},
	{MlName: "__sizeof__", MlMeth: methNoargs(_io__Buffered___sizeof__), MlFlags: METH_NOARGS, MlDoc: _io__Buffered___sizeof____doc__},

	{MlName: "__getstate__", MlMeth: methNoargs(_PyIOBase_cannot_pickle), MlFlags: METH_NOARGS},
}

var bufferedwriter_members = []PyMemberDef{
	bufferedRawMember,
	bufferedFinalizingMember,
}

var bufferedwriter_getset = []PyGetSetDef{
	{Name: "closed", Get: _io__Buffered_closed_get},
	{Name: "name", Get: _io__Buffered_name_get},
	{Name: "mode", Get: _io__Buffered_mode_get},
}

// PyBufferedWriter_Type is _io.BufferedWriter (C's bufferedwriter_spec).
var PyBufferedWriter_Type TypeObject

var bufferedrwpair_methods = []PyMethodDef{
	{MlName: "read", MlMeth: methVarargs(bufferedrwpair_read), MlFlags: METH_VARARGS},
	{MlName: "peek", MlMeth: methVarargs(bufferedrwpair_peek), MlFlags: METH_VARARGS},
	{MlName: "read1", MlMeth: methVarargs(bufferedrwpair_read1), MlFlags: METH_VARARGS},
	{MlName: "readinto", MlMeth: methVarargs(bufferedrwpair_readinto), MlFlags: METH_VARARGS},
	{MlName: "readinto1", MlMeth: methVarargs(bufferedrwpair_readinto1), MlFlags: METH_VARARGS},

	{MlName: "write", MlMeth: methVarargs(bufferedrwpair_write), MlFlags: METH_VARARGS},
	{MlName: "flush", MlMeth: methNoargs(bufferedrwpair_flush), MlFlags: METH_NOARGS},

	{MlName: "readable", MlMeth: methNoargs(bufferedrwpair_readable), MlFlags: METH_NOARGS},
	{MlName: "writable", MlMeth: methNoargs(bufferedrwpair_writable), MlFlags: METH_NOARGS},

	{MlName: "close", MlMeth: methNoargs(bufferedrwpair_close), MlFlags: METH_NOARGS},
	{MlName: "isatty", MlMeth: methNoargs(bufferedrwpair_isatty), MlFlags: METH_NOARGS},
}

// orochi: bufferedrwpair_members, __weaklistoffset__ and __dictoffset__,
// are tp_weaklistoffset and tp_dictoffset of the type (see init).

var bufferedrwpair_getset = []PyGetSetDef{
	{Name: "closed", Get: bufferedrwpair_closed_get},
}

// PyBufferedRWPair_Type is _io.BufferedRWPair (C's bufferedrwpair_spec).
var PyBufferedRWPair_Type TypeObject

var bufferedrandom_methods = []PyMethodDef{
	/* BufferedIOMixin methods */
	{MlName: "close", MlMeth: methNoargs(_io__Buffered_close), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_close__doc__},
	{MlName: "detach", MlMeth: methNoargs(_io__Buffered_detach), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_detach__doc__},
	{MlName: "seekable", MlMeth: methNoargs(_io__Buffered_seekable), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_seekable__doc__},
	{MlName: "readable", MlMeth: methNoargs(_io__Buffered_readable), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_readable__doc__},
	{MlName: "writable", MlMeth: methNoargs(_io__Buffered_writable), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_writable__doc__},
	{MlName: "fileno", MlMeth: methNoargs(_io__Buffered_fileno), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_fileno__doc__},
	{MlName: "isatty", MlMeth: methNoargs(_io__Buffered_isatty), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_isatty__doc__},
	{MlName: "_dealloc_warn", MlMeth: methO(_io__Buffered__dealloc_warn), MlFlags: METH_O, MlDoc: _io__Buffered__dealloc_warn__doc__},

	{MlName: "flush", MlMeth: methNoargs(_io__Buffered_flush), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_flush__doc__},

	{MlName: "seek", MlMeth: methFastcall(_io__Buffered_seek), MlFlags: METH_FASTCALL, MlDoc: _io__Buffered_seek__doc__},
	{MlName: "tell", MlMeth: methNoargs(_io__Buffered_tell), MlFlags: METH_NOARGS, MlDoc: _io__Buffered_tell__doc__},
	{MlName: "truncate", MlMeth: methMethod(_io__Buffered_truncate), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io__Buffered_truncate__doc__},
	{MlName: "read", MlMeth: methFastcall(_io__Buffered_read), MlFlags: METH_FASTCALL, MlDoc: _io__Buffered_read__doc__},
	{MlName: "read1", MlMeth: methFastcall(_io__Buffered_read1), MlFlags: METH_FASTCALL, MlDoc: _io__Buffered_read1__doc__},
	{MlName: "readinto", MlMeth: methO(_io__Buffered_readinto), MlFlags: METH_O, MlDoc: _io__Buffered_readinto__doc__},
	{MlName: "readinto1", MlMeth: methO(_io__Buffered_readinto1), MlFlags: METH_O, MlDoc: _io__Buffered_readinto1__doc__},
	{MlName: "readline", MlMeth: methFastcall(_io__Buffered_readline), MlFlags: METH_FASTCALL, MlDoc: _io__Buffered_readline__doc__},
	{MlName: "peek", MlMeth: methFastcall(_io__Buffered_peek), MlFlags: METH_FASTCALL, MlDoc: _io__Buffered_peek__doc__},
	{MlName: "write", MlMeth: methO(_io_BufferedWriter_write), MlFlags: METH_O, MlDoc: _io_BufferedWriter_write__doc__},
	{MlName: "__sizeof__", MlMeth: methNoargs(_io__Buffered___sizeof__), MlFlags: METH_NOARGS, MlDoc: _io__Buffered___sizeof____doc__},

	{MlName: "__getstate__", MlMeth: methNoargs(_PyIOBase_cannot_pickle), MlFlags: METH_NOARGS},
}

var bufferedrandom_members = []PyMemberDef{
	bufferedRawMember,
	bufferedFinalizingMember,
}

var bufferedrandom_getset = []PyGetSetDef{
	{Name: "closed", Get: _io__Buffered_closed_get},
	{Name: "name", Get: _io__Buffered_name_get},
	{Name: "mode", Get: _io__Buffered_mode_get},
}

// PyBufferedRandom_Type is _io.BufferedRandom (C's bufferedrandom_spec).
var PyBufferedRandom_Type TypeObject

// bufferedLayout is the layout of the instances of the buffered types.
func bufferedLayout() *layout {
	return layoutOfWeak(unsafe.Offsetof(buffered{}.dict), func(o *buffered) **weakrefList { return &o.weakreflist })
}

func init() {
	/* Do not set Py_TPFLAGS_HAVE_GC so that tp_traverse and tp_clear are inherited */
	PyBufferedIOBase_Type = TypeObject{
		TpName:    "_io._BufferedIOBase",
		specSlots: true,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:     bufferediobase_doc,
		TpMethods: bufferediobase_methods,
		TpBase:    &PyIOBase_Type,
	}
	registerStaticType(&PyBufferedIOBase_Type)

	PyBufferedReader_Type = TypeObject{
		TpName:      "_io.BufferedReader",
		specSlots:   true,
		TpBasicsize: 152, // sizeof(buffered)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpRepr:           buffered_repr,
		TpDoc:            _io_BufferedReader___init____doc__,
		TpIternext:       buffered_iternext,
		TpMethods:        bufferedreader_methods,
		TpMembers:        bufferedreader_members,
		TpGetset:         bufferedreader_getset,
		TpInit:           _io_BufferedReader___init__,
		TpBase:           &PyBufferedIOBase_Type,
		TpDictoffset:     136, // offsetof(buffered, dict)
		TpWeaklistoffset: 144, // offsetof(buffered, weakreflist)
		layout:           bufferedLayout(),
	}
	registerStaticType(&PyBufferedReader_Type)

	PyBufferedWriter_Type = TypeObject{
		TpName:      "_io.BufferedWriter",
		specSlots:   true,
		TpBasicsize: 152, // sizeof(buffered)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpRepr:           buffered_repr,
		TpDoc:            _io_BufferedWriter___init____doc__,
		TpMethods:        bufferedwriter_methods,
		TpMembers:        bufferedwriter_members,
		TpGetset:         bufferedwriter_getset,
		TpInit:           _io_BufferedWriter___init__,
		TpBase:           &PyBufferedIOBase_Type,
		TpDictoffset:     136, // offsetof(buffered, dict)
		TpWeaklistoffset: 144, // offsetof(buffered, weakreflist)
		layout:           bufferedLayout(),
	}
	registerStaticType(&PyBufferedWriter_Type)

	PyBufferedRWPair_Type = TypeObject{
		TpName:      "_io.BufferedRWPair",
		specSlots:   true,
		TpBasicsize: 48, // sizeof(rwpair)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:            _io_BufferedRWPair___init____doc__,
		TpMethods:        bufferedrwpair_methods,
		TpGetset:         bufferedrwpair_getset,
		TpInit:           _io_BufferedRWPair___init__,
		TpBase:           &PyBufferedIOBase_Type,
		TpDictoffset:     32, // offsetof(rwpair, dict)
		TpWeaklistoffset: 40, // offsetof(rwpair, weakreflist)
		layout:           layoutOfWeak(unsafe.Offsetof(rwpair{}.dict), func(o *rwpair) **weakrefList { return &o.weakreflist }),
	}
	registerStaticType(&PyBufferedRWPair_Type)

	PyBufferedRandom_Type = TypeObject{
		TpName:      "_io.BufferedRandom",
		specSlots:   true,
		TpBasicsize: 152, // sizeof(buffered)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpRepr:           buffered_repr,
		TpDoc:            _io_BufferedRandom___init____doc__,
		TpIternext:       buffered_iternext,
		TpMethods:        bufferedrandom_methods,
		TpMembers:        bufferedrandom_members,
		TpGetset:         bufferedrandom_getset,
		TpInit:           _io_BufferedRandom___init__,
		TpBase:           &PyBufferedIOBase_Type,
		TpDictoffset:     136, // offsetof(buffered, dict)
		TpWeaklistoffset: 144, // offsetof(buffered, weakreflist)
		layout:           bufferedLayout(),
	}
	registerStaticType(&PyBufferedRandom_Type)
}

/* --- The documentation (Modules/_io/bufferedio.c, clinic) ------------ */

const bufferediobase_doc = "Base class for buffered IO objects.\n" +
	"\n" +
	"The main difference with RawIOBase is that the read() method\n" +
	"supports omitting the size argument, and does not have a default\n" +
	"implementation that defers to readinto().\n" +
	"\n" +
	"In addition, read(), readinto() and write() may raise\n" +
	"BlockingIOError if the underlying raw stream is in non-blocking\n" +
	"mode and not ready; unlike their raw counterparts, they will never\n" +
	"return None.\n" +
	"\n" +
	"A typical implementation should not inherit from a RawIOBase\n" +
	"implementation, but wrap one.\n"

const _io__BufferedIOBase_readinto__doc__ = "readinto($self, buffer, /)\n" +
	"--\n" +
	"\n"

const _io__BufferedIOBase_readinto1__doc__ = "readinto1($self, buffer, /)\n" +
	"--\n" +
	"\n"

const _io__BufferedIOBase_detach__doc__ = "detach($self, /)\n" +
	"--\n" +
	"\n" +
	"Disconnect this buffer from its underlying raw stream and return it.\n" +
	"\n" +
	"After the raw stream has been detached, the buffer is in an unusable\n" +
	"state."

const _io__BufferedIOBase_read__doc__ = "read($self, size=-1, /)\n" +
	"--\n" +
	"\n" +
	"Read and return up to n bytes.\n" +
	"\n" +
	"If the size argument is omitted, None, or negative, read and\n" +
	"return all data until EOF.\n" +
	"\n" +
	"If the size argument is positive, and the underlying raw stream is\n" +
	"not 'interactive', multiple raw reads may be issued to satisfy\n" +
	"the byte count (unless EOF is reached first).\n" +
	"However, for interactive raw streams (as well as sockets and pipes),\n" +
	"at most one raw read will be issued, and a short result does not\n" +
	"imply that EOF is imminent.\n" +
	"\n" +
	"Return an empty bytes object on EOF.\n" +
	"\n" +
	"Return None if the underlying raw stream was open in non-blocking\n" +
	"mode and no data is available at the moment."

const _io__BufferedIOBase_read1__doc__ = "read1($self, size=-1, /)\n" +
	"--\n" +
	"\n" +
	"Read and return up to size bytes, with at most one read() call to the underlying raw stream.\n" +
	"\n" +
	"Return an empty bytes object on EOF.\n" +
	"A short result does not imply that EOF is imminent."

const _io__BufferedIOBase_write__doc__ = "write($self, b, /)\n" +
	"--\n" +
	"\n" +
	"Write buffer b to the IO stream.\n" +
	"\n" +
	"Return the number of bytes written, which is always\n" +
	"the length of b in bytes.\n" +
	"\n" +
	"Raise BlockingIOError if the buffer is full and the\n" +
	"underlying raw stream cannot accept more data at the moment."

const _io__Buffered___sizeof____doc__ = "__sizeof__($self, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered__dealloc_warn__doc__ = "_dealloc_warn($self, source, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_simple_flush__doc__ = "flush($self, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_close__doc__ = "close($self, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_detach__doc__ = "detach($self, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_seekable__doc__ = "seekable($self, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_readable__doc__ = "readable($self, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_writable__doc__ = "writable($self, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_fileno__doc__ = "fileno($self, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_isatty__doc__ = "isatty($self, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_flush__doc__ = "flush($self, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_peek__doc__ = "peek($self, size=0, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_read__doc__ = "read($self, size=-1, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_read1__doc__ = "read1($self, size=-1, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_readinto__doc__ = "readinto($self, buffer, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_readinto1__doc__ = "readinto1($self, buffer, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_readline__doc__ = "readline($self, size=-1, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_tell__doc__ = "tell($self, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_seek__doc__ = "seek($self, target, whence=0, /)\n" +
	"--\n" +
	"\n"

const _io__Buffered_truncate__doc__ = "truncate($self, pos=None, /)\n" +
	"--\n" +
	"\n"

const _io_BufferedReader___init____doc__ = "BufferedReader(raw, buffer_size=DEFAULT_BUFFER_SIZE)\n" +
	"--\n" +
	"\n" +
	"Create a new buffered reader using the given readable raw IO object."

const _io_BufferedWriter___init____doc__ = "BufferedWriter(raw, buffer_size=DEFAULT_BUFFER_SIZE)\n" +
	"--\n" +
	"\n" +
	"A buffer for a writeable sequential RawIO object.\n" +
	"\n" +
	"The constructor creates a BufferedWriter for the given writeable raw\n" +
	"stream. If the buffer_size is not given, it defaults to\n" +
	"DEFAULT_BUFFER_SIZE."

const _io_BufferedWriter_write__doc__ = "write($self, buffer, /)\n" +
	"--\n" +
	"\n"

const _io_BufferedRWPair___init____doc__ = "BufferedRWPair(reader, writer, buffer_size=DEFAULT_BUFFER_SIZE, /)\n" +
	"--\n" +
	"\n" +
	"A buffered reader and writer object together.\n" +
	"\n" +
	"A buffered reader object and buffered writer object put together to\n" +
	"form a sequential IO object that can read and write. This is typically\n" +
	"used with a socket or two-way pipe.\n" +
	"\n" +
	"reader and writer are RawIOBase objects that are readable and\n" +
	"writeable respectively. If the buffer_size is omitted it defaults to\n" +
	"DEFAULT_BUFFER_SIZE."

const _io_BufferedRandom___init____doc__ = "BufferedRandom(raw, buffer_size=DEFAULT_BUFFER_SIZE)\n" +
	"--\n" +
	"\n" +
	"A buffered interface to random access streams.\n" +
	"\n" +
	"The constructor creates a reader and writer for a seekable stream,\n" +
	"raw, given in the first argument. If the buffer_size is omitted it\n" +
	"defaults to DEFAULT_BUFFER_SIZE."
