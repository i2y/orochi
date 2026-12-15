package bzip2

import (
	"bytes"
	"math/rand"
	"os"
	"testing"
)

func compressBuff(t *testing.T, src []byte, level, workFactor int) ([]byte, int) {
	t.Helper()
	dst := make([]byte, len(src)+len(src)/2+1024)
	dlen := uint32(len(dst))
	if len(src) == 0 {
		// C requires non-NULL source; give it a non-nil empty slice
		src = []byte{}
	}
	ret := BZ2_bzBuffToBuffCompress(dst, &dlen, src, uint32(len(src)), level, 0, workFactor)
	return dst[:dlen], ret
}

func decompressBuff(t *testing.T, src []byte, outCap int, small int) ([]byte, int) {
	t.Helper()
	dst := make([]byte, outCap)
	dlen := uint32(len(dst))
	ret := BZ2_bzBuffToBuffDecompress(dst, &dlen, src, uint32(len(src)), small, 0)
	return dst[:dlen], ret
}

func TestSampleFilesByteIdentical(t *testing.T) {
	// bzip2's own Makefile compresses sample1 with -1, sample2 with -2,
	// sample3 with -3.
	for _, tc := range []struct {
		name  string
		level int
	}{
		{"sample1", 1},
		{"sample2", 2},
		{"sample3", 3},
	} {
		ref, err := os.ReadFile("../../third_party/bzip2/" + tc.name + ".ref")
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile("../../third_party/bzip2/" + tc.name + ".bz2")
		if err != nil {
			t.Fatal(err)
		}
		got, ret := compressBuff(t, ref, tc.level, 30)
		if ret != BZ_OK {
			t.Fatalf("%s: compress ret %d", tc.name, ret)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s: compressed bytes differ (got %d, want %d)", tc.name, len(got), len(want))
		}
		for _, small := range []int{0, 1} {
			back, ret := decompressBuff(t, want, len(ref)+10, small)
			if ret != BZ_OK {
				t.Fatalf("%s small=%d: decompress ret %d", tc.name, small, ret)
			}
			if !bytes.Equal(back, ref) {
				t.Fatalf("%s small=%d: round trip mismatch", tc.name, small)
			}
		}
	}
}

func testInputs(t *testing.T) map[string][]byte {
	t.Helper()
	rnd := rand.New(rand.NewSource(42))
	random1m := make([]byte, 1<<20)
	rnd.Read(random1m)
	text, err := os.ReadFile("../../third_party/bzip2/sample1.ref")
	if err != nil {
		t.Fatal(err)
	}
	runs := bytes.Repeat([]byte("aaaaabbbbcc"), 5000)
	zeros := make([]byte, 300000)
	// cross a block boundary even at level 9
	var big bytes.Buffer
	for big.Len() < 1000000 {
		var b [4096]byte
		rnd.Read(b[:])
		big.Write(b[:])
	}
	return map[string][]byte{
		"empty":  {},
		"one":    {'x'},
		"runs":   runs,
		"zeros":  zeros,
		"random": random1m[:100000],
		"text":   text,
		"big":    big.Bytes(),
	}
}

func TestRoundTrips(t *testing.T) {
	inputs := testInputs(t)
	for name, data := range inputs {
		for level := 1; level <= 9; level++ {
			for _, wf := range []int{0, 1, 30, 250} {
				comp, ret := compressBuff(t, data, level, wf)
				if ret != BZ_OK {
					t.Fatalf("%s level %d wf %d: compress ret %d", name, level, wf, ret)
				}
				for _, small := range []int{0, 1} {
					back, ret := decompressBuff(t, comp, len(data)+10, small)
					if ret != BZ_OK {
						t.Fatalf("%s level %d wf %d small %d: decompress ret %d", name, level, wf, small, ret)
					}
					if !bytes.Equal(back, data) {
						t.Fatalf("%s level %d wf %d small %d: round trip mismatch", name, level, wf, small)
					}
				}
			}
		}
	}
}

// decompress incrementally, feeding inchunk bytes at a time and offering
// outchunk bytes of output space.
func decompressInc(comp []byte, inchunk, outchunk, small int) ([]byte, int) {
	var strm Stream
	ret := BZ2_bzDecompressInit(&strm, 0, small)
	if ret != BZ_OK {
		return nil, ret
	}
	var out bytes.Buffer
	pos := 0
	steps := 0
	for {
		steps++
		if steps > 100000000 {
			return out.Bytes(), -999
		}
		if len(strm.In) == 0 && pos < len(comp) {
			n := inchunk
			if pos+n > len(comp) {
				n = len(comp) - pos
			}
			strm.In = comp[pos : pos+n]
			pos += n
		}
		obuf := make([]byte, outchunk)
		strm.Out = obuf
		ret = BZ2_bzDecompress(&strm)
		wrote := outchunk - len(strm.Out)
		out.Write(obuf[:wrote])
		if ret == BZ_STREAM_END {
			return out.Bytes(), ret
		}
		if ret != BZ_OK {
			return out.Bytes(), ret
		}
		if pos >= len(comp) && len(strm.In) == 0 && wrote == 0 {
			return out.Bytes(), -998
		}
	}
}

func TestIncrementalDecompress(t *testing.T) {
	ref, err := os.ReadFile("../../third_party/bzip2/sample1.ref")
	if err != nil {
		t.Fatal(err)
	}
	comp, err := os.ReadFile("../../third_party/bzip2/sample1.bz2")
	if err != nil {
		t.Fatal(err)
	}
	for _, small := range []int{0, 1} {
		for _, ic := range []int{1, 2, 3, 7, 1000, len(comp)} {
			for _, oc := range []int{1, 2, 5, 100, 200000} {
				got, ret := decompressInc(comp, ic, oc, small)
				if ret != BZ_STREAM_END {
					t.Fatalf("small=%d ic=%d oc=%d: ret=%d", small, ic, oc, ret)
				}
				if !bytes.Equal(got, ref) {
					t.Fatalf("small=%d ic=%d oc=%d: mismatch", small, ic, oc)
				}
			}
		}
	}
}

func TestCorruptStreams(t *testing.T) {
	ref, err := os.ReadFile("../../third_party/bzip2/sample3.ref")
	if err != nil {
		t.Fatal(err)
	}
	comp, ret := compressBuff(t, ref, 9, 30)
	if ret != BZ_OK {
		t.Fatal(ret)
	}

	// Bad magic: not a bzip2 stream at all.
	bad := append([]byte(nil), comp...)
	bad[0] = 'X'
	_, ret = decompressBuff(t, bad, len(ref)+10, 0)
	if ret != BZ_DATA_ERROR_MAGIC {
		t.Fatalf("bad magic byte 0: got %d, want BZ_DATA_ERROR_MAGIC", ret)
	}
	for i, b := range []byte{'Z', 'h'} {
		bad = append([]byte(nil), comp...)
		bad[i+1] = b + 1
		_, ret = decompressBuff(t, bad, len(ref)+10, 0)
		if ret != BZ_DATA_ERROR_MAGIC {
			t.Fatalf("bad magic byte %d: got %d, want BZ_DATA_ERROR_MAGIC", i+1, ret)
		}
	}
	// Bad block-size digit.
	bad = append([]byte(nil), comp...)
	bad[3] = '0'
	_, ret = decompressBuff(t, bad, len(ref)+10, 0)
	if ret != BZ_DATA_ERROR_MAGIC {
		t.Fatalf("bad level digit: got %d, want BZ_DATA_ERROR_MAGIC", ret)
	}

	// Corruption past the header must be a data error (CRC or structure).
	dataErrSeen := 0
	for _, pos := range []int{4, 10, 20, len(comp) / 2, len(comp) - 5} {
		bad = append([]byte(nil), comp...)
		bad[pos] ^= 0x40
		_, ret = decompressBuff(t, bad, len(ref)+10, 0)
		if ret == BZ_DATA_ERROR {
			dataErrSeen++
		} else if ret != BZ_OK && ret != BZ_UNEXPECTED_EOF && ret != BZ_OUTBUFF_FULL {
			t.Fatalf("corrupt at %d: unexpected ret %d", pos, ret)
		}
	}
	if dataErrSeen == 0 {
		t.Fatal("no corruption site produced BZ_DATA_ERROR")
	}

	// Truncations: never STREAM_END, no panic.
	for _, cut := range []int{1, 2, 5, 20, len(comp) / 2, len(comp) - 1} {
		_, ret = decompressBuff(t, comp[:cut], len(ref)+10, 0)
		if ret != BZ_UNEXPECTED_EOF {
			t.Fatalf("truncated to %d: got %d, want BZ_UNEXPECTED_EOF", cut, ret)
		}
		_, ret = decompressBuff(t, comp[:cut], len(ref)+10, 1)
		if ret != BZ_UNEXPECTED_EOF {
			t.Fatalf("small truncated to %d: got %d, want BZ_UNEXPECTED_EOF", cut, ret)
		}
	}
}

func hasRun4(d []byte) bool {
	run := 1
	for i := 1; i < len(d); i++ {
		if d[i] == d[i-1] {
			run++
			if run >= 4 {
				return true
			}
		} else {
			run = 1
		}
	}
	return false
}

func TestRandomizedBlocks(t *testing.T) {
	// Build data with no runs of 4 so that its first-stage RLE is the
	// identity and the decoder's derandomization positions line up with
	// data positions.
	var d []byte
	for i := 0; i < 20000; i++ {
		d = append(d, byte(i%251))
	}
	if hasRun4(d) {
		t.Fatal("test data has a run of 4")
	}

	// The mask sequence applied to chain bytes: one BZ_RAND_UPD_MASK per
	// byte, first byte included.
	rNToGo := int32(0)
	rTPos := int32(0)
	dprime := append([]byte(nil), d...)
	for i := range dprime {
		if rNToGo == 0 {
			rNToGo = BZ2_rNums[rTPos]
			rTPos++
			if rTPos == 512 {
				rTPos = 0
			}
		}
		rNToGo--
		if rNToGo == 1 {
			dprime[i] ^= 1
		}
	}
	if hasRun4(dprime) {
		t.Fatal("randomised test data has a run of 4")
	}

	// Compress dprime through the internal state so the CRC over the
	// original (unrandomised) data can be substituted before the block
	// is written, then set the randomisation bit in the output bitstream.
	var strm Stream
	if ret := BZ2_bzCompressInit(&strm, 9, 0, 30); ret != BZ_OK {
		t.Fatal(ret)
	}
	s := strm.state.(*EState)
	for _, b := range dprime {
		addCharToBlock(s, b)
	}
	flushRL(s)
	if int(s.nblock) != len(dprime) {
		t.Fatalf("nblock %d != input len %d: data is not run-free", s.nblock, len(dprime))
	}
	crc := uint32(0)
	bzInitialiseCRC(&crc)
	for _, b := range d {
		bzUpdateCRC(&crc, b)
	}
	s.blockCRC = crc // unfinalised; compressBlock finalises it
	BZ2_compressBlock(s, true)
	out := append([]byte(nil), s.zbits[:s.numZ]...)
	// The randomisation bit follows the byte-aligned stream header (4),
	// block magic (6) and block CRC (4): first bit of byte 14.
	out[14] |= 0x80

	for _, small := range []int{0, 1} {
		back, ret := decompressBuff(t, out, len(d)+10, small)
		if ret != BZ_OK {
			t.Fatalf("small=%d: decompress ret %d", small, ret)
		}
		if !bytes.Equal(back, d) {
			t.Fatalf("small=%d: randomised round trip mismatch (len %d)", small, len(back))
		}
	}
}

// slowHuffmanPrefixForTest is the bit-by-bit canonical decoder of C's
// GET_MTF_VAL, restricted to the first fastBits input bits. It returns
// the fasttab encoding (length<<9|symbol) when decoding finishes validly
// within fastBits bits, and zero otherwise: zero covers both undecided
// longer prefixes and every corrupt-input error path.
func slowHuffmanPrefixForTest(limit, base, perm []int32, minLen int32, bits uint32) uint32 {
	if minLen > fastBits {
		return 0
	}
	zn := minLen
	zvec := int32(bits >> uint(fastBits-zn))
	for zn <= fastBits {
		if zvec <= limit[zn] {
			pi := zvec - base[zn]
			if pi < 0 || pi >= BZ_MAX_ALPHA_SIZE {
				return 0
			}
			return uint32(zn)<<9 | uint32(perm[pi])
		}
		zn++
		if zn > fastBits {
			break
		}
		zvec = (zvec << 1) | int32((bits>>uint(fastBits-zn))&1)
	}
	return 0
}

// TestFastTabMatchesBitByBit exhaustively compares every fast-table entry
// with the bit-by-bit canonical decoder over arbitrary, including invalid
// and oversubscribed, length assignments. Corrupt streams can describe
// such tables; entries for which the slow decoder would consume more
// bits, hit the zn/range error paths, or otherwise fail must stay zero so
// the exact C error behavior is preserved.
func TestFastTabMatchesBitByBit(t *testing.T) {
	rng := rand.New(rand.NewSource(927))
	for _, alphaSize := range []int32{2, 3, 16, 64, BZ_MAX_ALPHA_SIZE} {
		for trial := 0; trial < 200; trial++ {
			var s DState
			minLen := int32(21)
			maxLen := int32(0)
			for i := int32(0); i < alphaSize; i++ {
				var l int32
				switch trial % 5 {
				case 0:
					l = 1 + int32(rng.Intn(20))
				case 1:
					l = 1 + int32(rng.Intn(4))
				case 2:
					l = 8 + int32(rng.Intn(13))
				case 3:
					l = int32(1 + ((int(i)*7 + trial) % 20))
				default:
					l = 10 + int32(rng.Intn(11))
				}
				s.len[0][i] = byte(l)
				if l < minLen {
					minLen = l
				}
				if l > maxLen {
					maxLen = l
				}
			}
			BZ2_hbCreateDecodeTables(
				s.limit[0][:], s.base[0][:], s.perm[0][:], s.len[0][:],
				minLen, maxLen, alphaSize,
			)
			s.minLens[0] = minLen
			s.maxLens[0] = maxLen
			buildFastTab(&s, 0)
			for x := uint32(0); x < 1<<fastBits; x++ {
				want := slowHuffmanPrefixForTest(s.limit[0][:], s.base[0][:], s.perm[0][:], minLen, x)
				if got := s.fasttab[0][x]; got != want {
					t.Fatalf("alpha=%d trial=%d min=%d max=%d bits=%03x: fasttab=%x slow=%x",
						alphaSize, trial, minLen, maxLen, x, got, want)
				}
			}
		}
	}
}

// TestFastBitWindow checks the non-consuming lookahead against the bit
// sequence that GET_BITS would see, including zero-padding past end of
// input, and checks consumeBits against an independent model of the chunk
// sizes of GET_MTF_VAL (minLen bits, then one bit at a time). The byte
// count is the externally visible part that must match C exactly.
func TestFastBitWindow(t *testing.T) {
	rng := rand.New(rand.NewSource(1927))
	for live := int32(0); live <= fastBits+2; live++ {
		for inLen := 0; inLen <= 4; inLen++ {
			for trial := 0; trial < 50; trial++ {
				in := make([]byte, inLen)
				for i := range in {
					in[i] = byte(rng.Intn(256))
				}
				// Choose the low live bits randomly; high bits are stale
				// consumed bits and must be ignored.
				buff := uint32(rng.Intn(1 << 30))
				strm := &Stream{In: in}
				s := &DState{strm: strm, bsBuff: buff, bsLive: live}
				got, gotAvail := s.fastBitWindow()

				var want uint32
				pos := uint(fastBits)
				for bit := int32(0); bit < live && pos > 0; bit++ {
					pos--
					want |= ((buff >> uint(live-1-bit)) & 1) << pos
				}
				for _, b := range in {
					for bit := 7; bit >= 0 && pos > 0; bit-- {
						pos--
						want |= (uint32(b) >> uint(bit) & 1) << pos
					}
				}
				if got != want {
					t.Fatalf("live=%d in=%x buff=%x: window %x want %x", live, in, buff, got, want)
				}
				wantAvail := int32(fastBits)
				if live < fastBits {
					needBytes := int32((fastBits - live + 7) / 8)
					if int32(inLen) < needBytes {
						needBytes = int32(inLen)
					}
					wantAvail = live + needBytes*8
					if wantAvail > fastBits {
						wantAvail = fastBits
					}
				}
				if gotAvail != wantAvail {
					t.Fatalf("live=%d inlen=%d: avail %d want %d", live, inLen, gotAvail, wantAvail)
				}
				if len(strm.In) != inLen {
					t.Fatalf("fastBitWindow consumed input")
				}
			}
		}
	}

	for start := int32(0); start < 8; start++ {
		for minLen := int32(1); minLen <= 15; minLen++ {
			for ln := minLen; ln <= 20; ln++ {
				in := make([]byte, 16)
				strm := &Stream{In: in}
				s := &DState{strm: strm, bsLive: start}
				s.consumeBits(ln)

				// Independent model: consume minLen bits, then ln-minLen
				// single bits. Every GET_BITS pulls whole bytes only while
				// the buffered bits are insufficient.
				live := start
				pulls := 0
				for live < minLen {
					live += 8
					pulls++
				}
				live -= minLen
				for rem := ln - minLen; rem > 0; rem-- {
					for live < 1 {
						live += 8
						pulls++
					}
					live--
				}
				if got := 16 - len(strm.In); got != pulls {
					t.Fatalf("start=%d minLen=%d ln=%d: pulled %d bytes, model %d", start, minLen, ln, got, pulls)
				}
				if s.bsLive != live {
					t.Fatalf("start=%d minLen=%d ln=%d: live %d, model %d", start, minLen, ln, s.bsLive, live)
				}
			}
		}
	}
}

// TestCRC32Fast checks crc32Fast against the byte-at-a-time reference on
// random buffers, lengths around the 8-byte step, and random initial
// values.
func TestCRC32Fast(t *testing.T) {
	rng := rand.New(rand.NewSource(1234))
	for trial := 0; trial < 3000; trial++ {
		n := rng.Intn(70)
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rng.Intn(256))
		}
		crc := uint32(rng.Intn(1<<32 - 1))
		want := crc
		for _, c := range b {
			want = (want << 8) ^ BZ2_crc32Table[(want>>24)^uint32(c)]
		}
		got := crc32Fast(crc, b)
		if got != want {
			t.Fatalf("trial %d len %d: got %08x want %08x", trial, n, got, want)
		}
	}
}
