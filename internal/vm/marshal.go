// Translates Python/marshal.c and Python/clinic/marshal.c.h of CPython
// 3.15.3: the marshal module, which writes values to a binary format and
// reads them back, and the PyMarshal_* functions of the C API.
//
// orochi:
//   - Code objects hold orochi's register bytecode, which the fields of
//     CPython's TYPE_CODE cannot hold: their code, linetable and
//     exceptiontable are bytes in an encoding of orochi's own, and reading
//     a code object validates it (marshal_code.go).
//   - CPython marks an object with FLAG_REF when its reference count is
//     above 1, which orochi cannot know: see w_uniquely_referenced.
//   - C's FILE * is an io.Writer for writing and an io.Reader for reading;
//     the readers take from it the bytes they need and no more.
//   - MAX_MARSHAL_STACK_DEPTH is CPython's value for the platforms that
//     are not Windows, WASI or iOS, on every platform.

package vm

import (
	"hash/maphash"
	"io"
	"io/fs"
	"math/big"
	"math/bits"
	"slices"
	"unsafe"
)

// Py_MARSHAL_VERSION is the current version of the format
// (Include/marshal.h).
const Py_MARSHAL_VERSION = 6

/* High water mark to determine when the marshalled object is dangerously deep
 * and risks coring the interpreter.  When the object stack gets this deep,
 * raise an exception instead of continuing.
 * On Windows debug builds, reduce this value.
 *
 * BUG: https://bugs.python.org/issue33720
 * On Windows PGO builds, the r_object function overallocates its stack and
 * can cause a stack overflow. We reduce the maximum depth for all Windows
 * releases to protect against this.
 * #if defined(MS_WINDOWS) && defined(_DEBUG)
 */
// orochi: one value everywhere (see the top of the file).
const MAX_MARSHAL_STACK_DEPTH = 2000

/* Supported types */
const (
	TYPE_NULL           = '0'
	TYPE_NONE           = 'N'
	TYPE_FALSE          = 'F'
	TYPE_TRUE           = 'T'
	TYPE_STOPITER       = 'S'
	TYPE_ELLIPSIS       = '.'
	TYPE_BINARY_FLOAT   = 'g' // Version 0 uses TYPE_FLOAT instead.
	TYPE_BINARY_COMPLEX = 'y' // Version 0 uses TYPE_COMPLEX instead.
	TYPE_LONG           = 'l' // See also TYPE_INT.
	TYPE_STRING         = 's' // Bytes. (Name comes from Python 2.)
	TYPE_TUPLE          = '(' // See also TYPE_SMALL_TUPLE.
	TYPE_LIST           = '['
	TYPE_DICT           = '{'
	TYPE_FROZENDICT     = '}'
	TYPE_CODE           = 'c'
	TYPE_UNICODE        = 'u'
	TYPE_UNKNOWN        = '?'
	// added in version 2:
	TYPE_SET       = '<'
	TYPE_FROZENSET = '>'
	// added in version 5:
	TYPE_SLICE = ':'
	// Remember to update the version and documentation when adding new types.

	/* Special cases for unicode strings (added in version 4) */
	TYPE_INTERNED             = 't' // Version 1+
	TYPE_ASCII                = 'a'
	TYPE_ASCII_INTERNED       = 'A'
	TYPE_SHORT_ASCII          = 'z'
	TYPE_SHORT_ASCII_INTERNED = 'Z'

	/* Special cases for small objects */
	TYPE_INT         = 'i' // All versions. 32-bit encoding.
	TYPE_SMALL_TUPLE = ')' // Version 4+

	/* Supported for backwards compatibility */
	TYPE_COMPLEX = 'x' // Generated for version 0 only.
	TYPE_FLOAT   = 'f' // Generated for version 0 only.
	TYPE_INT64   = 'I' // Not generated any more.

	/* References (added in version 3) */
	TYPE_REF = 'r'
	FLAG_REF = 0x80 /* with a type, add obj to index */
)

// Error codes:
const (
	WFERR_OK               = 0
	WFERR_UNMARSHALLABLE   = 1
	WFERR_NESTEDTOODEEP    = 2
	WFERR_NOMEMORY         = 3
	WFERR_CODE_NOT_ALLOWED = 4
	WFERR_SET_CHANGED_SIZE = 5
	// orochi: the interrupt of the cancelled Run is raised (_Py_CheckVisit).
	WFERR_INTERRUPTED = 6
	// orochi: a list became shorter while its items were written.
	WFERR_LIST_CHANGED_SIZE = 7
)

// marshal_BUFSIZ is C's BUFSIZ, the size of the buffer of
// PyMarshal_WriteObjectToFile.
const marshal_BUFSIZ = 8192

// marshalRefKey is the key of an object in WFILE's hashtable and counts:
// the object's identity, which for an int or float held in a Value is its
// value, as the is operator compares them (Is).
type marshalRefKey struct {
	n uint64
	o *Object
}

func marshalKey(v Value) marshalRefKey { return marshalRefKey{v.N, v.O} }

// WFILE is the state of a write.
type WFILE struct {
	fp    io.Writer
	error int /* see WFERR_* values */
	depth int
	// orochi: C's str, ptr, end and buf: buf holds the bytes written,
	// those not yet flushed to fp when fp is set; cap(buf) is C's end then.
	// When writing to bytes, append grows it where C's w_reserve grows str.
	buf       []byte
	hashtable map[marshalRefKey]uint32
	version   int
	// orochi: C's int allow_code.
	allow_code int
	// orochi: the reference counts of w_uniquely_referenced, and the tuples of
	// the names of code objects.
	refs *marshalRefs
}

// marshalRefs are the reference counts of what is written.
type marshalRefs struct {
	counts map[marshalRefKey]int
	// names are the names of the code objects, by the hash of their tuple, and
	// tuples the tuples in the order of the count (w_count_root).
	names  map[Py_hash_t][]*marshalNames
	tuples []*TupleObject
}

// marshalNames are the co_names or co_localsplusnames of one or more code
// objects. The compiler merges the equal ones of a compilation and the equal
// constants, as CPython's does, so that marshal writes a reference for all but
// the first. The code objects have no tuples, so that they are found here by
// their contents: tuple is what is written for all of them, a constant if there
// is one, and count is the number of the references that code objects have.
type marshalNames struct {
	strs  []*StrObject
	tuple *TupleObject
	count int
}

// find returns what r has for the names strs, or nil.
func (r *marshalRefs) find(strs []*StrObject) *marshalNames {
	for _, e := range r.names[tuple_hash_strs(strs)] {
		if slices.Equal(e.strs, strs) {
			return e
		}
	}
	return nil
}

// countNames counts a reference of a code object to its names strs.
func (r *marshalRefs) countNames(strs []*StrObject) {
	if len(strs) == 0 {
		return
	}
	e := r.find(strs)
	if e == nil {
		if r.names == nil {
			r.names = make(map[Py_hash_t][]*marshalNames)
		}
		e = &marshalNames{strs: strs}
		h := tuple_hash_strs(strs)
		r.names[h] = append(r.names[h], e)
	}
	e.count++
}

// joinNames ends the count: it finds the tuples that are equal to names of code
// objects, makes the others, and adds the references of the code objects.
func (r *marshalRefs) joinNames() {
	if r.names == nil {
		return
	}
	longest := 0
	for _, list := range r.names {
		for _, e := range list {
			longest = max(longest, len(e.strs))
		}
	}
	strs := make([]*StrObject, 0, longest)
tuples:
	for _, t := range r.tuples {
		if len(t.ObItem) > longest {
			continue
		}
		strs = strs[:0]
		for _, v := range t.ObItem {
			s := exactStr(v)
			if s == nil || s.interned == SSTATE_NOT_INTERNED {
				continue tuples
			}
			strs = append(strs, s)
		}
		if e := r.find(strs); e != nil && e.tuple == nil {
			e.tuple = t
		}
	}
	for _, list := range r.names {
		for _, e := range list {
			if e.tuple == nil {
				e.tuple = tupleOfStrs(e.strs)
			}
			r.counts[marshalKey(e.tuple.value())] += e.count
		}
	}
}

// w_names writes the names strs of a code object as a tuple.
func w_names(ts *ThreadState, strs []*StrObject, p *WFILE) {
	if p.refs != nil {
		if e := p.refs.find(strs); e != nil {
			w_object(ts, e.tuple.value(), p)
			return
		}
	}
	w_object(ts, tupleOfStrs(strs).value(), p)
}

// w_byte writes the byte c.
func w_byte(c byte, p *WFILE) {
	if len(p.buf) == cap(p.buf) {
		w_full(p)
	}
	p.buf = append(p.buf, c)
}

// w_full makes room for a byte in the buffer, which is full.
func w_full(p *WFILE) {
	if p.fp != nil {
		w_flush(p)
	} else {
		w_reserve(1, p)
	}
}

// w_flush writes the buffer to p.fp. orochi: fwrite's errors are left
// out, as C leaves them to the callers' ferror(fp), which an io.Writer has
// no equivalent of.
func w_flush(p *WFILE) {
	_, _ = p.fp.Write(p.buf)
	p.buf = p.buf[:0]
}

// w_reserve asks for the memory that the buffer of a write to bytes takes with n
// more bytes. It returns false when there is not enough: then it has dropped what
// was written and set WFERR_NOMEMORY, unless there was an error before, and nothing
// more is written. orochi: C's grows the bytes object, here append grows the
// buffer, a large one by a quarter.
func w_reserve(n int, p *WFILE) bool {
	if n <= cap(p.buf)-len(p.buf) {
		return true
	}
	if p.error == WFERR_OK {
		if !allocTooLarge(max(len(p.buf)+n, cap(p.buf)+cap(p.buf)/4)) {
			return true
		}
		p.error = WFERR_NOMEMORY
	}
	p.buf = p.buf[:0]
	return false
}

// w_string writes the bytes of s.
func w_string(s string, p *WFILE) {
	n := len(s)
	if n == 0 {
		return
	}
	if p.fp != nil {
		m := cap(p.buf) - len(p.buf)
		if n <= m {
			p.buf = append(p.buf, s...)
		} else {
			w_flush(p)
			_, _ = io.WriteString(p.fp, s)
		}
	} else if n <= cap(p.buf)-len(p.buf) || w_reserve(n, p) {
		p.buf = append(p.buf, s...)
	}
}

// w_look checks the bounds of ts for 1024 items of a container that is written:
// the loops over the items call it at each 1024th. It returns false when the
// writing ends, with p.error set. The loops go on until then, as nothing is written
// after an error.
func w_look(ts *ThreadState, p *WFILE) bool {
	if p.error == WFERR_OK && _PyIter_CheckBounds(ts, 1024) != 0 {
		p.error = WFERR_INTERRUPTED
	}
	return p.error == WFERR_OK
}

// w_count_visit is _Py_CheckVisit for a container whose items w_count_refs
// counts: it returns false when the writing ends, with p.error set.
func w_count_visit(ts *ThreadState, p *WFILE) bool {
	if p.error == WFERR_OK && _Py_CheckVisit(ts) {
		p.error = WFERR_INTERRUPTED
	}
	return p.error == WFERR_OK
}

// w_short writes the low 16 bits of x, little-endian.
func w_short(x int, p *WFILE) {
	w_byte(byte(x&0xff), p)
	w_byte(byte((x>>8)&0xff), p)
}

// w_long writes the low 32 bits of x, little-endian.
func w_long(x int64, p *WFILE) {
	w_byte(byte(x&0xff), p)
	w_byte(byte((x>>8)&0xff), p)
	w_byte(byte((x>>16)&0xff), p)
	w_byte(byte((x>>24)&0xff), p)
}

const SIZE32_MAX = 0x7FFFFFFF

// W_SIZE writes the size n, or sets WFERR_UNMARSHALLABLE and returns false
// when n does not fit in 32 bits. orochi: C's macro returns from its
// caller, which returns when this returns false.
func W_SIZE(n int, p *WFILE) bool {
	if n > SIZE32_MAX {
		p.depth--
		p.error = WFERR_UNMARSHALLABLE
		return false
	}
	w_long(int64(n), p)
	return true
}

// w_pstring writes the size of s and its bytes.
func w_pstring(s string, n int, p *WFILE) {
	if !W_SIZE(n, p) {
		return
	}
	w_string(s, p)
}

// w_short_pstring writes the size of s in a byte and its bytes.
func w_short_pstring(s string, n int, p *WFILE) {
	w_byte(byte(n), p) // Py_SAFE_DOWNCAST(n, Py_ssize_t, unsigned char)
	w_string(s, p)
}

/* We assume that Python ints are stored internally in base some power of
   2**15; for the sake of portability we'll always read and write them in base
   exactly 2**15. */

const (
	PyLong_MARSHAL_SHIFT = 15
	PyLong_MARSHAL_BASE  = 1 << PyLong_MARSHAL_SHIFT
	PyLong_MARSHAL_MASK  = PyLong_MARSHAL_BASE - 1
)

// orochi: C's macro W_TYPE(t, p) is w_byte(t|flag, p).

// _r_digits32 writes the n digits of 30 bits of an int (the int's digits
// in the native layout of 64-bit CPython, as PyLong_Export gives them) in
// digits of 15 bits. orochi: C also instantiates the macro for 16-bit
// digits, which 64-bit CPython does not use.
func _r_digits32(digits []uint32, n int, negative bool, marshal_ratio int, p *WFILE) {
	/* set l to number of base PyLong_MARSHAL_BASE digits */
	l := (n - 1) * marshal_ratio
	d := digits[n-1]

	for {
		d >>= PyLong_MARSHAL_SHIFT
		l++
		if d == 0 {
			break
		}
	}
	if l > SIZE32_MAX {
		p.depth--
		p.error = WFERR_UNMARSHALLABLE
		return
	}
	if p.fp == nil && !w_reserve(4+2*l, p) {
		return
	}
	if negative {
		w_long(int64(-l), p)
	} else {
		w_long(int64(l), p)
	}

	for i := 0; i < n-1; i++ {
		d = digits[i]
		for j := 0; j < marshal_ratio; j++ {
			w_short(int(d&PyLong_MARSHAL_MASK), p)
			d >>= PyLong_MARSHAL_SHIFT
		}
	}
	d = digits[n-1]
	for {
		w_short(int(d&PyLong_MARSHAL_MASK), p)
		d >>= PyLong_MARSHAL_SHIFT
		if d == 0 {
			break
		}
	}
}

// w_PyLong writes the int ob as TYPE_LONG.
func w_PyLong(ob Value, flag byte, p *WFILE) {
	w_byte(TYPE_LONG|flag, p)
	if _PyLong_IsZero(ob) {
		w_long(0, p)
		return
	}

	// PyLong_Export: an int that fits in 64 bits gives its value, others
	// their digits.
	value, overflow := PyLong_AsLongAndOverflow(ob)
	if overflow == 0 {
		var sign int64 = 1
		if value < 0 {
			sign = -1
		}
		abs_value := uint64(value) // _Py_ABS_CAST(uint64_t, value)
		if value < 0 {
			abs_value = -abs_value
		}
		d := abs_value
		var l int64

		/* set l to number of base PyLong_MARSHAL_BASE digits */
		for {
			d >>= PyLong_MARSHAL_SHIFT
			l += sign
			if d == 0 {
				break
			}
		}
		w_long(l, p)

		d = abs_value
		for {
			w_short(int(d&PyLong_MARSHAL_MASK), p)
			d >>= PyLong_MARSHAL_SHIFT
			if d == 0 {
				break
			}
		}
		return
	}

	// orochi: an int is a math/big integer here, whose digits of
	// PyLong_SHIFT bits marshalLongDigits makes, as PyLong_Export gives
	// CPython's (PyLong_GetNativeLayout: 30-bit digits, least significant
	// first).
	_, x := longValue(ob)
	if allocTooLarge(4 * (x.BitLen()/PyLong_SHIFT + 1)) {
		p.error = WFERR_NOMEMORY
		return
	}
	digits := marshalLongDigits(x)
	marshal_ratio := PyLong_SHIFT / PyLong_MARSHAL_SHIFT
	_r_digits32(digits, len(digits), x.Sign() < 0, marshal_ratio, p)
}

// marshalLongDigits returns the digits of PyLong_SHIFT bits of the absolute
// value of x, which is not zero, least significant first.
func marshalLongDigits(x *big.Int) []uint32 {
	words := x.Bits()
	nbits := x.BitLen()
	digits := make([]uint32, 0, (nbits+PyLong_SHIFT-1)/PyLong_SHIFT)
	for off := 0; off < nbits; off += PyLong_SHIFT {
		w, s := off/bits.UintSize, uint(off%bits.UintSize)
		d := uint64(words[w]) >> s
		if s+PyLong_SHIFT > bits.UintSize && w+1 < len(words) {
			d |= uint64(words[w+1]) << (bits.UintSize - s)
		}
		digits = append(digits, uint32(d&(1<<PyLong_SHIFT-1)))
	}
	return digits
}

// w_float_bin writes v in IEEE 754 binary64, little-endian.
func w_float_bin(ts *ThreadState, v float64, p *WFILE) {
	var buf [8]byte
	if PyFloat_Pack8(ts, v, buf[:], 1) < 0 {
		p.error = WFERR_UNMARSHALLABLE
		return
	}
	w_string(string(buf[:]), p)
}

// w_float_str writes v as text with 17 significant digits.
func w_float_str(ts *ThreadState, v float64, p *WFILE) {
	buf, ok := PyOS_double_to_string(ts, v, 'g', 17, 0, nil)
	if !ok {
		p.error = WFERR_NOMEMORY
		return
	}
	w_short_pstring(buf, len(buf), p)
}

// w_uniquely_referenced reports whether v, which w_object writes, is
// uniquely referenced: C's _PyObject_IsUniquelyReferenced, which reads the
// reference count.
//
// orochi: objects have no reference counts. The count here is that of
// the references to v from what is being written, which w_count_refs
// counts before writing (the object written counting as referenced once,
// by the caller), and v is shared when:
//   - it is referenced more than once; identity is that of the is
//     operator, so that an int or float held in a Value is the same object
//     as an equal one (for floats, one with the same bits);
//   - it is one of the objects that CPython makes immortal, whose count
//     is never 1: the small ints (-5 to 1024), the empty tuple, the empty
//     bytes and the bytes of one byte, the empty str and the strs of one
//     Latin-1 character;
//   - it is an element of a set or frozenset, which the list of pairs of
//     w_complex_object also references while it is written, and while
//     _PyMarshal_WriteObjectToString writes it to make its sort key
//     (_PySet_NextEntryRef gave a reference to it).
//
// The objects referenced from outside what is written (by a variable,
// say, or a code object's constants) are counted by CPython and not here,
// so that the bytes differ from CPython's by the FLAG_REF of such objects
// when they occur once; ints and floats equal to one written before, which
// CPython writes again when they are other objects, are TYPE_REFs here.
// The values written are the same.
func w_uniquely_referenced(v Value, p *WFILE) bool {
	if marshalImmortal(v) {
		return false
	}
	return p.refs.counts[marshalKey(v)] <= 1
}

// marshalImmortal reports whether v stands for an immortal object of
// CPython (see w_uniquely_referenced).
func marshalImmortal(v Value) bool {
	switch v.O {
	case smallIntObject:
		i := int64(v.N)
		return -_PY_NSMALLNEGINTS <= i && i < _PY_NSMALLPOSINTS
	case &emptyTuple.Object, &emptyBytes.Object, &unicode_empty.Object:
		return true
	}
	if PyBytes_CheckExact(v) && PyBytes_GET_SIZE(v) == 1 {
		return v.O == &characters[PyBytes_AS_STRING(v)[0]].Object
	}
	if PyUnicode_CheckExact(v) {
		s := asStr(v)
		if PyUnicode_GET_LENGTH(s) == 1 && s.kind == PyUnicode_1BYTE_KIND {
			return s == latin1[s.data[0]]
		}
	}
	return false
}

// w_count_refs counts in p.refs the references to v and to the objects
// that w_complex_object writes as parts of v, each object's parts once.
// orochi: see w_uniquely_referenced; the elements of a set count twice,
// for the reference of the list of pairs. depth bounds the recursion as
// w_object's does.
func w_count_refs(ts *ThreadState, v Value, p *WFILE, depth int) {
	if v.IsNULL() || depth > MAX_MARSHAL_STACK_DEPTH ||
		Is(v, Py_None) || Is(v, typeValue(PyExc_StopIteration)) ||
		Is(v, Py_Ellipsis) || Is(v, Py_False) || Is(v, Py_True) ||
		marshalImmortal(v) {
		return
	}
	key := marshalKey(v)
	p.refs.counts[key]++
	if p.refs.counts[key] > 1 {
		return
	}
	switch {
	case PyTuple_CheckExact(v):
		if !w_count_visit(ts, p) {
			return
		}
		if n := len(p.refs.tuples); n == cap(p.refs.tuples) && allocTooLarge(2*n*sizeofPyObjectPtr) {
			p.error = WFERR_NOMEMORY
			return
		}
		p.refs.tuples = append(p.refs.tuples, asTuple(v))
		for i, item := range asTuple(v).ObItem {
			if i&1023 == 1023 && !w_look(ts, p) {
				return
			}
			w_count_refs(ts, item, p, depth+1)
		}
	case PyList_CheckExact(v):
		if !w_count_visit(ts, p) {
			return
		}
		for i, item := range asList(v).ObItem {
			if i&1023 == 1023 && !w_look(ts, p) {
				return
			}
			w_count_refs(ts, item, p, depth+1)
		}
	case PyAnyDict_CheckExact(v):
		if !w_count_visit(ts, p) {
			return
		}
		pos := 0
		var key, value Value
		for i := 0; (i&1023 != 1023 || w_look(ts, p)) && PyDict_Next(v, &pos, &key, &value); i++ {
			w_count_refs(ts, key, p, depth+1)
			w_count_refs(ts, value, p, depth+1)
		}
	case PyAnySet_CheckExact(v):
		if !w_count_visit(ts, p) {
			return
		}
		pos := 0
		var value Value
		var hash Py_hash_t
		for i := 0; (i&1023 != 1023 || w_look(ts, p)) && _PySet_NextEntryRef(v, &pos, &value, &hash); i++ {
			w_count_refs(ts, value, p, depth+1)
			if !marshalImmortal(value) {
				p.refs.counts[marshalKey(value)]++
			}
		}
	case PyCode_Check(v):
		co := asCode(v)
		w_count_refs(ts, co.coConsts.value(), p, depth+1)
		// The names are interned: how often they are referenced does not matter
		// (w_ref).
		p.refs.countNames(co.names())
		p.refs.countNames(co.localsplusnames())
		w_count_refs(ts, co.coFilename.value(), p, depth+1)
		w_count_refs(ts, co.coName.value(), p, depth+1)
		w_count_refs(ts, co.coQualname.value(), p, depth+1)
	case PySlice_Check(v):
		slice := asSlice(v)
		w_count_refs(ts, slice.start, p, depth+1)
		w_count_refs(ts, slice.stop, p, depth+1)
		w_count_refs(ts, slice.step, p, depth+1)
	}
}

// w_ref writes a reference to v when v was written before, returning 1,
// or registers v when it may be referenced again, setting FLAG_REF in
// *flag; it returns 1 with p.error set on error.
func w_ref(ts *ThreadState, v Value, flag *byte, p *WFILE) int {
	if p.version < 3 || p.hashtable == nil {
		return 0 /* not writing object references */
	}

	/* If it has only one reference, it definitely isn't shared.
	 * But we use TYPE_REF always for interned string, to PYC file stable
	 * as possible.
	 */
	if w_uniquely_referenced(v, p) &&
		!(PyUnicode_CheckExact(v) && asStr(v).interned != SSTATE_NOT_INTERNED) { // PyUnicode_CHECK_INTERNED(v)
		return 0
	}

	key := marshalKey(v)
	if w, ok := p.hashtable[key]; ok {
		/* write the reference index to the stream */
		if w&0x80000000 != 0 {
			PyErr_Format(ts, PyExc_ValueError, "cannot marshal recursion %T objects", v)
			goto err
		}
		/* we don't store "long" indices in the dict */
		w_byte(TYPE_REF, p)
		w_long(int64(w), p)
		return 1
	} else {
		w := uint32(len(p.hashtable))
		/* we don't support long indices */
		if w >= 0x7fffffff {
			PyErr_SetString(ts, PyExc_ValueError, "too many objects")
			goto err
		}
		// Corresponding code should call w_complete() after
		// writing the object.
		if PyCode_Check(v) || PySlice_Check(v) || PyFrozenDict_CheckExact(v) {
			w |= 0x80000000
		}
		p.hashtable[key] = w
		*flag |= FLAG_REF
		return 0
	}
err:
	p.error = WFERR_UNMARSHALLABLE
	return 1
}

// w_complete marks v, a code object, slice or frozendict that w_ref
// registered, as written, so that it may be referenced.
func w_complete(v Value, p *WFILE) {
	if p.version < 3 || p.hashtable == nil {
		return
	}
	if w_uniquely_referenced(v, p) {
		return
	}

	key := marshalKey(v)
	w, ok := p.hashtable[key]
	if !ok {
		return
	}
	w &^= 0x80000000
	p.hashtable[key] = w
}

// w_object writes v.
func w_object(ts *ThreadState, v Value, p *WFILE) {
	var flag byte

	if p.error != WFERR_OK {
		return
	}

	p.depth++

	if p.depth > MAX_MARSHAL_STACK_DEPTH {
		p.error = WFERR_NESTEDTOODEEP
	} else if v.IsNULL() {
		w_byte(TYPE_NULL, p)
	} else if Is(v, Py_None) {
		w_byte(TYPE_NONE, p)
	} else if Is(v, typeValue(PyExc_StopIteration)) {
		w_byte(TYPE_STOPITER, p)
	} else if Is(v, Py_Ellipsis) {
		w_byte(TYPE_ELLIPSIS, p)
	} else if Is(v, Py_False) {
		w_byte(TYPE_FALSE, p)
	} else if Is(v, Py_True) {
		w_byte(TYPE_TRUE, p)
	} else if w_ref(ts, v, &flag, p) == 0 {
		w_complex_object(ts, v, flag, p)
	}

	p.depth--
}

// w_error_of returns the error for the exception that is set in ts.
// orochi: the interrupt and the MemoryError of the memory limit stay.
func w_error_of(ts *ThreadState) int {
	if exc := ts.currentException; Is(exc, ts.cancelExc) || Py_IS_TYPE(exc, PyExc_MemoryError) {
		return WFERR_INTERRUPTED
	}
	return WFERR_UNMARSHALLABLE
}

// w_complex_object writes v, which is not a singleton, with the flag flag.
func w_complex_object(ts *ThreadState, v Value, flag byte, p *WFILE) {
	var i, n int

	if PyLong_CheckExact(v) {
		x, overflow := PyLong_AsLongAndOverflow(v)
		if overflow != 0 {
			w_PyLong(v, flag, p)
		} else {
			y := x >> 31 // Py_ARITHMETIC_RIGHT_SHIFT(long, x, 31)
			if y != 0 && y != -1 {
				/* Too large for TYPE_INT */
				w_PyLong(v, flag, p)
			} else {
				w_byte(TYPE_INT|flag, p)
				w_long(x, p)
			}
		}
	} else if PyFloat_CheckExact(v) {
		if p.version > 1 {
			w_byte(TYPE_BINARY_FLOAT|flag, p)
			w_float_bin(ts, PyFloat_AS_DOUBLE(v), p)
		} else {
			w_byte(TYPE_FLOAT|flag, p)
			w_float_str(ts, PyFloat_AS_DOUBLE(v), p)
		}
	} else if PyComplex_CheckExact(v) {
		if p.version > 1 {
			w_byte(TYPE_BINARY_COMPLEX|flag, p)
			w_float_bin(ts, PyComplex_RealAsDouble(ts, v), p)
			w_float_bin(ts, PyComplex_ImagAsDouble(ts, v), p)
		} else {
			w_byte(TYPE_COMPLEX|flag, p)
			w_float_str(ts, PyComplex_RealAsDouble(ts, v), p)
			w_float_str(ts, PyComplex_ImagAsDouble(ts, v), p)
		}
	} else if PyBytes_CheckExact(v) {
		w_byte(TYPE_STRING|flag, p)
		w_pstring(PyBytes_AS_STRING(v), PyBytes_GET_SIZE(v), p)
	} else if PyUnicode_CheckExact(v) {
		s := asStr(v)
		interned := s.interned != SSTATE_NOT_INTERNED // PyUnicode_CHECK_INTERNED(v)
		if p.version >= 4 && PyUnicode_IS_ASCII(s) {
			is_short := PyUnicode_GET_LENGTH(s) < 256
			if is_short {
				if interned {
					w_byte(TYPE_SHORT_ASCII_INTERNED|flag, p)
				} else {
					w_byte(TYPE_SHORT_ASCII|flag, p)
				}
				w_short_pstring(PyUnicode_AsUTF8(s), PyUnicode_GET_LENGTH(s), p)
			} else {
				if interned {
					w_byte(TYPE_ASCII_INTERNED|flag, p)
				} else {
					w_byte(TYPE_ASCII|flag, p)
				}
				w_pstring(PyUnicode_AsUTF8(s), PyUnicode_GET_LENGTH(s), p)
			}
		} else {
			utf8 := PyUnicode_AsEncodedString(ts, v, cstr("utf8"), cstr("surrogatepass"))
			if utf8.IsNULL() {
				p.depth--
				p.error = w_error_of(ts)
				return
			}
			if p.version >= 3 && interned {
				w_byte(TYPE_INTERNED|flag, p)
			} else {
				w_byte(TYPE_UNICODE|flag, p)
			}
			w_pstring(PyBytes_AS_STRING(utf8), PyBytes_GET_SIZE(utf8), p)
		}
	} else if PyTuple_CheckExact(v) {
		if _Py_CheckVisit(ts) {
			p.error = WFERR_INTERRUPTED
			return
		}
		items := asTuple(v).ObItem
		n = len(items)
		if p.version >= 4 && n < 256 {
			w_byte(TYPE_SMALL_TUPLE|flag, p)
			w_byte(byte(n), p)
		} else {
			w_byte(TYPE_TUPLE|flag, p)
			if !W_SIZE(n, p) {
				return
			}
		}
		for i = 0; i < n && (i&1023 != 1023 || w_look(ts, p)); i++ {
			w_object(ts, items[i], p)
		}
	} else if PyList_CheckExact(v) {
		if _Py_CheckVisit(ts) {
			p.error = WFERR_INTERRUPTED
			return
		}
		w_byte(TYPE_LIST|flag, p)
		l := asList(v)
		n = PyList_GET_SIZE(l)
		if !W_SIZE(n, p) {
			return
		}
		// orochi: C reads the size once, and past the list's end when the
		// list became shorter. Another thread can run at the look of an item
		// (_Py_CheckVisit).
		for i = 0; i < n && (i&1023 != 1023 || w_look(ts, p)); i++ {
			if i >= PyList_GET_SIZE(l) {
				if p.error == WFERR_OK {
					p.error = WFERR_LIST_CHANGED_SIZE
				}
				return
			}
			w_object(ts, PyList_GET_ITEM(l, i), p)
		}
	} else if PyAnyDict_CheckExact(v) {
		if _Py_CheckVisit(ts) {
			p.error = WFERR_INTERRUPTED
			return
		}
		var key, value Value
		if PyFrozenDict_CheckExact(v) {
			if p.version < 6 {
				w_byte(TYPE_UNKNOWN, p)
				p.error = WFERR_UNMARSHALLABLE
				return
			}
			w_byte(TYPE_FROZENDICT|flag, p)
		} else {
			w_byte(TYPE_DICT|flag, p)
		}
		/* This one is NULL object terminated! */
		pos := 0
		for ; (i&1023 != 1023 || w_look(ts, p)) && PyDict_Next(v, &pos, &key, &value); i++ {
			w_object(ts, key, p)
			w_object(ts, value, p)
		}
		w_object(ts, NULL, p)
		if PyFrozenDict_CheckExact(v) {
			w_complete(v, p)
		}
	} else if PyAnySet_CheckExact(v) {
		if _Py_CheckVisit(ts) {
			p.error = WFERR_INTERRUPTED
			return
		}
		var value Value
		pos := 0
		var hash Py_hash_t

		if PyFrozenSet_CheckExact(v) {
			w_byte(TYPE_FROZENSET|flag, p)
		} else {
			w_byte(TYPE_SET|flag, p)
		}
		n = PySet_GET_SIZE(v)
		if !W_SIZE(n, p) {
			return
		}
		// bpo-37596: To support reproducible builds, sets and frozensets need
		// to have their elements serialized in a consistent order (even when
		// they have been scrambled by hash randomization). To ensure this, we
		// use an order equivalent to sorted(v, key=marshal.dumps).
		// The list has a (dump, index, element) tuple for each element.
		// The indexes are all different, so that sorting never compares
		// two elements: elements with the same dump (NaNs which are
		// distinct objects) may not be orderable.
		if largeRefused(ts, n*sizeofValue) {
			p.error = WFERR_INTERRUPTED
			return
		}
		items := PyList_New(n)
		// Marshalling an element can run arbitrary code (an audit hook, or
		// the __buffer__() method of the element), which can add elements
		// to the set or remove some: n is not trusted to still be the size
		// of the set.
		i := 0
		changed := false
		for (i&1023 != 1023 || w_look(ts, p)) && _PySet_NextEntryRef(v, &pos, &value, &hash) {
			if i == n {
				changed = true
				break
			}
			dump := _PyMarshal_WriteObjectToString(ts, value, p.version, p.allow_code, p.refs)
			if dump.IsNULL() {
				p.error = w_error_of(ts)
				break
			}
			item := PyTuple_Pack(dump, PyLong_FromLong(int64(i)), value)
			PyList_SET_ITEM(items, i, item)
			i++
		}
		if p.error == WFERR_UNMARSHALLABLE || p.error == WFERR_NOMEMORY || p.error == WFERR_INTERRUPTED {
			return
		}
		if changed || i != n {
			p.error = WFERR_SET_CHANGED_SIZE
			return
		}
		if PyList_Sort(ts, items.value()) != 0 {
			// orochi: the interrupt or the MemoryError that it raised stays.
			p.error = WFERR_INTERRUPTED
			return
		}
		for i := 0; i < n && (i&1023 != 1023 || w_look(ts, p)); i++ {
			item := PyList_GET_ITEM(items, i)
			value = asTuple(item).ObItem[2]
			w_object(ts, value, p)
		}
	} else if PyCode_Check(v) {
		if p.allow_code == 0 {
			p.error = WFERR_CODE_NOT_ALLOWED
			return
		}
		co := asCode(v)
		// orochi: co_code, co_linetable and co_exceptiontable are
		// orochi's encodings of the instructions, their positions and
		// the exception table (marshal_code.go).
		co_code := marshal_code_bytes(co)
		w_byte(TYPE_CODE|flag, p)
		w_long(int64(co.coArgcount), p)
		w_long(int64(co.coPosonlyargcount), p)
		w_long(int64(co.coKwonlyargcount), p)
		w_long(int64(co.stacksize()), p)
		w_long(int64(co.coFlags), p)
		w_object(ts, co_code, p)
		w_object(ts, co.coConsts.value(), p)
		w_names(ts, co.names(), p)
		w_names(ts, co.localsplusnames(), p)
		w_object(ts, co.kindsObject(), p)
		w_object(ts, co.coFilename.value(), p)
		w_object(ts, co.coName.value(), p)
		w_object(ts, co.coQualname.value(), p)
		w_long(int64(co.coFirstlineno), p)
		w_object(ts, marshal_linetable(co), p)
		w_object(ts, marshal_exceptiontable(co), p)
		w_complete(v, p)
	} else if PyObject_CheckBuffer(v) {
		/* Write unknown bytes-like objects as a bytes object */
		view, ok := bytesLikeContents(ts, v) // PyObject_GetBuffer(v, &view, PyBUF_SIMPLE)
		if !ok {
			w_byte(TYPE_UNKNOWN, p)
			p.depth--
			p.error = w_error_of(ts)
			return
		}
		w_byte(TYPE_STRING|flag, p)
		w_pstring(view, len(view), p)
	} else if PySlice_Check(v) {
		if _Py_CheckVisit(ts) {
			p.error = WFERR_INTERRUPTED
			return
		}
		if p.version < 5 {
			w_byte(TYPE_UNKNOWN, p)
			p.error = WFERR_UNMARSHALLABLE
			return
		}
		slice := asSlice(v)
		w_byte(TYPE_SLICE|flag, p)
		w_object(ts, slice.start, p)
		w_object(ts, slice.stop, p)
		w_object(ts, slice.step, p)
		w_complete(v, p)
	} else {
		w_byte(TYPE_UNKNOWN|flag, p)
		p.error = WFERR_UNMARSHALLABLE
	}
}

// w_init_refs makes the table of the objects written, from version 3.
func w_init_refs(wf *WFILE, version int) int {
	if version >= 3 {
		wf.hashtable = make(map[marshalRefKey]uint32)
	}
	return 0
}

// w_clear_refs drops the table of the objects written.
func w_clear_refs(wf *WFILE) {
	wf.hashtable = nil
}

/* version currently has no effect for writing ints. */
/* Note that while the documentation states that this function
 * can error, currently it never does. Setting an exception in
 * this function should be regarded as an API-breaking change.
 */
// PyMarshal_WriteLongToFile writes the low 32 bits of x to fp.
func PyMarshal_WriteLongToFile(x int64, fp io.Writer, version int) {
	var wf WFILE
	wf.fp = fp
	wf.buf = make([]byte, 0, 4)
	wf.error = WFERR_OK
	wf.version = version
	w_long(x, &wf)
	w_flush(&wf)
}

// PyMarshal_WriteObjectToFile writes x to fp. Like C's, it raises no
// exception when x is unmarshallable.
func PyMarshal_WriteObjectToFile(ts *ThreadState, x Value, fp io.Writer, version int) {
	var wf WFILE
	if PySys_Audit(ts, "marshal.dumps", x, version) < 0 {
		return /* caller must check PyErr_Occurred() */
	}
	wf.fp = fp
	wf.buf = make([]byte, 0, marshal_BUFSIZ)
	wf.error = WFERR_OK
	wf.version = version
	wf.allow_code = 1
	if w_init_refs(&wf, version) != 0 {
		return /* caller must check PyErr_Occurred() */
	}
	w_count_root(ts, x, &wf, nil)
	w_object(ts, x, &wf)
	w_clear_refs(&wf)
	w_flush(&wf)
}

// w_count_root sets wf.refs for writing x: refs, the counts of the
// write that makes a sort key of one of its elements, else the counts of
// x. orochi: see w_uniquely_referenced.
func w_count_root(ts *ThreadState, x Value, wf *WFILE, refs *marshalRefs) {
	if wf.hashtable == nil {
		return
	}
	wf.refs = refs
	if refs == nil {
		wf.refs = &marshalRefs{counts: make(map[marshalRefKey]int)}
		w_count_refs(ts, x, wf, 1)
		if wf.error == WFERR_OK {
			wf.refs.joinNames()
		}
	}
}

// RFILE is the state of a read.
type RFILE struct {
	fp       io.Reader
	depth    int
	readable Value /* Stream-like object being read from */
	// orochi: C's ptr and end point into the data read from: here data,
	// with ptr and end offsets into it; ptr is -1 for C's NULL, when
	// reading from fp or readable.
	data string
	buf  []byte
	ptr  int
	end  int
	refs *ListObject /* a list */
	// orochi: names are the names of the code object being read (r_names),
	// lastNames those of the last one that r_code_object made, and namesBytes
	// the bytes of the arrays of names that it made since it asked for memory.
	names      []*StrObject
	lastNames  marshalLastNames
	namesBytes int
	allow_code int
	// trustedCode is set only for code embedded in the executable, which is
	// as trusted as the executable itself; it skips the hostile-input
	// bytecode verification of marshal.loads.
	trustedCode bool
	// static is set when strs, bytes objects and code objects refer to data
	// instead of a copy: when it is part of the executable, which is never
	// freed, or when parts, not nil then, notes them to give them a copy of what
	// they refer to at the end.
	static bool
	parts  *dataParts
	// borrow is set while r_code_object reads a field that it only decodes:
	// a bytes object may then refer to data.
	borrow bool
	// claimed is the number of items of the tuples being read that
	// r_read_long_tuple made room for before they were read.
	claimed int
}

// r_string reads n bytes. orochi: it returns them, and false where C
// returns NULL. In the fast path they are part of p.data, which the
// callers copy when they keep them, as C's copy them.
func r_string(ts *ThreadState, n int, p *RFILE) (string, bool) {
	if p.ptr >= 0 {
		/* Fast path for loads() */
		res := p.ptr
		left := p.end - p.ptr
		if left < n {
			PyErr_SetString(ts, PyExc_EOFError, "marshal data too short")
			return "", false
		}
		p.ptr += n
		return p.data[res:p.ptr], true
	}

	return r_string_file(ts, n, p)
}

// r_string_file is r_string for load(): Go makes the Py_buffer of the
// readinto() on the heap and sets the variables of a function to zero in every
// call, which loads() need not pay for.
//
//go:noinline
func r_string_file(ts *ThreadState, n int, p *RFILE) (string, bool) {
	read := -1

	// orochi: C reads into p->buf, which it grows to n bytes. The callers
	// may keep the bytes, so they are copied out of the buffer that a
	// readable's readinto() wrote to and may still refer to.
	var buf string
	if p.readable.IsNULL() {
		buf, read = r_fread(p.fp, n)
	} else {
		if cap(p.buf) < n {
			if allocTooLarge(n) {
				PyErr_NoMemory(ts)
				return "", false
			}
			p.buf = make([]byte, n)
		}
		var view Py_buffer
		if PyBuffer_FillInfo(ts, &view, NULL, p.buf[:n:n], 0, PyBUF_CONTIG) == -1 {
			return "", false
		}
		mview := PyMemoryView_FromBuffer(ts, &view)
		if mview.IsNULL() {
			return "", false
		}
		res := r_callmethod(ts, p.readable, _Py_ID.readinto.value(), mview)
		if !res.IsNULL() {
			read = PyNumber_AsSsize_t(ts, res, PyExc_ValueError)
			if read == n {
				var ok bool
				if buf, ok = copiedString(ts, p.buf[:n]); !ok {
					return "", false
				}
			}
		}
	}
	if read != n {
		if PyErr_Occurred(ts) == nil {
			if read > n {
				PyErr_Format(ts, PyExc_ValueError,
					"read() returned too much data: "+
						"%zd bytes requested, %zd returned",
					n, read)
			} else {
				PyErr_SetString(ts, PyExc_EOFError,
					"EOF read where not expected")
			}
		}
		return "", false
	}
	return buf, true
}

// r_callmethod is _PyObject_CallMethod(obj, name, format, arg) of a format
// with one item: unlike PyObject_CallMethodOneArg, it has an error of its own
// for an attribute that is not callable (callmethod of Objects/call.c).
func r_callmethod(ts *ThreadState, obj, name, arg Value) Value {
	callable := PyObject_GetAttr(ts, obj, name)
	if callable.IsNULL() {
		return NULL
	}
	if !PyCallable_Check(callable) {
		PyErr_Format(ts, PyExc_TypeError,
			"attribute of type '%.200s' is not callable",
			Py_TYPE(callable).TpName)
		return NULL
	}
	return PyObject_CallOneArg(ts, callable, arg)
}

// r_fread reads up to n bytes from fp, as C's fread(p->buf, 1, n, fp),
// and returns them and their number. orochi: it reads in pieces that
// double, so that a size that the file does not hold is not allocated.
func r_fread(fp io.Reader, n int) (string, int) {
	var b []byte
	for len(b) < n {
		k := min(n-len(b), max(len(b), 4096))
		b = append(b, make([]byte, k)...)
		m, err := io.ReadFull(fp, b[len(b)-k:])
		b = b[:len(b)-k+m]
		if err != nil {
			break
		}
	}
	return unsafe.String(unsafe.SliceData(b), len(b)), len(b)
}

// r_getc reads a byte from fp, as C's getc: EOF at the end of the file or
// on an error.
func r_getc(fp io.Reader) int {
	if br, ok := fp.(io.ByteReader); ok {
		c, err := br.ReadByte()
		if err != nil {
			return EOF
		}
		return int(c)
	}
	var b [1]byte
	if _, err := io.ReadFull(fp, b[:]); err != nil {
		return EOF
	}
	return int(b[0])
}

// r_byte reads a byte, or returns EOF with an exception set.
func r_byte(ts *ThreadState, p *RFILE) int {
	if p.ptr >= 0 {
		if p.ptr < p.end {
			c := p.data[p.ptr]
			p.ptr++
			return int(c)
		}
	} else if p.readable.IsNULL() {
		c := r_getc(p.fp)
		if c != EOF {
			return c
		}
	} else {
		ptr, ok := r_string(ts, 1, p)
		if ok {
			return int(ptr[0])
		}
		return EOF
	}
	PyErr_SetString(ts, PyExc_EOFError,
		"EOF read where not expected")
	return EOF
}

// r_short reads a signed 16-bit little-endian integer, or returns -1 with
// an exception set.
func r_short(ts *ThreadState, p *RFILE) int {
	x := int16(-1)

	buffer, ok := r_string(ts, 2, p)
	if ok {
		/* Sign-extension, in case short greater than 16 bits */
		// orochi: int16 extends the sign.
		x = int16(uint16(buffer[0]) | uint16(buffer[1])<<8)
	}
	return int(x)
}

// r_long reads a signed 32-bit little-endian integer, or returns -1 with
// an exception set.
func r_long(ts *ThreadState, p *RFILE) int64 {
	x := int64(-1)

	buffer, ok := r_string(ts, 4, p)
	if ok {
		/* Sign extension for 64-bit machines */
		// orochi: int32 extends the sign.
		x = int64(int32(uint32(buffer[0]) | uint32(buffer[1])<<8 |
			uint32(buffer[2])<<16 | uint32(buffer[3])<<24))
	}
	return x
}

/* r_long64 deals with the TYPE_INT64 code. */
func r_long64(ts *ThreadState, p *RFILE) Value {
	buffer, ok := r_string(ts, 8, p)
	if !ok {
		return NULL
	}
	return _PyLong_FromByteArray(ts, []byte(buffer),
		true /* little endian */, true /* signed */)
}

// _w_digits32 reads the digits of an int of size digits of 30 bits (the
// native layout of 64-bit CPython), each made of marshal_ratio digits of
// 15 bits, the top one of shorts_in_top_digit. orochi: C fills the digits
// of a PyLongWriter; here they are appended to *digits as they are read,
// so that a size that the data does not hold is not allocated, and C's
// instantiation for 16-bit digits is left out.
func _w_digits32(ts *ThreadState, digits *[]uint32, size int, marshal_ratio int,
	shorts_in_top_digit int, p *RFILE) int {
	var d uint32

	for i := 0; i < size-1; i++ {
		d = 0
		for j := 0; j < marshal_ratio; j++ {
			md := r_short(ts, p)
			if md < 0 || md > PyLong_MARSHAL_BASE {
				goto bad_digit
			}
			d += uint32(md) << (j * PyLong_MARSHAL_SHIFT)
		}
		if n := len(*digits); n == cap(*digits) && largeRefused(ts, 2*4*n) {
			return -1
		}
		*digits = append(*digits, d)
	}

	d = 0
	for j := 0; j < shorts_in_top_digit; j++ {
		md := r_short(ts, p)
		if md < 0 || md > PyLong_MARSHAL_BASE {
			goto bad_digit
		}
		/* topmost marshal digit should be nonzero */
		if md == 0 && j == shorts_in_top_digit-1 {
			PyErr_SetString(ts, PyExc_ValueError,
				"bad marshal data (unnormalized long data)")
			return -1
		}
		d += uint32(md) << (j * PyLong_MARSHAL_SHIFT)
	}
	/* top digit should be nonzero, else the resulting PyLong won't be
	   normalized */
	*digits = append(*digits, d)
	return 0

bad_digit:
	if PyErr_Occurred(ts) == nil {
		PyErr_SetString(ts, PyExc_ValueError,
			"bad marshal data (digit out of range in long)")
	}
	return -1
}

// r_PyLong reads the rest of a TYPE_LONG.
func r_PyLong(ts *ThreadState, p *RFILE) Value {
	n := r_long(ts, p)
	if n == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if n < -SIZE32_MAX || n > SIZE32_MAX {
		PyErr_SetString(ts, PyExc_ValueError,
			"bad marshal data (long size out of range)")
		return NULL
	}

	// orochi: CPython's native layout (PyLong_GetNativeLayout) is digits
	// of PyLong_SHIFT bits, least significant first, which decides which
	// marshal digits are checked; orochi reads the same.
	marshal_ratio := PyLong_SHIFT / PyLong_MARSHAL_SHIFT

	absn := int(n)
	if absn < 0 {
		absn = -absn
	}
	size := 1 + (absn-1)/marshal_ratio

	shorts_in_top_digit := 1 + (absn-1)%marshal_ratio
	digits := make([]uint32, 0, min(size, 64))

	ret := _w_digits32(ts, &digits, size, marshal_ratio, shorts_in_top_digit, p)
	if ret < 0 {
		return NULL
	}
	if largeRefused(ts, 4*len(digits)) {
		return NULL
	}
	return marshalLongFromDigits(digits, n < 0) // PyLongWriter_Finish(writer)
}

// marshalLongFromDigits returns the int of the digits of PyLong_SHIFT bits
// digits, least significant first, negated when negative.
func marshalLongFromDigits(digits []uint32, negative bool) Value {
	words := make([]big.Word, (len(digits)*PyLong_SHIFT+bits.UintSize-1)/bits.UintSize)
	for i, d := range digits {
		off := i * PyLong_SHIFT
		w, s := off/bits.UintSize, uint(off%bits.UintSize)
		words[w] |= big.Word(d) << s
		if s+PyLong_SHIFT > bits.UintSize {
			words[w+1] |= big.Word(d) >> (bits.UintSize - s)
		}
	}
	x := new(big.Int).SetBits(words)
	if negative {
		x.Neg(x)
	}
	return PyLong_FromBig(x)
}

// r_float_bin reads an IEEE 754 binary64, little-endian, or returns -1
// with an exception set.
func r_float_bin(ts *ThreadState, p *RFILE) float64 {
	buf, ok := r_string(ts, 8, p)
	if !ok {
		return -1
	}
	return PyFloat_Unpack8([]byte(buf), 1)
}

/* Issue #33720: Disable inlining for reducing the C stack consumption
   on PGO builds. */
// r_float_str reads a float written as text, or returns -1 with an
// exception set. orochi: C copies the text to a NUL-terminated buffer;
// PyOS_string_to_double stops at a NUL as C's string does.
func r_float_str(ts *ThreadState, p *RFILE) float64 {
	n := r_byte(ts, p)
	if n == EOF {
		return -1
	}
	ptr, ok := r_string(ts, n, p)
	if !ok {
		return -1
	}
	return PyOS_string_to_double(ts, ptr, nil, nil)
}

/* allocate the reflist index for a new object. Return -1 on failure */
func r_ref_reserve(ts *ThreadState, flag int, p *RFILE) int {
	if flag != 0 { /* currently only FLAG_REF is defined */
		idx := PyList_GET_SIZE(p.refs)
		if idx >= 0x7ffffffe {
			PyErr_SetString(ts, PyExc_ValueError, "bad marshal data (index list too large)")
			return -1
		}
		if PyList_Append(ts, p.refs.value(), Py_None) < 0 {
			return -1
		}
		return idx
	}
	return 0
}

/* insert the new object 'o' to the reflist at previously
 * allocated index 'idx'.
 * 'o' can be NULL, in which case nothing is done.
 * if 'o' was non-NULL, and the function succeeds, 'o' is returned.
 * if 'o' was non-NULL, and the function fails, 'o' is released and
 * NULL returned. This simplifies error checking at the call site since
 * a single test for NULL for the function result is enough.
 */
func r_ref_insert(o Value, idx int, flag int, p *RFILE) Value {
	if !o.IsNULL() && flag != 0 { /* currently only FLAG_REF is defined */
		PyList_SET_ITEM(p.refs, idx, o)
	}
	return o
}

/* combination of both above, used when an object can be
 * created whenever it is seen in the file, as opposed to
 * after having loaded its sub-objects.
 */
func r_ref(ts *ThreadState, o Value, flag int, p *RFILE) Value {
	if o.IsNULL() {
		return NULL
	}
	if PyList_Append(ts, p.refs.value(), o) < 0 {
		return NULL
	}
	return o
}

// r_look checks the bounds of ts for 1024 items of a container that is read: the
// loops over the items call it after each 1024. It returns false with an exception
// set.
func r_look(ts *ThreadState) bool { return _PyIter_CheckBounds(ts, 1024) == 0 }

// r_bytes returns a bytes object with a copy of ptr, or NULL with MemoryError set.
func r_bytes(ts *ThreadState, ptr string) Value {
	if largeRefused(ts, len(ptr)) {
		return NULL
	}
	return bytesCopy(ptr)
}

// r_object reads an object.
func r_object(ts *ThreadState, p *RFILE) Value {
	/* NULL is a valid return value, it does not necessarily means that
	   an exception is set. */
	var v, v2 Value
	idx := 0
	var n int64
	code := r_byte(ts, p)
	var typ, flag int
	is_interned := 0
	retval := NULL

	if code == EOF {
		if PyErr_ExceptionMatches(ts, PyExc_EOFError) {
			PyErr_SetString(ts, PyExc_EOFError,
				"EOF read where object expected")
		}
		return NULL
	}

	p.depth++

	if p.depth > MAX_MARSHAL_STACK_DEPTH {
		p.depth--
		PyErr_SetString(ts, PyExc_ValueError, "recursion limit exceeded")
		return NULL
	}

	flag = code & FLAG_REF
	typ = code &^ FLAG_REF

	// orochi: C's macro R_REF(O) is "if flag != 0 { O = r_ref(ts, O,
	// flag, p) }".

	switch typ {

	case TYPE_NULL:

	case TYPE_NONE:
		retval = Py_None

	case TYPE_STOPITER:
		retval = typeValue(PyExc_StopIteration)

	case TYPE_ELLIPSIS:
		retval = Py_Ellipsis

	case TYPE_FALSE:
		retval = Py_False

	case TYPE_TRUE:
		retval = Py_True

	case TYPE_INT:
		n = r_long(ts, p)
		if n == -1 && PyErr_Occurred(ts) != nil {
			break
		}
		retval = PyLong_FromLong(n)
		if flag != 0 {
			retval = r_ref(ts, retval, flag, p)
		}

	case TYPE_INT64:
		retval = r_long64(ts, p)
		if flag != 0 {
			retval = r_ref(ts, retval, flag, p)
		}

	case TYPE_LONG:
		retval = r_PyLong(ts, p)
		if flag != 0 {
			retval = r_ref(ts, retval, flag, p)
		}

	case TYPE_FLOAT:
		{
			x := r_float_str(ts, p)
			if x == -1.0 && PyErr_Occurred(ts) != nil {
				break
			}
			retval = PyFloat_FromDouble(x)
			if flag != 0 {
				retval = r_ref(ts, retval, flag, p)
			}
		}

	case TYPE_BINARY_FLOAT:
		{
			x := r_float_bin(ts, p)
			if x == -1.0 && PyErr_Occurred(ts) != nil {
				break
			}
			retval = PyFloat_FromDouble(x)
			if flag != 0 {
				retval = r_ref(ts, retval, flag, p)
			}
		}

	case TYPE_COMPLEX:
		{
			var c Py_complex
			c.real = r_float_str(ts, p)
			if c.real == -1.0 && PyErr_Occurred(ts) != nil {
				break
			}
			c.imag = r_float_str(ts, p)
			if c.imag == -1.0 && PyErr_Occurred(ts) != nil {
				break
			}
			retval = PyComplex_FromCComplex(c)
			if flag != 0 {
				retval = r_ref(ts, retval, flag, p)
			}
		}

	case TYPE_BINARY_COMPLEX:
		{
			var c Py_complex
			c.real = r_float_bin(ts, p)
			if c.real == -1.0 && PyErr_Occurred(ts) != nil {
				break
			}
			c.imag = r_float_bin(ts, p)
			if c.imag == -1.0 && PyErr_Occurred(ts) != nil {
				break
			}
			retval = PyComplex_FromCComplex(c)
			if flag != 0 {
				retval = r_ref(ts, retval, flag, p)
			}
		}

	case TYPE_STRING:
		{
			n = r_long(ts, p)
			if n < 0 || n > SIZE32_MAX {
				if PyErr_Occurred(ts) == nil {
					PyErr_SetString(ts, PyExc_ValueError,
						"bad marshal data (bytes object size out of range)")
				}
				break
			}
			ptr, ok := r_string(ts, int(n), p)
			if !ok {
				break
			}
			// Get a singleton for 1-byte string. orochi: as above, the
			// bytes are read before the object is made.
			if p.static || p.borrow {
				retval = PyBytes_FromStringAndSize(ptr)
				if p.parts != nil && (!p.borrow || flag != 0) {
					p.parts.addBytes(asBytes(retval))
				}
			} else {
				// A copy, so that a small object does not keep all the data
				// alive.
				retval = r_bytes(ts, ptr)
			}
			if flag != 0 {
				retval = r_ref(ts, retval, flag, p)
			}
		}

	case TYPE_ASCII_INTERNED:
		is_interned = 1
		fallthrough
	case TYPE_ASCII:
		n = r_long(ts, p)
		if n < 0 || n > SIZE32_MAX {
			if PyErr_Occurred(ts) == nil {
				PyErr_SetString(ts, PyExc_ValueError,
					"bad marshal data (string size out of range)")
			}
			break
		}
		retval = r_read_ascii(ts, int(n), is_interned, flag, p) // goto _read_ascii

	case TYPE_SHORT_ASCII_INTERNED:
		is_interned = 1
		fallthrough
	case TYPE_SHORT_ASCII:
		n = int64(r_byte(ts, p))
		if n == EOF {
			break
		}
		retval = r_read_ascii(ts, int(n), is_interned, flag, p)

	case TYPE_INTERNED:
		is_interned = 1
		fallthrough
	case TYPE_UNICODE:
		{
			n = r_long(ts, p)
			if n < 0 || n > SIZE32_MAX {
				if PyErr_Occurred(ts) == nil {
					PyErr_SetString(ts, PyExc_ValueError,
						"bad marshal data (string size out of range)")
				}
				break
			}
			if n != 0 {
				buffer, ok := r_string(ts, int(n), p)
				if !ok {
					break
				}
				v = PyUnicode_DecodeUTF8(ts, buffer, cstr("surrogatepass"))
			} else {
				v = unicode_empty.value() // Py_GetConstant(Py_CONSTANT_EMPTY_STR)
			}
			if v.IsNULL() {
				break
			}
			if is_interned != 0 {
				// marshal is meant to serialize .pyc files with code
				// objects, and code-related strings are currently immortal.
				// orochi: _PyUnicode_InternImmortal is PyUnicode_InternMortal:
				// without reference counts, immortality changes nothing.
				v = PyUnicode_InternMortal(ts, asStr(v)).value()
			}
			retval = v
			if flag != 0 {
				retval = r_ref(ts, retval, flag, p)
			}
		}

	case TYPE_SMALL_TUPLE:
		n = int64(r_byte(ts, p))
		if n == EOF {
			break
		}
		retval = r_read_tuple(ts, int(n), flag, p) // goto _read_tuple
	case TYPE_TUPLE:
		n = r_long(ts, p)
		if n < 0 || n > SIZE32_MAX {
			if PyErr_Occurred(ts) == nil {
				PyErr_SetString(ts, PyExc_ValueError,
					"bad marshal data (tuple size out of range)")
			}
			break
		}
		retval = r_read_long_tuple(ts, int(n), flag, p)

	case TYPE_LIST:
		n = r_long(ts, p)
		if n < 0 || n > SIZE32_MAX {
			if PyErr_Occurred(ts) == nil {
				PyErr_SetString(ts, PyExc_ValueError,
					"bad marshal data (list size out of range)")
			}
			break
		}
		{
			// orochi: C makes the list of n NULLs and sets the items as
			// it reads them; here the list grows as they are read, as for
			// tuples (see r_read_tuple).
			l := PyList_New(0)
			v = l.value()
			if flag != 0 {
				v = r_ref(ts, v, flag, p)
			}
			if v.IsNULL() || _Py_CheckVisit(ts) {
				break
			}
			for i := int(n); i > 0; i-- {
				v2 = r_object(ts, p)
				if v2.IsNULL() {
					if PyErr_Occurred(ts) == nil {
						PyErr_SetString(ts, PyExc_TypeError,
							"NULL object in marshal data for list")
					}
					v = NULL
					break
				}
				if PyList_Append(ts, l.value(), v2) < 0 || i&1023 == 0 && !r_look(ts) {
					v = NULL
					break
				}
			}
			retval = v
		}

	case TYPE_DICT, TYPE_FROZENDICT:
		v = PyDict_New()
		if v.IsNULL() || _Py_CheckVisit(ts) {
			break
		}
		if typ == TYPE_DICT {
			if flag != 0 {
				v = r_ref(ts, v, flag, p)
			}
			if v.IsNULL() {
				break
			}
		} else {
			idx = r_ref_reserve(ts, flag, p)
			if idx < 0 {
				break
			}
		}
		for i := 1; ; i++ {
			var key, val Value
			key = r_object(ts, p)
			if key.IsNULL() {
				break
			}
			val = r_object(ts, p)
			if val.IsNULL() {
				break
			}
			if PyDict_SetItem(ts, v, key, val) < 0 || i&1023 == 0 && !r_look(ts) {
				break
			}
		}
		if PyErr_Occurred(ts) != nil {
			v = NULL
		}
		if typ == TYPE_FROZENDICT && !v.IsNULL() {
			v = PyFrozenDict_New(ts, v)
			v = r_ref_insert(v, idx, flag, p)
		}
		retval = v

	case TYPE_SET, TYPE_FROZENSET:
		n = r_long(ts, p)
		if n < 0 || n > SIZE32_MAX {
			if PyErr_Occurred(ts) == nil {
				PyErr_SetString(ts, PyExc_ValueError,
					"bad marshal data (set size out of range)")
			}
			break
		}

		if n == 0 && typ == TYPE_FROZENSET {
			/* call frozenset() to get the empty frozenset singleton */
			v = _PyObject_CallNoArgs(ts, typeValue(&PyFrozenSet_Type))
			if v.IsNULL() {
				break
			}
			if flag != 0 {
				v = r_ref(ts, v, flag, p)
			}
			retval = v
		} else {
			if typ == TYPE_SET {
				v = PySet_New(ts, NULL)
			} else {
				v = PyFrozenSet_New(ts, NULL)
			}
			if typ == TYPE_SET {
				if flag != 0 {
					v = r_ref(ts, v, flag, p)
				}
			} else {
				/* must use delayed registration of frozensets because they must
				 * be init with a refcount of 1
				 */
				idx = r_ref_reserve(ts, flag, p)
				if idx < 0 {
					v = NULL /* signal error */
				}
			}
			if v.IsNULL() || _Py_CheckVisit(ts) {
				break
			}

			for i := int(n); i > 0; i-- {
				v2 = r_object(ts, p)
				if v2.IsNULL() {
					if PyErr_Occurred(ts) == nil {
						PyErr_SetString(ts, PyExc_TypeError,
							"NULL object in marshal data for set")
					}
					v = NULL
					break
				}
				if PySet_Add(ts, v, v2) == -1 || i&1023 == 0 && !r_look(ts) {
					v = NULL
					break
				}
			}
			if typ != TYPE_SET {
				v = r_ref_insert(v, idx, flag, p)
			}
			retval = v
		}

	case TYPE_CODE:
		retval = r_code_object(ts, flag, p)

	case TYPE_REF:
		n = r_long(ts, p)
		if n < 0 || n >= int64(PyList_GET_SIZE(p.refs)) {
			if PyErr_Occurred(ts) == nil {
				PyErr_SetString(ts, PyExc_ValueError,
					"bad marshal data (invalid reference)")
			}
			break
		}
		v = PyList_GET_ITEM(p.refs, int(n))
		if Is(v, Py_None) {
			PyErr_SetString(ts, PyExc_ValueError, "bad marshal data (invalid reference)")
			break
		}
		retval = v

	case TYPE_SLICE:
		{
			idx := r_ref_reserve(ts, flag, p)
			if idx < 0 {
				break
			}
			start := r_object(ts, p)
			if start.IsNULL() {
				break
			}
			stop := r_object(ts, p)
			if stop.IsNULL() {
				break
			}
			step := r_object(ts, p)
			if step.IsNULL() {
				break
			}
			retval = PySlice_New(start, stop, step)
			r_ref_insert(retval, idx, flag, p)
		}

	default:
		/* Bogus data got written, which isn't ideal.
		   This will let you keep working and recover. */
		PyErr_SetString(ts, PyExc_ValueError, "bad marshal data (unknown type code)")
	}
	p.depth--
	return retval
}

// r_read_ascii reads the n Latin-1 characters of a TYPE_ASCII or
// TYPE_SHORT_ASCII and makes their str: r_object's _read_ascii. orochi:
// Go cannot jump into the block of another case.
func r_read_ascii(ts *ThreadState, n int, is_interned int, flag int, p *RFILE) Value {
	ptr, ok := r_string(ts, n, p)
	if !ok {
		return NULL
	}
	var v Value
	ascii := ucs1lib_find_max_char(ucsSlice[uint8](ptr)) < 128
	if is_interned != 0 && ascii {
		// orochi: most names are interned already, and C makes a str only to
		// find that. The key of an ASCII str is its data.
		if s := internedLookup(ts.interp, ptr); s != nil {
			v = s.value()
			if flag != 0 {
				v = r_ref(ts, v, flag, p)
			}
			return v
		}
	}
	if p.static && n > strWordSize && ascii && (is_interned == 0 || p.parts == nil) {
		s := &StrObject{Object: Object{ObType: &PyUnicode_Type}, data: ptr, hash: -1, kind: PyUnicode_1BYTE_KIND, ascii: true}
		if p.parts != nil {
			p.parts.addStr(s)
		}
		v = s.value()
	} else if !largeRefused(ts, n) {
		// Which names are new depends on the interpreter, so they are not among
		// the parts, which interpreters share.
		v = PyUnicode_FromKindAndData(ts, PyUnicode_1BYTE_KIND, ucsSlice[uint8](ptr))
	}
	if v.IsNULL() {
		return NULL
	}
	if is_interned != 0 {
		// marshal is meant to serialize .pyc files with code
		// objects, and code-related strings are currently immortal.
		// orochi: see TYPE_INTERNED.
		v = PyUnicode_InternMortal(ts, asStr(v)).value()
	}
	retval := v
	if flag != 0 {
		retval = r_ref(ts, retval, flag, p)
	}
	return retval
}

// r_read_tuple reads the n items of a tuple, 1024 at most, and makes it: r_object's
// _read_tuple.
//
// orochi: C makes the tuple of n NULLs and sets the items as it reads
// them, so that a reference to the tuple from its own items sees NULLs
// (hashing it then crashes CPython). Here the tuple grows as the items are
// read, so that it never holds NULL, a reference to it sees the items read
// so far, and a hash that the unfinished tuple cached is reset once it is
// complete; this also allocates no room for a size that the data does not
// hold, each item taking a byte at least.
func r_read_tuple(ts *ThreadState, n int, flag int, p *RFILE) Value {
	var t *TupleObject
	if n == 0 {
		t = PyTuple_New(0)
	} else if p.ptr < 0 || n <= p.end-p.ptr {
		t = newTupleObject(n)
		t.ObItem = t.ObItem[:0]
	} else {
		t = &TupleObject{Object: Object{ObType: &PyTuple_Type}, obHash: -1}
	}
	v := t.value()
	if flag != 0 {
		v = r_ref(ts, v, flag, p)
	}
	if v.IsNULL() || _Py_CheckVisit(ts) {
		return NULL
	}

	for i := 0; i < n; i++ {
		v2 := r_object(ts, p)
		if v2.IsNULL() {
			if PyErr_Occurred(ts) == nil {
				PyErr_SetString(ts, PyExc_TypeError,
					"NULL object in marshal data for tuple")
			}
			return NULL
		}
		t.ObItem = append(t.ObItem, v2) // PyTuple_SET_ITEM(v, i, v2)
	}
	if n != 0 {
		t.ObItem = t.ObItem[:n:n]
		_PyTuple_RESET_HASH_CACHE(t)
	}
	return v
}

// r_tuple_items reads n items and appends them to t, as r_read_tuple does. It
// returns false with an exception set.
func r_tuple_items(ts *ThreadState, t *TupleObject, n int, p *RFILE) bool {
	for range n {
		v := r_object(ts, p)
		if v.IsNULL() {
			if PyErr_Occurred(ts) == nil {
				PyErr_SetString(ts, PyExc_TypeError,
					"NULL object in marshal data for tuple")
			}
			return false
		}
		t.ObItem = append(t.ObItem, v)
	}
	return true
}

// r_read_long_tuple is r_read_tuple for any number of items. Of more than 1024 it
// makes room for all when the data can hold the items of all the tuples that are
// being read, as many tuples inside each other could claim all of it, and there is
// memory for them; p.claimed then counts them. Else the tuple grows.
func r_read_long_tuple(ts *ThreadState, n int, flag int, p *RFILE) Value {
	if n <= 1024 {
		return r_read_tuple(ts, n, flag, p)
	}
	room, claimed := 1024, p.claimed
	if p.ptr >= 0 && n <= p.end-p.ptr-claimed && !allocTooLarge(n*sizeofValue) {
		room = n
		p.claimed += n
	}
	t := &TupleObject{Object: Object{ObType: &PyTuple_Type}, ObItem: make([]Value, 0, room), obHash: -1}
	v := t.value()
	if flag != 0 {
		v = r_ref(ts, v, flag, p)
	}
	if v.IsNULL() || _Py_CheckVisit(ts) {
		return NULL
	}
	for done := 0; done < n; done += 1024 {
		if done != 0 && !r_look(ts) {
			return NULL
		}
		if done == room {
			room = min(n, 2*room)
			if largeRefused(ts, room*sizeofValue) {
				return NULL
			}
			t.ObItem = append(make([]Value, 0, room), t.ObItem...)
		}
		if !r_tuple_items(ts, t, min(n-done, 1024), p) {
			return NULL
		}
	}
	p.claimed = claimed
	t.ObItem = t.ObItem[:n:n]
	_PyTuple_RESET_HASH_CACHE(t)
	return v
}

// r_object_borrowed is r_object for an object that is decoded and dropped.
func r_object_borrowed(ts *ThreadState, p *RFILE) Value {
	p.borrow = true
	v := r_object(ts, p)
	p.borrow = false
	return v
}

// r_object_kept is r_object_borrowed for the bytes object of which a code object
// keeps the bytes. One that the data can refer to again is among p.parts already.
func r_object_kept(ts *ThreadState, p *RFILE) Value {
	once := p.parts != nil && p.ptr < p.end && p.data[p.ptr] == TYPE_STRING
	v := r_object_borrowed(ts, p)
	if once && !v.IsNULL() {
		p.parts.addBytes(asBytes(v))
	}
	return v
}

// marshalLastNames are the names strs of a code object that was read, n of them
// those of co_names, and the tuples that r_names returned for them.
type marshalLastNames struct {
	names, localsplusnames *TupleObject
	strs                   []*StrObject
	n                      int
}

// marshalNamesAsk is how many bytes of arrays of names a load makes without
// asking whether there is memory for them. The code objects of small data can
// refer to one large tuple of names and have an array each.
const marshalNamesAsk = 1 << 20

// r_names reads the tuple co_names or co_localsplusnames of a code object and
// adds its items to p.names, nil for one that is not a str. It returns whether
// the object that it read is a tuple, and false as C's NULL. A tuple that the
// data can refer to again (FLAG_REF) is made as r_object makes it, returned as
// t, and dropped with p.refs.
func r_names(ts *ThreadState, p *RFILE) (t *TupleObject, tuple, ok bool) {
	if p.ptr < 0 || p.end-p.ptr < 2 || p.data[p.ptr] != TYPE_SMALL_TUPLE || p.depth >= MAX_MARSHAL_STACK_DEPTH {
		v := r_object(ts, p)
		if v.IsNULL() || !PyTuple_Check(v) {
			return nil, false, !v.IsNULL()
		}
		t = asTuple(v)
		if n := len(p.names) + len(t.ObItem); n > cap(p.names) {
			// Code objects among the names of others can add to it, too.
			if largeRefused(ts, 2*n*sizeofPyObjectPtr) {
				return nil, false, false
			}
			p.names = slices.Grow(p.names, len(t.ObItem))
		}
		for _, item := range t.ObItem {
			p.names = append(p.names, exactStr(item))
		}
		return t, true, true
	}
	n := p.data[p.ptr+1]
	if n == 0 {
		t = emptyTuple
	}
	p.ptr += 2
	p.depth++
	for range n {
		if p.end-p.ptr >= 5 && p.data[p.ptr] == TYPE_REF {
			// Most names are references: r_object's case TYPE_REF, for a str.
			b := p.data[p.ptr+1 : p.ptr+5]
			i := uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
			if refs := p.refs.ObItem; uint(i) < uint(len(refs)) {
				if s := exactStr(refs[i]); s != nil {
					p.names = append(p.names, s)
					p.ptr += 5
					continue
				}
			}
		}
		v := r_object(ts, p)
		if v.IsNULL() {
			if PyErr_Occurred(ts) == nil {
				PyErr_SetString(ts, PyExc_TypeError,
					"NULL object in marshal data for tuple")
			}
			return nil, false, false
		}
		p.names = append(p.names, exactStr(v))
	}
	p.depth--
	return t, true, true
}

// r_code_object reads the rest of a TYPE_CODE with the flag flag: the case
// TYPE_CODE of r_object, in a function of its own as the code object's
// fields need. orochi: _PyCode_Validate is marshal_code.go's
// r_code_validate, and r_code_new calls _PyCode_New.
func r_code_object(ts *ThreadState, flag int, p *RFILE) Value {
	var v Value
	var idx int
	var argcount, posonlyargcount, kwonlyargcount, stacksize, flags int
	var code, consts, localspluskinds Value
	var names codeNames
	var namesTuple, localsplusnames *TupleObject
	var tuple, ok bool
	base := len(p.names) // hostile names can be code objects with names
	var filename, name, qualname Value
	var firstlineno int
	var linetable, exceptiontable Value
	var con marshalCodeConstructor

	if p.allow_code == 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"unmarshalling code objects is disallowed")
		return NULL
	}
	idx = r_ref_reserve(ts, flag, p)
	if idx < 0 {
		return NULL
	}

	v = NULL

	/* XXX ignore long->int overflows for now */
	argcount = int(r_long(ts, p))
	if argcount == -1 && PyErr_Occurred(ts) != nil {
		goto code_error
	}
	posonlyargcount = int(r_long(ts, p))
	if posonlyargcount == -1 && PyErr_Occurred(ts) != nil {
		goto code_error
	}
	kwonlyargcount = int(r_long(ts, p))
	if kwonlyargcount == -1 && PyErr_Occurred(ts) != nil {
		goto code_error
	}
	stacksize = int(r_long(ts, p))
	if stacksize == -1 && PyErr_Occurred(ts) != nil {
		goto code_error
	}
	flags = int(r_long(ts, p))
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto code_error
	}
	code = r_object_kept(ts, p)
	if code.IsNULL() {
		goto code_error
	}
	consts = r_object(ts, p)
	if consts.IsNULL() {
		goto code_error
	}
	if namesTuple, tuple, ok = r_names(ts, p); !ok {
		goto code_error
	}
	names.noTuple = !tuple
	names.n = len(p.names) - base
	if localsplusnames, tuple, ok = r_names(ts, p); !ok {
		goto code_error
	}
	names.noTuple = names.noTuple || !tuple
	if n := len(p.names) - base; n > 0 {
		last := &p.lastNames
		if namesTuple != nil && namesTuple == last.names && localsplusnames != nil && localsplusnames == last.localsplusnames &&
			names.n == last.n && n == len(last.strs) {
			// The same tuples, which can have grown if they are still being
			// read: one array for both code objects.
			names.strs = last.strs
		} else {
			if p.namesBytes += n * sizeofPyObjectPtr; p.namesBytes >= marshalNamesAsk {
				if largeRefused(ts, p.namesBytes) {
					goto code_error
				}
				p.namesBytes = 0
			}
			names.strs = make([]*StrObject, n)
			copy(names.strs, p.names[base:])
			if namesTuple != nil && localsplusnames != nil {
				*last = marshalLastNames{namesTuple, localsplusnames, names.strs, names.n}
			}
		}
		p.names = p.names[:base]
	}
	localspluskinds = r_object(ts, p)
	if localspluskinds.IsNULL() {
		goto code_error
	}
	filename = r_object(ts, p)
	if filename.IsNULL() {
		goto code_error
	}
	name = r_object(ts, p)
	if name.IsNULL() {
		goto code_error
	}
	qualname = r_object(ts, p)
	if qualname.IsNULL() {
		goto code_error
	}
	firstlineno = int(r_long(ts, p))
	if firstlineno == -1 && PyErr_Occurred(ts) != nil {
		goto code_error
	}
	linetable = r_object_kept(ts, p)
	if linetable.IsNULL() {
		goto code_error
	}
	exceptiontable = r_object_borrowed(ts, p)
	if exceptiontable.IsNULL() {
		goto code_error
	}

	con = marshalCodeConstructor{
		filename: filename,
		name:     name,
		qualname: qualname,
		flags:    flags,

		code:        code,
		firstlineno: firstlineno,
		linetable:   linetable,

		consts: consts,
		names:  names,

		localspluskinds: localspluskinds,

		argcount:        argcount,
		posonlyargcount: posonlyargcount,
		kwonlyargcount:  kwonlyargcount,

		stacksize: stacksize,

		exceptiontable: exceptiontable,
	}

	if p.trustedCode {
		// r_code_validate's inexpensive type and shape checks still run.
		if con.argcount < con.posonlyargcount || con.posonlyargcount < 0 ||
			con.kwonlyargcount < 0 || con.stacksize < 0 || con.flags < 0 ||
			!PyBytes_Check(con.code) || !PyTuple_Check(con.consts) ||
			con.names.noTuple ||
			!PyBytes_Check(con.localspluskinds) ||
			con.names.nlocalsplus() != PyBytes_GET_SIZE(con.localspluskinds) ||
			!PyUnicode_Check(con.name) || !PyUnicode_Check(con.qualname) ||
			!PyUnicode_Check(con.filename) || !PyBytes_Check(con.linetable) ||
			!PyBytes_Check(con.exceptiontable) {
			PyErr_BadInternalCall(ts)
			goto code_error
		}
		kinds := []byte(PyBytes_AS_STRING(con.localspluskinds))
		if len(kinds)+con.stacksize < len(kinds) {
			PyErr_BadInternalCall(ts)
			goto code_error
		}
		if err := marshal_decode_trusted_code(&con, p.static); err != nil {
			PyErr_SetString(ts, PyExc_ValueError, "bad marshal data ("+err.Error()+")")
			goto code_error
		}
	} else if r_code_validate(ts, &con, p.static) < 0 {
		goto code_error
	}

	v = r_code_new(ts, &con)
	if v.IsNULL() {
		goto code_error
	}
	if p.parts != nil {
		p.parts.codes = append(p.parts.codes, dataCode{asCode(v), asBytes(code), asBytes(linetable), asBytes(localspluskinds)})
	}

	v = r_ref_insert(v, idx, flag, p)

code_error:
	if v.IsNULL() && PyErr_Occurred(ts) == nil {
		PyErr_SetString(ts, PyExc_TypeError,
			"NULL object in marshal data for code object")
	}
	return v
}

// read_object reads an object, raising TypeError for TYPE_NULL.
func read_object(ts *ThreadState, p *RFILE) Value {
	if PyErr_Occurred(ts) != nil {
		writeStderr("XXX readobject called with exception set\n")
		return NULL
	}
	if p.ptr >= 0 {
		if PySys_Audit(ts, "marshal.loads", PyBytes_FromString(p.data[p.ptr:p.end])) < 0 {
			return NULL
		}
	} else if p.fp != nil || !p.readable.IsNULL() {
		if PySys_Audit(ts, "marshal.load") < 0 {
			return NULL
		}
	}
	v := r_object(ts, p)
	if v.IsNULL() && PyErr_Occurred(ts) == nil {
		PyErr_SetString(ts, PyExc_TypeError, "NULL object in marshal data for object")
	}
	return v
}

// PyMarshal_ReadShortFromFile reads a signed 16-bit integer from fp, or
// returns -1 with an exception set.
func PyMarshal_ReadShortFromFile(ts *ThreadState, fp io.Reader) int {
	var rf RFILE
	rf.readable = NULL
	rf.fp = fp
	rf.ptr, rf.end = -1, -1
	res := r_short(ts, &rf)
	return res
}

// PyMarshal_ReadLongFromFile reads a signed 32-bit integer from fp, or
// returns -1 with an exception set.
func PyMarshal_ReadLongFromFile(ts *ThreadState, fp io.Reader) int64 {
	var rf RFILE
	rf.fp = fp
	rf.readable = NULL
	rf.ptr, rf.end = -1, -1
	res := r_long(ts, &rf)
	return res
}

/* Return size of file in bytes; < 0 if unknown or INT_MAX if too big */
// orochi: the size is known when fp has a Stat method, as *os.File has.
func getfilesize(fp io.Reader) int64 {
	f, ok := fp.(interface{ Stat() (fs.FileInfo, error) })
	if !ok {
		return -1
	}
	st, err := f.Stat()
	if err != nil {
		return -1
	}
	return st.Size()
}

/* If we can get the size of the file up-front, and it's reasonably small,
 * read it in one gulp and delegate to ...FromString() instead.  Much quicker
 * than reading a byte at a time from file; speeds .pyc imports.
 * CAUTION:  since this may read the entire remainder of the file, don't
 * call it unless you know you're done with the file.
 */
func PyMarshal_ReadLastObjectFromFile(ts *ThreadState, fp io.Reader) Value {
	/* REASONABLE_FILE_LIMIT is by defn something big enough for Tkinter.pyc. */
	const REASONABLE_FILE_LIMIT = 1 << 18
	filesize := getfilesize(fp)
	if filesize > 0 && filesize <= REASONABLE_FILE_LIMIT {
		pBuf := make([]byte, filesize)
		n, _ := io.ReadFull(fp, pBuf)
		v := PyMarshal_ReadObjectFromString(ts, unsafe.String(unsafe.SliceData(pBuf), n))
		return v
	}
	/* We don't have fstat, or we do but the file is larger than
	 * REASONABLE_FILE_LIMIT or malloc failed -- read a byte at a time.
	 */
	return PyMarshal_ReadObjectFromFile(ts, fp)
}

// PyMarshal_ReadObjectFromFile reads an object from fp.
func PyMarshal_ReadObjectFromFile(ts *ThreadState, fp io.Reader) Value {
	var rf RFILE
	rf.allow_code = 1
	rf.fp = fp
	rf.readable = NULL
	rf.depth = 0
	rf.ptr, rf.end = -1, -1
	rf.refs = PyList_New(0)
	result := read_object(ts, &rf)
	return result
}

// PyMarshal_ReadObjectFromString reads an object from str. orochi: a Go
// string carries C's len.
func PyMarshal_ReadObjectFromString(ts *ThreadState, str string) Value {
	var rf RFILE
	rf.allow_code = 1
	rf.fp = nil
	rf.readable = NULL
	rf.data = str
	rf.ptr = 0
	rf.end = len(str)
	rf.depth = 0
	rf.refs = PyList_New(0)
	result := read_object(ts, &rf)
	return result
}

// new_code_refs returns the empty list of the references of an object that is
// read from data. orochi: for a code object it has room for the references that
// most have for their size, instead of growing to it in many steps.
func new_code_refs(data string) *ListObject {
	const (
		bytes_per_ref = 64
		max_room      = 1 << 14
	)
	refs := PyList_New(0)
	if room := min(len(data)/bytes_per_ref, max_room); room > LIST_SMALL_ALLOCATED && data[0]&^FLAG_REF == TYPE_CODE {
		refs.ObItem = make([]Value, 0, room)
		refs.allocated = room
	}
	return refs
}

// PyMarshal_ReadTrustedObjectFromString is PyMarshal_ReadObjectFromString
// for marshal data embedded in the executable. Its code objects skip the
// verification against hostile input: embedded data is part of the
// executable, not input.
// static says that str is itself part of the executable, not a copy.
func PyMarshal_ReadTrustedObjectFromString(ts *ThreadState, str string, static bool) Value {
	if !static {
		return readTrusted(ts, str, false, read_object)
	}
	if t := codeTemplateOf(ts, str); t != nil {
		return readTemplate(ts, str, t)
	}
	v := readTrusted(ts, str, true, read_object)
	if !v.IsNULL() && PyCode_Check(v) {
		noteLibraryCode(ts, str)
	}
	return v
}

// readTemplate is read_object for the marshal data data, whose template is t.
func readTemplate(ts *ThreadState, data string, t *codeTemplate) Value {
	if PySys_Audit(ts, "marshal.loads", PyBytes_FromString(data)) < 0 {
		return NULL
	}
	return t.instantiate(ts)
}

// readTrusted reads the object of str with read, which is read_object or
// r_object (without the audit event).
func readTrusted(ts *ThreadState, str string, static bool, read func(ts *ThreadState, p *RFILE) Value) Value {
	var rf RFILE
	rf.static = static
	rf.allow_code = 1
	rf.trustedCode = true
	rf.fp = nil
	rf.readable = NULL
	rf.data = str
	rf.ptr = 0
	rf.end = len(str)
	rf.depth = 0
	rf.refs = new_code_refs(str)
	return read(ts, &rf)
}

// _PyMarshal_WriteObjectToString returns the bytes of x in the format
// version. orochi: refs, when not nil, holds the reference counts of
// the write that makes the sort key of x, one of its elements (see
// w_uniquely_referenced); the callers other than w_complex_object pass
// nil.
func _PyMarshal_WriteObjectToString(ts *ThreadState, x Value, version int, allow_code int, refs *marshalRefs) Value {
	var wf WFILE

	if PySys_Audit(ts, "marshal.dumps", x, version) < 0 {
		return NULL
	}
	wf.buf = make([]byte, 0, 50)
	wf.error = WFERR_OK
	wf.version = version
	wf.allow_code = allow_code
	if w_init_refs(&wf, version) != 0 {
		return NULL
	}
	w_count_root(ts, x, &wf, refs)
	w_object(ts, x, &wf)
	w_clear_refs(&wf)
	if wf.error != WFERR_OK {
		switch wf.error {
		case WFERR_INTERRUPTED:
		case WFERR_NOMEMORY:
			PyErr_NoMemory(ts)
		case WFERR_NESTEDTOODEEP:
			PyErr_SetString(ts, PyExc_ValueError,
				"object too deeply nested to marshal")
		case WFERR_CODE_NOT_ALLOWED:
			PyErr_SetString(ts, PyExc_ValueError,
				"marshalling code objects is disallowed")
		case WFERR_SET_CHANGED_SIZE:
			PyErr_SetString(ts, PyExc_RuntimeError,
				"set changed size during iteration")
		case WFERR_LIST_CHANGED_SIZE:
			PyErr_SetString(ts, PyExc_RuntimeError,
				"list changed size during iteration")
		default: // WFERR_UNMARSHALLABLE
			PyErr_SetString(ts, PyExc_ValueError,
				"unmarshallable object")
		}
		return NULL
	}
	return bytesFromSlice(wf.buf)
}

// PyMarshal_WriteObjectToString returns the bytes of x in the format
// version.
func PyMarshal_WriteObjectToString(ts *ThreadState, x Value, version int) Value {
	return _PyMarshal_WriteObjectToString(ts, x, version, 1, nil)
}

/* And an interface for Python programs... */
/*[clinic input]
marshal.dump

    value: object
        Must be a supported type.
    file: object
        Must be a writeable binary file.
    version: int(c_default="Py_MARSHAL_VERSION") = version
        Indicates the data format that dump should use.
    /
    *
    allow_code: bool = True
        Allow to write code objects.

Write the value on the open file.

If the value has (or contains an object that has) an unsupported type, a
ValueError exception is raised - but garbage data will also be written
to the file. The object will not be properly read back by load().
[clinic start generated code]*/

func marshal_dump_impl(ts *ThreadState, module, value, file Value, version int, allow_code int) Value {
	/* XXX Quick hack -- need to do this differently */
	s := _PyMarshal_WriteObjectToString(ts, value, version, allow_code, nil)
	if s.IsNULL() {
		return NULL
	}
	res := PyObject_CallMethodOneArg(ts, file, _Py_ID.write.value(), s)
	return res
}

/*[clinic input]
marshal.load

    file: object
        Must be readable binary file.
    /
    *
    allow_code: bool = True
        Allow to load code objects.

Read one value from the open file and return it.

If no valid value is read (e.g. because the data has a different Python
version's incompatible marshal format), raise EOFError, ValueError or
TypeError.

Note: If an object containing an unsupported type was marshalled with
dump(), load() will substitute None for the unmarshallable type.
[clinic start generated code]*/

func marshal_load_impl(ts *ThreadState, module, file Value, allow_code int) Value {
	var result Value
	var rf RFILE

	/*
	 * Make a call to the read method, but read zero bytes.
	 * This is to ensure that the object passed in at least
	 * has a read method which returns bytes.
	 * This can be removed if we guarantee good error handling
	 * for r_string()
	 */
	data := r_callmethod(ts, file, _Py_ID.read.value(), MakeInt(0))
	if data.IsNULL() {
		return NULL
	}
	if !PyBytes_Check(data) {
		PyErr_Format(ts, PyExc_TypeError,
			"file.read() returned not bytes but %.100s",
			Py_TYPE(data).TpName)
		result = NULL
	} else {
		rf.allow_code = allow_code
		rf.depth = 0
		rf.fp = nil
		rf.readable = file
		rf.ptr, rf.end = -1, -1
		rf.refs = PyList_New(0)
		result = read_object(ts, &rf)
	}
	return result
}

/*[clinic input]
marshal.dumps

    value: object
        Must be a supported type.
    version: int(c_default="Py_MARSHAL_VERSION") = version
        Indicates the data format that dumps should use.
    /
    *
    allow_code: bool = True
        Allow to write code objects.

Return the bytes object that would be written to a file by dump(value, file).

Raise a ValueError exception if value has (or contains an object that
has) an unsupported type.
[clinic start generated code]*/

func marshal_dumps_impl(ts *ThreadState, module, value Value, version int, allow_code int) Value {
	return _PyMarshal_WriteObjectToString(ts, value, version, allow_code, nil)
}

/*[clinic input]
marshal.loads

    bytes: Py_buffer
    /
    *
    allow_code: bool = True
        Allow to load code objects.

Convert the bytes-like object to a value.

If no valid value is found, raise EOFError, ValueError or TypeError.
Extra bytes in the input are ignored.
[clinic start generated code]*/

// codeDataMin is the least size of the marshal data of a code object whose
// instructions are decoded when they first run.
const codeDataMin = 1024

// marshalData returns the bytes of the argument of loads. orochi: those of a
// view of a bytes object, such as importlib passes, are not copied: they do not
// change.
func marshalData(ts *ThreadState, obj Value) (string, bool) {
	if !PyMemoryView_Check(obj) || !PyBytes_CheckExact(_PyMemoryView_CAST(obj).view.Obj) {
		return bytesLikeContents(ts, obj)
	}
	var view Py_buffer
	if getSimpleBuffer(ts, obj, &view) != 0 {
		return "", false
	}
	s := unsafe.String(unsafe.SliceData(view.Buf), view.Len)
	releaseSimpleBuffer(ts, &view)
	return s, true
}

// marshal_loads_impl reads an object from bytes, C's Py_buffer. orochi: the code
// object of a module refers to one block with what it needs of the bytes, which
// the interpreters share (dataParts), other objects have copies.
func marshal_loads_impl(ts *ThreadState, module Value, bytes string, allow_code int) Value {
	var rf RFILE
	rf.allow_code = allow_code
	rf.fp = nil
	rf.readable = NULL
	rf.data = bytes
	rf.ptr = 0
	rf.end = len(bytes)
	rf.depth = 0
	rf.refs = new_code_refs(bytes)
	if len(bytes) < codeDataMin || bytes[0]&^FLAG_REF != TYPE_CODE {
		return read_object(ts, &rf)
	}
	rf.static, rf.parts = true, newDataParts(len(bytes))
	result := read_object(ts, &rf)
	if !result.IsNULL() && rf.parts.keep(ts, maphash.String(sharedCodeSeed, bytes)) < 0 {
		return NULL
	}
	return result
}

// The argument parsing that Argument Clinic generates
// (Python/clinic/marshal.c.h).

const marshal_dump__doc__ = "dump($module, value, file, version=version, /, *, allow_code=True)\n" +
	"--\n" +
	"\n" +
	"Write the value on the open file.\n" +
	"\n" +
	"  value\n" +
	"    Must be a supported type.\n" +
	"  file\n" +
	"    Must be a writeable binary file.\n" +
	"  version\n" +
	"    Indicates the data format that dump should use.\n" +
	"  allow_code\n" +
	"    Allow to write code objects.\n" +
	"\n" +
	"If the value has (or contains an object that has) an unsupported type, a\n" +
	"ValueError exception is raised - but garbage data will also be written\n" +
	"to the file. The object will not be properly read back by load()."

var marshal_dump_parser = _PyArg_Parser{keywords: []string{"", "", "", "allow_code"}, fname: "dump"}

func marshal_dump(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	nargs := builtinNargs(args, kwnames)
	var argsbuf [4]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	var value, file Value
	version := Py_MARSHAL_VERSION
	allow_code := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &marshal_dump_parser,
		/*minpos*/ 2 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	value = args[0]
	file = args[1]
	if nargs < 3 {
		goto skip_optional_posonly
	}
	noptargs--
	version = PyLong_AsInt(ts, args[2])
	if version == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_posonly:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	allow_code = PyObject_IsTrue(ts, args[3])
	if allow_code < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = marshal_dump_impl(ts, module, value, file, version, allow_code)

exit:
	return return_value
}

const marshal_load__doc__ = "load($module, file, /, *, allow_code=True)\n" +
	"--\n" +
	"\n" +
	"Read one value from the open file and return it.\n" +
	"\n" +
	"  file\n" +
	"    Must be readable binary file.\n" +
	"  allow_code\n" +
	"    Allow to load code objects.\n" +
	"\n" +
	"If no valid value is read (e.g. because the data has a different Python\n" +
	"version's incompatible marshal format), raise EOFError, ValueError or\n" +
	"TypeError.\n" +
	"\n" +
	"Note: If an object containing an unsupported type was marshalled with\n" +
	"dump(), load() will substitute None for the unmarshallable type."

var marshal_load_parser = _PyArg_Parser{keywords: []string{"", "allow_code"}, fname: "load"}

func marshal_load(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var file Value
	allow_code := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &marshal_load_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	file = args[0]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	allow_code = PyObject_IsTrue(ts, args[1])
	if allow_code < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = marshal_load_impl(ts, module, file, allow_code)

exit:
	return return_value
}

const marshal_dumps__doc__ = "dumps($module, value, version=version, /, *, allow_code=True)\n" +
	"--\n" +
	"\n" +
	"Return the bytes object that would be written to a file by dump(value, file).\n" +
	"\n" +
	"  value\n" +
	"    Must be a supported type.\n" +
	"  version\n" +
	"    Indicates the data format that dumps should use.\n" +
	"  allow_code\n" +
	"    Allow to write code objects.\n" +
	"\n" +
	"Raise a ValueError exception if value has (or contains an object that\n" +
	"has) an unsupported type."

var marshal_dumps_parser = _PyArg_Parser{keywords: []string{"", "", "allow_code"}, fname: "dumps"}

func marshal_dumps(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var value Value
	version := Py_MARSHAL_VERSION
	allow_code := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &marshal_dumps_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	value = args[0]
	if nargs < 2 {
		goto skip_optional_posonly
	}
	noptargs--
	version = PyLong_AsInt(ts, args[1])
	if version == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_posonly:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	allow_code = PyObject_IsTrue(ts, args[2])
	if allow_code < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = marshal_dumps_impl(ts, module, value, version, allow_code)

exit:
	return return_value
}

const marshal_loads__doc__ = "loads($module, bytes, /, *, allow_code=True)\n" +
	"--\n" +
	"\n" +
	"Convert the bytes-like object to a value.\n" +
	"\n" +
	"  allow_code\n" +
	"    Allow to load code objects.\n" +
	"\n" +
	"If no valid value is found, raise EOFError, ValueError or TypeError.\n" +
	"Extra bytes in the input are ignored."

var marshal_loads_parser = _PyArg_Parser{keywords: []string{"", "allow_code"}, fname: "loads"}

func marshal_loads(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var bytes string
	var ok bool
	allow_code := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &marshal_loads_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	bytes, ok = marshalData(ts, args[0]) // PyObject_GetBuffer(args[0], &bytes, PyBUF_SIMPLE)
	if !ok {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	allow_code = PyObject_IsTrue(ts, args[1])
	if allow_code < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = marshal_loads_impl(ts, module, bytes, allow_code)

exit:
	return return_value
}

var marshal_methods = []PyMethodDef{
	{MlName: "dump", MlMeth: methFastcallKw(marshal_dump), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: marshal_dump__doc__},
	{MlName: "load", MlMeth: methFastcallKw(marshal_load), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: marshal_load__doc__},
	{MlName: "dumps", MlMeth: methFastcallKw(marshal_dumps), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: marshal_dumps__doc__},
	{MlName: "loads", MlMeth: methFastcallKw(marshal_loads), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: marshal_loads__doc__},
}

// marshal_module_doc is C's module_doc.
const marshal_module_doc = "This module contains functions that can read and write Python values in\n" +
	"a binary format. The format is specific to Python, but independent of\n" +
	"machine architecture issues.\n" +
	"\n" +
	"Not all Python object types are supported; in general, only objects\n" +
	"whose value is independent from a particular invocation of Python can be\n" +
	"written and read by this module. The following types are supported:\n" +
	"None, integers, floating-point numbers, strings, bytes, bytearrays,\n" +
	"tuples, lists, sets, dictionaries, and code objects, where it\n" +
	"should be understood that tuples, lists and dictionaries are only\n" +
	"supported as long as the values contained therein are themselves\n" +
	"supported; and recursive lists and dictionaries should not be written\n" +
	"(they will cause infinite loops).\n" +
	"\n" +
	"Variables:\n" +
	"\n" +
	"version -- indicates the format that the module uses. Version 0 is the\n" +
	"    historical format, version 1 shares interned strings and version 2\n" +
	"    uses a binary format for floating-point numbers.\n" +
	"    Version 3 shares common object references (New in version 3.4).\n" +
	"\n" +
	"Functions:\n" +
	"\n" +
	"dump() -- write value to a file\n" +
	"load() -- read value from a file\n" +
	"dumps() -- marshal value as a bytes object\n" +
	"loads() -- read value from a bytes-like object"

// marshal_module_exec adds version to the module (its Py_mod_exec slot).
func marshal_module_exec(ts *ThreadState, mod Value) int {
	if PyModule_AddIntConstant(ts, mod, "version", Py_MARSHAL_VERSION) < 0 {
		return -1
	}
	return 0
}

// marshalmodule is the definition of the module. orochi: see the top of
// the file for its slots.
var marshalmodule = PyModuleDef{
	MName:    "marshal",
	MDoc:     marshal_module_doc,
	MMethods: marshal_methods,
	MExec:    marshal_module_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyMarshal_Init returns the marshal module. orochi: CPython returns the
// definition for multi-phase initialization (PyModuleDef_Init), from which
// the import system makes the module; a module of orochi's inittab
// returns the module.
func PyMarshal_Init(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &marshalmodule)
}

func init() {
	// orochi: CPython lists marshal in the table of built-in modules that
	// Modules/config.c fills (_PyImport_Inittab).
	PyImport_AppendInittab("marshal", PyMarshal_Init)
}
