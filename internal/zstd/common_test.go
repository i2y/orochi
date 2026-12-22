package zstd

import (
	"bytes"
	"math/rand"
	"testing"
)

func TestXXH64(t *testing.T) {
	for _, tc := range []struct {
		in   string
		seed uint64
		want uint64
	}{
		{"", 0, 0xEF46DB3751D8E999},
		{"a", 0, 0xD24EC4F1A98C6E5B},
		{"abc", 0, 0x44BC2CF5AD770999},
		{"The quick brown fox jumps over the lazy dog", 0, 0x0B242D361FDA71BC},
	} {
		if got := XXH64([]byte(tc.in), tc.seed); got != tc.want {
			t.Errorf("XXH64(%q, %d) = %#x, want %#x", tc.in, tc.seed, got, tc.want)
		}
	}
	rnd := rand.New(rand.NewSource(1))
	data := make([]byte, 300)
	rnd.Read(data)
	for n := 0; n <= len(data); n++ {
		want := XXH64(data[:n], 5)
		var state XXH64_state
		XXH64_reset(&state, 5)
		for rest := data[:n]; len(rest) > 0; {
			k := min(1+rnd.Intn(70), len(rest))
			XXH64_update(&state, rest[:k])
			rest = rest[k:]
		}
		if got := XXH64_digest(&state); got != want {
			t.Fatalf("%d bytes in pieces: %#x, want %#x", n, got, want)
		}
	}
}

// A bitstream is read back in the reverse order.
func TestBitStream(t *testing.T) {
	rnd := rand.New(rand.NewSource(2))
	for round := 0; round < 200; round++ {
		n := rnd.Intn(60)
		values := make([]uint64, n)
		sizes := make([]uint32, n)
		buf := make([]byte, 400)
		var bitC BIT_CStream
		if code := BIT_initCStream(&bitC, buf); code != 0 {
			t.Fatal(code)
		}
		for i := range values {
			sizes[i] = uint32(rnd.Intn(32))
			values[i] = rnd.Uint64()
			BIT_addBits(&bitC, values[i], sizes[i])
			BIT_flushBits(&bitC)
		}
		size := BIT_closeCStream(&bitC)
		if size == 0 {
			t.Fatal("the stream did not fit")
		}
		var bitD BIT_DStream
		if code := BIT_initDStream(&bitD, buf[:size]); code != 0 {
			t.Fatal(code)
		}
		for i := n - 1; i >= 0; i-- {
			if got, want := BIT_readBits(&bitD, sizes[i]), BIT_getLowerBits(values[i], sizes[i]); got != want {
				t.Fatalf("round %d, value %d: %#x, want %#x", round, i, got, want)
			}
			BIT_reloadDStream(&bitD)
		}
		if !BIT_endOfDStream(&bitD) {
			t.Fatalf("round %d: not at the end", round)
		}
		BIT_readBits(&bitD, 1)
		if status := BIT_reloadDStream(&bitD); status != BIT_DStream_overflow {
			t.Fatalf("round %d: status %d after the end", round, status)
		}
	}
	var bitC BIT_CStream
	if code := BIT_initCStream(&bitC, make([]byte, 8)); code != Error_dstSize_tooSmall {
		t.Fatalf("8 bytes: %v", code)
	}
	BIT_initCStream(&bitC, make([]byte, 9))
	for range 5 {
		BIT_addBits(&bitC, 1, 31)
		BIT_flushBits(&bitC)
	}
	if size := BIT_closeCStream(&bitC); size != 0 {
		t.Fatalf("overflow: size %d", size)
	}
}

// The weights are those of the example in the description of the format:
// direct representation, 4 bits each.
func TestHUFReadStats(t *testing.T) {
	var weights [HUF_SYMBOLVALUE_MAX + 1]byte
	var rankStats [HUF_TABLELOG_MAX + 1]uint32
	// weights 4 3 2 0 1, and the implied 1
	src := []byte{127 + 5, 0x43, 0x20, 0x10}
	nbSymbols, tableLog, size, code := HUF_readStats(weights[:], &rankStats, src)
	if code != 0 || nbSymbols != 6 || tableLog != 4 || size != 4 {
		t.Fatalf("got %d symbols, log %d, size %d, %v", nbSymbols, tableLog, size, code)
	}
	if !bytes.Equal(weights[:6], []byte{4, 3, 2, 0, 1, 1}) {
		t.Fatalf("weights %v", weights[:6])
	}
	for n := range src {
		if _, _, _, code := HUF_readStats(weights[:], &rankStats, src[:n]); code != Error_srcSize_wrong {
			t.Fatalf("%d bytes: %v", n, code)
		}
	}
}

func TestErrorNames(t *testing.T) {
	if got := GetErrorName(Error_srcSize_wrong); got != "Src size is incorrect" {
		t.Error(got)
	}
	if got := GetErrorName(ErrorCode(0).err()); got != "No error detected" {
		t.Error(got)
	}
	if got := GetErrorName(ErrorCode(99)); got != "Unspecified error code" {
		t.Error(got)
	}
}
