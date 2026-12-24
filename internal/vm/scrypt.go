// Parts of this file are translated to Go, with changes, from these files of
// OpenSSL 3.6:
//   crypto/evp/pbe_scrypt.c
//   providers/implementations/kdfs/scrypt.c
//     Copyright The OpenSSL Project Authors
// Licensed under the Apache License 2.0; its text is in section 3.9 of
// THIRD_PARTY_NOTICES.md.

// scrypt (RFC 7914): the password-based key derivation function that
// _hashlib.scrypt (hashopenssl.go) provides in place of OpenSSL's
// EVP_PBE_scrypt. orochi: Go's standard library has no scrypt, and
// golang.org/x/crypto is not a dependency, so this is a translation of the
// RFC over crypto/pbkdf2 (PBKDF2-HMAC-SHA-256, its only use of a hash) and a
// Salsa20/8 core.

package vm

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"math"
	"math/bits"
)

// scryptMaxMemDefault is the memory that OpenSSL lets scrypt use when the
// caller gives maxmem 0 (SCRYPT_MAX_MEM of crypto/evp/pbe_scrypt.c).
const scryptMaxMemDefault = 32 * 1024 * 1024

// scryptPRMax bounds p * r (SCRYPT_PR_MAX of
// providers/implementations/kdfs/scrypt.c: ((1 << 30) - 1)).
const scryptPRMax = (1 << 30) - 1

// scryptCheck is the check of the parameters of scrypt that OpenSSL's
// EVP_PBE_scrypt makes when it is given no key to fill in (the check
// scrypt_alg makes before it allocates, after the provider's
// parameter-setting). It returns "" when the parameters are valid, the
// reason of OpenSSL's error (reason strings of ERR_LIB_EVP) when OpenSSL
// raises one, and scryptInvalid when it fails without an error on its queue.
func scryptCheck(N, r, p, maxmem uint64) string {
	if r > math.MaxUint32 || p > math.MaxUint32 {
		return "parameter too large" // EVP_R_PARAMETER_TOO_LARGE
	}
	if maxmem == 0 {
		maxmem = scryptMaxMemDefault
	}
	/* initial check, r,p must be non zero, N >= 2 and a power of 2 */
	if r == 0 || p == 0 || N < 2 || N&(N-1) != 0 {
		return scryptInvalid
	}
	const memoryLimit = "memory limit exceeded" // EVP_R_MEMORY_LIMIT_EXCEEDED
	/* Check p * r < SCRYPT_PR_MAX avoiding overflow */
	if p > scryptPRMax/r {
		return memoryLimit
	}
	/*
	 * Need to check N: if 2^(128 * r / 8) overflows limit this is
	 * automatically satisfied since N <= UINT64_MAX.
	 */
	if 16*r <= 63 { // LOG2_UINT64_MAX
		if N >= uint64(1)<<(16*r) {
			return memoryLimit
		}
	}
	/* B size in section 5 step 1.S */
	Blen := p * 128 * r
	if Blen > math.MaxInt32 {
		return memoryLimit
	}
	/* Check 32 * r * (N + 2) * sizeof(uint32_t) fits in uint64_t */
	i := uint64(math.MaxUint64) / (32 * 4)
	if N+2 > i/r {
		return memoryLimit
	}
	Vlen := 32 * r * (N + 2) * 4
	/* check total allocated size fits in uint64_t */
	if Blen > math.MaxUint64-Vlen {
		return memoryLimit
	}
	if Blen+Vlen > maxmem {
		return memoryLimit
	}
	return ""
}

// scryptInvalid is what scryptCheck returns for parameters that OpenSSL
// rejects without an error.
const scryptInvalid = "\x00invalid"

// salsa20_8 is the Salsa20/8 core of RFC 7914 section 3, in place on the 16
// words of b.
func salsa20_8(b *[16]uint32) {
	x0, x1, x2, x3 := b[0], b[1], b[2], b[3]
	x4, x5, x6, x7 := b[4], b[5], b[6], b[7]
	x8, x9, x10, x11 := b[8], b[9], b[10], b[11]
	x12, x13, x14, x15 := b[12], b[13], b[14], b[15]
	for i := 0; i < 8; i += 2 {
		// Operate on columns.
		x4 ^= bits.RotateLeft32(x0+x12, 7)
		x8 ^= bits.RotateLeft32(x4+x0, 9)
		x12 ^= bits.RotateLeft32(x8+x4, 13)
		x0 ^= bits.RotateLeft32(x12+x8, 18)

		x9 ^= bits.RotateLeft32(x5+x1, 7)
		x13 ^= bits.RotateLeft32(x9+x5, 9)
		x1 ^= bits.RotateLeft32(x13+x9, 13)
		x5 ^= bits.RotateLeft32(x1+x13, 18)

		x14 ^= bits.RotateLeft32(x10+x6, 7)
		x2 ^= bits.RotateLeft32(x14+x10, 9)
		x6 ^= bits.RotateLeft32(x2+x14, 13)
		x10 ^= bits.RotateLeft32(x6+x2, 18)

		x3 ^= bits.RotateLeft32(x15+x11, 7)
		x7 ^= bits.RotateLeft32(x3+x15, 9)
		x11 ^= bits.RotateLeft32(x7+x3, 13)
		x15 ^= bits.RotateLeft32(x11+x7, 18)

		// Operate on rows.
		x1 ^= bits.RotateLeft32(x0+x3, 7)
		x2 ^= bits.RotateLeft32(x1+x0, 9)
		x3 ^= bits.RotateLeft32(x2+x1, 13)
		x0 ^= bits.RotateLeft32(x3+x2, 18)

		x6 ^= bits.RotateLeft32(x5+x4, 7)
		x7 ^= bits.RotateLeft32(x6+x5, 9)
		x4 ^= bits.RotateLeft32(x7+x6, 13)
		x5 ^= bits.RotateLeft32(x4+x7, 18)

		x11 ^= bits.RotateLeft32(x10+x9, 7)
		x8 ^= bits.RotateLeft32(x11+x10, 9)
		x9 ^= bits.RotateLeft32(x8+x11, 13)
		x10 ^= bits.RotateLeft32(x9+x8, 18)

		x12 ^= bits.RotateLeft32(x15+x14, 7)
		x13 ^= bits.RotateLeft32(x12+x15, 9)
		x14 ^= bits.RotateLeft32(x13+x12, 13)
		x15 ^= bits.RotateLeft32(x14+x13, 18)
	}
	b[0] += x0
	b[1] += x1
	b[2] += x2
	b[3] += x3
	b[4] += x4
	b[5] += x5
	b[6] += x6
	b[7] += x7
	b[8] += x8
	b[9] += x9
	b[10] += x10
	b[11] += x11
	b[12] += x12
	b[13] += x13
	b[14] += x14
	b[15] += x15
}

// scryptBlockMix is scryptBlockMix of RFC 7914 section 4: it writes the mix
// of the 2*r blocks of 16 words of in to out (which do not overlap). tmp
// holds a block.
func scryptBlockMix(out, in []uint32, r int, tmp *[16]uint32) {
	copy(tmp[:], in[(2*r-1)*16:])
	for i := 0; i < 2*r; i++ {
		blk := in[i*16 : i*16+16]
		for j := range tmp {
			tmp[j] ^= blk[j]
		}
		salsa20_8(tmp)
		// Even blocks go to the first half of the output, odd ones to the
		// second.
		dst := (i/2 + (i%2)*r) * 16
		copy(out[dst:dst+16], tmp[:])
	}
}

// errKDFStopped is the error of a key derivation that its stop function
// ended.
var errKDFStopped = errors.New("the key derivation was interrupted")

// kdfStop returns the stop function of a key derivation, which takes as long
// as the arguments say, for the thread of ts: nil, or, for a Run that can be
// cancelled and for a thread that Python code started, one that reports whether
// the cancellation or the end of the interpreter interrupts it, also without the
// GIL (cancel.go). The caller has the GIL.
func kdfStop(ts *ThreadState) func() bool {
	c, stage, pre := cancel_wait(ts)
	if c == nil {
		return nil
	}
	return func() bool { return pre || cancel_moved(c, stage) || c.callsEnd.Load() }
}

// pbkdf2Key is pbkdf2.Key, which stop, when it is not nil, ends with
// errKDFStopped: it is asked once in 1,024 iterations.
func pbkdf2Key(newHash func() hash.Hash, password string, salt []byte, iter, keyLen int, stop func() bool) ([]byte, error) {
	if stop == nil {
		return pbkdf2.Key(newHash, password, salt, iter, keyLen)
	}
	// The first iteration checks what pbkdf2.Key does, and is right for a
	// key of one iteration.
	if _, err := pbkdf2.Key(newHash, password, nil, 1, 1); err != nil {
		return nil, err
	}
	prf := hmac.New(newHash, []byte(password))
	size := prf.Size()
	key := make([]byte, 0, (keyLen+size-1)/size*size)
	u := make([]byte, 0, size)
	n := 0
	for block := uint32(1); len(key) < keyLen; block++ {
		prf.Reset()
		prf.Write(salt)
		prf.Write(binary.BigEndian.AppendUint32(nil, block))
		start := len(key)
		key = prf.Sum(key)
		t := key[start:]
		u = append(u[:0], t...)
		for i := 1; ; i++ {
			if n++; n%1024 == 0 && stop() {
				return nil, errKDFStopped
			}
			if i >= iter {
				break
			}
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for j := range u {
				t[j] ^= u[j]
			}
		}
	}
	return key[:keyLen], nil
}

// scryptKey returns the keyLen bytes that scrypt derives from the password
// and the salt with the (valid) parameters N, r and p (RFC 7914 section 6).
// stop, when it is not nil, ends it with errKDFStopped.
func scryptKey(password, salt []byte, N, r, p, keyLen int, stop func() bool) ([]byte, error) {
	B, err := pbkdf2Key(sha256.New, string(password), salt, 1, p*128*r, stop)
	if err != nil {
		return nil, err
	}
	n := 32 * r
	xy := make([]uint32, 2*n)
	v := make([]uint32, N*n)
	blk := make([]uint32, n)
	for i := 0; i < p; i++ {
		chunk := B[i*128*r : (i+1)*128*r]
		for j := range blk {
			blk[j] = binary.LittleEndian.Uint32(chunk[4*j:])
		}
		if !scryptROMixBuf(blk, N, r, v, xy[:n], xy[n:], stop) {
			return nil, errKDFStopped
		}
		for j := range blk {
			binary.LittleEndian.PutUint32(chunk[4*j:], blk[j])
		}
	}
	return pbkdf2Key(sha256.New, string(password), B, 1, keyLen, stop)
}

// scryptROMixBuf is scryptROMix of RFC 7914 section 5 on the block b of
// 32*r words, with x and y as scratch blocks and v as N blocks of space. It
// leaves the result in b, or returns false when stop ended it.
func scryptROMixBuf(b []uint32, N, r int, v, x, y []uint32, stop func() bool) bool {
	n := 32 * r
	var tmp [16]uint32
	copy(x, b)
	// stop is asked once in 64 iterations, or more often for large blocks.
	every := max(64/r, 1)
	for i := 0; i < N; i++ {
		if stop != nil && i%every == 0 && stop() {
			return false
		}
		copy(v[i*n:(i+1)*n], x)
		scryptBlockMix(y, x, r, &tmp)
		x, y = y, x
	}
	for i := 0; i < N; i++ {
		if stop != nil && i%every == 0 && stop() {
			return false
		}
		/* Integerify: the low bits of the first word of the last block. */
		j := int(x[(2*r-1)*16] & uint32(N-1))
		vj := v[j*n : (j+1)*n]
		for k := range x {
			x[k] ^= vj[k]
		}
		scryptBlockMix(y, x, r, &tmp)
		x, y = y, x
	}
	copy(b, x)
	return true
}
