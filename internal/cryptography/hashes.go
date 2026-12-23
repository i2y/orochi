package cryptography

import (
	"crypto"
	"crypto/hmac"
	_ "crypto/md5"
	_ "crypto/sha1"
	_ "crypto/sha256"
	"crypto/sha3"
	_ "crypto/sha512"
	"hash"
	"math"

	"github.com/i2y/orochi/internal/vm"
)

// digest is a hash that the module has.
type digest struct {
	id  crypto.Hash // 0 for one that crypto has no implementation of
	new func() hash.Hash
	// shake is the extendable output function, whose length is that of the
	// algorithm object.
	shake func() *sha3.SHAKE
}

// digests are the hashes by the name of the algorithm object.
var digests = map[string]*digest{
	"md5":        {id: crypto.MD5},
	"sha1":       {id: crypto.SHA1},
	"sha224":     {id: crypto.SHA224},
	"sha256":     {id: crypto.SHA256},
	"sha384":     {id: crypto.SHA384},
	"sha512":     {id: crypto.SHA512},
	"sha512-224": {id: crypto.SHA512_224},
	"sha512-256": {id: crypto.SHA512_256},
	"sha3-224":   {id: crypto.SHA3_224},
	"sha3-256":   {id: crypto.SHA3_256},
	"sha3-384":   {id: crypto.SHA3_384},
	"sha3-512":   {id: crypto.SHA3_512},
	"blake2b":    {new: vm.NewBLAKE2b512},
	"blake2s":    {new: vm.NewBLAKE2s256},
	"shake128":   {shake: sha3.NewSHAKE128},
	"shake256":   {shake: sha3.NewSHAKE256},
}

func init() {
	for _, d := range digests {
		switch d.id {
		case 0:
		case crypto.SHA3_224, crypto.SHA3_256, crypto.SHA3_384, crypto.SHA3_512:
			d.new = func() hash.Hash { return sha3Hash{d.id.New().(*sha3.SHA3)} }
		default:
			d.new = d.id.New
		}
	}
}

// sha3Hash is SHA-3 for HMAC.copy: crypto/hmac takes a *sha3.SHA3 apart, and
// what is in it cannot be cloned.
type sha3Hash struct{ *sha3.SHA3 }

// digestOf returns the hash of the algorithm object, or nil with an exception
// set: UnsupportedAlgorithm for a hash that the module does not have.
func digestOf(ts *TS, algorithm Value) (*digest, string) {
	is, ok := isInstance(ts, algorithm, "hazmat.primitives.hashes", "HashAlgorithm")
	if !ok {
		return nil, ""
	}
	if !is {
		typeError(ts, "Expected instance of hashes.HashAlgorithm.")
		return nil, ""
	}
	name, ok := textAttr(ts, algorithm, "name")
	if !ok {
		return nil, ""
	}
	d := digests[name]
	if d == nil {
		unsupported(ts, name+" is not a supported hash on this backend", "UNSUPPORTED_HASH")
	}
	return d, name
}

// digestSize returns the attribute digest_size of the algorithm object.
func digestSize(ts *TS, algorithm Value) (int, bool) {
	v := vm.PyObject_GetAttrString(ts, algorithm, "digest_size")
	if v.IsNULL() {
		return 0, false
	}
	return indexArg(ts, v, "", math.MaxInt64)
}

/* ----- Hash */

// hashObject is Hash and HMAC. After finalize both h and shake are nil.
type hashObject struct {
	vm.Object
	algorithm Value
	h         hash.Hash
	shake     *sha3.SHAKE
}

const finalizedText = "Context was already finalized."

func (o *hashObject) finalized(ts *TS) bool {
	if o.h == nil && o.shake == nil {
		alreadyFinalized(ts, finalizedText)
		return true
	}
	return false
}

func hashUpdate(ts *TS, self Value, args []Value) Value {
	o := vm.ObjectOf[hashObject](self)
	done := false
	ok := withBuffer(ts, args[0], "data", func(data []byte) {
		if done = o.h == nil && o.shake == nil; done {
			return
		}
		if o.shake != nil {
			o.shake.Write(data)
		} else {
			o.h.Write(data)
		}
	})
	if !ok {
		return vm.NULL
	}
	if done {
		return alreadyFinalized(ts, finalizedText)
	}
	return vm.Py_None
}

func hashFinalize(ts *TS, self Value) Value {
	o := vm.ObjectOf[hashObject](self)
	if o.finalized(ts) {
		return vm.NULL
	}
	if o.shake == nil {
		sum := o.h.Sum(nil)
		o.h = nil
		return newBytes(sum)
	}
	n, ok := digestSize(ts, o.algorithm)
	if !ok {
		return vm.NULL
	}
	// The attribute's code may have used the context.
	if o.finalized(ts) {
		return vm.NULL
	}
	shake := o.shake
	o.shake = nil
	return squeeze(ts, shake, n)
}

// squeeze reads n bytes from the extendable output function.
func squeeze(ts *TS, shake *sha3.SHAKE, n int) Value {
	return vm.PyBytes_FromReader(ts, n, func(p []byte) { shake.Read(p) })
}

// cloneShake copies the state of s, which has no Clone. The copy must be of
// the same function to take it.
func cloneShake(s *sha3.SHAKE) *sha3.SHAKE {
	c := sha3.NewSHAKE256()
	if s.BlockSize() != c.BlockSize() {
		c = sha3.NewSHAKE128()
	}
	if state, err := s.MarshalBinary(); err != nil || c.UnmarshalBinary(state) != nil {
		return nil // never: the state is one that the package wrote
	}
	return c
}

// copyHash returns a copy of the object, of the class of spec.
func copyHash(spec **classSpec) func(ts *TS, self Value) Value {
	return func(ts *TS, self Value) Value {
		o := vm.ObjectOf[hashObject](self)
		if o.finalized(ts) {
			return vm.NULL
		}
		v, c := newObject[hashObject](ts, *spec)
		if v.IsNULL() {
			return vm.NULL
		}
		c.algorithm = o.algorithm
		if o.shake != nil {
			c.shake = cloneShake(o.shake)
			return v
		}
		cloner, ok := o.h.(hash.Cloner)
		if !ok {
			return unsupported(ts, "the hash cannot be copied", "UNSUPPORTED_HASH")
		}
		clone, err := cloner.Clone()
		if err != nil {
			return valueError(ts, err.Error())
		}
		c.h = clone
		return v
	}
}

func hashNew(ts *TS, args []Value) Value {
	d, _ := digestOf(ts, args[0])
	if d == nil {
		return vm.NULL
	}
	v, o := newObject[hashObject](ts, classHash)
	if v.IsNULL() {
		return vm.NULL
	}
	o.algorithm = args[0]
	if d.shake != nil {
		o.shake = d.shake()
	} else {
		o.h = d.new()
	}
	return v
}

func hashSupported(ts *TS, args []Value) Value {
	is, ok := isInstance(ts, args[0], "hazmat.primitives.hashes", "HashAlgorithm")
	if !ok {
		return vm.NULL
	}
	if !is {
		return vm.Py_False
	}
	name, ok := textAttr(ts, args[0], "name")
	if !ok {
		vm.PyErr_Clear(ts)
	}
	return vm.PyBool_FromLong(digests[name] != nil)
}

/* ----- XOFHash */

type xofObject struct {
	vm.Object
	algorithm Value
	shake     *sha3.SHAKE
	squeezed  bool
	left      int // the bytes that may still be read: digest_size in all
}

func xofNew(ts *TS, args []Value) Value {
	is, ok := isInstance(ts, args[0], "hazmat.primitives.hashes", "ExtendableOutputFunction")
	if !ok {
		return vm.NULL
	}
	if !is {
		typeError(ts, "Expected instance of an extendable output function.")
		return vm.NULL
	}
	d, name := digestOf(ts, args[0])
	if d == nil {
		return vm.NULL
	}
	if d.shake == nil {
		return unsupported(ts, name+" is not a supported hash on this backend", "UNSUPPORTED_HASH")
	}
	size, ok := digestSize(ts, args[0])
	if !ok {
		return vm.NULL
	}
	v, o := newObject[xofObject](ts, classXOFHash)
	if v.IsNULL() {
		return vm.NULL
	}
	o.algorithm, o.shake, o.left = args[0], d.shake(), size
	return v
}

func xofUpdate(ts *TS, self Value, args []Value) Value {
	o := vm.ObjectOf[xofObject](self)
	done := false
	ok := withBuffer(ts, args[0], "data", func(data []byte) {
		if done = o.squeezed; !done {
			o.shake.Write(data)
		}
	})
	if !ok {
		return vm.NULL
	}
	if done {
		return alreadyFinalized(ts, "Context was already squeezed.")
	}
	return vm.Py_None
}

func xofSqueeze(ts *TS, self Value, args []Value) Value {
	n, ok := indexArg(ts, args[0], "length", math.MaxInt64)
	if !ok {
		return vm.NULL
	}
	o := vm.ObjectOf[xofObject](self)
	o.squeezed = true
	if n > o.left {
		return valueError(ts, "Exceeded maximum squeeze limit specified by digest_size.")
	}
	o.left -= n
	return squeeze(ts, o.shake, n)
}

func xofCopy(ts *TS, self Value) Value {
	o := vm.ObjectOf[xofObject](self)
	v, c := newObject[xofObject](ts, classXOFHash)
	if v.IsNULL() {
		return vm.NULL
	}
	c.algorithm, c.shake, c.squeezed, c.left = o.algorithm, cloneShake(o.shake), o.squeezed, o.left
	return v
}

/* ----- HMAC */

func hmacNew(ts *TS, args []Value) Value {
	key, ok := bufferArg(ts, args[0], "key")
	if !ok {
		return vm.NULL
	}
	d, _ := digestOf(ts, args[1])
	if d == nil {
		return vm.NULL
	}
	if d.shake != nil {
		return unsupported(ts, "Digest is not supported for HMAC", "UNSUPPORTED_HASH")
	}
	v, o := newObject[hashObject](ts, classHMAC)
	if v.IsNULL() {
		return vm.NULL
	}
	o.algorithm, o.h = args[1], hmac.New(d.new, key)
	return v
}

func hmacVerify(ts *TS, self Value, args []Value) Value {
	want, ok := bytesArg(ts, args[0], "signature")
	if !ok {
		return vm.NULL
	}
	o := vm.ObjectOf[hashObject](self)
	if o.finalized(ts) {
		return vm.NULL
	}
	sum := o.h.Sum(nil)
	o.h = nil
	if !hmac.Equal(sum, want) {
		return raise(ts, "InvalidSignature", vm.PyUnicode_FromString("Signature did not match digest."))
	}
	return vm.Py_None
}

/* ----- the classes */

var classHash, classXOFHash, classHMAC *classSpec

func init() {
	addFunction("openssl.hashes", sig("hash_supported", "(algorithm)", 0, "algorithm"), hashSupported)

	hashSlots := func(spec **classSpec, name string, s *signature, new func(ts *TS, args []Value) Value, more ...vm.PyMethodDef) func(t *vm.TypeObject) {
		update := method(sig(name+".update", "($self, data)", 0, "data"), hashUpdate)
		return func(t *vm.TypeObject) {
			t.TpNew = newFunc(s, new)
			t.TpMethods = append([]vm.PyMethodDef{*update, noargs("finalize", hashFinalize), noargs("copy", copyHash(spec))}, more...)
			t.TpGetset = []vm.PyGetSetDef{getter("algorithm", func(o *hashObject) Value { return o.algorithm })}
		}
	}
	classHash = addClass(&classSpec{
		in: "openssl.hashes", name: "Hash", layout: vm.LayoutOf[hashObject](0), basicsize: 48,
		textSignature: "(algorithm, backend=None)",
		slots:         hashSlots(&classHash, "Hash", sig("Hash.__new__", "", 1, "algorithm", "backend"), hashNew),
	})
	classHMAC = addClass(&classSpec{
		in: "openssl.hmac", name: "HMAC", layout: vm.LayoutOf[hashObject](0), basicsize: 48,
		textSignature: "(key, algorithm, backend=None)",
		slots: hashSlots(&classHMAC, "HMAC", sig("HMAC.__new__", "", 1, "key", "algorithm", "backend"), hmacNew,
			*method(sig("HMAC.verify", "($self, signature)", 0, "signature"), hmacVerify)),
	})
	classXOFHash = addClass(&classSpec{
		in: "openssl.hashes", name: "XOFHash", layout: vm.LayoutOf[xofObject](0), basicsize: 48,
		textSignature: "(algorithm)",
		slots: func(t *vm.TypeObject) {
			t.TpNew = newFunc(sig("XOFHash.__new__", "", 0, "algorithm"), xofNew)
			t.TpMethods = []vm.PyMethodDef{
				*method(sig("XOFHash.update", "($self, data)", 0, "data"), xofUpdate),
				*method(sig("XOFHash.squeeze", "($self, length)", 0, "length"), xofSqueeze),
				noargs("copy", xofCopy),
			}
			t.TpGetset = []vm.PyGetSetDef{getter("algorithm", func(o *xofObject) Value { return o.algorithm })}
		},
	})
}
