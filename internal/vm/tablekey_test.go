package vm

import (
	"math"
	"testing"
	"unsafe"
)

// TestTableKey checks that a key comes out of a table as it went in, with its
// hash, whatever its type: an int or a float held in a value, whose hash is a
// function of it, or an object, whose hash is kept beside the pointer.
func TestTableKey(t *testing.T) {
	ts := newTestThreadState(t)
	if n := unsafe.Sizeof(setentry{}); n != sizeofSetentry {
		t.Errorf("an entry of a set has %d bytes, C's has %d", n, sizeofSetentry)
	}
	if n := unsafe.Sizeof(PyDictKeyEntry{}); n != 32 {
		t.Errorf("an entry of a general table of a dict has %d bytes, want 32", n)
	}
	if n := unsafe.Sizeof(PyDictUnicodeEntry{}); n != 24 {
		t.Errorf("an entry of a table of str keys has %d bytes, want 24", n)
	}
	const m = _PyHASH_MODULUS
	keys := []Value{Py_None, Py_True, Py_False, PyUnicode_FromString("a"), PyTuple_Pack(MakeInt(1), MakeInt(2)), PyLong_FromUnsignedLongLong(math.MaxUint64)}
	for _, i := range []int64{0, 1, 2, -1, -2, -3, m - 1, m, m + 1, -m, -m - 1, -m + 1, 2 * m, math.MaxInt64, math.MinInt64} {
		keys = append(keys, MakeInt(i))
	}
	for _, f := range []float64{0, math.Copysign(0, -1), 1, -1, -2, 0.5, 1e300, 5e-324, math.Inf(1), math.Inf(-1), math.NaN(), m} {
		keys = append(keys, MakeFloat(f))
	}
	hashes := map[Py_hash_t]bool{0: true, -1: true}
	for _, key := range keys {
		hashes[PyObject_Hash(ts, key)] = true
	}
	for _, key := range keys {
		hash := PyObject_Hash(ts, key)
		k := newTableKey(key, hash)
		if !Is(k.value(), key) || k.hash() != hash || !k.is(key) || k.IsNULL() {
			t.Errorf("%s: value %v, want %v; hash %d, want %d", Py_TYPE(key).TpName, k.value(), key, k.hash(), hash)
		}
		for h := range hashes {
			if k.hashIs(h) != (h == hash) {
				t.Errorf("%s of hash %d: hashIs(%d) is %v", Py_TYPE(key).TpName, hash, h, k.hashIs(h))
			}
			if !k.number(smallIntObject, floatObject) && (k.N == uint64(h)) != (h == hash) {
				t.Errorf("%s of hash %d is no number, but its N is %d", Py_TYPE(key).TpName, hash, k.N)
			}
		}
		for _, other := range keys {
			if k.is(other) != Is(key, other) {
				t.Errorf("%s of hash %d: is is %v for a %s", Py_TYPE(key).TpName, hash, k.is(other), Py_TYPE(other).TpName)
			}
		}
	}
	if null := (tableKey{}); !null.IsNULL() || null.hash() != 0 || !null.value().IsNULL() {
		t.Errorf("the NULL key: hash %d", null.hash())
	}
	if dummy.hash() != -1 || dummy.hashIs(0) {
		t.Errorf("the dummy key: hash %d", dummy.hash())
	}
}
