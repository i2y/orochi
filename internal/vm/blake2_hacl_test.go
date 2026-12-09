package vm

// Tests of blake2_hacl.go, the translation of HACL*'s BLAKE2b and BLAKE2s:
// known answers (RFC 7693's, and the first and last of the keyed tests of
// the BLAKE2 reference, blake2b-kat.txt and blake2s-kat.txt), the same data
// hashed in pieces of every size, copies, and the 128-bit counter of
// BLAKE2b. blake2module_test.go compares the _blake2 module with CPython.

import (
	"bytes"
	"encoding/hex"
	"testing"
)

// blake2TestParams returns the parameters of a hash of digest_size bytes with
// a key of key_length bytes and the other parameters at their defaults.
func blake2TestParams(digest_size, key_length int, salt, personal []byte) *Hacl_Hash_Blake2b_blake2_params {
	return &Hacl_Hash_Blake2b_blake2_params{
		digest_length: uint8(digest_size),
		key_length:    uint8(key_length),
		fanout:        1,
		depth:         1,
		salt:          salt,
		personal:      personal,
	}
}

// blake2bHex hashes the pieces with BLAKE2b and returns the digest in hex.
func blake2bHex(digest_size int, key []byte, pieces ...[]byte) string {
	var salt, personal [HACL_HASH_BLAKE2B_SALT_BYTES]byte
	s := Hacl_Hash_Blake2b_malloc_with_params_and_key(blake2TestParams(digest_size, len(key), salt[:], personal[:]), false, key)
	for _, p := range pieces {
		Hacl_Hash_Blake2b_update(s, p, uint32(len(p)))
	}
	var out [HACL_HASH_BLAKE2B_OUT_BYTES]byte
	n := Hacl_Hash_Blake2b_digest(s, out[:])
	return hex.EncodeToString(out[:n])
}

// blake2sHex hashes the pieces with BLAKE2s and returns the digest in hex.
func blake2sHex(digest_size int, key []byte, pieces ...[]byte) string {
	var salt, personal [HACL_HASH_BLAKE2B_SALT_BYTES]byte
	s := Hacl_Hash_Blake2s_malloc_with_params_and_key(blake2TestParams(digest_size, len(key), salt[:], personal[:]), false, key)
	for _, p := range pieces {
		Hacl_Hash_Blake2s_update(s, p, uint32(len(p)))
	}
	var out [HACL_HASH_BLAKE2S_OUT_BYTES]byte
	n := Hacl_Hash_Blake2s_digest(s, out[:])
	return hex.EncodeToString(out[:n])
}

// blake2Counting returns the n bytes 0, 1, 2, ... (modulo 256).
func blake2Counting(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}

// TestBlake2HACLKnownAnswers compares digests with known answers.
func TestBlake2HACLKnownAnswers(t *testing.T) {
	for _, c := range []struct {
		name, got, want string
	}{
		// RFC 7693, appendices A and B.
		{"BLAKE2b-512(abc)", blake2bHex(64, nil, []byte("abc")),
			"ba80a53f981c4d0d6a2797b69f12f6e94c212f14685ac4b74b12bb6fdbffa2d1" +
				"7d87c5392aab792dc252d5de4533cc9518d38aa8dbf1925ab92386edd4009923"},
		{"BLAKE2s-256(abc)", blake2sHex(32, nil, []byte("abc")),
			"508c5e8c327c14e2e1a72ba34eeb452f37458b209ed63a294d999b4c86675982"},
		// blake2b-kat.txt and blake2s-kat.txt: the key is 00 01 02 ...,
		// the message 00 01 02 ... of 0 and of 255 bytes.
		{"blake2b-kat 0", blake2bHex(64, blake2Counting(64)),
			"10ebb67700b1868efb4417987acf4690ae9d972fb7a590c2f02871799aaa4786" +
				"b5e996e8f0f4eb981fc214b005f42d2ff4233499391653df7aefcbc13fc51568"},
		{"blake2b-kat 255", blake2bHex(64, blake2Counting(64), blake2Counting(255)),
			"142709d62e28fcccd0af97fad0f8465b971e82201dc51070faa0372aa43e9248" +
				"4be1c1e73ba10906d5d1853db6a4106e0a7bf9800d373d6dee2d46d62ef2a461"},
		{"blake2s-kat 0", blake2sHex(32, blake2Counting(32)),
			"48a8997da407876b3d79c0d92325ad3b89cbb754d86ab71aee047ad345fd2c49"},
		{"blake2s-kat 255", blake2sHex(32, blake2Counting(32), blake2Counting(255)),
			"3fb735061abc519dfe979e54c1ee5bfad0a9d858b3315bad34bde999efd724dd"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %s, want %s", c.name, c.got, c.want)
		}
	}
}

// TestBlake2HACLPieces checks that the data hashed in pieces of every size
// from 1 to 300 bytes, with and without a key, gives the digest of the data
// hashed in one piece, and that a copy taken in the middle goes on as its
// original.
func TestBlake2HACLPieces(t *testing.T) {
	data := blake2Counting(1500)
	for _, key := range [][]byte{nil, []byte("k"), blake2Counting(32)} {
		for _, n := range []int{0, 1, 63, 64, 65, 127, 128, 129, 1000, 1500} {
			wantB := blake2bHex(64, key, data[:n])
			wantS := blake2sHex(32, key, data[:n])
			for size := 1; size <= 300; size++ {
				var pieces [][]byte
				for i := 0; i < n; i += size {
					pieces = append(pieces, data[i:min(i+size, n)])
				}
				if got := blake2bHex(64, key, pieces...); got != wantB {
					t.Fatalf("BLAKE2b key %d bytes, %d bytes in pieces of %d: %s, want %s", len(key), n, size, got, wantB)
				}
				if got := blake2sHex(32, key, pieces...); got != wantS {
					t.Fatalf("BLAKE2s key %d bytes, %d bytes in pieces of %d: %s, want %s", len(key), n, size, got, wantS)
				}
			}
		}
	}

	var salt, personal [HACL_HASH_BLAKE2B_SALT_BYTES]byte
	for _, half := range []int{0, 1, 64, 128, 129, 700} {
		b := Hacl_Hash_Blake2b_malloc_with_params_and_key(blake2TestParams(40, 3, salt[:], personal[:]), true, []byte("key"))
		s := Hacl_Hash_Blake2s_malloc_with_params_and_key(blake2TestParams(20, 3, salt[:], personal[:]), true, []byte("key"))
		Hacl_Hash_Blake2b_update(b, data[:half], uint32(half))
		Hacl_Hash_Blake2s_update(s, data[:half], uint32(half))
		bc := Hacl_Hash_Blake2b_copy(b)
		sc := Hacl_Hash_Blake2s_copy(s)
		rest := data[half:1000]
		Hacl_Hash_Blake2b_update(b, rest, uint32(len(rest)))
		Hacl_Hash_Blake2s_update(s, rest, uint32(len(rest)))
		Hacl_Hash_Blake2b_update(bc, rest, uint32(len(rest)))
		Hacl_Hash_Blake2s_update(sc, rest, uint32(len(rest)))
		var d1, d2 [64]byte
		if Hacl_Hash_Blake2b_digest(b, d1[:]) != 40 || Hacl_Hash_Blake2b_digest(bc, d2[:]) != 40 || !bytes.Equal(d1[:], d2[:]) {
			t.Errorf("BLAKE2b copy after %d bytes: %x, want %x", half, d2, d1)
		}
		if Hacl_Hash_Blake2s_digest(s, d1[:]) != 20 || Hacl_Hash_Blake2s_digest(sc, d2[:]) != 20 || !bytes.Equal(d1[:], d2[:]) {
			t.Errorf("BLAKE2s copy after %d bytes: %x, want %x", half, d2, d1)
		}
		if info := Hacl_Hash_Blake2b_info(bc); info != (Hacl_Hash_Blake2b_index{key_length: 3, digest_length: 40, last_node: true}) {
			t.Errorf("Hacl_Hash_Blake2b_info = %+v", info)
		}
		if info := Hacl_Hash_Blake2s_info(sc); info != (Hacl_Hash_Blake2b_index{key_length: 3, digest_length: 20, last_node: true}) {
			t.Errorf("Hacl_Hash_Blake2s_info = %+v", info)
		}
	}
}

// TestBlake2HACLLengths checks the 128-bit arithmetic of BLAKE2b's counter
// and that update refuses data past 2**64 - 1 bytes in all.
func TestBlake2HACLLengths(t *testing.T) {
	max := FStar_UInt128_uint64_to_uint128(0xffffffffffffffff)
	sum := FStar_UInt128_add_mod(max, FStar_UInt128_uint64_to_uint128(129))
	if sum != (FStar_UInt128_uint128{low: 128, high: 1}) {
		t.Errorf("2**64 - 1 + 129 = %+v", sum)
	}
	if hi := FStar_UInt128_shift_right(sum, 64); hi != (FStar_UInt128_uint128{low: 1}) {
		t.Errorf("(2**64 + 128) >> 64 = %+v", hi)
	}
	if lo := FStar_UInt128_shift_right(sum, 3); lo != (FStar_UInt128_uint128{low: 16 | 1<<61}) {
		t.Errorf("(2**64 + 128) >> 3 = %+v", lo)
	}
	all := FStar_UInt128_add_mod(FStar_UInt128_uint128{low: 0xffffffffffffffff, high: 0xffffffffffffffff}, FStar_UInt128_uint64_to_uint128(2))
	if all != (FStar_UInt128_uint128{low: 1}) {
		t.Errorf("2**128 - 1 + 2 = %+v", all)
	}

	var salt, personal [HACL_HASH_BLAKE2B_SALT_BYTES]byte
	b := Hacl_Hash_Blake2b_malloc_with_params_and_key(blake2TestParams(64, 0, salt[:], personal[:]), false, nil)
	s := Hacl_Hash_Blake2s_malloc_with_params_and_key(blake2TestParams(32, 0, salt[:], personal[:]), false, nil)
	b.total_len = 0xffffffffffffffff - 10
	s.total_len = 0xffffffffffffffff - 10
	if r := Hacl_Hash_Blake2b_update(b, make([]byte, 11), 11); r != Hacl_Streaming_Types_MaximumLengthExceeded {
		t.Errorf("Hacl_Hash_Blake2b_update past 2**64 - 1 bytes = %d", r)
	}
	if r := Hacl_Hash_Blake2s_update(s, make([]byte, 11), 11); r != Hacl_Streaming_Types_MaximumLengthExceeded {
		t.Errorf("Hacl_Hash_Blake2s_update past 2**64 - 1 bytes = %d", r)
	}
	if r := Hacl_Hash_Blake2b_update(b, make([]byte, 10), 10); r != Hacl_Streaming_Types_Success {
		t.Errorf("Hacl_Hash_Blake2b_update up to 2**64 - 1 bytes = %d", r)
	}
	if r := Hacl_Hash_Blake2s_update(s, make([]byte, 10), 10); r != Hacl_Streaming_Types_Success {
		t.Errorf("Hacl_Hash_Blake2s_update up to 2**64 - 1 bytes = %d", r)
	}
}
