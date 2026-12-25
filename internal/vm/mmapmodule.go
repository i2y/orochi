//go:build darwin || linux

// Translates Modules/mmapmodule.c and Modules/clinic/mmapmodule.c.h of
// CPython 3.15.3 on Unix: the mmap module and its mmap type. The platform
// constants, mremap and macOS's F_FULLFSYNC are in mmapmodule_darwin.go and
// mmapmodule_linux.go.
//
// orochi: how this differs from CPython, and what is left out:
//   - The Windows half of mmapmodule.c is left out (the build constraint
//     above): named mappings, handles, __sizeof__ and _protect are
//     Windows-only.
//   - mmap.mmap is a static type shared by all interpreters, as array.array
//     is (arraymodule.go). CPython makes it a heap type per module
//     object with PyType_FromModuleAndSpec. It stands for that heap type (see
//     specSlots of TypeObject): Python code sees the __flags__ and the
//     __module__ of a heap type.
//   - mmap_object_dealloc has no counterpart in the type (Go's collector
//     frees the object). A Go cleanup (runtime.AddCleanup) closes the
//     duplicated fd and unmaps the mapping of an object that is collected
//     while open, through the shared mmap_resource. CPython's critical
//     sections have no counterpart: orochi's interpreter lock serializes
//     Python code, and the cleanup cannot run while a method holds the
//     object.
//   - HANDLE_INVALID_MEM is Windows SEH only. On Unix a mapping whose
//     backing file is truncated can raise SIGBUS in CPython and orochi
//     alike, so the safe_* wrappers are plain Go memory operations.
//   - Both target systems have MAP_ANONYMOUS, so the fallback that opens
//     /dev/zero for anonymous memory is not translated.

package vm

import (
	"bytes"
	"math"
	"runtime"
	"strings"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"
)

/*[clinic input]
module mmap
class mmap.mmap "mmap_object *" ""
[clinic start generated code]*/
/*[clinic end generated code: output=da39a3ee5e6b4b0d input=82a9f8a529905b9b]*/

type access_mode int

const (
	ACCESS_DEFAULT access_mode = 0
	ACCESS_READ    access_mode = 1
	ACCESS_WRITE   access_mode = 2
	ACCESS_COPY    access_mode = 3
)

// mmap_resource is the open Unix resource of an mmap object: the mapping
// and the duplicated file descriptor. It is shared with the Go cleanup so
// that the cleanup argument does not keep the Python object alive (orochi:
// see the header).
type mmap_resource struct {
	data []byte // the whole mapping, or nil once closed
	fd   int    // the duplicated fd, or -1
}

type mmap_object struct {
	Object
	size        int   // relative to offset
	pos         int   // relative to offset
	offset      int64 // off_t
	exports     atomic.Int32
	resource    *mmap_resource
	trackfd     bool
	flags       int
	weakreflist *weakrefList
	access      access_mode
	// orochi: the memoryviews that hold exports (memoryview_exports.go).
	views memoryview_exports
}

func mmap_object_CAST(op Value) *mmap_object { return cast[mmap_object](op.O) }

// _As_Py_ssize_t returns a Py_ssize_t from the object arg. This conversion
// logic is similar to what AC uses for Py_ssize_t arguments. It returns -1
// on error; use PyErr_Occurred to disambiguate.
func _As_Py_ssize_t(ts *ThreadState, arg Value) int {
	ival := -1
	iobj := _PyNumber_Index(ts, arg)
	if !iobj.IsNULL() {
		ival = PyLong_AsSsize_t(ts, iobj)
	}
	return ival
}

// mmap_close_resource is the Unix resource release of mmap_object_dealloc
// and mmap.close: close fd first, then unmap data. Errors are ignored, as
// they are in C.
func mmap_close_resource(fd int, data []byte) {
	if fd >= 0 {
		_ = unix.Close(fd)
	}
	if data != nil {
		_ = unix.Munmap(data)
	}
}

// mmap_cleanup stands for mmap_object_dealloc when an mmap object is
// collected: it closes the resource that resource holds. orochi: see the
// header; it runs outside Python, on the goroutine of Go's cleanups.
func mmap_cleanup(resource *mmap_resource) {
	fd := resource.fd
	data := resource.data
	resource.fd = -1
	resource.data = nil
	mmap_close_resource(fd, data)
}

func mmap_check_valid(ts *ThreadState, self *mmap_object) bool {
	if self.resource == nil || self.resource.data == nil {
		PyErr_SetString(ts, PyExc_ValueError, "mmap closed or invalid")
		return false
	}
	return true
}

func mmap_data(self *mmap_object) []byte { return self.resource.data }

/*[clinic input]
@critical_section
mmap.mmap.close
[clinic start generated code]*/

func mmap_mmap_close_impl(ts *ThreadState, self *mmap_object) Value {
	if self.exports.Load() > 0 {
		// orochi: a memoryview that only a finished expression referred to
		// has released its export in CPython by now (its reference count is
		// zero). orochi gives back the exports of the views that nothing
		// refers to, synchronously (the dead temporary registers dropped,
		// the heap collected); live views keep theirs, as in CPython. mmap
		// keeps this exact check in every mode: releasing a mapping under a
		// live view would crash. See memoryview_settle_exports.
		memoryview_settle_exports(ts, nil, &self.views, "mmap")
	}
	if self.exports.Load() > 0 {
		PyErr_SetString(ts, PyExc_BufferError, "cannot close exported pointers exist")
		return NULL
	}
	resource := self.resource
	fd := resource.fd
	data := resource.data
	resource.fd = -1
	resource.data = nil
	_save := PyEval_SaveThread(ts)
	mmap_close_resource(fd, data)
	PyEval_RestoreThread(_save)
	return Py_None
}

const mmap_mmap_close__doc__ = "close($self, /)\n--\n\n"

func mmap_mmap_close(ts *ThreadState, self Value) Value {
	return mmap_mmap_close_impl(ts, mmap_object_CAST(self))
}

/*[clinic input]
@critical_section
mmap.mmap.read_byte
[clinic start generated code]*/

func mmap_mmap_read_byte_impl(ts *ThreadState, self *mmap_object) Value {
	if !mmap_check_valid(ts, self) {
		return NULL
	}
	if self.pos >= self.size {
		PyErr_SetString(ts, PyExc_ValueError, "read byte out of range")
		return NULL
	}
	dest := mmap_data(self)[self.pos]
	self.pos++
	return PyLong_FromLong(int64(dest))
}

const mmap_mmap_read_byte__doc__ = "read_byte($self, /)\n--\n\n"

func mmap_mmap_read_byte(ts *ThreadState, self Value) Value {
	return mmap_mmap_read_byte_impl(ts, mmap_object_CAST(self))
}

/*[clinic input]
@critical_section
mmap.mmap.readline
[clinic start generated code]*/

func mmap_mmap_readline_impl(ts *ThreadState, self *mmap_object) Value {
	if !mmap_check_valid(ts, self) {
		return NULL
	}
	remaining := 0
	if self.pos < self.size {
		remaining = self.size - self.pos
	}
	if remaining == 0 {
		return bytes_get_empty() // Py_GetConstant(Py_CONSTANT_EMPTY_BYTES)
	}
	data := mmap_data(self)
	start := self.pos
	end := self.size
	if eol := bytes.IndexByte(data[start:start+remaining], '\n'); eol >= 0 {
		end = start + eol + 1
	}
	result := bytesCopy(data[start:end])
	self.pos += end - start
	return result
}

const mmap_mmap_readline__doc__ = "readline($self, /)\n--\n\n"

func mmap_mmap_readline(ts *ThreadState, self Value) Value {
	return mmap_mmap_readline_impl(ts, mmap_object_CAST(self))
}

/*[clinic input]
@critical_section
mmap.mmap.read

  n as num_bytes: object(converter='_Py_convert_optional_to_ssize_t', type='Py_ssize_t', c_default='PY_SSIZE_T_MAX') = None
  /
[clinic start generated code]*/

func mmap_mmap_read_impl(ts *ThreadState, self *mmap_object, num_bytes int) Value {
	if !mmap_check_valid(ts, self) {
		return NULL
	}

	/* silently 'adjust' out-of-range requests */
	remaining := 0
	if self.pos < self.size {
		remaining = self.size - self.pos
	}
	if num_bytes < 0 || num_bytes > remaining {
		num_bytes = remaining
	}
	if num_bytes == 0 {
		// The position can be behind the end after resize().
		return bytes_get_empty()
	}
	result := bytesCopy(mmap_data(self)[self.pos : self.pos+num_bytes])
	self.pos += num_bytes
	return result
}

const mmap_mmap_read__doc__ = "read($self, n=None, /)\n--\n\n"

func mmap_mmap_read(ts *ThreadState, self Value, args []Value) Value {
	num_bytes := math.MaxInt
	if !_PyArg_CheckPositional(ts, "read", len(args), 0, 1) {
		return NULL
	}
	if len(args) >= 1 && _Py_convert_optional_to_ssize_t(ts, args[0], &num_bytes) == 0 {
		return NULL
	}
	return mmap_mmap_read_impl(ts, mmap_object_CAST(self), num_bytes)
}

func mmap_gfind_lock_held(ts *ThreadState, self *mmap_object, view *Py_buffer, start_obj, end_obj Value, reverse bool) Value {
	start := self.pos
	end := self.size

	if !mmap_check_valid(ts, self) {
		return NULL
	}
	if !Is(start_obj, Py_None) {
		start = _As_Py_ssize_t(ts, start_obj)
		if start == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}

		if !Is(end_obj, Py_None) {
			end = _As_Py_ssize_t(ts, end_obj)
			if end == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
		}
	}

	if start < 0 {
		start += self.size
	}
	if start < 0 {
		start = 0
	}

	if end < 0 {
		end += self.size
	}
	if end < 0 {
		end = 0
	} else if end > self.size {
		end = self.size
	}

	if !mmap_check_valid(ts, self) {
		return NULL
	}
	if end < start {
		return PyLong_FromSsize_t(-1)
	}
	data := mmap_data(self)[start:end]
	needle := view.Buf[:view.Len]
	index := 0
	if reverse {
		index = _PyBytes_ReverseFind(data, needle, start)
	} else {
		index = _PyBytes_Find(data, needle, start)
	}
	return PyLong_FromSsize_t(index)
}

/*[clinic input]
@critical_section
mmap.mmap.find

  view: Py_buffer
  start: object = None
  end: object = None
  /
[clinic start generated code]*/

func mmap_mmap_find_impl(ts *ThreadState, self *mmap_object, view *Py_buffer, start, end Value) Value {
	return mmap_gfind_lock_held(ts, self, view, start, end, false)
}

const mmap_mmap_find__doc__ = "find($self, view, start=None, end=None, /)\n--\n\n"

func mmap_mmap_find(ts *ThreadState, self Value, args []Value) Value {
	var view Py_buffer
	start := Py_None
	end := Py_None
	if !_PyArg_CheckPositional(ts, "find", len(args), 1, 3) {
		return NULL
	}
	if PyObject_GetBuffer(ts, args[0], &view, PyBUF_SIMPLE) != 0 {
		return NULL
	}
	defer PyBuffer_Release(ts, &view)
	if len(args) >= 2 {
		start = args[1]
	}
	if len(args) >= 3 {
		end = args[2]
	}
	return mmap_mmap_find_impl(ts, mmap_object_CAST(self), &view, start, end)
}

/*[clinic input]
@critical_section
mmap.mmap.rfind = mmap.mmap.find
[clinic start generated code]*/

func mmap_mmap_rfind_impl(ts *ThreadState, self *mmap_object, view *Py_buffer, start, end Value) Value {
	return mmap_gfind_lock_held(ts, self, view, start, end, true)
}

const mmap_mmap_rfind__doc__ = "rfind($self, view, start=None, end=None, /)\n--\n\n"

func mmap_mmap_rfind(ts *ThreadState, self Value, args []Value) Value {
	var view Py_buffer
	start := Py_None
	end := Py_None
	if !_PyArg_CheckPositional(ts, "rfind", len(args), 1, 3) {
		return NULL
	}
	if PyObject_GetBuffer(ts, args[0], &view, PyBUF_SIMPLE) != 0 {
		return NULL
	}
	defer PyBuffer_Release(ts, &view)
	if len(args) >= 2 {
		start = args[1]
	}
	if len(args) >= 3 {
		end = args[2]
	}
	return mmap_mmap_rfind_impl(ts, mmap_object_CAST(self), &view, start, end)
}

func is_writable(ts *ThreadState, self *mmap_object) bool {
	if self.access != ACCESS_READ {
		return true
	}
	PyErr_Format(ts, PyExc_TypeError, "mmap can't modify a readonly memory map.")
	return false
}

func is_resizeable(ts *ThreadState, self *mmap_object) bool {
	if self.exports.Load() > 0 {
		// orochi: the exports of temporary memoryviews that CPython has
		// released already (see mmap_mmap_close_impl).
		memoryview_settle_exports(ts, nil, &self.views, "mmap")
	}
	if self.exports.Load() > 0 {
		PyErr_SetString(ts, PyExc_BufferError,
			"mmap can't resize with extant buffers exported.")
		return false
	}
	if !self.trackfd {
		PyErr_SetString(ts, PyExc_ValueError,
			"mmap can't resize with trackfd=False.")
		return false
	}
	if self.access == ACCESS_WRITE || self.access == ACCESS_DEFAULT {
		return true
	}
	PyErr_Format(ts, PyExc_TypeError,
		"mmap can't resize a readonly or copy-on-write memory map.")
	return false
}

/*[clinic input]
@critical_section
mmap.mmap.write

    bytes as data: Py_buffer
    /
[clinic start generated code]*/

func mmap_mmap_write_impl(ts *ThreadState, self *mmap_object, data *Py_buffer) Value {
	if !mmap_check_valid(ts, self) {
		return NULL
	}
	if !is_writable(ts, self) {
		return NULL
	}

	if self.pos > self.size || self.size-self.pos < data.Len {
		PyErr_SetString(ts, PyExc_ValueError, "data out of range")
		return NULL
	}

	if !mmap_check_valid(ts, self) {
		return NULL
	}
	copy(mmap_data(self)[self.pos:self.pos+data.Len], data.Buf[:data.Len])
	self.pos += data.Len
	return PyLong_FromSsize_t(data.Len)
}

const mmap_mmap_write__doc__ = "write($self, bytes, /)\n--\n\n"

func mmap_mmap_write(ts *ThreadState, self, arg Value) Value {
	var data Py_buffer
	if PyObject_GetBuffer(ts, arg, &data, PyBUF_SIMPLE) != 0 {
		return NULL
	}
	defer PyBuffer_Release(ts, &data)
	return mmap_mmap_write_impl(ts, mmap_object_CAST(self), &data)
}

/*[clinic input]
@critical_section
mmap.mmap.write_byte

    byte as value: unsigned_char
    /
[clinic start generated code]*/

func mmap_mmap_write_byte_impl(ts *ThreadState, self *mmap_object, value byte) Value {
	if !mmap_check_valid(ts, self) {
		return NULL
	}
	if !is_writable(ts, self) {
		return NULL
	}

	if !mmap_check_valid(ts, self) {
		return NULL
	}
	if self.pos >= self.size {
		PyErr_SetString(ts, PyExc_ValueError, "write byte out of range")
		return NULL
	}

	mmap_data(self)[self.pos] = value
	self.pos++
	return Py_None
}

const mmap_mmap_write_byte__doc__ = "write_byte($self, byte, /)\n--\n\n"

func mmap_mmap_write_byte(ts *ThreadState, self, arg Value) Value {
	ival := PyLong_AsLong(ts, arg)
	if ival == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	} else if ival < 0 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"unsigned byte integer is less than minimum")
		return NULL
	} else if ival > math.MaxUint8 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"unsigned byte integer is greater than maximum")
		return NULL
	}
	return mmap_mmap_write_byte_impl(ts, mmap_object_CAST(self), byte(ival))
}

/*[clinic input]
@critical_section
mmap.mmap.size
[clinic start generated code]*/

func mmap_mmap_size_impl(ts *ThreadState, self *mmap_object) Value {
	if !mmap_check_valid(ts, self) {
		return NULL
	}
	if self.resource.fd != -1 {
		var status _Py_stat_struct
		if _Py_fstat(ts, self.resource.fd, &status) == -1 {
			return NULL
		}
		return PyLong_FromLongLong(status.Size)
	}
	if self.trackfd {
		return PyLong_FromSsize_t(self.size)
	}
	PyErr_SetString(ts, PyExc_ValueError,
		"can't get size with trackfd=False")
	return NULL
}

const mmap_mmap_size__doc__ = "size($self, /)\n--\n\n"

func mmap_mmap_size(ts *ThreadState, self Value) Value {
	return mmap_mmap_size_impl(ts, mmap_object_CAST(self))
}

/*[clinic input]
@critical_section
mmap.mmap.resize

    newsize as new_size: Py_ssize_t
    /
[clinic start generated code]*/

func mmap_mmap_resize_impl(ts *ThreadState, self *mmap_object, new_size int) Value {
	if !mmap_check_valid(ts, self) {
		return NULL
	}
	if !is_resizeable(ts, self) {
		return NULL
	}
	if new_size < 0 || math.MaxInt-new_size < int(self.offset) {
		PyErr_SetString(ts, PyExc_ValueError, "new size out of range")
		return NULL
	}

	if !mmap_HAVE_MREMAP {
		PyErr_SetString(ts, PyExc_SystemError,
			"mmap: resizing not available--no mremap()")
		return NULL
	}

	if runtime.GOOS == "linux" && self.resource.fd == -1 && self.flags&unix.MAP_PRIVATE == 0 && new_size > self.size {
		PyErr_Format(ts, PyExc_ValueError,
			"mmap: can't expand a shared anonymous mapping")
		return NULL
	}
	if self.resource.fd != -1 {
		if sandboxDeniesFdChange(ts, self.resource.fd, sbFdChange) {
			// orochi: ftruncate of the file (sandbox.go).
			return NULL
		}
		if err := unix.Ftruncate(self.resource.fd, self.offset+int64(new_size)); err != nil {
			PyErr_SetFromErrno(ts, PyExc_OSError, posix_errno(err))
			return NULL
		}
	}

	newmap, err := mmap_mremap(mmap_data(self), new_size)
	if err != nil {
		PyErr_SetFromErrno(ts, PyExc_OSError, posix_errno(err))
		return NULL
	}
	self.resource.data = newmap
	self.size = new_size
	return Py_None
}

const mmap_mmap_resize__doc__ = "resize($self, newsize, /)\n--\n\n"

func mmap_mmap_resize(ts *ThreadState, self, arg Value) Value {
	new_size := _As_Py_ssize_t(ts, arg)
	if new_size == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return mmap_mmap_resize_impl(ts, mmap_object_CAST(self), new_size)
}

/*[clinic input]
@critical_section
mmap.mmap.tell
[clinic start generated code]*/

func mmap_mmap_tell_impl(ts *ThreadState, self *mmap_object) Value {
	if !mmap_check_valid(ts, self) {
		return NULL
	}
	return PyLong_FromSize_t(uint(self.pos))
}

const mmap_mmap_tell__doc__ = "tell($self, /)\n--\n\n"

func mmap_mmap_tell(ts *ThreadState, self Value) Value {
	return mmap_mmap_tell_impl(ts, mmap_object_CAST(self))
}

/*[clinic input]
@critical_section
mmap.mmap.flush

    offset: Py_ssize_t = 0
    size as size_obj: object = None
    /
[clinic start generated code]*/

func mmap_mmap_flush_impl(ts *ThreadState, self *mmap_object, offset, size, flags int) Value {
	if !mmap_check_valid(ts, self) {
		return NULL
	}
	if size == -1 {
		size = self.size - offset
	}

	if size < 0 || offset < 0 || self.size-offset < size {
		PyErr_SetString(ts, PyExc_ValueError, "flush values out of range")
		return NULL
	}

	if self.access == ACCESS_READ || self.access == ACCESS_COPY {
		return Py_None
	}

	if flags == 0 {
		flags = unix.MS_SYNC
	}
	if ts.interp.sandbox != nil && flags&^(unix.MS_SYNC|unix.MS_ASYNC|unix.MS_INVALIDATE) != 0 {
		return sandboxForbid(ts) // orochi: a flag that the sandbox does not know
	}
	if sandboxRecords(ts, uint64(flags)) {
		return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}
	if err := mmap_msync(mmap_data(self), offset, size, flags); err != nil {
		PyErr_SetFromErrno(ts, PyExc_OSError, posix_errno(err))
		return NULL
	}
	return Py_None
}

const mmap_mmap_flush__doc__ = "flush($self, offset=0, size=-1, /, *, flags=0)\n--\n\n"

var mmap_mmap_flush_parser = _PyArg_Parser{keywords: []string{"", "", "flags"}, fname: "flush"}

func mmap_mmap_flush(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args)
	offset := 0
	size := -1
	flags := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &mmap_mmap_flush_parser,
		/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if nargs >= 1 {
		noptargs--
		offset = _As_Py_ssize_t(ts, args[0])
		if offset == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if nargs >= 2 {
		noptargs--
		size = _As_Py_ssize_t(ts, args[1])
		if size == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if noptargs != 0 {
		flags = PyLong_AsInt(ts, args[2])
		if flags == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	return_value = mmap_mmap_flush_impl(ts, mmap_object_CAST(self), offset, size, flags)

exit:
	return return_value
}

// mmap_mmap_set_name_impl is mmap.mmap.set_name.
func mmap_mmap_set_name_impl(ts *ThreadState, self *mmap_object, name string) Value {
	if runtime.GOOS == "linux" {
		prefix := "cpython:mmap:"
		if len(name)+len(prefix) > 79 {
			PyErr_SetString(ts, PyExc_ValueError, "name is too long")
			return NULL
		}
		if self.flags&unix.MAP_ANONYMOUS != 0 {
			if mmap_annotate(ts, mmap_data(self), prefix+name) < 0 {
				PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
				return NULL
			}
			return Py_None
		}
		PyErr_SetString(ts, PyExc_ValueError,
			"Cannot set annotation on non-anonymous mappings")
		return NULL
	}
	PyErr_SetString(ts, PyExc_NotImplementedError,
		"Annotation of mmap is not supported on this platform")
	return NULL
}

const mmap_mmap_set_name__doc__ = "set_name($self, name, /)\n--\n\n"

func mmap_mmap_set_name(ts *ThreadState, self, arg Value) Value {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "set_name", "argument", "str", arg)
		return NULL
	}
	name, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(arg))
	if !ok {
		return NULL
	}
	if strings.IndexByte(name, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}
	return mmap_mmap_set_name_impl(ts, mmap_object_CAST(self), name)
}

/*[clinic input]
@critical_section
mmap.mmap.seek

    pos as dist: Py_ssize_t
    whence as how: int = 0
    /
[clinic start generated code]*/

func mmap_mmap_seek_impl(ts *ThreadState, self *mmap_object, dist, how int) Value {
	if !mmap_check_valid(ts, self) {
		return NULL
	}
	var where int
	switch how {
	case 0: /* relative to start */
		where = dist
	case 1: /* relative to current position */
		if math.MaxInt-self.pos < dist {
			goto onoutofrange
		}
		where = self.pos + dist
	case 2: /* relative to end */
		if math.MaxInt-self.size < dist {
			goto onoutofrange
		}
		where = self.size + dist
	default:
		PyErr_SetString(ts, PyExc_ValueError, "unknown seek type")
		return NULL
	}
	if where > self.size || where < 0 {
		goto onoutofrange
	}
	self.pos = where
	return PyLong_FromSsize_t(self.pos)

onoutofrange:
	PyErr_SetString(ts, PyExc_ValueError, "seek out of range")
	return NULL
}

const mmap_mmap_seek__doc__ = "seek($self, pos, whence=0, /)\n--\n\n"

func mmap_mmap_seek(ts *ThreadState, self Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "seek", len(args), 1, 2) {
		return NULL
	}
	dist := _As_Py_ssize_t(ts, args[0])
	if dist == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	how := 0
	if len(args) >= 2 {
		how = PyLong_AsInt(ts, args[1])
		if how == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	return mmap_mmap_seek_impl(ts, mmap_object_CAST(self), dist, how)
}

/*[clinic input]
mmap.mmap.seekable
[clinic start generated code]*/

func mmap_mmap_seekable_impl(ts *ThreadState, self *mmap_object) Value {
	return Py_True
}

const mmap_mmap_seekable__doc__ = "seekable($self, /)\n--\n\n"

func mmap_mmap_seekable(ts *ThreadState, self Value) Value {
	return mmap_mmap_seekable_impl(ts, mmap_object_CAST(self))
}

/*[clinic input]
@critical_section
mmap.mmap.move

    dest: Py_ssize_t
    src: Py_ssize_t
    count as cnt: Py_ssize_t
    /
[clinic start generated code]*/

func mmap_mmap_move_impl(ts *ThreadState, self *mmap_object, dest, src, cnt int) Value {
	if !mmap_check_valid(ts, self) {
		return NULL
	}
	if !is_writable(ts, self) {
		return NULL
	}
	/* bounds check the values */
	if dest < 0 || src < 0 || cnt < 0 {
		goto bounds
	}
	if self.size-dest < cnt || self.size-src < cnt {
		goto bounds
	}

	if !mmap_check_valid(ts, self) {
		return NULL
	}
	copy(mmap_data(self)[dest:dest+cnt], mmap_data(self)[src:src+cnt])
	return Py_None

bounds:
	PyErr_SetString(ts, PyExc_ValueError,
		"source, destination, or count out of range")
	return NULL
}

const mmap_mmap_move__doc__ = "move($self, dest, src, count, /)\n--\n\n"

func mmap_mmap_move(ts *ThreadState, self Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "move", len(args), 3, 3) {
		return NULL
	}
	dest := _As_Py_ssize_t(ts, args[0])
	if dest == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	src := _As_Py_ssize_t(ts, args[1])
	if src == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	cnt := _As_Py_ssize_t(ts, args[2])
	if cnt == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return mmap_mmap_move_impl(ts, mmap_object_CAST(self), dest, src, cnt)
}

func mmap_closed_get(ts *ThreadState, op Value, closure any) Value {
	self := mmap_object_CAST(op)
	if self.resource == nil || self.resource.data == nil {
		return Py_True
	}
	return Py_False
}

/*[clinic input]
@critical_section
mmap.mmap.__enter__
[clinic start generated code]*/

func mmap_mmap___enter___impl(ts *ThreadState, self *mmap_object) Value {
	if !mmap_check_valid(ts, self) {
		return NULL
	}
	return valueOf(self)
}

const mmap_mmap___enter____doc__ = "__enter__($self, /)\n--\n\n"

func mmap_mmap___enter__(ts *ThreadState, self Value) Value {
	return mmap_mmap___enter___impl(ts, mmap_object_CAST(self))
}

/*[clinic input]
@critical_section
mmap.mmap.__exit__

    exc_type: object
    exc_value: object
    traceback: object
    /
[clinic start generated code]*/

func mmap_mmap___exit___impl(ts *ThreadState, self *mmap_object, exc_type, exc_value, traceback Value) Value {
	return mmap_mmap_close_impl(ts, self)
}

const mmap_mmap___exit____doc__ = "__exit__($self, exc_type, exc_value, traceback, /)\n--\n\n"

func mmap_mmap___exit__(ts *ThreadState, self Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "__exit__", len(args), 3, 3) {
		return NULL
	}
	return mmap_mmap___exit___impl(ts, mmap_object_CAST(self), args[0], args[1], args[2])
}

func mmap__repr__method_lock_held(ts *ThreadState, op Value) Value {
	mobj := mmap_object_CAST(op)
	if mobj.resource == nil || mobj.resource.data == nil {
		return PyUnicode_FromFormat(ts, "<%s closed=True>", Py_TYPE(op).TpName)
	}

	var access_str string
	switch mobj.access {
	case ACCESS_DEFAULT:
		access_str = "ACCESS_DEFAULT"
	case ACCESS_READ:
		access_str = "ACCESS_READ"
	case ACCESS_WRITE:
		access_str = "ACCESS_WRITE"
	case ACCESS_COPY:
		access_str = "ACCESS_COPY"
	default:
		panic("orochi: mmap access mode out of range")
	}

	return PyUnicode_FromFormat(ts, "<%s closed=False, access=%s, length=%zd, "+
		"pos=%zd, offset=%lld>",
		Py_TYPE(op).TpName, access_str,
		mobj.size, mobj.pos, mobj.offset)
}

func mmap__repr__method(ts *ThreadState, op Value) Value {
	return mmap__repr__method_lock_held(ts, op)
}

/*[clinic input]
@critical_section
mmap.mmap.madvise

  option: int
  start: Py_ssize_t = 0
  length as length_obj: object = None
  /
[clinic start generated code]*/

func mmap_mmap_madvise_impl(ts *ThreadState, self *mmap_object, option, start int, length_obj Value) Value {
	var length int

	if !mmap_check_valid(ts, self) {
		return NULL
	}
	if Is(length_obj, Py_None) {
		length = self.size
	} else {
		length = _As_Py_ssize_t(ts, length_obj)
		if length == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}

	if start < 0 || start >= self.size {
		PyErr_SetString(ts, PyExc_ValueError, "madvise start out of bounds")
		return NULL
	}
	if length < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "madvise length invalid")
		return NULL
	}
	if math.MaxInt-start < length {
		PyErr_SetString(ts, PyExc_OverflowError, "madvise length too large")
		return NULL
	}

	if start+length > self.size {
		length = self.size - start
	}

	if !mmap_check_valid(ts, self) {
		return NULL
	}
	if ts.interp.sandbox != nil && !mmapSandboxAdvice(option) {
		return sandboxForbid(ts) // orochi: advice about the machine's memory
	}
	if sandboxRecords(ts, uint64(option)) {
		return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	}
	if err := unix.Madvise(mmap_data(self)[start:start+length], option); err != nil {
		PyErr_SetFromErrno(ts, PyExc_OSError, posix_errno(err))
		return NULL
	}
	return Py_None
}

const mmap_mmap_madvise__doc__ = "madvise($self, option, start=0, length=None, /)\n--\n\n"

func mmap_mmap_madvise(ts *ThreadState, self Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "madvise", len(args), 1, 3) {
		return NULL
	}
	option := PyLong_AsInt(ts, args[0])
	if option == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	start := 0
	if len(args) >= 2 {
		start = _As_Py_ssize_t(ts, args[1])
		if start == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	length_obj := Py_None
	if len(args) >= 3 {
		length_obj = args[2]
	}
	return mmap_mmap_madvise_impl(ts, mmap_object_CAST(self), option, start, length_obj)
}

var mmap_object_methods = []PyMethodDef{
	{MlName: "close", MlMeth: methNoargs(mmap_mmap_close), MlFlags: METH_NOARGS, MlDoc: mmap_mmap_close__doc__},
	{MlName: "find", MlMeth: methFastcall(mmap_mmap_find), MlFlags: METH_FASTCALL, MlDoc: mmap_mmap_find__doc__},
	{MlName: "rfind", MlMeth: methFastcall(mmap_mmap_rfind), MlFlags: METH_FASTCALL, MlDoc: mmap_mmap_rfind__doc__},
	{MlName: "flush", MlMeth: methFastcallKw(mmap_mmap_flush), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: mmap_mmap_flush__doc__},
	{MlName: "madvise", MlMeth: methFastcall(mmap_mmap_madvise), MlFlags: METH_FASTCALL, MlDoc: mmap_mmap_madvise__doc__},
	{MlName: "move", MlMeth: methFastcall(mmap_mmap_move), MlFlags: METH_FASTCALL, MlDoc: mmap_mmap_move__doc__},
	{MlName: "read", MlMeth: methFastcall(mmap_mmap_read), MlFlags: METH_FASTCALL, MlDoc: mmap_mmap_read__doc__},
	{MlName: "read_byte", MlMeth: methNoargs(mmap_mmap_read_byte), MlFlags: METH_NOARGS, MlDoc: mmap_mmap_read_byte__doc__},
	{MlName: "readline", MlMeth: methNoargs(mmap_mmap_readline), MlFlags: METH_NOARGS, MlDoc: mmap_mmap_readline__doc__},
	{MlName: "resize", MlMeth: methO(mmap_mmap_resize), MlFlags: METH_O, MlDoc: mmap_mmap_resize__doc__},
	{MlName: "seek", MlMeth: methFastcall(mmap_mmap_seek), MlFlags: METH_FASTCALL, MlDoc: mmap_mmap_seek__doc__},
	{MlName: "seekable", MlMeth: methNoargs(mmap_mmap_seekable), MlFlags: METH_NOARGS, MlDoc: mmap_mmap_seekable__doc__},
	{MlName: "set_name", MlMeth: methO(mmap_mmap_set_name), MlFlags: METH_O, MlDoc: mmap_mmap_set_name__doc__},
	{MlName: "size", MlMeth: methNoargs(mmap_mmap_size), MlFlags: METH_NOARGS, MlDoc: mmap_mmap_size__doc__},
	{MlName: "tell", MlMeth: methNoargs(mmap_mmap_tell), MlFlags: METH_NOARGS, MlDoc: mmap_mmap_tell__doc__},
	{MlName: "write", MlMeth: methO(mmap_mmap_write), MlFlags: METH_O, MlDoc: mmap_mmap_write__doc__},
	{MlName: "write_byte", MlMeth: methO(mmap_mmap_write_byte), MlFlags: METH_O, MlDoc: mmap_mmap_write_byte__doc__},
	{MlName: "__enter__", MlMeth: methNoargs(mmap_mmap___enter__), MlFlags: METH_NOARGS, MlDoc: mmap_mmap___enter____doc__},
	{MlName: "__exit__", MlMeth: methFastcall(mmap_mmap___exit__), MlFlags: METH_FASTCALL, MlDoc: mmap_mmap___exit____doc__},
	// __sizeof__ and _protect are Windows-only (orochi: see the header).
}

// mmap_methods is mmap_object_methods without resize where HAVE_MREMAP is
// false: CPython 3.15 does not define the method there.
func mmap_methods() []PyMethodDef {
	if mmap_HAVE_MREMAP {
		return mmap_object_methods
	}
	methods := make([]PyMethodDef, 0, len(mmap_object_methods)-1)
	for _, method := range mmap_object_methods {
		if method.MlName != "resize" {
			methods = append(methods, method)
		}
	}
	return methods
}

var mmap_object_getset = []PyGetSetDef{
	{Name: "closed", Get: mmap_closed_get},
}

/* Functions for treating an mmap'ed file as a buffer */

func mmap_buffer_getbuf(ts *ThreadState, op Value, view *Py_buffer, flags int) int {
	self := mmap_object_CAST(op)
	if !mmap_check_valid(ts, self) {
		return -1
	}
	readonly := 0
	if self.access == ACCESS_READ {
		readonly = 1
	}
	if PyBuffer_FillInfo(ts, view, op, mmap_data(self), readonly, flags) < 0 {
		return -1
	}
	self.exports.Add(1)
	return 0
}

func mmap_buffer_releasebuf(ts *ThreadState, op Value, view *Py_buffer) {
	self := mmap_object_CAST(op)
	self.exports.Add(-1)
}

func mmap_length(ts *ThreadState, op Value) int {
	self := mmap_object_CAST(op)
	if !mmap_check_valid(ts, self) {
		return -1
	}
	return self.size
}

func mmap_item(ts *ThreadState, op Value, i int) Value {
	self := mmap_object_CAST(op)
	if !mmap_check_valid(ts, self) {
		return NULL
	}
	if i < 0 || i >= self.size {
		PyErr_SetString(ts, PyExc_IndexError, "mmap index out of range")
		return NULL
	}
	return bytesCopy(mmap_data(self)[i : i+1])
}

func mmap_subscript(ts *ThreadState, op, item Value) Value {
	self := mmap_object_CAST(op)
	if !mmap_check_valid(ts, self) {
		return NULL
	}
	if PyIndex_Check(item) {
		i := PyNumber_AsSsize_t(ts, item, PyExc_IndexError)
		if i == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if i < 0 {
			i += self.size
		}
		if i < 0 || i >= self.size {
			PyErr_SetString(ts, PyExc_IndexError,
				"mmap index out of range")
			return NULL
		}
		if !mmap_check_valid(ts, self) {
			return NULL
		}
		return PyLong_FromLong(int64(mmap_data(self)[i]))
	} else if PySlice_Check(item) {
		var start, stop, step int

		if PySlice_Unpack(ts, item, &start, &stop, &step) < 0 {
			return NULL
		}
		slicelen := PySlice_AdjustIndices(self.size, &start, &stop, step)

		if !mmap_check_valid(ts, self) {
			return NULL
		}
		if slicelen <= 0 {
			return bytes_get_empty() // Py_GetConstant(Py_CONSTANT_EMPTY_BYTES)
		} else if step == 1 {
			return bytesCopy(mmap_data(self)[start : start+slicelen])
		} else {
			result_buf := make([]byte, slicelen)
			data := mmap_data(self)
			for cur, i := start, 0; i < slicelen; cur, i = cur+step, i+1 {
				result_buf[i] = data[cur]
			}
			return bytesCopy(result_buf)
		}
	} else {
		PyErr_SetString(ts, PyExc_TypeError,
			"mmap indices must be integers")
		return NULL
	}
}

func mmap_ass_item(ts *ThreadState, op Value, i int, v Value) int {
	self := mmap_object_CAST(op)
	if !mmap_check_valid(ts, self) {
		return -1
	}
	if i < 0 || i >= self.size {
		PyErr_SetString(ts, PyExc_IndexError, "mmap index out of range")
		return -1
	}
	if v.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError,
			"mmap object doesn't support item deletion")
		return -1
	}
	if !(PyBytes_Check(v) && PyBytes_GET_SIZE(v) == 1) {
		PyErr_SetString(ts, PyExc_IndexError,
			"mmap assignment must be length-1 bytes()")
		return -1
	}
	if !is_writable(ts, self) {
		return -1
	}
	buf := PyBytes_AS_STRING(v)
	mmap_data(self)[i] = buf[0]
	return 0
}

func mmap_ass_subscript(ts *ThreadState, op, item, value Value) int {
	self := mmap_object_CAST(op)

	if !is_writable(ts, self) {
		return -1
	}

	if PyIndex_Check(item) {
		i := PyNumber_AsSsize_t(ts, item, PyExc_IndexError)

		if i == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		if value.IsNULL() {
			PyErr_SetString(ts, PyExc_TypeError,
				"mmap doesn't support item deletion")
			return -1
		}
		if !PyIndex_Check(value) {
			PyErr_SetString(ts, PyExc_TypeError,
				"mmap item value must be an int")
			return -1
		}
		v := PyNumber_AsSsize_t(ts, value, PyExc_TypeError)
		if v == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		if v < 0 || v > 255 {
			PyErr_SetString(ts, PyExc_ValueError,
				"mmap item value must be in range(0, 256)")
			return -1
		}

		// Converting item or value above may have run arbitrary code that
		// resized or closed the mmap, so bounds are checked now.
		if !mmap_check_valid(ts, self) {
			return -1
		}
		if i < 0 {
			i += self.size
		}
		if i < 0 || i >= self.size {
			PyErr_SetString(ts, PyExc_IndexError,
				"mmap index out of range")
			return -1
		}
		mmap_data(self)[i] = byte(v)
		return 0
	} else if PySlice_Check(item) {
		var start, stop, step int
		var vbuf Py_buffer

		if PySlice_Unpack(ts, item, &start, &stop, &step) < 0 {
			return -1
		}
		if value.IsNULL() {
			PyErr_SetString(ts, PyExc_TypeError,
				"mmap object doesn't support slice deletion")
			return -1
		}
		if PyObject_GetBuffer(ts, value, &vbuf, PyBUF_SIMPLE) < 0 {
			return -1
		}
		defer PyBuffer_Release(ts, &vbuf)

		// Acquiring the buffer above may have run arbitrary code that
		// resized or closed this mmap, so the slice bounds are computed now.
		if !mmap_check_valid(ts, self) {
			return -1
		}
		slicelen := PySlice_AdjustIndices(self.size, &start, &stop, step)
		if vbuf.Len != slicelen {
			PyErr_SetString(ts, PyExc_IndexError,
				"mmap slice assignment is wrong size")
			return -1
		}

		if slicelen == 0 {
		} else if step == 1 {
			copyBuffer(mmap_data(self)[start:start+slicelen], vbuf.Buf[:vbuf.Len])
		} else {
			data := mmap_data(self)
			for cur, i := start, 0; i < slicelen; cur, i = cur+step, i+1 {
				data[cur] = vbuf.Buf[i]
			}
		}
		return 0
	} else {
		PyErr_SetString(ts, PyExc_TypeError,
			"mmap indices must be integer")
		return -1
	}
}

func new_mmap_object(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwdict *DictObject) Value {
	var status _Py_stat_struct
	fstat_result := -1
	map_size := 0
	offset := int64(0)
	fd := 0
	flags := unix.MAP_SHARED
	prot := unix.PROT_WRITE | unix.PROT_READ
	access := int(ACCESS_DEFAULT)
	trackfd := 1
	keywords := []string{"fileno", "length", "flags", "prot", "access", "offset", "trackfd"}

	if !PyArg_ParseTupleAndKeywords(ts, args, kwdict,
		"in|iiiL$p", keywords,
		&fd, &map_size, &flags, &prot,
		&access, &offset, &trackfd) {
		return NULL
	}
	if map_size < 0 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"memory mapped length must be positive")
		return NULL
	}
	if offset < 0 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"memory mapped offset must be positive")
		return NULL
	}

	if access != int(ACCESS_DEFAULT) &&
		(flags != unix.MAP_SHARED || prot != unix.PROT_WRITE|unix.PROT_READ) {
		return PyErr_Format(ts, PyExc_ValueError,
			"mmap can't specify both access and flags, prot.")
	}
	switch access_mode(access) {
	case ACCESS_READ:
		flags = unix.MAP_SHARED
		prot = unix.PROT_READ
	case ACCESS_WRITE:
		flags = unix.MAP_SHARED
		prot = unix.PROT_READ | unix.PROT_WRITE
	case ACCESS_COPY:
		flags = unix.MAP_PRIVATE
		prot = unix.PROT_READ | unix.PROT_WRITE
	case ACCESS_DEFAULT:
		/* map prot to access type */
		if prot&unix.PROT_READ != 0 && prot&unix.PROT_WRITE != 0 {
			/* ACCESS_DEFAULT */
		} else if prot&unix.PROT_WRITE != 0 {
			access = int(ACCESS_WRITE)
		} else {
			access = int(ACCESS_READ)
		}
	default:
		return PyErr_Format(ts, PyExc_ValueError,
			"mmap invalid access parameter.")
	}

	if PySys_Audit(ts, "mmap.__new__", fd, map_size, access, offset) < 0 {
		return NULL
	}
	if ts.interp.sandbox != nil {
		// orochi: MAP_FIXED would replace memory of the program, and
		// the other flags that are refused take memory of the machine. The
		// methods of the mapping read pages of every prot, so in a sandbox
		// all pages are readable: reading one that is not is a fault, which
		// ends the interpreter (runtime_end.go).
		if flags&^mmapSandboxFlags != 0 || prot&^(unix.PROT_READ|unix.PROT_WRITE|unix.PROT_EXEC) != 0 {
			return sandboxForbid(ts)
		}
		if sandboxRecords(ts, uint64(flags)) {
			return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		}
		prot |= unix.PROT_READ
	}
	if fd != -1 {
		// orochi: a descriptor of the code, held until it is mapped
		// (sandbox_fds.go). The copy that trackfd keeps is the
		// interpreter's, not the code's.
		if !sandboxFdUse(ts, fd) {
			return NULL
		}
		defer sandboxFdDone(ts, fd)
	}

	mmap_fullfsync(ts, fd)

	if fd != -1 {
		settleFd(ts, fd) // orochi: dropped_files.go
		_save := PyEval_SaveThread(ts)
		fstat_result = _Py_fstat_noraise(ts, fd, &status)
		PyEval_RestoreThread(_save)
	}

	if fd != -1 && fstat_result == 0 && S_ISREG(mode_t(status.Mode)) {
		if map_size == 0 {
			if status.Size == 0 {
				PyErr_SetString(ts, PyExc_ValueError,
					"cannot mmap an empty file")
				return NULL
			}
			if offset >= status.Size {
				PyErr_SetString(ts, PyExc_ValueError,
					"mmap offset is greater than file size")
				return NULL
			}
			if status.Size-offset > int64(math.MaxInt) {
				PyErr_SetString(ts, PyExc_ValueError,
					"mmap length is too large")
				return NULL
			}
			map_size = int(status.Size - offset)
		} else if offset > status.Size || status.Size-offset < int64(map_size) {
			PyErr_SetString(ts, PyExc_ValueError,
				"mmap length is greater than file size")
			return NULL
		}
	}

	m_objv := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if m_objv.IsNULL() {
		return NULL
	}
	m_obj := mmap_object_CAST(m_objv)
	m_obj.size = map_size
	m_obj.pos = 0
	m_obj.offset = offset
	m_obj.trackfd = trackfd != 0
	m_obj.resource = &mmap_resource{fd: -1}

	if fd == -1 {
		/* Assume the caller wants to map anonymous memory.
		   This is the same behaviour as Windows. mmap.mmap(-1, size)
		   on both Windows and Unix map anonymous memory. */
		flags |= unix.MAP_ANONYMOUS
	} else if trackfd != 0 {
		m_obj.resource.fd = _Py_dup(ts, fd)
		if m_obj.resource.fd == -1 {
			return NULL
		}
	}
	m_obj.flags = flags

	// orochi: see mmap_cleanup. The thread can end when it takes the GIL
	// below (runtime_end.go).
	runtime.AddCleanup(m_obj, guarded_cleanup(ts, mmap_cleanup), m_obj.resource)
	_save := PyEval_SaveThread(ts)
	data, err := unix.Mmap(fd, offset, map_size, prot, flags)
	if err == nil {
		m_obj.resource.data = data
		mapped_add(uintptr(unsafe.Pointer(unsafe.SliceData(data))), uintptr(len(data))) // orochi: runtime_end_maps.go
	}
	PyEval_RestoreThread(_save)

	if err != nil {
		if m_obj.resource.fd != -1 {
			_ = unix.Close(m_obj.resource.fd)
			m_obj.resource.fd = -1
		}
		PyErr_SetFromErrno(ts, PyExc_OSError, posix_errno(err))
		return NULL
	}
	if m_obj.flags&unix.MAP_ANONYMOUS != 0 {
		_ = mmap_annotate(ts, data, "cpython:mmap")
	}
	m_obj.access = access_mode(access)
	return m_objv
}

const mmap_doc = "Windows: mmap(fileno, length[, tagname[, access[, offset[, trackfd]]]])\n" +
	"\n" +
	"Maps length bytes from the file specified by the file handle fileno,\n" +
	"and returns a mmap object.  If length is larger than the current size\n" +
	"of the file, the file is extended to contain length bytes.  If length\n" +
	"is 0, the maximum length of the map is the current size of the file,\n" +
	"except that if the file is empty Windows raises an exception (you cannot\n" +
	"create an empty mapping on Windows).\n" +
	"\n" +
	"Unix: mmap(fileno, length[, flags[, prot[, access[, offset[, trackfd]]]]])\n" +
	"\n" +
	"Maps length bytes from the file specified by the file descriptor fileno,\n" +
	"and returns a mmap object.  If length is 0, the maximum length of the map\n" +
	"will be the current size of the file when mmap is called.\n" +
	"flags specifies the nature of the mapping. MAP_PRIVATE creates a\n" +
	"private copy-on-write mapping, so changes to the contents of the mmap\n" +
	"object will be private to this process, and MAP_SHARED creates a mapping\n" +
	"that's shared with all other processes mapping the same areas of the file.\n" +
	"The default value is MAP_SHARED.\n" +
	"\n" +
	"To map anonymous memory, pass -1 as the fileno (both versions)."

// mmap_object_type is mmap.mmap (C's mmap_object_slots and
// mmap_object_spec; orochi: a static type, see the header).
var mmap_object_type TypeObject

func mmap_exec(ts *ThreadState, module Value) int {
	if PyModule_AddObjectRef(ts, module, "error", typeValue(PyExc_OSError)) < 0 {
		return -1
	}
	if PyModule_AddType(ts, module, &mmap_object_type) < 0 {
		return -1
	}
	if mmap_add_platform_constants(ts, module) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, module, "PAGESIZE", int64(unix.Getpagesize())) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, module, "ALLOCATIONGRANULARITY", int64(unix.Getpagesize())) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, module, "ACCESS_DEFAULT", int64(ACCESS_DEFAULT)) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, module, "ACCESS_READ", int64(ACCESS_READ)) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, module, "ACCESS_WRITE", int64(ACCESS_WRITE)) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, module, "ACCESS_COPY", int64(ACCESS_COPY)) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, module, "MS_INVALIDATE", int64(unix.MS_INVALIDATE)) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, module, "MS_ASYNC", int64(unix.MS_ASYNC)) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, module, "MS_SYNC", int64(unix.MS_SYNC)) < 0 {
		return -1
	}
	if mmap_add_madvise_constants(ts, module) < 0 {
		return -1
	}
	return 0
}

// mmapmodule is the definition of the mmap module (C's mmap_slots go with
// it: Py_mod_exec is MExec).
var mmapmodule = PyModuleDef{
	MName:  "mmap",
	MExec:  mmap_exec,
	MSlots: perInterpreterGILModuleSlots,
}

// PyInit_mmap makes the mmap module.
func PyInit_mmap(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &mmapmodule)
}

var mmap_object_slots = TypeSlots{
	PySequenceMethods: PySequenceMethods{
		SqLength:  mmap_length,
		SqItem:    mmap_item,
		SqAssItem: mmap_ass_item,
	},
	PyMappingMethods: PyMappingMethods{
		MpLength:       mmap_length,
		MpSubscript:    mmap_subscript,
		MpAssSubscript: mmap_ass_subscript,
	},
	PyBufferProcs: PyBufferProcs{
		BfGetbuffer:     mmap_buffer_getbuf,
		BfReleasebuffer: mmap_buffer_releasebuf,
	},
}

func init() {
	mmap_object_type = TypeObject{
		TpName:      "mmap.mmap",
		specSlots:   true,
		TpBasicsize: 80, // sizeof(mmap_object)
		TpRepr:      mmap__repr__method,
		TpGetattro:  PyObject_GenericGetAttr,
		TpDoc:       mmap_doc,
		TpMethods:   mmap_methods(),
		// Py_tp_members (mmap_object_members): the member
		// __weaklistoffset__ is TpWeaklistoffset.
		TpWeaklistoffset: 64, // offsetof(mmap_object, weakreflist)
		TpGetset:         mmap_object_getset,
		TpNew:            new_mmap_object,

		/* as sequence */
		TypeSlots: &mmap_object_slots,

		/* as mapping */

		/* as buffer */

		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOfWeak(0, func(o *mmap_object) **weakrefList { return &o.weakreflist }),
	}
	registerStaticType(&mmap_object_type)
	memoryview_register_exporter(mmap_buffer_releasebuf, func(obj *Object) *memoryview_exports {
		return &cast[mmap_object](obj).views
	}, func(obj *Object) *memoryview_counters {
		return nil
	})
	PyImport_AppendInittab("mmap", PyInit_mmap)
}
