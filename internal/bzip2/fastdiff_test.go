package bzip2

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"testing"
)

// These tests compare the decoder with its fast Huffman tables on against
// the decoder with them off (fastTabDisabled), which is C's bit-by-bit
// decoder. Every call of BZ2_bzDecompress is compared: the return code, the
// input left and the output produced. A corrupt stream must show the same
// trace on both, whatever the chunking of the input and of the output.

type traceRec struct {
	ret     int
	inLeft  int
	outLen  int
	outCRC  uint32
	totalIn uint32
}

func (r traceRec) String() string {
	return fmt.Sprintf("{ret %d inLeft %d out %d crc %08x totalIn %d}", r.ret, r.inLeft, r.outLen, r.outCRC, r.totalIn)
}

func decodeTrace(data []byte, inChunk, outChunk int, small, disable bool) []traceRec {
	fastTabDisabled = disable
	defer func() { fastTabDisabled = false }()
	var strm Stream
	sm := 0
	if small {
		sm = 1
	}
	if BZ2_bzDecompressInit(&strm, 0, sm) != BZ_OK {
		panic("init")
	}
	var trace []traceRec
	pos := 0
	obuf := make([]byte, outChunk)
	totalOut := 0
	for step := 0; step < 1<<24; step++ {
		if len(strm.In) == 0 && pos < len(data) {
			n := min(inChunk, len(data)-pos)
			strm.In = data[pos : pos+n : pos+n]
			pos += n
		}
		strm.Out = obuf
		ret := BZ2_bzDecompress(&strm)
		wrote := outChunk - len(strm.Out)
		totalOut += wrote
		trace = append(trace, traceRec{ret, len(strm.In), wrote, crc32Fast(0, obuf[:wrote]), strm.TotalInLo32})
		if ret != BZ_OK {
			return trace
		}
		if pos >= len(data) && len(strm.In) == 0 && wrote == 0 {
			return trace
		}
		if totalOut > 1<<22 {
			// a block can expand to megabytes; both decoders are cut
			// at the same place
			return trace
		}
	}
	panic("trace did not terminate")
}

func equalTraces(a, b []traceRec) (int, bool) {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return i, false
		}
	}
	return min(len(a), len(b)), len(a) == len(b)
}

// bitWriter builds bzip2 bit streams from scratch, so that tests can make
// block headers the compressor never emits.
type bitWriter struct {
	buf  []byte
	cur  uint32
	nbit int
}

func (w *bitWriter) bits(n int, v uint32) {
	for i := n - 1; i >= 0; i-- {
		w.cur = w.cur<<1 | (v>>uint(i))&1
		w.nbit++
		if w.nbit == 8 {
			w.buf = append(w.buf, byte(w.cur))
			w.cur, w.nbit = 0, 0
		}
	}
}

func (w *bitWriter) flush() []byte {
	for w.nbit != 0 {
		w.bits(1, 0)
	}
	return w.buf
}

// synthStream returns a stream whose block header is well formed up to the
// Huffman tables (which are random, valid or not) followed by random bits.
func synthStream(rng *rand.Rand) []byte {
	var w bitWriter
	w.bits(8, 'B')
	w.bits(8, 'Z')
	w.bits(8, 'h')
	w.bits(8, uint32('0'+1+rng.Intn(2)))
	for _, b := range []uint32{0x31, 0x41, 0x59, 0x26, 0x53, 0x59} {
		w.bits(8, b)
	}
	w.bits(32, rng.Uint32())
	if rng.Intn(4) == 0 {
		w.bits(1, 1) // randomised
	} else {
		w.bits(1, 0)
	}
	orig := uint32(rng.Intn(40))
	if rng.Intn(20) == 0 {
		orig = rng.Uint32() & 0xffffff
	}
	w.bits(24, orig)
	// symbol map: a few ranges in use
	var inUse [256]bool
	nUse := 1 + rng.Intn(12)
	if rng.Intn(5) == 0 {
		nUse = 1 + rng.Intn(256)
	}
	for i := 0; i < nUse; i++ {
		inUse[rng.Intn(256)] = true
	}
	if rng.Intn(60) == 0 {
		inUse = [256]bool{} // nothing in use: BZ_DATA_ERROR
	}
	var in16 [16]bool
	n := 0
	for i := 0; i < 256; i++ {
		if inUse[i] {
			in16[i/16] = true
			n++
		}
	}
	for i := 0; i < 16; i++ {
		if in16[i] {
			w.bits(1, 1)
		} else {
			w.bits(1, 0)
		}
	}
	for i := 0; i < 16; i++ {
		if !in16[i] {
			continue
		}
		for j := 0; j < 16; j++ {
			if inUse[i*16+j] {
				w.bits(1, 1)
			} else {
				w.bits(1, 0)
			}
		}
	}
	alpha := n + 2
	nGroups := 2 + rng.Intn(5) // 2..6
	if rng.Intn(50) == 0 {
		nGroups = rng.Intn(8) // sometimes 0, 1, 7: invalid
	}
	w.bits(3, uint32(nGroups))
	nSel := 8 + rng.Intn(40)
	if rng.Intn(10) == 0 {
		nSel = 1 + rng.Intn(6)
	}
	if rng.Intn(100) == 0 {
		nSel = 0
	}
	w.bits(15, uint32(nSel))
	for i := 0; i < nSel; i++ {
		j := rng.Intn(max(nGroups, 1))
		if rng.Intn(40) == 0 {
			j = nGroups // out of range: BZ_DATA_ERROR
		}
		for k := 0; k < j; k++ {
			w.bits(1, 1)
		}
		w.bits(1, 0)
	}
	for t := 0; t < nGroups; t++ {
		lens := synthLengths(rng, alpha)
		cur := 1 + rng.Intn(20)
		if rng.Intn(30) == 0 {
			cur = rng.Intn(32) // 0 and >20 are errors
		}
		w.bits(5, uint32(cur))
		for i := 0; i < alpha; i++ {
			target := lens[i]
			for cur != target {
				w.bits(1, 1)
				if cur < target {
					w.bits(1, 0)
					cur++
				} else {
					w.bits(1, 1)
					cur--
				}
			}
			w.bits(1, 0)
		}
	}
	// the symbols: random bits
	nb := rng.Intn(400)
	for i := 0; i < nb; i++ {
		w.bits(8, uint32(rng.Intn(256)))
	}
	return w.flush()
}

// synthLengths returns code lengths for alpha symbols: Kraft-complete
// (a valid code), under- or oversubscribed, with lengths up to 20.
func synthLengths(rng *rand.Rand, alpha int) []int {
	lens := make([]int, alpha)
	switch rng.Intn(14) {
	case 0: // all equal
		l := 1 + rng.Intn(20)
		for i := range lens {
			lens[i] = l
		}
	case 1, 2: // random lengths anywhere
		for i := range lens {
			lens[i] = 1 + rng.Intn(20)
		}
	case 3: // skewed long
		for i := range lens {
			lens[i] = 8 + rng.Intn(13)
		}
	default:
		// a complete code by repeated splitting of the longest leaf
		ls := []int{1, 1}
		for len(ls) < alpha {
			// split a random leaf
			k := rng.Intn(len(ls))
			if rng.Intn(3) != 0 {
				// prefer deep leaves
				best := k
				for i := range ls {
					if ls[i] > ls[best] {
						best = i
					}
				}
				if rng.Intn(2) == 0 {
					k = best
				}
			}
			if ls[k] >= 20 {
				continue
			}
			ls[k]++
			ls = append(ls, ls[k])
		}
		rng.Shuffle(len(ls), func(i, j int) { ls[i], ls[j] = ls[j], ls[i] })
		copy(lens, ls)
		if rng.Intn(8) == 0 {
			lens[rng.Intn(alpha)] = 1 + rng.Intn(20) // break completeness
		}
	}
	return lens
}

func mutate(rng *rand.Rand, comp []byte) []byte {
	bad := append([]byte(nil), comp...)
	hdrLimit := min(len(bad), 400)
	pos := func() int {
		if rng.Intn(3) != 0 {
			return rng.Intn(hdrLimit)
		}
		return rng.Intn(len(bad))
	}
	switch rng.Intn(9) {
	case 0, 1, 2:
		for k := rng.Intn(3); k >= 0; k-- {
			bad[pos()] ^= 1 << uint(rng.Intn(8))
		}
	case 3:
		return bad[:rng.Intn(len(bad)+1)]
	case 4:
		p := pos()
		bad[p] = byte(rng.Intn(256))
	case 5:
		p := pos()
		bad[p] = 0xff
	case 6:
		p := pos()
		bad = append(bad[:p], bad[min(p+1+rng.Intn(3), len(bad)):]...)
	case 7:
		p := pos()
		ins := make([]byte, 1+rng.Intn(4))
		rng.Read(ins)
		bad = append(bad[:p], append(ins, bad[p:]...)...)
	case 8:
		p := pos()
		n := min(1+rng.Intn(16), len(bad)-p)
		for i := 0; i < n; i++ {
			bad[p+i] = byte(rng.Intn(256))
		}
	}
	return bad
}

func fuzzInput(rng *rand.Rand) []byte {
	n := rng.Intn(3000)
	switch rng.Intn(5) {
	case 0:
		b := make([]byte, n)
		rng.Read(b)
		return b
	case 1:
		return make([]byte, n)
	case 2:
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rng.Intn(4))
		}
		return b
	case 3:
		var b []byte
		for len(b) < n {
			c := byte(rng.Intn(6))
			for k := rng.Intn(300); k >= 0; k-- {
				b = append(b, c)
			}
		}
		return b[:n]
	default:
		b := make([]byte, n)
		for i := range b {
			b[i] = byte('a' + rng.Intn(26) + (rng.Intn(3) / 2 * 0))
			if rng.Intn(7) == 0 {
				b[i] = ' '
			}
		}
		return b
	}
}

var inChunks = []int{1, 2, 3, 4, 5, 7, 8, 13, 63, 64, 1000, 1 << 20}
var outChunks = []int{1, 2, 3, 64, 1000, 1 << 17}

func fuzzCount(def int) int {
	if s := os.Getenv("BZ_FUZZ_N"); s != "" {
		if n, err := strconv.Atoi(s); err == nil {
			return n
		}
	}
	return def
}

func fuzzSeed(def int64) int64 {
	if s := os.Getenv("BZ_FUZZ_SEED"); s != "" {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n*10 + def
		}
	}
	return def
}

func checkSame(t *testing.T, label string, data []byte, rng *rand.Rand) {
	t.Helper()
	ic := inChunks[rng.Intn(len(inChunks))]
	oc := outChunks[rng.Intn(len(outChunks))]
	if rng.Intn(4) == 0 {
		oc = 1 << 17
	}
	small := rng.Intn(6) == 0
	a := decodeTrace(data, ic, oc, small, false)
	b := decodeTrace(data, ic, oc, small, true)
	diffStats[fmt.Sprintf("final ret %d", a[len(a)-1].ret)]++
	diffStats[fmt.Sprintf("calls>3: %v", len(a) > 3)]++
	for _, r := range a {
		if r.outLen > 0 {
			diffStats["streams with output before the last call"]++
			break
		}
	}
	if i, ok := equalTraces(a, b); !ok {
		t.Fatalf("%s: fast and bit-by-bit differ at call %d (in chunk %d, out chunk %d, small %v, %d bytes): fast %v, slow %v",
			label, i, ic, oc, small, len(data), tail(a, i), tail(b, i))
	}
}

var diffStats = map[string]int{}

func logStats(t *testing.T) {
	t.Helper()
	for k, v := range diffStats {
		t.Logf("%s: %d", k, v)
	}
	clear(diffStats)
}

func tail(a []traceRec, i int) string {
	if i < len(a) {
		return a[i].String()
	}
	return "(ended)"
}

func TestFastTabDifferentialMutated(t *testing.T) {
	n := fuzzCount(300)
	rng := rand.New(rand.NewSource(fuzzSeed(1)))
	for it := 0; it < n; it++ {
		in := fuzzInput(rng)
		comp, ret := compressBuff(t, in, 1+rng.Intn(2), 30)
		if ret != BZ_OK {
			t.Fatal(ret)
		}
		for k := 0; k < 4; k++ {
			checkSame(t, fmt.Sprintf("mutated %d/%d", it, k), mutate(rng, comp), rng)
		}
	}
	logStats(t)
}

func TestFastTabDifferentialSynthetic(t *testing.T) {
	n := fuzzCount(300)
	rng := rand.New(rand.NewSource(fuzzSeed(2)))
	for it := 0; it < n; it++ {
		data := synthStream(rng)
		for k := 0; k < 3; k++ {
			checkSame(t, fmt.Sprintf("synthetic %d/%d", it, k), data, rng)
		}
	}
	logStats(t)
}

// Valid streams must decode to the input in every chunking, fast or not.
func TestFastTabDifferentialValid(t *testing.T) {
	n := fuzzCount(100) / 4
	rng := rand.New(rand.NewSource(fuzzSeed(3)))
	for it := 0; it < n; it++ {
		in := fuzzInput(rng)
		comp, ret := compressBuff(t, in, 1+rng.Intn(9), 30)
		if ret != BZ_OK {
			t.Fatal(ret)
		}
		checkSame(t, fmt.Sprintf("valid %d", it), comp, rng)
	}
}
