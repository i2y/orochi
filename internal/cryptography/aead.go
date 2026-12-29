package cryptography

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"math"

	"github.com/i2y/orochi/internal/vm"
)

/* ----- AESGCM */

type aesgcmObject struct {
	vm.Object
	block cipher.Block
	gcm   cipher.AEAD // for a nonce of 12 bytes, which nearly all are
}

const (
	gcmNonceSize = 12
	gcmTagSize   = 16
)

func aesgcmNew(ts *TS, args []Value) Value {
	// The original names no argument in the error for this one.
	key, ok := bufferArg(ts, args[0], "")
	if !ok {
		return vm.NULL
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return valueError(ts, "AESGCM key must be 128, 192, or 256 bits.")
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return unsupported(ts, err.Error(), "UNSUPPORTED_CIPHER")
	}
	v, o := newObject[aesgcmObject](ts, classAESGCM)
	if v.IsNULL() {
		return vm.NULL
	}
	o.block, o.gcm = block, gcm
	return v
}

func aesgcmGenerateKey(ts *TS, _ Value, args []Value) Value {
	bits, ok := indexArg(ts, args[0], "bit_length", math.MaxInt64)
	if !ok {
		return vm.NULL
	}
	if bits != 128 && bits != 192 && bits != 256 {
		return valueError(ts, "bit_length must be 128, 192, or 256")
	}
	key := make([]byte, bits/8)
	rand.Read(key)
	return newBytes(key)
}

// forNonce returns the mode for nonces of the length of nonce, or nil with an
// exception set.
func (o *aesgcmObject) forNonce(ts *TS, nonce []byte) cipher.AEAD {
	if n := len(nonce); n < 8 || n > 128 {
		valueError(ts, "Nonce must be between 8 and 128 bytes")
		return nil
	} else if n == gcmNonceSize {
		return o.gcm
	}
	gcm, err := cipher.NewGCMWithNonceSize(o.block, len(nonce))
	if err != nil {
		unsupported(ts, err.Error(), "UNSUPPORTED_CIPHER")
		return nil
	}
	return gcm
}

// aeadTooLong sets OverflowError when one of the lengths is more than the original
// takes, which is less than what GCM allows.
func aeadTooLong(ts *TS, lengths ...int) bool {
	for _, n := range lengths {
		if n > math.MaxInt32 {
			vm.PyErr_SetString(ts, vm.PyExc_OverflowError, "Data or associated data too long. Max 2**31 - 1 bytes")
			return true
		}
	}
	return false
}

func aesgcmEncrypt(ts *TS, o *aesgcmObject, nonce, data, aad []byte) Value {
	gcm := o.forNonce(ts, nonce)
	if gcm == nil || aeadTooLong(ts, len(data), len(aad)) {
		return vm.NULL
	}
	return vm.PyBytes_FromFunc(ts, len(data)+gcmTagSize, func(p []byte) bool {
		gcm.Seal(p[:0:len(p)], nonce, data, aad)
		return true
	})
}

func aesgcmDecrypt(ts *TS, o *aesgcmObject, nonce, data, aad []byte) Value {
	gcm := o.forNonce(ts, nonce)
	if gcm == nil {
		return vm.NULL
	}
	size := len(data) - gcmTagSize
	if size < 0 {
		return raise(ts, "InvalidTag")
	}
	if aeadTooLong(ts, size, len(aad)) {
		return vm.NULL
	}
	good := true
	v := vm.PyBytes_FromFunc(ts, size, func(p []byte) bool {
		_, err := gcm.Open(p[:0:len(p)], nonce, data, aad)
		good = err == nil
		return good
	})
	if !good {
		return raise(ts, "InvalidTag")
	}
	return v
}

// aesgcmMethod is a method with the parameters nonce, data and associated_data.
func aesgcmMethod(name string, f func(ts *TS, o *aesgcmObject, nonce, data, aad []byte) Value) vm.PyMethodDef {
	s := sig("AESGCM."+name, "($self, nonce, data, associated_data)", 0, "nonce", "data", "associated_data")
	return *method(s, func(ts *TS, self Value, args []Value) Value {
		o := vm.ObjectOf[aesgcmObject](self)
		result := vm.NULL // stays so when an argument has no buffer
		withBuffer(ts, args[0], "nonce", func(nonce []byte) {
			withBuffer(ts, args[1], "data", func(data []byte) {
				if isNone(args[2]) {
					result = f(ts, o, nonce, data, nil)
					return
				}
				withBuffer(ts, args[2], "associated_data", func(aad []byte) { result = f(ts, o, nonce, data, aad) })
			})
		})
		return result
	})
}

var classAESGCM *classSpec

func init() {
	generate := method(sig("AESGCM.generate_key", "(bit_length)", 0, "bit_length"), aesgcmGenerateKey)
	generate.MlFlags |= vm.METH_STATIC
	classAESGCM = addClass(&classSpec{
		in: "openssl.aead", name: "AESGCM", layout: vm.LayoutOf[aesgcmObject](0), basicsize: 48, textSignature: "(key)",
		slots: func(t *vm.TypeObject) {
			t.TpNew = newFunc(sig("AESGCM.__new__", "", 0, "key"), aesgcmNew)
			t.TpMethods = []vm.PyMethodDef{*generate, aesgcmMethod("encrypt", aesgcmEncrypt), aesgcmMethod("decrypt", aesgcmDecrypt)}
		},
	})
}
