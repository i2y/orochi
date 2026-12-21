// Tests of the compressor: its output has to be, byte for byte, that of the C
// library that the reference interpreter is linked with.

package zstd

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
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
			if o.end == E_continue && in.Pos == len(in.Src) || o.end != E_continue && r == 0 {
				break
			}
		}
		res.out = append(res.out, out)
		res.hints = append(res.hints, hints)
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
func compareCompress(t *testing.T, ref func(*cRequest) cResult, cctx *CCtx, q *cRequest) {
	t.Helper()
	want := ref(q)
	got := runCompress(cctx, q)
	if want.err != "" || got.err != "" {
		if got.err == "" || !strings.Contains(want.err, got.err) {
			t.Fatalf("%v: error %q, want %q", q, got.err, want.err)
		}
		return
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

// testLevels are the levels of the tests; the translated strategies.
var testStrategies = []Strategy{fast, dfast}

func strategyIsTested(s Strategy) bool { return s <= testStrategies[len(testStrategies)-1] }

// Every level gives what C gives, for sizes on both sides of the limits of the
// tables of levels.
func TestCompressLevels(t *testing.T) {
	ref := startReference(t)
	cctx := CreateCCtx()
	for _, name := range testCorpusNames {
		data := testCorpora()[name]
		for _, level := range []int{-131072, -1000, -20, -5, -1, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22} {
			for _, size := range []int{700, 9000, 100000, 280000} {
				if size == 280000 && level > 19 || !strategyIsTested(getCParams(level, uint64(size), 0).strategy) {
					continue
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
			if !strategyIsTested(getCParams(level, uint64(max(1, size)), 0).strategy) {
				continue
			}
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
func randomRequest(r *rand.Rand, corpora map[string][]byte, names []string, strategies []Strategy, maxLog int) *cRequest {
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
	q.params = append(q.params, [2]int{int(C_strategy), int(strategies[r.Intn(len(strategies))])})
	if r.Intn(2) == 0 {
		param(C_windowLog, 10, 18)
	} else {
		maybe(C_windowLog, 10, 23)
	}
	maybe(C_hashLog, 6, 18)
	maybe(C_chainLog, 6, 18)
	maybe(C_searchLog, 1, 7)
	maybe(C_minMatch, 3, 7)
	if r.Intn(3) == 0 {
		param(C_targetLength, 0, 1<<uint(r.Intn(13)))
	}
	maybe(C_checksumFlag, 0, 1)
	maybe(C_contentSizeFlag, 0, 1)
	maybe(C_dictIDFlag, 0, 1)

	if r.Intn(2) == 0 {
		q.dictMode = 1 + r.Intn(3)
		if q.dict = source(min(16, maxLog)); len(q.dict) < 8 {
			q.dictMode, q.dict = dictNone, nil
		}
		for q.dictMode == dictCDict && !strategyIsTested(getCParams_internal(q.level, CONTENTSIZE_UNKNOWN, len(q.dict), cpm_createCDict).strategy) {
			q.level--
			q.params[0][1]--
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
		q := randomRequest(rand.New(rand.NewSource(int64(seed))), testCorpora(), testCorpusNames, testStrategies, 17)
		q.name = fmt.Sprint("seed ", seed)
		compareCompress(t, ref, cctx, q)
	}
}
