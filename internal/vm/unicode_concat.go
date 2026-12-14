// str concatenation that appends in place (orochi's own; CPython's
// counterpart is unicode_modifiable and resize_compact in PyUnicode_Append,
// which Objects/unicodeobject.c and Python/ceval.c's BINARY_OP_INPLACE_ADD_UNICODE
// use when the left operand's reference count is 1).
//
// orochi has no reference counts, so `s += x` in a loop would copy all of s
// each time. The design is Ekuma's: a concatenation result can share a buffer
// with spare capacity, and a record in the buffer holds its high-water mark,
// the number of bytes some string views. `a + b` writes b into the spare
// capacity after a and returns a new str that views the longer prefix, when
// a ends exactly at the high-water mark (so no other string has claimed
// those bytes) and the kind of the result is the kind of a. Otherwise it
// makes a new buffer. Strings stay immutable: no byte that a str views ever
// changes, since only bytes past every viewer's length are written.
//
// The record is the header of the buffer's own allocation (the code units
// follow it), so a str needs no field for it: StrObject.cat says whether
// data points to the code units of such a buffer, and the header is found
// at a fixed distance before data. Only buffers that this file allocates
// carry the flag. Code units that come from anywhere else (Go string
// literals, static and interned strings, inline data, memory that unsafe
// took from an immutable Go string, a str subclass instance sharing the
// data of a str) are never written, because their str has no flag.
//
// The spare capacity follows Go's append, so a short result never pins an
// unboundedly larger buffer than realloc growth would: double up to 256
// bytes, then 1.25x plus 192 bytes, rounded up to Go's size class. A buffer
// is made only for a chain of concatenations (`s += x`), whose evidence is a
// left operand that a concatenation made and that has not been a left
// operand yet (catResult), or a buffer that is full; and only for a result
// of more than the bytes a str keeps inline. The results of `prefix + x` for
// many x, and of a left operand whose buffer another result extended, are
// exact, as CPython's PyUnicode_Concat makes them.
//
// The GIL serializes the check and the claim. Free threading would need the
// claim to be a compare-and-swap of the high-water mark from the length of
// the left operand to the new length, done before the bytes are written
// (the loser allocates a new buffer); the written bytes reach other threads
// through the publication of the new str, as any object's fields do.

package vm

import (
	"slices"
	"unsafe"
)

// StrObject.cat says what data of a str is.
const (
	// catNone: data is memory of any other origin. No code writes it.
	catNone = 0
	// catResult: the str is the result of a concatenation, whose data is
	// of exact size (inline or its own allocation), and which has not been
	// the left operand of one yet.
	catResult = 1
	// catSpent: like catResult, and the str has been the left operand of a
	// concatenation that made a buffer. Another one makes an exact result:
	// the str is a prefix that several results share, not a chain's link.
	catSpent = 2
	// catShared: data points to the code units of a concatenation buffer,
	// the first len(data) of them (the header is catBuf, just before data).
	catShared = 3
)

// catBuf is the header of a concatenation buffer's allocation. The code
// units follow it; the allocation is []uint64, so they are 8-byte aligned,
// whatever the kind.
type catBuf struct {
	// capBytes is the size in bytes of the code units' memory.
	capBytes uintptr
	// used is the high-water mark: the code units in bytes [0, used) are
	// viewed by some str (or were, when used by one that is now garbage),
	// and the rest of the memory is unclaimed. All the strs that view the
	// buffer are prefixes of it of the one kind.
	used uintptr
}

const catBufHeader = unsafe.Sizeof(catBuf{})

// catBufOf returns the header of the buffer of s, whose cat is catShared.
func catBufOf(s *StrObject) *catBuf {
	return (*catBuf)(unsafe.Add(unsafe.Pointer(unsafe.StringData(s.data)), -int(catBufHeader)))
}

// catInlineBytes is the size of the code units that a str keeps inside its
// object (see newStrAlloc): a result of up to that many bytes gets no buffer.
const catInlineBytes = int(unsafe.Sizeof(StrObject{}.inlineData))

// catGrow returns the capacity in bytes of a new buffer for a result of need
// bytes whose left operand has old bytes: Go's growslice policy.
func catGrow(old, need int) int {
	const threshold = 256
	doublecap := old + old
	if need > doublecap {
		return need
	}
	if old < threshold {
		return doublecap
	}
	newcap := old
	for newcap < need {
		// Transition from growing 2x for small slices to growing 1.25x
		// for large slices.
		newcap += (newcap + 3*threshold) >> 2
	}
	return newcap
}

// newCatBuffer returns the code units' memory of a buffer for at least
// capacity bytes, with its header set to a high-water mark of used. The
// memory is rounded up to the size class Go allocates, which the capacity
// then includes.
func newCatBuffer(capacity, used int) *byte {
	words := slices.Grow([]uint64(nil), int((catBufHeader+uintptr(capacity)+7)/8))
	words = words[:cap(words)]
	h := (*catBuf)(unsafe.Pointer(&words[0]))
	h.capBytes = uintptr(len(words)*8) - catBufHeader
	h.used = uintptr(used)
	return (*byte)(unsafe.Pointer(&words[catBufHeader/8]))
}

// unicodeConcatStrs returns left+right, for two non-empty strs whose
// lengths do not overflow. The result's memory is the left operand's spare
// capacity when that has some that nothing else claimed. Otherwise it is
// new: with a buffer when left is a link of a chain of concatenations (a
// str that a concatenation made, which this one extends first or which
// filled its buffer), else of exact size. It returns nil with an exception
// set when the result is too large.
func unicodeConcatStrs(ts *ThreadState, left, right *StrObject) *StrObject {
	left_len := PyUnicode_GET_LENGTH(left)
	right_len := PyUnicode_GET_LENGTH(right)
	new_len := left_len + right_len

	// The kind of a result is the larger of the operands' kinds; it is
	// ASCII when both operands are (PyUnicode_New's maxchar).
	kind := left.kind
	if right.kind > kind {
		kind = right.kind
	}
	ascii := left.ascii && right.ascii
	nbytes := new_len * int(kind)

	// grow is whether left is evidence of a chain.
	grow := left.cat == catResult
	if left.cat == catShared && left.kind == kind {
		// The result's code units extend left's: they fit when the buffer
		// has room and left ends where the claimed bytes end.
		h := catBufOf(left)
		if h.used == uintptr(len(left.data)) {
			if uintptr(nbytes) <= h.capBytes {
				h.used = uintptr(nbytes)
				res := &StrObject{Object: Object{ObType: &PyUnicode_Type}, hash: -1, kind: kind, ascii: ascii, cat: catShared,
					data: unsafe.String(unsafe.StringData(left.data), nbytes)}
				catWrite(res, left_len, right)
				return res
			}
			// The buffer is full: the chain goes on in a larger one.
			grow = true
		}
	}

	// orochi: the failure of PyObject_Malloc (see allocTooLarge).
	if allocTooLarge(sizeofPyCompactUnicodeObject + nbytes + int(kind)) {
		PyErr_NoMemory(ts)
		return nil
	}
	if grow && nbytes > catInlineBytes {
		capacity := catGrow(len(left.data), nbytes)
		if allocTooLarge(sizeofPyCompactUnicodeObject + capacity + int(kind)) {
			capacity = nbytes
		}
		if capacity > nbytes {
			if left.cat == catResult {
				left.cat = catSpent
			}
			data := newCatBuffer(capacity, nbytes)
			res := &StrObject{Object: Object{ObType: &PyUnicode_Type}, hash: -1, kind: kind, ascii: ascii, cat: catShared,
				data: unsafe.String(data, nbytes)}
			catWrite(res, 0, left)
			catWrite(res, left_len, right)
			return res
		}
	}
	res := newStrAlloc(new_len, int(kind), ascii)
	res.cat = catResult
	catWrite(res, 0, left)
	catWrite(res, left_len, right)
	return res
}

// catWrite stores the code points of from in dst, a str being made, from
// index at on, widening them when from's kind is the narrower.
func catWrite(dst *StrObject, at int, from *StrObject) {
	if from.kind == dst.kind {
		n := int(dst.kind)
		copy(unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(unsafe.StringData(dst.data)), at*n)), len(from.data)), from.data)
		return
	}
	_PyUnicode_FastCopyCharacters(dst, at, from, 0, PyUnicode_GET_LENGTH(from))
}
