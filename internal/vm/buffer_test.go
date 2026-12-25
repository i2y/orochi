// Tests of buffer.go: the buffer protocol of bytes, the contiguity tests,
// PyBuffer_FillInfo, PyBuffer_FillContiguousStrides, PyBuffer_GetPointer,
// PyBuffer_ToContiguous, PyBuffer_FromContiguous, PyObject_CopyData and
// PyBuffer_SizeFromFormat, with the results of the C functions. Strided
// and PIL-style buffers come from a test exporter (CPython tests them with
// _testbuffer's ndarray).

package vm

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

// bufferTestExporter is an object whose buffers have the layout of view
// (shape, strides, itemsize, readonly, len) over its memory mem, starting
// at mem[start].
type bufferTestExporter struct {
	Object
	mem      []byte
	start    int
	view     Py_buffer
	released int // the number of views released
}

var bufferTestExporterType TypeObject

func bufferTestExporter_getbuffer(ts *ThreadState, obj Value, view *Py_buffer, flags int) int {
	e := cast[bufferTestExporter](obj.O)
	if flags&PyBUF_WRITABLE == PyBUF_WRITABLE && e.view.Readonly != 0 {
		PyErr_SetString(ts, PyExc_BufferError, "Object is not writable.")
		return -1
	}
	*view = e.view
	view.Buf = e.mem[e.start:]
	view.Obj = obj
	return 0
}

func bufferTestExporter_releasebuffer(ts *ThreadState, obj Value, view *Py_buffer) {
	cast[bufferTestExporter](obj.O).released++
}

var bufferTestExporter_slots = TypeSlots{
	PyBufferProcs: PyBufferProcs{BfGetbuffer: bufferTestExporter_getbuffer, BfReleasebuffer: bufferTestExporter_releasebuffer},
}

func init() {
	bufferTestExporterType = TypeObject{
		TpName:      "bufferTestExporter",
		TpBasicsize: 16,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		layout:      layoutOf[bufferTestExporter](0),
		TypeSlots:   &bufferTestExporter_slots,
	}
}

// newBufferTestExporter returns an exporter whose memory holds the bytes
// 0, 1, ..., size-1, and whose views start at mem[start] with the given
// shape, strides and itemsize.
func newBufferTestExporter(t *testing.T, ts *ThreadState, size, start, itemsize int, shape, strides []int, readonly int) (Value, *bufferTestExporter) {
	t.Helper()
	if bufferTestExporterType.TpFlags&Py_TPFLAGS_READY == 0 && PyType_Ready(ts, &bufferTestExporterType) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	e := &bufferTestExporter{Object: Object{ObType: &bufferTestExporterType}, mem: make([]byte, size), start: start}
	for i := range e.mem {
		e.mem[i] = byte(i)
	}
	n := itemsize
	for _, d := range shape {
		n *= d
	}
	e.view = Py_buffer{Len: n, Itemsize: itemsize, Readonly: readonly, Ndim: len(shape), Format: "B", Shape: shape, Strides: strides}
	if itemsize != 1 {
		e.view.Format = fmt.Sprintf("%ds", itemsize)
	}
	return valueOf(e), e
}

// bufferException returns the type and the message of the exception
// raised, and clears it.
func bufferException(t *testing.T, ts *ThreadState) string {
	t.Helper()
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		t.Fatal("no exception raised")
	}
	return Py_TYPE(exc).TpName + ": " + asStr(mustOK(t, ts, PyObject_Str(ts, exc))).goString()
}

// TestBufferBytes checks the buffer of a bytes object for each kind of
// request, the errors of PyObject_GetBuffer and PyBuffer_FillInfo, and
// PyBuffer_Release.
func TestBufferBytes(t *testing.T) {
	ts := newTestThreadState(t)
	b := PyBytes_FromString("abcdef")
	if !PyObject_CheckBuffer(b) || PyObject_CheckBuffer(MakeInt(1)) || PyObject_CheckBuffer(PyUnicode_FromString("x")) {
		t.Error("PyObject_CheckBuffer")
	}
	for _, c := range []struct {
		flags int
		want  string
	}{
		{PyBUF_SIMPLE, "abcdef len 6 itemsize 1 readonly 1 ndim 1 format \"\" shape [] strides []"},
		{PyBUF_FORMAT, "abcdef len 6 itemsize 1 readonly 1 ndim 1 format \"B\" shape [] strides []"},
		{PyBUF_ND, "abcdef len 6 itemsize 1 readonly 1 ndim 1 format \"\" shape [6] strides []"},
		{PyBUF_STRIDES, "abcdef len 6 itemsize 1 readonly 1 ndim 1 format \"\" shape [6] strides [1]"},
		{PyBUF_FULL_RO, "abcdef len 6 itemsize 1 readonly 1 ndim 1 format \"B\" shape [6] strides [1]"},
		{PyBUF_RECORDS_RO, "abcdef len 6 itemsize 1 readonly 1 ndim 1 format \"B\" shape [6] strides [1]"},
		{PyBUF_CONTIG_RO, "abcdef len 6 itemsize 1 readonly 1 ndim 1 format \"\" shape [6] strides []"},
		{PyBUF_WRITABLE, "BufferError: Object is not writable."},
		{PyBUF_FULL, "BufferError: Object is not writable."},
		{PyBUF_CONTIG, "BufferError: Object is not writable."},
	} {
		var view Py_buffer
		var got string
		if PyObject_GetBuffer(ts, b, &view, c.flags) < 0 {
			got = bufferException(t, ts)
		} else {
			if !Is(view.Obj, b) || view.Suboffsets != nil || view.Internal != nil {
				t.Errorf("flags %#x: obj, suboffsets or internal", c.flags)
			}
			shape := view.Shape
			if shape != nil && &shape[0] != &view.Len {
				t.Errorf("flags %#x: shape is not &view.len", c.flags)
			}
			got = fmt.Sprintf("%s len %d itemsize %d readonly %d ndim %d format %q shape %v strides %v",
				view.Buf[:view.Len], view.Len, view.Itemsize, view.Readonly, view.Ndim, view.Format, view.Shape, view.Strides)
			PyBuffer_Release(ts, &view)
			if !view.Obj.IsNULL() {
				t.Errorf("flags %#x: PyBuffer_Release left view.obj", c.flags)
			}
		}
		if got != c.want {
			t.Errorf("PyObject_GetBuffer(b'abcdef', %#x):\n got %s\nwant %s", c.flags, got, c.want)
		}
	}
	// The memory of the view is the object's.
	var view Py_buffer
	if PyObject_GetBuffer(ts, b, &view, PyBUF_SIMPLE) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if unsafe.SliceData(view.Buf) != unsafe.StringData(PyBytes_AS_STRING(b)) {
		t.Error("the view of a bytes object is a copy")
	}
	PyBuffer_Release(ts, &view)
	PyBuffer_Release(ts, &view) // a released view: nothing happens

	for _, flags := range []int{PyBUF_READ, PyBUF_WRITE} {
		if PyObject_GetBuffer(ts, b, &view, flags) != -1 {
			t.Errorf("PyObject_GetBuffer(%#x) succeeded", flags)
		} else if exc := bufferException(t, ts); !strings.HasPrefix(exc, "SystemError: ") {
			t.Errorf("PyObject_GetBuffer(%#x) raised %s", flags, exc)
		}
	}
	for _, obj := range []Value{MakeInt(1), PyUnicode_FromString("x"), Py_None} {
		if PyObject_GetBuffer(ts, obj, &view, PyBUF_SIMPLE) != -1 {
			t.Errorf("PyObject_GetBuffer(%s) succeeded", Py_TYPE(obj).TpName)
		} else if exc, want := bufferException(t, ts), "TypeError: a bytes-like object is required, not '"+Py_TYPE(obj).TpName+"'"; exc != want {
			t.Errorf("PyObject_GetBuffer(%s) raised %s, want %s", Py_TYPE(obj).TpName, exc, want)
		}
	}
	if PyBuffer_FillInfo(ts, nil, b, []byte("x"), 1, PyBUF_SIMPLE) != -1 {
		t.Error("PyBuffer_FillInfo(NULL) succeeded")
	} else if exc := bufferException(t, ts); exc != "BufferError: PyBuffer_FillInfo: view==NULL argument is obsolete" {
		t.Errorf("PyBuffer_FillInfo(NULL) raised %s", exc)
	}
	mem := []byte("xyz")
	if PyBuffer_FillInfo(ts, &view, NULL, mem, 0, PyBUF_FULL) != 0 || view.Readonly != 0 || view.Len != 3 || view.Format != "B" {
		t.Errorf("PyBuffer_FillInfo of writable memory: %+v", view)
	}
	PyBuffer_Release(ts, &view) // NULL obj: nothing happens
}

// TestBufferContiguity checks PyBuffer_IsContiguous (_IsCContiguous and
// _IsFortranContiguous) and PyBuffer_FillContiguousStrides.
func TestBufferContiguity(t *testing.T) {
	for _, c := range []struct {
		len, itemsize       int
		shape, strides      []int
		suboffsets          []int
		wantC, wantF, wantA bool
	}{
		{0, 1, []int{0, 3}, []int{-7, 9}, nil, true, true, true},
		{6, 1, []int{6}, nil, nil, true, true, true},
		{6, 1, []int{2, 3}, nil, nil, true, false, true},
		{3, 1, []int{1, 3}, nil, nil, true, true, true},
		{6, 1, []int{2, 3}, []int{3, 1}, nil, true, false, true},
		{6, 1, []int{2, 3}, []int{1, 2}, nil, false, true, true},
		{3, 1, []int{1, 3}, []int{100, 1}, nil, true, true, true},
		{3, 1, []int{3, 1}, []int{1, 100}, nil, true, true, true},
		{6, 1, []int{2, 3}, []int{-3, 1}, nil, false, false, false},
		{6, 1, []int{2, 3}, []int{6, 2}, nil, false, false, false},
		{12, 4, []int{3}, []int{4}, nil, true, true, true},
		{12, 4, []int{3}, []int{8}, nil, false, false, false},
		{24, 4, []int{2, 3}, []int{12, 4}, nil, true, false, true},
		{24, 4, []int{2, 3}, []int{4, 8}, nil, false, true, true},
		{6, 1, []int{2, 3}, []int{3, 1}, []int{-1, -1}, false, false, false},
	} {
		view := Py_buffer{Len: c.len, Itemsize: c.itemsize, Ndim: len(c.shape), Shape: c.shape, Strides: c.strides, Suboffsets: c.suboffsets}
		gotC, gotF, gotA := PyBuffer_IsContiguous(&view, 'C'), PyBuffer_IsContiguous(&view, 'F'), PyBuffer_IsContiguous(&view, 'A')
		if gotC != c.wantC || gotF != c.wantF || gotA != c.wantA || PyBuffer_IsContiguous(&view, 'X') {
			t.Errorf("len %d itemsize %d shape %v strides %v suboffsets %v: C %v F %v A %v, want %v %v %v",
				c.len, c.itemsize, c.shape, c.strides, c.suboffsets, gotC, gotF, gotA, c.wantC, c.wantF, c.wantA)
		}
	}

	shape := []int{2, 3, 4}
	strides := make([]int, 3)
	PyBuffer_FillContiguousStrides(3, shape, strides, 8, 'C')
	if fmt.Sprint(strides) != "[96 32 8]" {
		t.Errorf("PyBuffer_FillContiguousStrides C = %v", strides)
	}
	PyBuffer_FillContiguousStrides(3, shape, strides, 8, 'F')
	if fmt.Sprint(strides) != "[8 16 48]" {
		t.Errorf("PyBuffer_FillContiguousStrides F = %v", strides)
	}
	PyBuffer_FillContiguousStrides(3, shape, strides, 2, 'A')
	if fmt.Sprint(strides) != "[24 8 2]" {
		t.Errorf("PyBuffer_FillContiguousStrides A = %v", strides)
	}
}

// TestBufferContiguousCopies checks PyBuffer_GetPointer,
// PyBuffer_ToContiguous and PyBuffer_FromContiguous on strided views:
// with positive and negative strides, items of two bytes, and views that
// are C- or Fortran-contiguous.
func TestBufferContiguousCopies(t *testing.T) {
	ts := newTestThreadState(t)
	for _, c := range []struct {
		name                 string
		start, itemsize      int
		shape, strides       []int
		wantC, wantF, wantA  string
		wantFromC, wantFromF string // the indices of mem that FromContiguous writes, in order
	}{
		{"strided", 1, 1, []int{2, 3}, []int{12, 2}, "1 3 5 13 15 17", "1 13 3 15 5 17", "1 3 5 13 15 17", "1 3 5 13 15 17", "1 13 3 15 5 17"},
		{"negative", 10, 1, []int{3}, []int{-2}, "10 8 6", "10 8 6", "10 8 6", "10 8 6", "10 8 6"},
		{"negative 2-d", 22, 1, []int{2, 2}, []int{-12, -3}, "22 19 10 7", "22 10 19 7", "22 19 10 7", "22 19 10 7", "22 10 19 7"},
		{"itemsize 2", 0, 2, []int{2, 2}, []int{8, 2}, "0 1 2 3 8 9 10 11", "0 1 8 9 2 3 10 11", "0 1 2 3 8 9 10 11", "0 1 2 3 8 9 10 11", "0 1 8 9 2 3 10 11"},
		{"C-contiguous", 0, 1, []int{2, 3}, []int{3, 1}, "0 1 2 3 4 5", "0 3 1 4 2 5", "0 1 2 3 4 5", "0 1 2 3 4 5", "0 3 1 4 2 5"},
		{"F-contiguous", 0, 1, []int{2, 3}, []int{1, 2}, "0 2 4 1 3 5", "0 1 2 3 4 5", "0 1 2 3 4 5", "0 2 4 1 3 5", "0 1 2 3 4 5"},
	} {
		obj, e := newBufferTestExporter(t, ts, 24, c.start, c.itemsize, c.shape, c.strides, 0)
		var view Py_buffer
		if PyObject_GetBuffer(ts, obj, &view, PyBUF_FULL) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		for _, o := range []struct {
			order byte
			want  string
		}{{'C', c.wantC}, {'F', c.wantF}, {'A', c.wantA}} {
			buf := make([]byte, view.Len)
			if PyBuffer_ToContiguous(ts, buf, &view, view.Len, o.order) < 0 {
				t.Fatal(formatExceptionForPanic(ts))
			}
			if got := strings.Trim(fmt.Sprint(buf), "[]"); got != o.want {
				t.Errorf("%s: PyBuffer_ToContiguous(%c) = %s, want %s", c.name, o.order, got, o.want)
			}
		}
		if PyBuffer_ToContiguous(ts, make([]byte, view.Len+1), &view, view.Len+1, 'C') != -1 {
			t.Errorf("%s: PyBuffer_ToContiguous with a wrong len succeeded", c.name)
		} else if exc := bufferException(t, ts); exc != "ValueError: PyBuffer_ToContiguous: len != view->len" {
			t.Errorf("%s: PyBuffer_ToContiguous with a wrong len raised %s", c.name, exc)
		}

		// The last item's address.
		last := make([]int, view.Ndim)
		for i := range last {
			last[i] = view.Shape[i] - 1
		}
		lastIndex := c.start
		for i := range last {
			lastIndex += last[i] * view.Strides[i]
		}
		if PyBuffer_GetPointer(&view, last) != unsafe.Pointer(&e.mem[lastIndex]) {
			t.Errorf("%s: PyBuffer_GetPointer(%v) is not &mem[%d]", c.name, last, lastIndex)
		}

		// FromContiguous writes 100, 101, ... to the items in the order.
		for _, o := range []struct {
			order byte
			want  string
		}{{'C', c.wantFromC}, {'F', c.wantFromF}} {
			src := make([]byte, view.Len+5)
			for i := range src {
				src[i] = byte(100 + i)
			}
			for i := range e.mem {
				e.mem[i] = 0
			}
			if PyBuffer_FromContiguous(ts, &view, src, len(src), o.order) < 0 {
				t.Fatal(formatExceptionForPanic(ts))
			}
			var written []string
			for k := 100; k < 100+view.Len; k++ {
				i := strings.IndexByte(string(e.mem), byte(k))
				written = append(written, fmt.Sprint(i))
			}
			if got := strings.Join(written, " "); got != o.want {
				t.Errorf("%s: PyBuffer_FromContiguous(%c) wrote at %s, want %s", c.name, o.order, got, o.want)
			}
			if strings.ContainsRune(string(e.mem), rune(100+view.Len)) {
				t.Errorf("%s: PyBuffer_FromContiguous(%c) wrote past view.len", c.name, o.order)
			}
		}
		PyBuffer_Release(ts, &view)
		if e.released != 1 {
			t.Errorf("%s: released %d views", c.name, e.released)
		}
	}
}

// TestBufferCopyData checks PyObject_CopyData: contiguous and strided
// copies, and its errors.
func TestBufferCopyData(t *testing.T) {
	ts := newTestThreadState(t)
	items := func(e *bufferTestExporter) string {
		var view Py_buffer
		if PyObject_GetBuffer(ts, valueOf(e), &view, PyBUF_FULL_RO) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		buf := make([]byte, view.Len)
		if PyBuffer_ToContiguous(ts, buf, &view, view.Len, 'C') < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		PyBuffer_Release(ts, &view)
		return strings.Trim(fmt.Sprint(buf), "[]")
	}

	// A C-contiguous source into a strided destination, and back.
	dst, de := newBufferTestExporter(t, ts, 24, 1, 1, []int{2, 3}, []int{12, 2}, 0)
	src, se := newBufferTestExporter(t, ts, 6, 0, 1, []int{2, 3}, []int{3, 1}, 1)
	for i := range se.mem {
		se.mem[i] = byte(200 + i)
	}
	if PyObject_CopyData(ts, dst, src) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if got := items(de); got != "200 201 202 203 204 205" {
		t.Errorf("PyObject_CopyData into a strided view: %s", got)
	}
	if de.released != 2 || se.released != 1 {
		t.Errorf("released %d and %d views", de.released, se.released)
	}
	back, be := newBufferTestExporter(t, ts, 6, 0, 1, []int{2, 3}, []int{1, 2}, 0)
	if PyObject_CopyData(ts, back, dst) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if got := items(be); got != "200 201 202 203 204 205" {
		t.Errorf("PyObject_CopyData from a strided view into a Fortran one: %s", got)
	}

	// Both C-contiguous: a copy of the bytes.
	c1, e1 := newBufferTestExporter(t, ts, 8, 0, 1, []int{8}, []int{1}, 0)
	if PyObject_CopyData(ts, c1, PyBytes_FromString("ABCDEFGH")) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if string(e1.mem) != "ABCDEFGH" {
		t.Errorf("PyObject_CopyData of bytes: %q", e1.mem)
	}

	for _, c := range []struct {
		name      string
		dest, src Value
		want      string
	}{
		{"into bytes", PyBytes_FromString("abc"), PyBytes_FromString("xyz"), "BufferError: Object is not writable."},
		{"too small", c1, PyBytes_FromString("123456789"), "BufferError: destination is too small to receive data from source"},
		{"from an int", c1, MakeInt(1), "TypeError: both destination and source must be bytes-like objects"},
		{"into a str", PyUnicode_FromString("x"), PyBytes_FromString("x"), "TypeError: both destination and source must be bytes-like objects"},
		{"into a read-only object", src, PyBytes_FromString("x"), "BufferError: Object is not writable."},
	} {
		if PyObject_CopyData(ts, c.dest, c.src) != -1 {
			t.Errorf("PyObject_CopyData %s succeeded", c.name)
		} else if got := bufferException(t, ts); got != c.want {
			t.Errorf("PyObject_CopyData %s raised %s, want %s", c.name, got, c.want)
		}
	}
	if e1.released != 2 {
		t.Errorf("the views of a failed copy were not released: %d", e1.released)
	}
}

// TestBufferBytesOfExporter checks the bytes that bytesobject.go makes of
// a strided buffer: bytes(x) (PyBytes_FromObject, _PyBytes_FromBuffer)
// and b'%s' % x (format_obj) copy its items in C order, and release it.
func TestBufferBytesOfExporter(t *testing.T) {
	ts := newTestThreadState(t)
	obj, e := newBufferTestExporter(t, ts, 24, 1, 1, []int{2, 3}, []int{12, 2}, 1)
	want := `b'\x01\x03\x05\r\x0f\x11'`
	if got := reprOf(t, ts, mustOK(t, ts, PyBytes_FromObject(ts, obj))); got != want {
		t.Errorf("PyBytes_FromObject(x) = %s, want %s", got, want)
	}
	if got := reprOf(t, ts, mustOK(t, ts, PyObject_Bytes(ts, obj))); got != want {
		t.Errorf("PyObject_Bytes(x) = %s, want %s", got, want)
	}
	if got := reprOf(t, ts, mustOK(t, ts, PyObject_Call(ts, typeValue(&PyBytes_Type), tupleFromSlice([]Value{obj}), nil))); got != want {
		t.Errorf("bytes(x) = %s, want %s", got, want)
	}
	if got := reprOf(t, ts, mustOK(t, ts, bytes_mod(ts, PyBytes_FromString("<%s|%b>"), tupleFromSlice([]Value{obj, obj}).value()))); got != `b'<\x01\x03\x05\r\x0f\x11|\x01\x03\x05\r\x0f\x11>'` {
		t.Errorf("b'<%%s|%%b>' %% (x, x) = %s", got)
	}
	if e.released != 5 {
		t.Errorf("released %d views, want 5", e.released)
	}
}

// TestBufferSuboffsets checks a PIL-style buffer: its first dimension
// holds pointers to its rows, and suboffsets [1, -1] put each row's items
// one byte past where the pointer points. It is contiguous in no order;
// PyBuffer_GetPointer follows the pointers; PyBuffer_ToContiguous copies
// it in C and Fortran order (copy_rec and copy_base); bytes() of it is its
// C copy; PyBuffer_FromContiguous and PyObject_CopyData write through the
// pointers, and PyObject_CopyData reads through them.
func TestBufferSuboffsets(t *testing.T) {
	ts := newTestThreadState(t)
	if bufferTestExporterType.TpFlags&Py_TPFLAGS_READY == 0 && PyType_Ready(ts, &bufferTestExporterType) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	rows := [][]byte{{0xa0, 0xa1, 0xa2, 0xa3}, {0xb0, 0xb1, 0xb2, 0xb3}}
	// The pointers live in memory of pointer type, so that Go's collector
	// sees them; the exporter's memory is the bytes of that array.
	ptrs := []unsafe.Pointer{unsafe.Pointer(&rows[0][0]), unsafe.Pointer(&rows[1][0])}
	ptrSize := int(unsafe.Sizeof(ptrs[0]))
	e := &bufferTestExporter{Object: Object{ObType: &bufferTestExporterType}, mem: unsafe.Slice((*byte)(unsafe.Pointer(&ptrs[0])), len(ptrs)*ptrSize)}
	e.view = Py_buffer{Len: 6, Itemsize: 1, Ndim: 2, Format: "B", Shape: []int{2, 3}, Strides: []int{ptrSize, 1}, Suboffsets: []int{1, -1}}
	obj := valueOf(e)
	hex := func(b []byte) string { return fmt.Sprintf("%x", b) }

	var view Py_buffer
	if PyObject_GetBuffer(ts, obj, &view, PyBUF_FULL_RO) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	for _, order := range []byte{'C', 'F', 'A'} {
		if PyBuffer_IsContiguous(&view, order) {
			t.Errorf("PyBuffer_IsContiguous(%c) of a PIL-style buffer", order)
		}
	}
	if p := PyBuffer_GetPointer(&view, []int{1, 2}); p != unsafe.Pointer(&rows[1][3]) {
		t.Errorf("PyBuffer_GetPointer([1 2]) is not the address of the last item of row 1")
	}
	for _, c := range []struct {
		order byte
		want  string
	}{
		{'C', "a1a2a3b1b2b3"},
		{'A', "a1a2a3b1b2b3"},
		{'F', "a1b1a2b2a3b3"},
	} {
		buf := make([]byte, 6)
		if PyBuffer_ToContiguous(ts, buf, &view, 6, c.order) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		if got := hex(buf); got != c.want {
			t.Errorf("PyBuffer_ToContiguous(%c) = %s, want %s", c.order, got, c.want)
		}
	}
	PyBuffer_Release(ts, &view)

	b := PyBytes_FromObject(ts, obj)
	if b.IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if got := hex(bytesData(b)); got != "a1a2a3b1b2b3" {
		t.Errorf("PyBytes_FromObject = %s", got)
	}

	// Writing: Fortran order through the pointers, then a C-contiguous
	// source of the same shape with PyObject_CopyData (which indexes both
	// buffers with the source's indices).
	if PyObject_GetBuffer(ts, obj, &view, PyBUF_FULL) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if PyBuffer_FromContiguous(ts, &view, []byte{1, 2, 3, 4, 5, 6}, 6, 'F') < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	PyBuffer_Release(ts, &view)
	if got := hex(rows[0]) + " " + hex(rows[1]); got != "a0010305 b0020406" {
		t.Errorf("PyBuffer_FromContiguous(F) gives the rows %s", got)
	}
	src, se := newBufferTestExporter(t, ts, 6, 0, 1, []int{2, 3}, []int{3, 1}, 1)
	copy(se.mem, "ABCDEF")
	if PyObject_CopyData(ts, obj, src) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if got := string(rows[0][1:]) + string(rows[1][1:]); got != "ABCDEF" {
		t.Errorf("PyObject_CopyData into a PIL-style buffer gives %q", got)
	}

	// Reading with PyObject_CopyData into a C-contiguous exporter of the
	// same shape.
	dst, de := newBufferTestExporter(t, ts, 6, 0, 1, []int{2, 3}, []int{3, 1}, 0)
	if PyObject_CopyData(ts, dst, obj) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if string(de.mem) != "ABCDEF" {
		t.Errorf("PyObject_CopyData from a PIL-style buffer gives %q", de.mem)
	}
	runtime.KeepAlive(ptrs)
}

// bufferCalcsize is the calcsize of the module "struct" that
// TestBufferSizeFromFormat puts in sys.modules.
const bufferCalcsize = `
calls = []
def calcsize(fmt):
    calls.append(fmt)
    if fmt == 'neg':
        return -5
    if fmt == 'str':
        return 'x'
    if fmt == 'big':
        return 2**70
    return {'i': 4, '3h': 6, '<qB': 9}[fmt]
`

// TestBufferSizeFromFormat checks PyBuffer_SizeFromFormat against
// CPython's, which the CPython side calls through ctypes, both with a
// module "struct" of the test's own in sys.modules. Its calcsize returns sizes, a negative number (which C
// returns with no exception), a str and a huge int (the errors of
// PyLong_AsSsize_t), or raises KeyError; one format is not UTF-8.
func TestBufferSizeFromFormat(t *testing.T) {
	formats := []string{"i", "3h", "<qB", "neg", "x", "str", "big", "\xff", "\xc3\xa9"}
	want := runCPython(t, "import ctypes, sys, types\n"+bufferCalcsize+`
m = types.ModuleType('struct')
m.calcsize = calcsize
sys.modules['struct'] = m
f = ctypes.pythonapi.PyBuffer_SizeFromFormat
f.argtypes = [ctypes.c_char_p]
f.restype = ctypes.c_ssize_t
for fmt in [b'i', b'3h', b'<qB', b'neg', b'x', b'str', b'big', b'\xff', b'\xc3\xa9']:
    try:
        r = f(fmt)
    except BaseException as e:
        print(fmt, '!', type(e).__name__, e)
    else:
        print(fmt, r)
print(calls)
`)

	ts := newInitializedThreadState(t)
	globals := PyDict_New()
	if PyDict_SetItemString(ts, globals, "__builtins__", PyEval_GetBuiltins(ts)) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	mustOK(t, ts, PyRun_StringFlags(ts, []byte(bufferCalcsize), Py_file_input, globals, globals, nil))
	var calcsize, calls Value
	if PyDict_GetItemStringRef(ts, globals, "calcsize", &calcsize) <= 0 || PyDict_GetItemStringRef(ts, globals, "calls", &calls) <= 0 {
		t.Fatal("no calcsize or calls")
	}
	mod := mustOK(t, ts, PyModule_New(ts, "struct"))
	if PyObject_SetAttrString(ts, mod, "calcsize", calcsize) < 0 || PyDict_SetItemString(ts, PyImport_GetModuleDict(ts).value(), "struct", mod) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	str := func(v Value) string { return asStr(mustOK(t, ts, v)).goString() }
	var out strings.Builder
	for _, format := range formats {
		r := str(PyObject_Repr(ts, PyBytes_FromString(format)))
		n := PyBuffer_SizeFromFormat(ts, format)
		if exc := PyErr_GetRaisedException(ts); !exc.IsNULL() {
			fmt.Fprintf(&out, "%s ! %s %s\n", r, Py_TYPE(exc).TpName, str(PyObject_Str(ts, exc)))
		} else {
			fmt.Fprintf(&out, "%s %d\n", r, n)
		}
	}
	fmt.Fprintf(&out, "%s\n", str(PyObject_Repr(ts, calls)))
	if got := out.String(); got != want {
		t.Errorf("PyBuffer_SizeFromFormat:\n%s", lineDiff(got, want))
	}
}

// The static types of the tests are readied with the others, before any
// interpreter runs (static_shared.go).
func init() {
	registerStaticType(&bufferTestExporterType)
}

// TestReleaseBufferOfBuiltinSubclass tests when a class that derives from a
// type with a buffer of its own, and passes __buffer__ on to it, gets
// __release_buffer__ called: with the end of the last view of the buffer.
func TestReleaseBufferOfBuiltinSubclass(t *testing.T) {
	checkSameAsCPython(t, `import mmap

def show(label, fn):
    try:
        r = fn()
    except BaseException as e:
        print(label, type(e).__name__, e)
    else:
        print(label, 'ok', r)

class B(bytearray):
    def __buffer__(self, flags):
        print('buffer', flags)
        return super().__buffer__(flags)
    def __release_buffer__(self, view):
        print('release', view.tobytes())
        super().__release_buffer__(view)

b = B(b'hello')
with memoryview(b) as mv:
    print(mv.tobytes())
print('after with')
bytes(b)
b.append(33)
print(bytes(mv := memoryview(b)))
show('append', lambda: b.append(34))
mv.release()
show('append', lambda: b.append(34))
v = memoryview(b)
s = v[1:3]
v.release()
print('slice', s.tobytes())
s.release()
print('slice released')
show('append', lambda: b.append(35))

class Releaser:
    def __release_buffer__(self, buffer):
        self.buffer = buffer

class C(Releaser, bytearray):
    def __buffer__(self, flags):
        return super().__buffer__(flags)

c = C(b'hello C')
with memoryview(c) as mv:
    print(mv.tobytes())
show('clear', c.clear)
show('buffer', lambda: c.buffer.tobytes())

class Cached(bytearray):
    view = None
    def __buffer__(self, flags):
        if self.view is None:
            self.view = super().__buffer__(flags)
        return self.view
    def __release_buffer__(self, view):
        print('release', view is self.view, view.tobytes())
        super().__release_buffer__(view)

k = Cached(b'cached')
for i in range(2):
    with memoryview(k) as mv:
        print(mv.tobytes())
show('cached view', lambda: k.view.tobytes())
show('cached append', lambda: k.append(1))

show('cached release', lambda: k.view.release())
show('cached append', lambda: k.append(1))

ba = bytearray(b'hello')
class D:
    def __buffer__(self, flags):
        return memoryview(ba)
    def __release_buffer__(self, buffer):
        self.buffer = buffer
d = D()
with memoryview(d) as mv:
    print(mv.tobytes())
show('saved', lambda: d.buffer.tobytes())
show('clear', ba.clear)
d.buffer.release()
show('clear', ba.clear)

class M(mmap.mmap):
    def __buffer__(self, flags):
        return super().__buffer__(flags)
    def __release_buffer__(self, view):
        print('mmap release', view[:2].tobytes())
        super().__release_buffer__(view)
m = M(-1, 10)
m.write(b'0123456789')
with memoryview(m) as mv:
    print(mv.tobytes())
show('close', m.close)
`)
}

// TestReleaseBufferViewKept checks that a memoryview that __buffer__ returned
// and kept, wherever it is, stays valid when the last buffer that was made
// from it is released, with and without a method __release_buffer__.
func TestReleaseBufferViewKept(t *testing.T) {
	checkSameAsCPython(t, `import collections, json, types

box = types.SimpleNamespace()
queue = collections.deque()
cache = {}
class Holder: pass
def default(v=[]): return v

def plain(store):
    class B(bytearray):
        def __buffer__(self, flags):
            v = super().__buffer__(flags)
            store(v)
            return v
    return B
def releasing(store):
    class B(plain(store)):
        def __release_buffer__(self, view):
            print('release')
            super().__release_buffer__(view)
    return B

for label, store, get in [
        ('namespace', lambda v: setattr(box, 'v', v), lambda: box.v),
        ('deque', queue.append, lambda: queue[-1]),
        ('class', lambda v: setattr(Holder, 'v', v), lambda: Holder.v),
        ('module', lambda v: setattr(json, 'v', v), lambda: json.v),
        ('default', lambda v: default().append(v), lambda: default()[-1]),
        ('deep', lambda v: cache.update(a={'b': {'c': {'d': [v]}}}), lambda: cache['a']['b']['c']['d'][0]),
        ('late', lambda v: cache.update(late=[None] * 100 + [v]), lambda: cache['late'][-1])]:
    for make in plain, releasing:
        x = make(store)(b'hello')
        with memoryview(x) as m:
            m[0]
        print(label, get().tobytes())
        get().release()
        x.append(1)
        print(label, x)
`)
}
