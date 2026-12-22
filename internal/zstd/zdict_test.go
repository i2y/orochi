package zstd

import (
	"fmt"
	"runtime"
	"testing"
)

// zdictSamples makes the samples of the tests of the dictionary builder: n
// samples of 8 to maxLen+7 bytes of made-up records (kind 0), random bytes
// (kind 1) or one byte repeated (kind 2).
func zdictSamples(kind, n, maxLen int) (samples []byte, sizes []int) {
	r := uint32(1)
	rnd := func() uint32 {
		r ^= r << 13
		r ^= r >> 17
		r ^= r << 5
		return r
	}
	for range n {
		size := int(rnd()%uint32(maxLen)) + 8
		end := len(samples) + size
		for len(samples) < end {
			switch kind {
			case 0:
				key := rnd() % 64
				key *= rnd() % 8
				word := fmt.Sprintf("key%d=%x;", key, rnd()%300)
				samples = append(samples, word[:min(len(word), end-len(samples))]...)
			case 1:
				samples = append(samples, byte(rnd()>>7))
			default:
				samples = append(samples, 'a')
			}
		}
		sizes = append(sizes, size)
	}
	return samples, sizes
}

// TestDictionaryBuilder compares the dictionaries of the builder with those
// of the C library 1.6.0, given by their size and XXH64, and the names of its
// errors.
func TestDictionaryBuilder(t *testing.T) {
	for _, c := range []struct {
		trainer            string
		kind, n, maxLen    int
		capacity, wantSize int
		wantHash           uint64
		wantErr            string
	}{
		{"train", 0, 400, 300, 4096, 4096, 0x6133ebc578761436, ""},
		{"finalize", 0, 400, 300, 4096, 3113, 0xa489ecc26b1bdc44, ""},
		{"train", 0, 3000, 200, 20000, 20000, 0xa29780fb76f872b2, ""},
		{"finalize", 0, 3000, 200, 20000, 3113, 0x110d2c8375e4b06c, ""},
		{"train", 1, 100, 500, 2000, 2000, 0xcf559132e1065a8e, ""},
		{"finalize", 1, 100, 500, 2000, 0, 0, "Destination buffer is too small"},
		{"train", 2, 300, 100, 1024, 119, 0x8362adc46d0c82f6, ""},
		{"finalize", 2, 300, 100, 1024, 0, 0, "Destination buffer is too small"},
		{"train", 0, 4, 300, 1024, 0, 0, "Src size is incorrect"},
		{"finalize", 0, 4, 300, 1024, 443, 0x496c18460ea20545, ""},
		{"train", 0, 6, 40, 256, 0, 0, "Src size is incorrect"},
		{"finalize", 0, 6, 40, 256, 256, 0x028a45aa9d6baa07, ""},
		{"train", 0, 400, 300, 200, 0, 0, "Destination buffer is too small"},
		{"finalize", 0, 400, 300, 200, 0, 0, "Destination buffer is too small"},
		{"train", 0, 1500, 900, 112640, 112640, 0xbd0583d927b402b3, ""},
		{"finalize", 0, 1500, 900, 112640, 3112, 0x22a11759ebc01391, ""},
	} {
		t.Run(fmt.Sprintf("%s/%d/%d/%d/%d", c.trainer, c.kind, c.n, c.maxLen, c.capacity), func(t *testing.T) {
			samples, sizes := zdictSamples(c.kind, c.n, c.maxLen)
			dict := make([]byte, c.capacity)
			var size int
			var err error
			switch c.trainer {
			case "train":
				size, err = TrainFromBuffer(dict, samples, sizes)
			case "finalize":
				content := samples[:min(len(samples), 3000)]
				size, err = FinalizeDictionary(dict, content, samples, sizes, Params{CompressionLevel: 7})
			}
			if c.wantErr != "" {
				if err == nil || GetErrorName(err) != c.wantErr {
					t.Fatalf("size %d, error %v; want the error %q", size, err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if hash := XXH64(dict[:size], 0); size != c.wantSize || hash != c.wantHash {
				t.Fatalf("size %d, hash %#x; want %d, %#x", size, hash, c.wantSize, c.wantHash)
			}
		})
	}
}

// TestTrainFromBufferMemory checks that a capacity much larger than the samples
// costs no memory but the caller's buffer.
func TestTrainFromBufferMemory(t *testing.T) {
	samples, sizes := zdictSamples(0, 300, 300)
	dict := make([]byte, 1<<28)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	size, err := TrainFromBuffer(dict, samples, sizes)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if size > 2*len(samples) {
		t.Errorf("a dictionary of %d bytes from samples of %d bytes", size, len(samples))
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 200<<20 {
		t.Errorf("it allocated %d MiB", got>>20)
	}
}
