package zstd

import (
	"fmt"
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

// TestDictionaryBuilder compares the dictionaries of the trainers with those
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
		{"cover6", 0, 400, 300, 4096, 4096, 0x10bc86558beffd32, ""},
		{"fast6", 0, 400, 300, 4096, 4096, 0x527557ea0e3575c9, ""},
		{"cover8", 0, 400, 300, 4096, 4096, 0xe4d9628ac4ae94c5, ""},
		{"fast8", 0, 400, 300, 4096, 4096, 0x65553fee67b598d1, ""},
		{"optcover", 0, 400, 300, 4096, 4096, 0x4058f5ccb0980fa0, ""},
		{"legacy", 0, 400, 300, 4096, 4096, 0x7542696e3a0b6bf8, ""},
		{"legacy12", 0, 400, 300, 4096, 4096, 0x7542696e3a0b6bf8, ""},
		{"finalize", 0, 400, 300, 4096, 3113, 0xa489ecc26b1bdc44, ""},
		{"train", 0, 3000, 200, 20000, 20000, 0xa29780fb76f872b2, ""},
		{"cover6", 0, 3000, 200, 20000, 20000, 0xeb65512ce122c40c, ""},
		{"fast6", 0, 3000, 200, 20000, 20000, 0x0584a954529878cc, ""},
		{"cover8", 0, 3000, 200, 20000, 20000, 0x095c7a7e555abab4, ""},
		{"fast8", 0, 3000, 200, 20000, 20000, 0x3c5b2f2c7e43a0ef, ""},
		{"legacy", 0, 3000, 200, 20000, 20000, 0x07524ab5e98b5fca, ""},
		{"legacy12", 0, 3000, 200, 20000, 20000, 0xd6d32538364669d4, ""},
		{"finalize", 0, 3000, 200, 20000, 3113, 0x110d2c8375e4b06c, ""},
		{"train", 1, 100, 500, 2000, 2000, 0xcf559132e1065a8e, ""},
		{"cover6", 1, 100, 500, 2000, 2000, 0x0d78cafa61da8079, ""},
		{"fast6", 1, 100, 500, 2000, 2000, 0xe307e9ffccba6849, ""},
		{"cover8", 1, 100, 500, 2000, 2000, 0xf0bc3e62faab69f0, ""},
		{"fast8", 1, 100, 500, 2000, 2000, 0xb03d3a7077d27b67, ""},
		{"optcover", 1, 100, 500, 2000, 2000, 0x70075083468f2417, ""},
		{"legacy", 1, 100, 500, 2000, 0, 0, "Cannot create Dictionary from provided samples"},
		{"legacy12", 1, 100, 500, 2000, 0, 0, "Cannot create Dictionary from provided samples"},
		{"finalize", 1, 100, 500, 2000, 0, 0, "Destination buffer is too small"},
		{"train", 2, 300, 100, 1024, 119, 0x8362adc46d0c82f6, ""},
		{"cover6", 2, 300, 100, 1024, 118, 0xcaebb012c1db1856, ""},
		{"fast6", 2, 300, 100, 1024, 119, 0x2f448cc5d3a2b318, ""},
		{"cover8", 2, 300, 100, 1024, 118, 0xc6d4adcafda5450c, ""},
		{"fast8", 2, 300, 100, 1024, 155, 0x83b86f497cec14d1, ""},
		{"optcover", 2, 300, 100, 1024, 118, 0xcaebb012c1db1856, ""},
		{"legacy", 2, 300, 100, 1024, 0, 0, "Cannot create Dictionary from provided samples"},
		{"legacy12", 2, 300, 100, 1024, 0, 0, "Cannot create Dictionary from provided samples"},
		{"finalize", 2, 300, 100, 1024, 0, 0, "Destination buffer is too small"},
		{"train", 0, 4, 300, 1024, 0, 0, "Src size is incorrect"},
		{"cover6", 0, 4, 300, 1024, 0, 0, "Src size is incorrect"},
		{"fast6", 0, 4, 300, 1024, 0, 0, "Src size is incorrect"},
		{"cover8", 0, 4, 300, 1024, 0, 0, "Src size is incorrect"},
		{"fast8", 0, 4, 300, 1024, 0, 0, "Src size is incorrect"},
		{"optcover", 0, 4, 300, 1024, 0, 0, "Src size is incorrect"},
		{"legacy", 0, 4, 300, 1024, 0, 0xef46db3751d8e999, ""},
		{"legacy12", 0, 4, 300, 1024, 0, 0xef46db3751d8e999, ""},
		{"finalize", 0, 4, 300, 1024, 443, 0x496c18460ea20545, ""},
		{"train", 0, 6, 40, 256, 0, 0, "Src size is incorrect"},
		{"cover6", 0, 6, 40, 256, 256, 0xb8249c3e6db2ddeb, ""},
		{"fast6", 0, 6, 40, 256, 256, 0x20a24729dda19ca2, ""},
		{"cover8", 0, 6, 40, 256, 256, 0x028a45aa9d6baa07, ""},
		{"fast8", 0, 6, 40, 256, 256, 0xf7bef869887b58f5, ""},
		{"optcover", 0, 6, 40, 256, 256, 0x6f1eec5d9d11ab5a, ""},
		{"legacy", 0, 6, 40, 256, 0, 0xef46db3751d8e999, ""},
		{"legacy12", 0, 6, 40, 256, 0, 0xef46db3751d8e999, ""},
		{"finalize", 0, 6, 40, 256, 256, 0x028a45aa9d6baa07, ""},
		{"train", 0, 400, 300, 200, 0, 0, "Destination buffer is too small"},
		{"cover6", 0, 400, 300, 200, 0, 0, "Destination buffer is too small"},
		{"fast6", 0, 400, 300, 200, 0, 0, "Destination buffer is too small"},
		{"cover8", 0, 400, 300, 200, 0, 0, "Destination buffer is too small"},
		{"fast8", 0, 400, 300, 200, 0, 0, "Destination buffer is too small"},
		{"optcover", 0, 400, 300, 200, 0, 0, "Destination buffer is too small"},
		{"legacy", 0, 400, 300, 200, 0, 0, "Destination buffer is too small"},
		{"legacy12", 0, 400, 300, 200, 0, 0, "Destination buffer is too small"},
		{"finalize", 0, 400, 300, 200, 0, 0, "Destination buffer is too small"},
		{"train", 0, 1500, 900, 112640, 112640, 0xbd0583d927b402b3, ""},
		{"cover6", 0, 1500, 900, 112640, 112640, 0x3528394a5ea6dff6, ""},
		{"fast6", 0, 1500, 900, 112640, 112640, 0x7b930cf6c53cd21b, ""},
		{"cover8", 0, 1500, 900, 112640, 112640, 0xf06efc0ad8a0a68f, ""},
		{"fast8", 0, 1500, 900, 112640, 112640, 0x2591e083328700af, ""},
		{"legacy", 0, 1500, 900, 112640, 51903, 0xe03ab93aaedbb79d, ""},
		{"legacy12", 0, 1500, 900, 112640, 51903, 0xe03ab93aaedbb79d, ""},
		{"finalize", 0, 1500, 900, 112640, 3112, 0x22a11759ebc01391, ""},
	} {
		t.Run(fmt.Sprintf("%s/%d/%d/%d/%d", c.trainer, c.kind, c.n, c.maxLen, c.capacity), func(t *testing.T) {
			samples, sizes := zdictSamples(c.kind, c.n, c.maxLen)
			dict := make([]byte, c.capacity)
			var size int
			var err error
			cover := func(d uint32) {
				p := zdict_cover_params{k: 200, d: d}
				p.zParams.CompressionLevel = 3
				n, code := trainFromBuffer_cover(dict, samples, sizes, p)
				size, err = n, code.err()
			}
			fast := func(d, accel uint32) {
				p := zdict_fastCover_params{k: 200, d: d, f: 18, accel: accel}
				p.zParams = Params{CompressionLevel: 5, DictID: 77}
				n, code := trainFromBuffer_fastCover(dict, samples, sizes, p)
				size, err = n, code.err()
			}
			legacy := func(selectivity uint32) {
				p := zdict_legacy_params{selectivityLevel: selectivity}
				p.zParams.CompressionLevel = 3
				n, code := trainFromBuffer_legacy(dict, samples, sizes, p)
				size, err = n, code.err()
			}
			switch c.trainer {
			case "train":
				size, err = TrainFromBuffer(dict, samples, sizes)
			case "cover6":
				cover(6)
			case "cover8":
				cover(8)
			case "fast6":
				fast(6, 1)
			case "fast8":
				fast(8, 4)
			case "optcover":
				p := zdict_cover_params{steps: 4, shrinkDict: true}
				p.zParams.CompressionLevel = 3
				n, code := optimizeTrainFromBuffer_cover(dict, samples, sizes, &p)
				size, err = n, code.err()
			case "legacy":
				legacy(0)
			case "legacy12":
				legacy(12)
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
