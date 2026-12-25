// Tests of the compressor: its output has to be, byte for byte, that of the C
// library that the reference interpreter is linked with.

package zstd

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// cOp is one call of the compress method.
type cOp struct {
	src []byte
	end EndDirective
	// cap is the size of the output buffers; 0 is the bound of src for the first
	// buffer and 32 KB for the next ones, as in the module.
	cap int
}

const (
	dictNone = iota
	dictLoad
	dictCDict
	dictPrefix
)

// cRequest is a use of a context.
type cRequest struct {
	name     string
	params   [][2]int
	dictMode int
	level    int // of the CDict
	dict     []byte
	pledged  int // -1: not given
	ops      []cOp
	joined   bool // compare the output of all the ops together
}

func (q *cRequest) String() string {
	s := fmt.Sprintf("%s params=%v dict=(%d, level %d, %d bytes) pledged=%d ops:", q.name, q.params, q.dictMode, q.level, len(q.dict), q.pledged)
	for i, o := range q.ops {
		if i == 12 {
			return s + fmt.Sprintf(" ...%d", len(q.ops))
		}
		s += fmt.Sprintf(" (%d, %d, cap %d)", len(o.src), o.end, o.cap)
	}
	return s
}

// cResult is what a request gave: the output of every op, and the first error,
// which ends it.
type cResult struct {
	out   [][]byte
	hints []uint64 // the results of CompressStream2, folded
	err   string

	corrections uint32 // how often the indices were reduced
}

// runCompress does the request with cctx, which it resets.
func runCompress(cctx *CCtx, q *cRequest) (res cResult) {
	cctx.Reset(Reset_session_and_parameters)
	defer cctx.Reset(Reset_session_and_parameters)
	fail := func(err error) bool {
		if err != nil {
			res.err = GetErrorName(err)
		}
		return err != nil
	}
	for _, p := range q.params {
		if fail(cctx.SetParameter(CParameter(p[0]), p[1])) {
			return res
		}
	}
	var err error
	switch q.dictMode {
	case dictLoad:
		err = cctx.LoadDictionary(q.dict)
	case dictCDict:
		cdict := CreateCDict(q.dict, q.level)
		if cdict == nil {
			res.err = "Failed to create a ZSTD_CDict"
			return res
		}
		err = cctx.RefCDict(cdict)
	case dictPrefix:
		err = cctx.RefPrefix(q.dict)
	}
	if fail(err) {
		return res
	}
	if q.pledged >= 0 && fail(cctx.SetPledgedSrcSize(uint64(q.pledged))) {
		return res
	}
	for _, o := range q.ops {
		in := InBuffer{Src: o.src}
		var out []byte
		var hints uint64
		for {
			size := o.cap
			if size == 0 {
				size = 32 * KB
				if len(out) == 0 {
					size = CompressBound(len(o.src))
				}
			}
			ob := OutBuffer{Dst: make([]byte, size)}
			r, err := cctx.CompressStream2(&ob, &in, o.end)
			out = append(out, ob.Dst[:ob.Pos]...)
			if fail(err) {
				return res
			}
			hints = hints*31 + r
			if r == 0 || q.joined && o.end == E_continue && in.Pos == len(in.Src) && ob.Pos < len(ob.Dst) {
				break // as the module does it with workers
			}
		}
		res.out = append(res.out, out)
		res.hints = append(res.hints, hints)
		if cctx.cctxWork != nil {
			res.corrections = cctx.blockState.matchState.window.nbOverflowCorrections
		}
	}
	return res
}

// refScript compresses with the reference interpreter. It reads requests from
// stdin, and writes for each one the outputs and the error.
const refScript = `
import sys, struct
try:
    import _zstd
except ImportError:
    sys.exit(3)
if _zstd.zstd_version != '1.6.0':
    sys.exit(3)
from compression import zstd
inp, outp = sys.stdin.buffer, sys.stdout.buffer
def num():
    return struct.unpack('<i', inp.read(4))[0]
def data():
    return inp.read(num())
def put(b):
    outp.write(struct.pack('<i', len(b)))
    outp.write(b)
while True:
    head = inp.read(4)
    if not head:
        break
    params = {}
    for _ in range(struct.unpack('<i', head)[0]):
        k = num()
        params[k] = num()
    mode, level, dic, pledged = num(), num(), data(), num()
    ops = [(num(), data()) for _ in range(num())]
    outs, err = [], ''
    try:
        zd = None
        if mode:
            zd = zstd.ZstdDict(dic, is_raw=True)
            if mode == 1:
                zd = zd.as_undigested_dict
            elif mode == 2:
                zd = zd.as_digested_dict
            else:
                zd = zd.as_prefix
        c = zstd.ZstdCompressor(options=params, zstd_dict=zd)
        if pledged >= 0:
            c.set_pledged_input_size(pledged)
        for end, src in ops:
            outs.append(c.compress(src, end))
    except zstd.ZstdError as e:
        err = str(e)
    except ValueError as e:
        err = 'ValueError: ' + str(e)
    outp.write(struct.pack('<i', len(outs)))
    for o in outs:
        put(o)
    put(err.encode())
    outp.flush()
`

// startReference runs refScript, and returns a function that does a request
// with it. The test is skipped if there is no interpreter with the C library of
// this version.
func startReference(t *testing.T) func(q *cRequest) cResult {
	cmd := cpytest.Command(t, "-c", refScript)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stdin.Close()
		cmd.Wait()
	})
	w := bufio.NewWriterSize(stdin, 1<<16)
	r := bufio.NewReaderSize(stdout, 1<<16)
	first := true
	num := func() int {
		var b [4]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			cmd.Wait()
			if first && cmd.ProcessState.ExitCode() == 3 {
				t.Skip("the reference interpreter has no zstd " + VERSION_STRING)
			}
			t.Fatalf("the reference interpreter: %v\n%s", err, stderr.Bytes())
		}
		first = false
		return int(int32(binary.LittleEndian.Uint32(b[:])))
	}
	data := func() []byte {
		b := make([]byte, num())
		io.ReadFull(r, b)
		return b
	}
	return func(q *cRequest) (res cResult) {
		// The writes fail if the interpreter ended; the read tells why.
		var head []byte
		put := func(v int) { head = binary.LittleEndian.AppendUint32(head, uint32(v)) }
		put(len(q.params))
		for _, p := range q.params {
			put(p[0])
			put(p[1])
		}
		put(q.dictMode)
		put(q.level)
		put(len(q.dict))
		head = append(head, q.dict...)
		put(q.pledged)
		put(len(q.ops))
		w.Write(head)
		for _, o := range q.ops {
			head = head[:0]
			put(int(o.end))
			put(len(o.src))
			w.Write(head)
			w.Write(o.src)
		}
		w.Flush()
		for range num() {
			res.out = append(res.out, data())
		}
		res.err = string(data())
		return res
	}
}

// compareCompress does the request with both.
func compareCompress(t *testing.T, ref func(*cRequest) cResult, cctx *CCtx, q *cRequest) (got cResult) {
	t.Helper()
	want := ref(q)
	got = runCompress(cctx, q)
	if want.err != "" || got.err != "" {
		if got.err == "" || !strings.Contains(want.err, got.err) {
			t.Fatalf("%v: error %q, want %q", q, got.err, want.err)
		}
		return got
	}
	if q.joined {
		got.out = [][]byte{bytes.Join(got.out, nil)}
		want.out = [][]byte{bytes.Join(want.out, nil)}
	}
	for i := range want.out {
		g, w := got.out[i], want.out[i]
		if !bytes.Equal(g, w) {
			d := 0
			for d < len(g) && d < len(w) && g[d] == w[d] {
				d++
			}
			t.Fatalf("%v: op %d gives %d bytes, want %d; the first difference is at %d", q, i, len(g), len(w), d)
		}
	}
	checkRoundTrip(t, q, got)
	return got
}

// checkRoundTrip decompresses the output of a request.
func checkRoundTrip(t *testing.T, q *cRequest, res cResult) {
	t.Helper()
	dctx := CreateDCtx()
	defer dctx.Free()
	var err error
	switch q.dictMode {
	case dictLoad, dictCDict:
		err = dctx.LoadDictionary(q.dict)
	case dictPrefix:
		err = dctx.RefPrefix(q.dict)
	}
	var want, out []byte
	for _, o := range q.ops {
		want = append(want, o.src...)
	}
	in := InBuffer{Src: bytes.Join(res.out, nil)}
	buf := make([]byte, 1<<17)
	for err == nil {
		ob := OutBuffer{Dst: buf}
		_, err = dctx.DecompressStream(&ob, &in)
		out = append(out, buf[:ob.Pos]...)
		if in.Pos == len(in.Src) && ob.Pos < len(buf) {
			break
		}
	}
	if err != nil || !bytes.Equal(out, want) {
		t.Fatalf("%v: decompressed to %d bytes, want %d: %v", q, len(out), len(want), err)
	}
}

// testCorpora returns data of many kinds, by name; each has 200 KB at least.
var testCorpora = sync.OnceValue(func() map[string][]byte {
	const size = 300 << 10
	r := rand.New(rand.NewSource(1))
	m := map[string][]byte{"zeros": make([]byte, size)}

	// source text: the files of this package
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		b, _ := os.ReadFile(f)
		m["source"] = append(m["source"], b...)
	}

	words := make([]string, 2000)
	for i := range words {
		for range 2 + r.Intn(9) {
			words[i] += string(rune('a' + r.Intn(5)*r.Intn(6)))
		}
	}
	for len(m["words"]) < size {
		m["words"] = append(m["words"], words[int(r.ExpFloat64()*150)%len(words)]+" "...)
	}

	random := make([]byte, size)
	r.Read(random)
	m["random"] = random

	periodic := make([]byte, size)
	for i := range periodic {
		periodic[i] = byte(i % 251 * (i >> 14))
	}
	m["periodic"] = periodic

	few := make([]byte, size)
	for i := range few {
		few[i] = "abcdefgh"[r.Intn(8)&r.Intn(8)]
	}
	m["few symbols"] = few

	for i := 0; len(m["records"]) < size; i++ {
		b := fmt.Appendf(m["records"], "%d,%d,item%d,%x\n", i, r.Intn(1000), i%37, r.Uint32())
		m["records"] = binary.LittleEndian.AppendUint32(b, uint32(i*7))
	}

	// parts of the others, and of itself
	var mixed []byte
	for len(mixed) < size {
		s := mixed
		if k := r.Intn(6); k < 5 || len(mixed) < 1000 {
			s = m[[]string{"zeros", "source", "words", "random", "records"}[k%5]]
		}
		n := 1 + r.Intn(min(len(s)-1, 1<<uint(4+r.Intn(12))))
		o := r.Intn(len(s) - n)
		mixed = append(mixed, append([]byte(nil), s[o:o+n]...)...)
	}
	m["mixed"] = mixed
	return m
})

var testCorpusNames = []string{"source", "words", "random", "zeros", "periodic", "few symbols", "records", "mixed"}

// Every level gives what C gives, for sizes on both sides of the limits of the
// tables of levels.
func TestCompressLevels(t *testing.T) {
	ref := startReference(t)
	cctx := CreateCCtx()
	for _, name := range testCorpusNames {
		data := testCorpora()[name]
		for _, level := range []int{-131072, -1000, -20, -5, -1, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22} {
			for _, size := range []int{700, 9000, 40000, 140000, 280000} {
				if size > 100000 && level > 12 && name != "mixed" {
					continue // it takes long
				}
				compareCompress(t, ref, cctx, &cRequest{
					name:    name,
					params:  [][2]int{{int(C_compressionLevel), level}, {int(C_checksumFlag), 1}},
					pledged: -1,
					ops:     []cOp{{src: data[1000:min(len(data), 1000+size)], end: E_end}},
				})
			}
		}
	}
}

// Every small size.
func TestCompressShort(t *testing.T) {
	ref := startReference(t)
	cctx := CreateCCtx()
	for _, name := range testCorpusNames {
		data := testCorpora()[name][5000:]
		for size := 0; size <= 300; size++ {
			level := []int{-7, 1, 3, 5, 6, 8, 13, 16, 17, 19}[size%10]
			compareCompress(t, ref, cctx, &cRequest{
				name:    name,
				params:  [][2]int{{int(C_compressionLevel), level}},
				pledged: -1,
				ops:     []cOp{{src: data[:size], end: E_end}},
			})
		}
	}
}

// randomRequest makes a request of random parameters, dictionary, pieces and
// flushes, for sources of less than 1<<maxLog bytes.
func randomRequest(r *rand.Rand, corpora map[string][]byte, names []string, maxLog int) *cRequest {
	q := &cRequest{pledged: -1}
	param := func(p CParameter, lo, hi int) {
		q.params = append(q.params, [2]int{int(p), lo + r.Intn(hi-lo+1)})
	}
	maybe := func(p CParameter, lo, hi int) {
		if r.Intn(3) == 0 {
			param(p, lo, hi)
		}
	}
	source := func(maxLog int) []byte {
		b := corpora[names[r.Intn(len(names))]]
		n := min(r.Intn(1<<uint(1+r.Intn(maxLog))), len(b)-1)
		o := r.Intn(len(b) - n)
		return b[o : o+n]
	}

	q.level = r.Intn(30) - 7
	param(C_compressionLevel, q.level, q.level)
	param(C_strategy, int(fast), int(btultra2))
	if r.Intn(2) == 0 {
		param(C_windowLog, 10, 18)
	} else {
		param(C_windowLog, 10, 23) // the default is 27 for long distance matching
	}
	if q.level > 12 { // the tables are large
		param(C_hashLog, 6, 18)
		param(C_chainLog, 6, 18)
	} else {
		maybe(C_hashLog, 6, 18)
		maybe(C_chainLog, 6, 18)
	}
	maybe(C_searchLog, 1, 7)
	maybe(C_minMatch, 3, 7)
	if r.Intn(3) == 0 {
		param(C_targetLength, 0, 1<<uint(r.Intn(13)))
	}
	maybe(C_checksumFlag, 0, 1)
	maybe(C_contentSizeFlag, 0, 1)
	maybe(C_dictIDFlag, 0, 1)
	if r.Intn(4) == 0 {
		param(C_enableLongDistanceMatching, 0, 1)
		maybe(C_ldmHashLog, 6, 20)
		maybe(C_ldmMinMatch, 4, 100)
		maybe(C_ldmBucketSizeLog, 1, 8)
		maybe(C_ldmHashRateLog, 0, 8)
	}
	if r.Intn(4) == 0 {
		param(C_targetCBlockSize, 1, 1<<uint(10+r.Intn(8)))
	}
	if r.Intn(4) == 0 { // parameters without a name in Python
		maybe(c_forceMaxWindow, 0, 1)
		maybe(c_forceAttachDict, 0, 3)
		maybe(c_literalCompressionMode, 0, 2)
		maybe(c_srcSizeHint, 0, 1<<20)
		maybe(c_enableDedicatedDictSearch, 0, 1)
		maybe(c_splitAfterSequences, 0, 2)
		maybe(c_useRowMatchFinder, 0, 2)
		maybe(c_deterministicRefPrefix, 0, 1)
		maybe(c_maxBlockSize, 1024, 1<<17)
		maybe(c_blockSplitterLevel, 0, 6)
	}

	if r.Intn(2) == 0 {
		q.dictMode = 1 + r.Intn(3)
		if q.dict = source(min(16, maxLog)); len(q.dict) < 8 {
			q.dictMode, q.dict = dictNone, nil
		}
	}

	for f := range 1 + r.Intn(2) {
		src := source(maxLog)
		if len(q.dict) > 0 && r.Intn(4) == 0 { // the end of the dictionary too
			src = append(append([]byte(nil), src...), q.dict[r.Intn(len(q.dict)):]...)
		}
		if r.Intn(3) == 0 {
			q.ops = append(q.ops, cOp{src: src, end: E_end})
			continue
		}
		if f == 0 && r.Intn(4) == 0 {
			q.pledged = len(src)
			if r.Intn(5) == 0 {
				q.pledged += r.Intn(3)
			}
		}
		pieceLog := uint(1 + r.Intn(maxLog))
		for len(src) > 0 {
			n := min(len(src), 1+r.Intn(1<<pieceLog))
			o := cOp{src: src[:n]}
			if r.Intn(4) == 0 {
				o.end = E_flush
			}
			if r.Intn(8) == 0 {
				o.cap = max(20, r.Intn(1<<uint(5+r.Intn(12))))
			}
			q.ops = append(q.ops, o)
			src = src[n:]
		}
		q.ops = append(q.ops, cOp{end: E_end})
	}
	return q
}

func TestCompressRandom(t *testing.T) {
	ref := startReference(t)
	cctx := CreateCCtx()
	for seed := range 300 {
		q := randomRequest(rand.New(rand.NewSource(int64(seed))), testCorpora(), testCorpusNames, 17)
		q.name = fmt.Sprint("seed ", seed)
		compareCompress(t, ref, cctx, q)
	}
}

// Every number of a parameter, at and between its bounds and outside, is
// accepted or refused as in C, and has the same effect. The parameters without a
// name in Python can be given by their number.
func TestCompressParameters(t *testing.T) {
	ref := startReference(t)
	cctx := CreateCCtx()
	src := testCorpora()["source"][:3000]
	accepted := 0
	for _, keys := range [][2]int{{98, 110}, {128, 132}, {158, 166}, {198, 204}, {398, 404}, {498, 502}, {998, 1021}, {8, 12}, {0, 2}} {
		for key := keys[0]; key <= keys[1]; key++ {
			values := []int{math.MinInt32, -1, 0, 1, 2, 3, 7, 1000, 100000, math.MaxInt32}
			if b, err := CParamGetBounds(CParameter(key)); err == nil {
				values = append(values, b.LowerBound-1, b.LowerBound, (b.LowerBound+b.UpperBound)/2, b.UpperBound)
				if b.UpperBound < math.MaxInt32 {
					values = append(values, b.UpperBound+1)
				}
			}
			for _, value := range values {
				q := &cRequest{name: "parameter", params: [][2]int{{key, value}}, pledged: -1, ops: []cOp{{src: src, end: E_end}}}
				if key == int(c_format) && value == int(f_zstd1_magicless) {
					continue // checkRoundTrip cannot read it
				}
				want := ref(q)
				if strings.Contains(want.err, "illegal compression level") {
					continue // the module checks the level itself
				}
				if strings.HasPrefix(want.err, "ValueError") {
					if err := cctx.SetParameter(CParameter(key), value); err == nil {
						t.Errorf("parameter %d = %d is accepted, want %s", key, value, want.err)
					}
					cctx.Reset(Reset_session_and_parameters)
					continue
				}
				accepted++
				compareCompress(t, ref, cctx, q)
			}
		}
	}
	t.Log(accepted, "accepted")
}

// The output of the multithreaded compressor depends on the number of workers
// only by the size of the jobs, not on the time that they take.
func TestCompressWorkers(t *testing.T) {
	ref := startReference(t)
	cctx := CreateCCtx()
	var src []byte
	for _, name := range testCorpusNames {
		b := testCorpora()[name]
		src = append(src, b[:min(len(b), 250<<10)]...)
	}
	for seed := range 24 {
		r := rand.New(rand.NewSource(int64(seed)))
		q := &cRequest{
			name:    fmt.Sprint("seed ", seed),
			params:  [][2]int{{int(C_strategy), 1 + seed%6}, {int(C_windowLog), 10 + r.Intn(10)}, {int(C_nbWorkers), 1 + r.Intn(4)}},
			pledged: -1,
			joined:  true,
		}
		param := func(p CParameter, lo, hi int) {
			if r.Intn(2) == 0 {
				q.params = append(q.params, [2]int{int(p), lo + r.Intn(hi-lo+1)})
			}
		}
		param(C_jobSize, 1, 1<<20)
		param(C_overlapLog, 0, 9)
		param(C_checksumFlag, 0, 1)
		param(C_enableLongDistanceMatching, 0, 1)
		param(C_targetCBlockSize, 0, 20000)
		param(c_rsyncable, 0, 1)
		if r.Intn(3) == 0 {
			q.dictMode = 1 + r.Intn(3)
			q.level = 1 + r.Intn(8)
			q.params = append(q.params, [2]int{int(C_compressionLevel), q.level}) // that of the CDict in Python
			q.dict = src[r.Intn(1<<20):][:1+r.Intn(100000)]
		}
		data := src[r.Intn(len(src)/2):]
		if r.Intn(3) == 0 {
			q.pledged = len(data)
		}
		for len(data) > 0 && r.Intn(5) != 0 {
			n := min(len(data), 1+r.Intn(1<<20))
			q.ops = append(q.ops, cOp{src: data[:n], end: EndDirective(r.Intn(8) / 7)})
			data = data[n:]
		}
		q.ops = append(q.ops, cOp{src: data, end: E_end})
		compareCompress(t, ref, cctx, q)
	}
}

// The indices of positions are reduced before they go beyond 32 bits. The
// result is the same with a low limit.
func TestCompressIndexOverflow(t *testing.T) {
	ref := startReference(t)
	cctx := CreateCCtx()
	defer func(limit uint32) { CURRENT_MAX = limit }(CURRENT_MAX)
	CURRENT_MAX = 1 << 19
	corrections := uint32(0)
	for seed := range 18 {
		r := rand.New(rand.NewSource(int64(seed)))
		var src []byte
		for len(src) < 2<<20 {
			b := testCorpora()[testCorpusNames[r.Intn(len(testCorpusNames))]]
			n := 1 + r.Intn(200000)
			src = append(src, b[r.Intn(len(b)-n):][:n]...)
		}
		q := &cRequest{
			name:    fmt.Sprint("seed ", seed),
			params:  [][2]int{{int(C_strategy), 1 + seed%9}, {int(C_windowLog), 10 + r.Intn(8)}, {int(C_chainLog), 6 + r.Intn(11)}, {int(C_searchLog), 1 + r.Intn(5)}},
			pledged: -1,
		}
		if seed%3 == 0 {
			q.params = append(q.params, [2]int{int(C_enableLongDistanceMatching), 1})
		}
		for len(src) > 0 {
			n := min(len(src), 1+r.Intn(1<<20))
			q.ops = append(q.ops, cOp{src: src[:n], end: EndDirective(r.Intn(2))})
			src = src[n:]
		}
		q.ops = append(q.ops, cOp{end: E_end})
		corrections += compareCompress(t, ref, cctx, q).corrections
	}
	if corrections == 0 {
		t.Error("no correction")
	}
}

// The reads of the match finders stay between the start and the length of their
// slice, whatever the index: what lies between the length and the capacity is
// left over from other data.
func TestReadBounds(t *testing.T) {
	array := make([]byte, 64)
	for i := range array {
		array[i] = byte(i * 7)
	}
	ok := func(f func()) (ok bool) {
		defer func() { ok = recover() == nil }()
		f()
		return
	}
	for n := range 32 {
		b := array[8 : 8+n] // there is memory on both sides
		for i := -9; i <= n+1; i++ {
			var v32 uint32
			var v64 uint64
			if got, want := ok(func() { v32 = readLE32(b, i) }), i >= 0 && i+4 <= n; got != want {
				t.Fatalf("readLE32 at %d of %d bytes: read %v", i, n, got)
			} else if want && v32 != binary.LittleEndian.Uint32(b[i:]) {
				t.Fatalf("readLE32 at %d of %d bytes = %#x", i, n, v32)
			}
			if got, want := ok(func() { v64 = readLE64(b, i) }), i >= 0 && i+8 <= n; got != want {
				t.Fatalf("readLE64 at %d of %d bytes: read %v", i, n, got)
			} else if want && v64 != binary.LittleEndian.Uint64(b[i:]) {
				t.Fatalf("readLE64 at %d of %d bytes = %#x", i, n, v64)
			}
			for limit := max(i, 0) + 1; limit <= n+1; limit++ {
				want := i >= 0 && limit <= n
				if got := ok(func() { count(b, i, array, 8, limit) }); got != want {
					t.Fatalf("count from %d to %d of %d bytes: read %v", i, limit, n, got)
				}
				if got := ok(func() { count(array, 8, b, i, 8+limit-i) }); got != want {
					t.Fatalf("count of a match from %d to %d of %d bytes: read %v", i, limit, n, got)
				}
			}
		}
	}
	for n := range 40 {
		a, b := make([]byte, n), make([]byte, n)
		for differs := 0; differs <= n; differs++ {
			clear(b)
			if differs < n {
				b[differs] = 1 << (differs & 7)
			}
			if got := count(a, 0, b, 0, n); got != differs {
				t.Fatalf("count of %d bytes = %d, not %d", n, got, differs)
			}
		}
	}
}

// TestCompressWorkersMemory checks that many workers cost no memory for the
// sections of the input that a short input does not have.
func TestCompressWorkersMemory(t *testing.T) {
	cctx := CreateCCtx()
	if err := cctx.SetParameter(C_nbWorkers, 200); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	dst := make([]byte, 1<<20)
	in, out := InBuffer{Src: make([]byte, 100000)}, OutBuffer{Dst: dst}
	for {
		left, err := cctx.CompressStream2(&out, &in, E_end)
		if err != nil {
			t.Fatal(err)
		}
		if left == 0 {
			break
		}
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 200<<20 {
		t.Errorf("it allocated %d MiB", got>>20)
	}
}

// TestCompressWorkerPanics makes a worker panic in the part of its job that the others
// wait for: guard gets the panic, and the compression fails and does not wait for ever.
func TestCompressWorkerPanics(t *testing.T) {
	cctx := CreateCCtx()
	if err := cctx.SetParameter(C_nbWorkers, 2); err != nil {
		t.Fatal(err)
	}
	panics := make(chan any, 10)
	cctx.GuardWorkers(func(f func()) {
		defer func() {
			if r := recover(); r != nil {
				panics <- r
			}
		}()
		f()
	})
	src := make([]byte, 1000)
	out := OutBuffer{Dst: make([]byte, 1<<20)}
	if _, err := cctx.CompressStream2(&out, &InBuffer{Src: src}, E_continue); err != nil {
		t.Fatal(err)
	}
	serial := &cctx.mtctx.serial
	serial.params.fParams.checksumFlag = true
	serial.xxhState.memsize = -1000
	for left, err := uint64(1), error(nil); err == nil; {
		if left == 0 {
			t.Fatal("the compression of a job that panicked did not fail")
		}
		left, err = cctx.CompressStream2(&out, &InBuffer{Src: src}, E_flush)
	}
	if len(panics) == 0 {
		t.Error("the guard got no panic")
	}
	// The context works for another frame.
	if err := cctx.Reset(Reset_session_only); err != nil {
		t.Fatal(err)
	}
	out.Pos = 0
	for left, err := uint64(1), error(nil); left != 0; {
		if left, err = cctx.CompressStream2(&out, &InBuffer{Src: src}, E_end); err != nil {
			t.Fatal(err)
		}
	}
}
