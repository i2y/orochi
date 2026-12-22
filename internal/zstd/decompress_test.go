package zstd

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// testdata/decompress.bin has calls of ZSTD_decompressStream and what libzstd
// 1.6.0 (macOS, arm64) returned for them: frames of many levels, parameters and
// dictionaries, frames put together from random literals and sequences, and
// damaged ones of both kinds. testdata/decompress.c is the program that made the
// results; it does the same calls as streamCase.run. All texts, dictionaries and
// damages come from random generators, nothing is taken from another source.
//
// The file starts with the number of dictionaries and the dictionaries; then
// comes case after case. A number is a uvarint, a string has its length before
// it.

type streamCase struct {
	params   [][2]int
	dictMode int // 0: none, 1: LoadDictionary, 2: RefDDict, 3: RefPrefix, 4: RefDDict with dict and dict2
	dict     []byte
	dict2    []byte
	inChunk  int // each call gets so many bytes of src more, 0: all
	outSize  int // the size of the output buffer
	limit    int // stop after so many bytes of output
	src      []byte
	want     streamResult
}

type streamResult struct {
	last  uint64 // of the last call: the hint, or 1<<63 + the error
	calls uint64
	total uint64 // size of the output
	hash  uint64 // of the results of all calls and the output
}

func (r streamResult) String() string {
	last := fmt.Sprint(r.last)
	if r.last>>63 != 0 {
		last = strconv.Quote(ErrorCode(r.last).Error())
	}
	return fmt.Sprintf("%s after %d calls and %d bytes, hash %x", last, r.calls, r.total, r.hash)
}

// traceHash is FNV-1a, with words of 8 bytes for the output.
type traceHash uint64

func (h *traceHash) number(v uint64) {
	for range 8 {
		*h = (*h ^ traceHash(v&255)) * 1099511628211
		v >>= 8
	}
}

func (h *traceHash) output(p []byte) {
	for ; len(p) >= 8; p = p[8:] {
		*h = (*h ^ traceHash(binary.LittleEndian.Uint64(p))) * 1099511628211
		*h ^= *h >> 29
	}
	for _, c := range p {
		*h = (*h ^ traceHash(c)) * 1099511628211
	}
}

func (h *traceHash) result(size int, err error) uint64 {
	v := uint64(size)
	if err != nil {
		v = 1<<63 | uint64(err.(ErrorCode))
	}
	h.number(v)
	return v
}

func (h *traceHash) bool(b bool) {
	if b {
		h.number(1)
	} else {
		h.number(0)
	}
}

func (c *streamCase) run() streamResult {
	h := traceHash(14695981039346656037)
	var res streamResult
	dctx := CreateDCtx()
	defer dctx.Free()
	stable := false
	for _, p := range c.params {
		err := dctx.SetParameter(DParameter(p[0]), p[1])
		h.result(0, err)
		if DParameter(p[0]) == D_stableOutBuffer && err == nil {
			stable = p[1] == 1
		}
	}
	switch c.dictMode {
	case 1:
		h.result(0, dctx.LoadDictionary(c.dict))
	case 2, 4:
		ddict := CreateDDict(c.dict)
		h.bool(ddict != nil)
		if ddict != nil {
			h.number(uint64(ddict.DictID()))
			h.result(0, dctx.RefDDict(ddict))
		}
		if c.dictMode == 4 {
			ddict = CreateDDict(c.dict2)
			h.bool(ddict != nil)
			if ddict != nil {
				h.result(0, dctx.RefDDict(ddict))
			}
		}
	case 3:
		h.result(0, dctx.RefPrefix(c.dict))
	}

	out := OutBuffer{Dst: make([]byte, c.outSize)}
	pos, avail, idle := 0, 0, 0
	for {
		if avail += c.inChunk; c.inChunk == 0 || avail > len(c.src) {
			avail = len(c.src)
		}
		in := InBuffer{Src: c.src[:avail:avail], Pos: pos}
		if !stable || out.Pos == len(out.Dst) {
			out.Pos = 0
		}
		start := out.Pos
		n, err := dctx.DecompressStream(&out, &in)
		res.calls++
		res.last = h.result(n, err)
		if err != nil {
			break
		}
		h.number(uint64(in.Pos))
		h.number(uint64(out.Pos))
		h.output(out.Dst[start:out.Pos])
		res.total += uint64(out.Pos - start)
		if in.Pos != pos || out.Pos != start {
			idle = 0
		} else if avail == len(c.src) {
			if idle++; idle > 20 {
				break
			}
		}
		pos = in.Pos
		if res.total > uint64(c.limit) || n == 0 && pos == len(c.src) {
			break
		}
	}
	res.hash = uint64(h)
	return res
}

type caseReader struct {
	t testing.TB
	b []byte
}

func (r *caseReader) number() uint64 {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.t.Fatal("testdata/decompress.bin is damaged")
	}
	r.b = r.b[n:]
	return v
}

func (r *caseReader) int() int { return int(r.number()) }

func (r *caseReader) string() []byte {
	n := r.int()
	s := r.b[:n:n]
	r.b = r.b[n:]
	return s
}

func readStreamCases(t testing.TB) []streamCase {
	b, err := os.ReadFile("testdata/decompress.bin")
	if err != nil {
		t.Fatal(err)
	}
	r := &caseReader{t, b}
	dicts := make([][]byte, r.int())
	for i := range dicts {
		dicts[i] = r.string()
	}
	var cases []streamCase
	for len(r.b) > 0 {
		var c streamCase
		for range r.int() {
			key := r.int()
			c.params = append(c.params, [2]int{key, r.int()})
		}
		c.dictMode = r.int()
		if c.dictMode != 0 {
			c.dict = dicts[r.int()]
		}
		if c.dictMode == 4 {
			c.dict2 = dicts[r.int()]
		}
		c.inChunk, c.outSize, c.limit = r.int(), r.int(), r.int()
		c.src = r.string()
		c.want = streamResult{r.number(), r.number(), r.number(), r.number()}
		cases = append(cases, c)
	}
	return cases
}

func TestDecompressStream(t *testing.T) {
	cases := readStreamCases(t)
	ok, failed := 0, map[ErrorCode]int{}
	for i, c := range cases {
		if got := c.run(); got != c.want {
			t.Errorf("case %d (params %v, dictionary mode %d, input %d, output %d):\n got %v\nwant %v", i, c.params, c.dictMode, c.inChunk, c.outSize, got, c.want)
		}
		if c.want.last>>63 != 0 {
			failed[ErrorCode(c.want.last)]++
		} else if c.want.last == 0 {
			ok++
		}
	}
	t.Logf("%d cases, %d complete frames, errors: %v", len(cases), ok, failed)
	if len(cases) < 500 || ok < 100 || len(failed) < 10 {
		t.Error("too few cases")
	}
}

// TestDecompressDamaged checks that no input makes the decompressor panic or
// use much memory, and that all ways to decompress it agree.
func TestDecompressDamaged(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	dst := make([]byte, 300000)
	for _, c := range readStreamCases(t) {
		if c.want.total > 1<<20 {
			continue
		}
		for range 10 {
			src := bytes.Clone(c.src)
			for range 1 + r.Intn(3) {
				if len(src) > 0 {
					src[r.Intn(len(src))] = byte(r.Uint32())
				}
			}
			if r.Intn(4) == 0 {
				src = src[:r.Intn(len(src)+1)]
			}
			d := streamCase{params: c.params, dictMode: c.dictMode, dict: c.dict, dict2: c.dict2, src: src, outSize: len(dst), limit: 1 << 20}
			all := d.run()
			d.inChunk = 1 + r.Intn(50)
			parts := d.run()
			if all.last == 0 && parts.last == 0 && all.total != parts.total {
				t.Errorf("%x: %v, in parts: %v", src, all, parts)
			}
			dctx := CreateDCtx()
			if c.dictMode == 1 {
				dctx.LoadDictionary(c.dict)
			}
			n, err := dctx.Decompress(dst[:r.Intn(len(dst))], src)
			if c.dictMode < 2 && len(c.params) == 0 && err == nil && all.last == 0 && uint64(n) != all.total {
				t.Errorf("%x: %d bytes in one step, %v", src, n, all)
			}
			dctx.Free()
			FindFrameCompressedSize(src)
			GetFrameContentSize(src)
			GetDictID_fromFrame(src)
		}
	}
}

// TestDecompressOverrun has a frame in whose four Huffman streams one ends too
// early. libzstd 1.6.0 does not notice it and decodes bits it has seen before, so
// this must do the same. The hash is that of its output.
func TestDecompressOverrun(t *testing.T) {
	src, err := hex.DecodeString("28b52ffd002fed010006530e841220200c000c000b0002d09189302c20ac18027b074009384676c003420473a1055000ee07" +
		"28eafc11145aa307080029d413d0c12afdb10100")
	if err != nil {
		t.Fatal(err)
	}
	dst := make([]byte, 1000)
	dctx := CreateDCtx()
	defer dctx.Free()
	n, err := dctx.Decompress(dst, src)
	h := traceHash(14695981039346656037)
	h.output(dst[:n])
	if err != nil || n != 304 || h != 0x157093c862f0ef30 {
		t.Errorf("%d bytes, hash %x, %v", n, h, err)
	}
}

// TestDecompressMemory checks that a small frame which declares a large window
// does not take the memory for it.
func TestDecompressMemory(t *testing.T) {
	src := []byte("\x28\xb5\x2f\xfd\x00\x88\x18\x00\x00abc\x19\x00\x00def") // a window of 128 MiB, two raw blocks
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	dctx := CreateDCtx()
	out := OutBuffer{Dst: make([]byte, 10)}
	var got []byte
	for i := range src { // one byte a call
		in := InBuffer{Src: src[:i+1], Pos: i}
		out.Pos = 0
		if _, err := dctx.DecompressStream(&out, &in); err != nil {
			t.Fatal(err)
		}
		got = append(got, out.Dst[:out.Pos]...)
	}
	runtime.ReadMemStats(&after)
	if string(got) != "abcdef" {
		t.Errorf("got %q", got)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Errorf("%d bytes allocated", n)
	}
}

func TestDecompressParameters(t *testing.T) {
	dctx := CreateDCtx()
	for _, c := range []struct {
		param DParameter
		value int
		want  error
	}{
		{D_windowLogMax, 0, nil},
		{D_windowLogMax, 9, Error_parameter_outOfBound},
		{D_windowLogMax, 10, nil},
		{D_windowLogMax, 31, nil},
		{D_windowLogMax, 32, Error_parameter_outOfBound},
		{D_format, 2, Error_parameter_outOfBound},
		{D_maxBlockSize, 0, nil},
		{D_maxBlockSize, 5, Error_parameter_outOfBound},
		{D_maxBlockSize, 2048, nil},
		{1006, 0, Error_parameter_unsupported},
	} {
		if err := dctx.SetParameter(c.param, c.value); err != c.want {
			t.Errorf("SetParameter(%d, %d): %v, want %v", c.param, c.value, err, c.want)
		}
	}
	if b, err := DParamGetBounds(D_windowLogMax); err != nil || b != (Bounds{10, 31}) {
		t.Errorf("DParamGetBounds(D_windowLogMax) = %v, %v", b, err)
	}
	if _, err := DParamGetBounds(107); err != Error_parameter_unsupported {
		t.Errorf("DParamGetBounds of an unknown parameter: %v", err)
	}

	// In the middle of a frame, the parameters cannot change.
	in := InBuffer{Src: []byte("\x28\xb5\x2f\xfd\x00\x00")}
	if hint, err := dctx.DecompressStream(&OutBuffer{Dst: make([]byte, 1)}, &in); hint != 3 || err != nil {
		t.Errorf("hint %d, %v", hint, err)
	}
	if err := dctx.SetParameter(D_windowLogMax, 20); err != Error_stage_wrong {
		t.Errorf("SetParameter in a frame: %v", err)
	}
	if err := dctx.RefDDict(nil); err != Error_stage_wrong {
		t.Errorf("RefDDict in a frame: %v", err)
	}
	if err := dctx.LoadDictionary(nil); err != Error_stage_wrong {
		t.Errorf("LoadDictionary in a frame: %v", err)
	}
	if err := dctx.Reset(Reset_parameters); err != Error_stage_wrong {
		t.Errorf("Reset(Reset_parameters) in a frame: %v", err)
	}
	if err := dctx.Reset(Reset_session_and_parameters); err != nil {
		t.Error(err)
	}
	if err := dctx.SetParameter(D_windowLogMax, 20); err != nil {
		t.Error(err)
	}
}

const referenceScript = `
import random, sys
from compression import zstd
if zstd.zstd_version != sys.argv[1]:
    print('version', zstd.zstd_version)
    sys.exit()
r = random.Random(5)
words = [bytes(r.choices(b'abcdefghijklmnop', k=r.randint(2, 9))) for _ in range(500)]
text = b' '.join(r.choices(words, k=40000))
binary = b''.join(i.to_bytes(4, 'little') + r.randbytes(2) + bytes(6) for i in range(12000))
sample = [b' '.join(r.choices(words, k=30)) for _ in range(500)]
trained = zstd.train_dict(sample, 5000)
raw = zstd.ZstdDict(text[1000:9000], is_raw=True)
P = zstd.CompressionParameter
print('start')
for data in text, binary, r.randbytes(5000), bytes(200000), b'', b'x':
    for options in ({P.compression_level: -5}, {P.compression_level: 1, P.checksum_flag: 1}, {P.compression_level: 3, P.window_log: 12},
                    {P.compression_level: 7, P.content_size_flag: 0, P.enable_long_distance_matching: 1}, {P.compression_level: 13, P.window_log: 15},
                    {P.compression_level: 19, P.checksum_flag: 1}):
        for zd in None, trained, raw:
            frame = zstd.compress(data, options=options, zstd_dict=zd)
            damaged = bytearray(frame)
            for _ in range(r.randint(1, 3)):
                damaged[r.randrange(len(damaged))] ^= 1 << r.randrange(8)
            for f, expected in (frame, 'ok'), (bytes(damaged), None):
                try:
                    out = zstd.ZstdDecompressor(zd).decompress(f)
                    result = 'ok'
                    assert expected is None or out == data
                except zstd.ZstdError as e:
                    out = b''
                    result = str(e)
                print('' if zd is None else zd.dict_content.hex(), f.hex(), out.hex(), result, sep='\t')
`

// TestDecompressReference compares with the zstd module of a CPython that has the
// same version of the library.
func TestDecompressReference(t *testing.T) {
	python := os.Getenv("OROCHI_CPYTHON")
	if python == "" {
		t.Skip("OROCHI_CPYTHON is not set")
	}
	cmd := exec.Command(python, "-I", "-B", "-c", referenceScript, VersionString())
	cmd.Stderr = os.Stderr
	b, err := cmd.Output()
	if err != nil {
		t.Skipf("no reference: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if lines[0] != "start" {
		t.Skipf("the reference has zstd %s", lines[0])
	}
	unhex := func(s string) []byte {
		var b []byte
		if _, err := fmt.Sscanf(s+" ", "%x", &b); err != nil && s != "" {
			t.Fatal(err)
		}
		return b
	}
	for i, line := range lines[1:] {
		f := strings.Split(line, "\t")
		dict, frame, want, result := unhex(f[0]), unhex(f[1]), unhex(f[2]), f[3]
		dctx := CreateDCtx()
		if err := dctx.LoadDictionary(dict); err != nil {
			t.Fatal(err)
		}
		in := InBuffer{Src: frame}
		var got []byte
		buf := make([]byte, 50000)
		msg := "ok"
		for {
			out := OutBuffer{Dst: buf}
			n, err := dctx.DecompressStream(&out, &in)
			if err != nil {
				msg = "Unable to decompress Zstandard data: " + GetErrorName(err)
				got = nil
				break
			}
			got = append(got, buf[:out.Pos]...)
			if n == 0 || in.Pos == len(frame) && out.Pos < len(buf) {
				break
			}
		}
		if msg != result || !bytes.Equal(got, want) {
			t.Errorf("frame %d: %s and %d bytes, want %s and %d bytes", i, msg, len(got), result, len(want))
		}
		dctx.Free()
	}
}
