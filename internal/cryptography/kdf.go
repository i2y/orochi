package cryptography

import (
	"crypto/hkdf"
	"crypto/hmac"
	"fmt"
	"math"

	"github.com/i2y/orochi/internal/vm"
)

/* ----- HKDF and HKDFExpand */

type hkdfObject struct {
	vm.Object
	algorithm  Value
	length     int
	salt       []byte
	info       string
	expandOnly bool // HKDFExpand
	used       bool
}

// optionalBytes is bytesArg for a parameter that may be None, which is empty.
func optionalBytes(ts *TS, v Value, param string) ([]byte, bool) {
	if isNone(v) {
		return nil, true
	}
	return bytesArg(ts, v, param)
}

// newHKDF makes an object of the class of spec. salt is NULL for HKDFExpand.
func newHKDF(ts *TS, spec **classSpec, algorithm, length, salt, info Value) Value {
	n, ok := indexArg(ts, length, "length", math.MaxInt64)
	if !ok {
		return vm.NULL
	}
	saltBytes, ok := optionalBytes(ts, salt, "salt")
	if !ok {
		return vm.NULL
	}
	infoBytes, ok := optionalBytes(ts, info, "info")
	if !ok {
		return vm.NULL
	}
	size, ok := digestSize(ts, algorithm)
	if !ok {
		return vm.NULL
	}
	if uint64(size) > math.MaxUint64/255 {
		return valueError(ts, "Digest size too large, would cause overflow in max length calculation")
	}
	if most := 255 * uint64(size); uint64(n) > most {
		return valueError(ts, fmt.Sprintf("Cannot derive keys larger than %d octets.", most))
	}
	v, o := newObject[hkdfObject](ts, *spec)
	if v.IsNULL() {
		return vm.NULL
	}
	o.algorithm, o.length, o.salt, o.info, o.expandOnly = algorithm, n, saltBytes, string(infoBytes), spec == &classHKDFExpand
	return v
}

// derive returns the key, or nil with an exception set. An object derives one
// key only.
func (o *hkdfObject) derive(ts *TS, secret []byte) []byte {
	if o.used {
		alreadyFinalized(ts, finalizedText)
		return nil
	}
	o.used = true
	d, _ := digestOf(ts, o.algorithm)
	if d == nil {
		return nil
	}
	if d.shake != nil {
		unsupported(ts, "Digest is not supported for HMAC", "UNSUPPORTED_HASH")
		return nil
	}
	var key []byte
	var err error
	if o.expandOnly {
		key, err = hkdf.Expand(d.new, secret, o.info, o.length)
	} else {
		key, err = hkdf.Key(d.new, secret, o.salt, o.info, o.length)
	}
	if err != nil { // an algorithm object whose digest_size is not that of the hash
		valueError(ts, err.Error())
		return nil
	}
	return append([]byte{}, key...) // never nil
}

func hkdfDerive(ts *TS, self Value, args []Value) Value {
	var key []byte
	withBuffer(ts, args[0], "key_material", func(secret []byte) { key = vm.ObjectOf[hkdfObject](self).derive(ts, secret) })
	if key == nil {
		return vm.NULL
	}
	return newBytes(key)
}

func hkdfVerify(ts *TS, self Value, args []Value) Value {
	var key []byte
	equal := false
	withBuffer(ts, args[0], "key_material", func(secret []byte) {
		withBuffer(ts, args[1], "expected_key", func(want []byte) {
			key = vm.ObjectOf[hkdfObject](self).derive(ts, secret)
			equal = key != nil && hmac.Equal(key, want)
		})
	})
	if key == nil {
		return vm.NULL
	}
	if !equal {
		return raise(ts, "InvalidKey", vm.PyUnicode_FromString("Keys do not match."))
	}
	return vm.Py_None
}

var classHKDF, classHKDFExpand *classSpec

func init() {
	spec := func(name, text string, s *signature, new func(ts *TS, args []Value) Value) *classSpec {
		return addClass(&classSpec{
			in: "openssl.kdf", name: name, module: "cryptography.hazmat.primitives.kdf.hkdf",
			layout: vm.LayoutOf[hkdfObject](0), basicsize: 64, textSignature: text,
			slots: func(t *vm.TypeObject) {
				t.TpNew = newFunc(s, new)
				t.TpMethods = []vm.PyMethodDef{
					*method(sig(name+".derive", "($self, key_material)", 0, "key_material"), hkdfDerive),
					*method(sig(name+".verify", "($self, key_material, expected_key)", 0, "key_material", "expected_key"), hkdfVerify),
				}
			},
		})
	}
	classHKDF = spec("HKDF", "(algorithm, length, salt=None, info=None, backend=None)",
		sig("HKDF.__new__", "", 3, "algorithm", "length", "salt", "info", "backend"),
		func(ts *TS, args []Value) Value { return newHKDF(ts, &classHKDF, args[0], args[1], args[2], args[3]) })
	classHKDFExpand = spec("HKDFExpand", "(algorithm, length, info, backend=None)",
		sig("HKDFExpand.__new__", "", 1, "algorithm", "length", "info", "backend"),
		func(ts *TS, args []Value) Value {
			return newHKDF(ts, &classHKDFExpand, args[0], args[1], vm.NULL, args[2])
		})
}
