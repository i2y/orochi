// The buffer protocol of the host types (hosttype.go): memory of the program that
// embeds orochi, which Python code sees through memoryviews.

package vm

// HostBuffer is memory that an instance of a host type lends: items of the format
// and the size, one after the other, the last dimension first (C-contiguous).
type HostBuffer struct {
	Data     []byte
	Format   string
	Itemsize int
	Shape    []int
	Readonly bool
}

// hostGetbuffer returns the bf_getbuffer of a host type whose instances lend what
// get returns; get returns false with an exception set. A view keeps the memory
// alive, whatever becomes of the instance, and there is nothing to be released.
//
// It gives each request what memory_getbuf gives it for a C-contiguous view.
func hostGetbuffer(get func(ts *ThreadState, self Value) (HostBuffer, bool)) getbufferproc {
	return func(ts *ThreadState, self Value, view *Py_buffer, flags int) int {
		view.Obj = NULL
		b, ok := get(ts, self)
		if !ok {
			return -1
		}
		fail := func(text string) int {
			PyErr_SetString(ts, PyExc_BufferError, Py_TYPE(self).TpName+": "+text)
			return -1
		}
		if REQ_WRITABLE(flags) && b.Readonly {
			return fail("the buffer is not writable")
		}
		*view = Py_buffer{Buf: b.Data, Len: len(b.Data), Itemsize: b.Itemsize, Ndim: len(b.Shape), Shape: b.Shape}
		if view.Buf == nil {
			view.Buf = []byte{}
		}
		if b.Readonly {
			view.Readonly = 1
		}
		if REQ_FORMAT(flags) {
			view.Format = b.Format
		}
		view.Strides = make([]int, len(b.Shape))
		stride := b.Itemsize
		for i := len(b.Shape) - 1; i >= 0; i-- {
			view.Strides[i] = stride
			stride *= b.Shape[i]
		}
		if REQ_F_CONTIGUOUS(flags) && !PyBuffer_IsContiguous(view, 'F') {
			return fail("the buffer is not Fortran contiguous")
		}
		if !REQ_STRIDES(flags) {
			view.Strides = nil
		}
		if !REQ_SHAPE(flags) {
			if view.Format != "" {
				return fail("cannot cast to unsigned bytes if the format flag is present")
			}
			view.Ndim, view.Shape = 1, nil
		}
		view.Obj = self
		return 0
	}
}
