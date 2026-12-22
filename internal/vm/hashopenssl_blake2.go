// The BLAKE2 digests of hashopenssl.go, OpenSSL's blake2b512 and blake2s256.
//
// orochi: Go's standard library has no BLAKE2, so these are Go hashes over the
// translation of HACL*'s functions (blake2_hacl.go) that the _blake2 module
// uses, without a key and with the default parameters, as OpenSSL's digests.

package vm

import "hash"

// hashopenssl_blake2_params returns the parameters of a sequential hash of
// digest_size bytes without a key.
func hashopenssl_blake2_params(digest_size uint8, salt_size int) *Hacl_Hash_Blake2b_blake2_params {
	return &Hacl_Hash_Blake2b_blake2_params{
		digest_length: digest_size,
		fanout:        1,
		depth:         1,
		salt:          make([]byte, salt_size),
		personal:      make([]byte, salt_size),
	}
}

// hashopenssl_blake2_chunk is the most that a call of the update functions
// takes here: their lengths are 32-bit integers.
const hashopenssl_blake2_chunk = 1 << 30

// hashopenssl_blake2b is BLAKE2b with a digest of 64 bytes.
type hashopenssl_blake2b struct {
	state *Hacl_Hash_Blake2b_state_t
}

func hashopenssl_blake2b_new() hash.Hash {
	h := &hashopenssl_blake2b{}
	h.Reset()
	return h
}

func (h *hashopenssl_blake2b) Reset() {
	params := hashopenssl_blake2_params(HACL_HASH_BLAKE2B_OUT_BYTES, HACL_HASH_BLAKE2B_SALT_BYTES)
	h.state = Hacl_Hash_Blake2b_malloc_with_params_and_key(params, false, nil)
}

func (h *hashopenssl_blake2b) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		chunk := p[:min(len(p), hashopenssl_blake2_chunk)]
		Hacl_Hash_Blake2b_update(h.state, chunk, uint32(len(chunk)))
		p = p[len(chunk):]
	}
	return n, nil
}

func (h *hashopenssl_blake2b) Sum(b []byte) []byte {
	var digest [HACL_HASH_BLAKE2B_OUT_BYTES]byte
	n := Hacl_Hash_Blake2b_digest(h.state, digest[:])
	return append(b, digest[:n]...)
}

func (h *hashopenssl_blake2b) Size() int      { return HACL_HASH_BLAKE2B_OUT_BYTES }
func (h *hashopenssl_blake2b) BlockSize() int { return HACL_HASH_BLAKE2B_BLOCK_BYTES }

// Clone makes hashopenssl_blake2b a hash.Cloner (hashlib_clone).
func (h *hashopenssl_blake2b) Clone() (hash.Cloner, error) {
	return &hashopenssl_blake2b{state: Hacl_Hash_Blake2b_copy(h.state)}, nil
}

// hashopenssl_blake2s is BLAKE2s with a digest of 32 bytes.
type hashopenssl_blake2s struct {
	state *Hacl_Hash_Blake2s_state_t
}

func hashopenssl_blake2s_new() hash.Hash {
	h := &hashopenssl_blake2s{}
	h.Reset()
	return h
}

func (h *hashopenssl_blake2s) Reset() {
	params := hashopenssl_blake2_params(HACL_HASH_BLAKE2S_OUT_BYTES, HACL_HASH_BLAKE2S_SALT_BYTES)
	h.state = Hacl_Hash_Blake2s_malloc_with_params_and_key(params, false, nil)
}

func (h *hashopenssl_blake2s) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		chunk := p[:min(len(p), hashopenssl_blake2_chunk)]
		Hacl_Hash_Blake2s_update(h.state, chunk, uint32(len(chunk)))
		p = p[len(chunk):]
	}
	return n, nil
}

func (h *hashopenssl_blake2s) Sum(b []byte) []byte {
	var digest [HACL_HASH_BLAKE2S_OUT_BYTES]byte
	n := Hacl_Hash_Blake2s_digest(h.state, digest[:])
	return append(b, digest[:n]...)
}

func (h *hashopenssl_blake2s) Size() int      { return HACL_HASH_BLAKE2S_OUT_BYTES }
func (h *hashopenssl_blake2s) BlockSize() int { return HACL_HASH_BLAKE2S_BLOCK_BYTES }

// Clone makes hashopenssl_blake2s a hash.Cloner (hashlib_clone).
func (h *hashopenssl_blake2s) Clone() (hash.Cloner, error) {
	return &hashopenssl_blake2s{state: Hacl_Hash_Blake2s_copy(h.state)}, nil
}
