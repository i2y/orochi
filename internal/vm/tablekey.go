package vm

import "unsafe"

// tableKey is a key in the table of a dict or a set, with its hash. orochi: C
// has the hash beside the key (me_hash, setentry's hash). A Value has a second
// word, which only ints and floats held in values use, whose hashes are
// functions of it; the hash of every other key is kept there. So an entry of a
// set is two words and one of a general table of a dict four, not three and five.
//
// It is a type of its own because such a key must never leave the table: a
// Value whose N is not 0 is another object to Is. value gives the key itself.
//
// The zero tableKey is C's NULL key of hash 0. The table of a dict whose keys are
// all strs has none of these (PyDictUnicodeEntry).
type tableKey struct {
	_ [0]func()
	N uint64
	O *Object
}

// newTableKey returns key, whose hash is hash, as it is kept in a table.
func newTableKey(key Value, hash Py_hash_t) tableKey {
	if key.O == smallIntObject || key.O == floatObject {
		return tableKey{N: key.N, O: key.O}
	}
	return tableKey{N: uint64(hash), O: key.O}
}

// IsNULL reports whether k is C's NULL.
func (k tableKey) IsNULL() bool { return k.O == nil }

// value returns the key.
func (k tableKey) value() Value {
	if k.O == smallIntObject || k.O == floatObject {
		return Value{N: k.N, O: k.O}
	}
	return Value{O: k.O}
}

// str returns the key, which must be a str.
func (k tableKey) str() *StrObject { return (*StrObject)(unsafe.Pointer(k.O)) }

// is reports whether the key is key, whatever its hash is now.
func (k tableKey) is(key Value) bool {
	return k.O == key.O && (k.N == key.N || k.O != smallIntObject && k.O != floatObject)
}

// same reports whether k and o are the same key with the same hash: that a
// comparison left an entry as it was.
func (k tableKey) same(o tableKey) bool { return k.O == o.O && k.N == o.N }

// hash returns the hash of the key: 0 for NULL, and -1 for the dummy key of a
// set.
func (k tableKey) hash() Py_hash_t {
	if k.O != floatObject && (k.O != smallIntObject || k.N < _PyHASH_MODULUS) {
		return Py_hash_t(k.N) // also that of an int that is not negative
	}
	return tableNumberHash(k)
}

// hashIs reports whether hash is the hash of the key.
func (k tableKey) hashIs(hash Py_hash_t) bool {
	if k.O != floatObject && (k.O != smallIntObject || k.N < _PyHASH_MODULUS) {
		return k.N == uint64(hash)
	}
	return tableNumberHash(k) == hash
}

// number reports whether the hash of k may be another number than N: whether k is
// a float, or an int that is negative or not below the modulus. small and float
// are smallIntObject and floatObject, which a loop loads once.
func (k *tableKey) number(small, float *Object) bool {
	return k.O == float || k.O == small && k.N >= _PyHASH_MODULUS
}

// tableNumberHash is hash of an int or a float held in a value.
func tableNumberHash(k tableKey) Py_hash_t {
	if k.O == smallIntObject {
		return longHashSmall(int64(k.N))
	}
	v := Value{N: k.N, O: k.O}
	return _Py_HashDouble(v, v.inlineFloat())
}
