// Translates Objects/bytes_methods.c of CPython 3.14.6 and the byte string
// instances of the stringlib templates that Objects/bytesobject.c and
// Objects/bytearrayobject.c compile (Objects/stringlib/join.h so far).
//
// orochi: C compiles each template once per type, with the STRINGLIB_*
// macros of the type; here the templates are generic functions whose type
// parameter implements stringlibBytes (bytesStringlib for bytes; bytearray
// will bring its own).

package vm

// stringlibBytes holds the STRINGLIB_* macros of a byte string type
// (Objects/stringlib/stringdefs.h for bytes, the defines before the
// stringlib includes of Objects/bytearrayobject.c for bytearray).
// STRINGLIB_CHAR is byte, STRINGLIB_ISSPACE is Py_ISSPACE and
// STRINGLIB_ISLINEBREAK is a test for '\n' and '\r' for both.
type stringlibBytes interface {
	// STR returns the bytes of op (STRINGLIB_STR). Only the code that has
	// just made op with NEW_NULL writes to them.
	STR(op Value) []byte
	// LEN returns the length of op (STRINGLIB_LEN).
	LEN(op Value) int
	// NEW returns a new object holding a copy of s (STRINGLIB_NEW(s, n)).
	NEW(ts *ThreadState, s []byte) Value
	// NEW_NULL returns a new object of n bytes for the caller to fill in
	// (STRINGLIB_NEW(NULL, n)).
	NEW_NULL(ts *ThreadState, n int) Value
	// CHECK_EXACT reports whether op is exactly of the type
	// (STRINGLIB_CHECK_EXACT).
	CHECK_EXACT(op Value) bool
	// MUTABLE reports whether the type is mutable (STRINGLIB_MUTABLE).
	MUTABLE() bool
	// GET_EMPTY returns the empty singleton of the type
	// (STRINGLIB_GET_EMPTY), or NULL for a type that has none (where C
	// leaves STRINGLIB_GET_EMPTY undefined).
	GET_EMPTY() Value
}

// bytesStringlib is the stringlib instance of bytes (Objects/bytesobject.c
// with Objects/stringlib/stringdefs.h).
type bytesStringlib struct{}

func (bytesStringlib) STR(op Value) []byte { return bytesData(op) }
func (bytesStringlib) LEN(op Value) int    { return PyBytes_GET_SIZE(op) }
func (bytesStringlib) NEW(ts *ThreadState, s []byte) Value {
	return bytesCopy(s)
}
func (bytesStringlib) NEW_NULL(ts *ThreadState, n int) Value {
	return PyBytes_FromStringAndSizeNULL(ts, n)
}
func (bytesStringlib) CHECK_EXACT(op Value) bool { return PyBytes_CheckExact(op) }
func (bytesStringlib) MUTABLE() bool             { return false }
func (bytesStringlib) GET_EMPTY() Value          { return bytes_get_empty() }

/* stringlib: bytes joining implementation */

const (
	NB_STATIC_BUFFERS = 10
	GIL_THRESHOLD     = 1048576
)

// stringlib_bytes_join returns the items of iterable, bytes-like objects,
// joined by sep (STRINGLIB(bytes_join) of Objects/stringlib/join.h).
func stringlib_bytes_join[L stringlibBytes](ts *ThreadState, sep, iterable Value) Value {
	var lib L
	sepstr := lib.STR(sep)
	seplen := lib.LEN(sep)
	var res Value
	var p int
	seqlen := 0
	sz := 0
	var i, nbufs int
	var seq, item Value
	var buffers []Py_buffer
	var static_buffers [NB_STATIC_BUFFERS]Py_buffer
	drop_gil := 1
	var save *ThreadState

	seq = PySequence_Fast(ts, iterable, "can only join an iterable")
	if seq.IsNULL() {
		return NULL
	}

	seqlen = len(PySequence_Fast_ITEMS(seq))
	if seqlen == 0 {
		return lib.NEW_NULL(ts, 0)
	}
	if !lib.MUTABLE() {
		if seqlen == 1 {
			item = PySequence_Fast_ITEMS(seq)[0]
			if lib.CHECK_EXACT(item) {
				return item
			}
		}
	}
	if seqlen > NB_STATIC_BUFFERS {
		buffers = make([]Py_buffer, seqlen)
	} else {
		buffers = static_buffers[:]
	}

	/* Here is the general case.  Do a pre-pass to figure out the total
	 * amount of space we'll need (sz), and see whether all arguments are
	 * bytes-like.
	 */
	for i, nbufs = 0, 0; i < seqlen; i++ {
		var itemlen int
		item = PySequence_Fast_ITEMS(seq)[i]
		if PyBytes_CheckExact(item) {
			/* Fast path. */
			buffers[i].Obj = item
			buffers[i].Buf = bytesData(item)
			buffers[i].Len = PyBytes_GET_SIZE(item)
		} else {
			if PyObject_GetBuffer(ts, item, &buffers[i], PyBUF_SIMPLE) != 0 {
				PyErr_Format(ts, PyExc_TypeError,
					"sequence item %zd: expected a bytes-like object, "+
						"%.80s found",
					i, Py_TYPE(item).TpName)
				goto error
			}
			/* If the backing objects are mutable, then dropping the GIL
			 * opens up race conditions where another thread tries to modify
			 * the object which we hold a buffer on it. Such code has data
			 * races anyway, but this is a conservative approach that avoids
			 * changing the behaviour of that data race.
			 */
			drop_gil = 0
		}
		nbufs = i + 1 /* for error cleanup */
		itemlen = buffers[i].Len
		if itemlen > maxSsize-sz {
			PyErr_SetString(ts, PyExc_OverflowError,
				"join() result is too long")
			goto error
		}
		sz += itemlen
		if i != 0 {
			if seplen > maxSsize-sz {
				PyErr_SetString(ts, PyExc_OverflowError,
					"join() result is too long")
				goto error
			}
			sz += seplen
		}
		if seqlen != len(PySequence_Fast_ITEMS(seq)) {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"sequence changed size during iteration")
			goto error
		}
	}

	/* Allocate result space. */
	res = lib.NEW_NULL(ts, sz)
	if res.IsNULL() {
		goto error
	}

	/* Catenate everything. */
	p = 0
	if sz < GIL_THRESHOLD {
		drop_gil = 0 /* Benefits are likely outweighed by the overheads */
	}
	if drop_gil != 0 {
		save = PyEval_SaveThread(ts)
	}
	{
		dst := lib.STR(res)
		if seplen == 0 {
			/* fast path */
			for i = 0; i < nbufs; i++ {
				n := buffers[i].Len
				q := buffers[i].Buf
				copy(dst[p:p+n], q[:n])
				p += n
			}
		} else {
			for i = 0; i < nbufs; i++ {
				var n int
				var q []byte
				if i != 0 {
					copy(dst[p:p+seplen], sepstr[:seplen])
					p += seplen
				}
				n = buffers[i].Len
				q = buffers[i].Buf
				copy(dst[p:p+n], q[:n])
				p += n
			}
		}
	}
	if drop_gil != 0 {
		PyEval_RestoreThread(save)
	}
	goto done

error:
	res = NULL
done:
	for i = 0; i < nbufs; i++ {
		PyBuffer_Release(ts, &buffers[i])
	}
	return res
}
