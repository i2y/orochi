package lzma

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func encodeOneShot(t *testing.T, init func(*Stream) Ret, input []byte) []byte {
	t.Helper()
	var s Stream
	if ret := init(&s); ret != OK {
		t.Fatalf("encoder init: %v", ret)
	}
	out := make([]byte, len(input)*3+4096)
	s.In = input
	s.Out = out
	ret := s.Code(Finish)
	if ret != StreamEnd {
		t.Fatalf("encode ret %v, input left %d output left %d", ret, len(s.In), len(s.Out))
	}
	return out[:len(out)-len(s.Out)]
}

func decodeOneShot(t *testing.T, init func(*Stream) Ret, input []byte, wantSize int) ([]byte, Ret) {
	t.Helper()
	var s Stream
	if ret := init(&s); ret != OK {
		t.Fatalf("decoder init: %v", ret)
	}
	s.In = input
	var result []byte
	for {
		out := make([]byte, max(wantSize+1024, 4096))
		s.Out = out
		ret := s.Code(Finish)
		used := len(out) - len(s.Out)
		result = append(result, out[:used]...)
		if ret != OK {
			return result, ret
		}
	}
}

func TestContainerRoundTrips(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	inputs := [][]byte{
		{},
		{0},
		bytes.Repeat([]byte("abcabcabc\n"), 1000),
		bytes.Repeat([]byte{0}, 10000),
	}
	random := make([]byte, 100000)
	r.Read(random)
	inputs = append(inputs, random)

	for _, input := range inputs {
		for _, check := range []Check{CheckNone, CheckCRC32, CheckCRC64, CheckSHA256} {
			encoded := encodeOneShot(t, func(s *Stream) Ret { return EasyEncoder(s, 1, check) }, input)
			decoded, ret := decodeOneShot(t, func(s *Stream) Ret { return StreamDecoder(s, 1<<30, 0) }, encoded, len(input))
			if ret != StreamEnd || !bytes.Equal(decoded, input) {
				t.Fatalf("xz check %v len %d: ret %v decoded %d", check, len(input), ret, len(decoded))
			}
		}

		var aloneOpt OptionsLZMA
		if LZMAPreset(&aloneOpt, 6) {
			t.Fatal("preset 6")
		}
		encoded := encodeOneShot(t, func(s *Stream) Ret { return AloneEncoder(s, &aloneOpt) }, input)
		decoded, ret := decodeOneShot(t, func(s *Stream) Ret { return AloneDecoder(s, 1<<30) }, encoded, len(input))
		if ret != StreamEnd || !bytes.Equal(decoded, input) {
			t.Fatalf("alone len %d: ret %v decoded %d", len(input), ret, len(decoded))
		}

		var rawOpt OptionsLZMA
		LZMAPreset(&rawOpt, 3)
		filters := []Filter{{ID: FilterLZMA2, Options: &rawOpt}, {ID: VLIUnknown}}
		encoded = encodeOneShot(t, func(s *Stream) Ret { return RawEncoder(s, filters) }, input)
		decoded, ret = decodeOneShot(t, func(s *Stream) Ret { return RawDecoder(s, filters) }, encoded, len(input))
		if ret != StreamEnd || !bytes.Equal(decoded, input) {
			t.Fatalf("raw len %d: ret %v decoded %d", len(input), ret, len(decoded))
		}
	}
}

func TestFilterChainRoundTrips(t *testing.T) {
	input := make([]byte, 30000)
	for i := range input {
		input[i] = byte(i*37 + i>>3)
	}
	chains := [][]Filter{
		{{ID: FilterDelta, Options: &OptionsDelta{Type: DeltaTypeByte, Dist: 4}}, {ID: FilterLZMA2}},
		{{ID: FilterX86, Options: &OptionsSimple{}}, {ID: FilterLZMA2}},
		{{ID: FilterPowerPC, Options: &OptionsSimple{StartOffset: 4}}, {ID: FilterLZMA2}},
		{{ID: FilterIA64, Options: &OptionsSimple{}}, {ID: FilterLZMA2}},
		{{ID: FilterARM, Options: &OptionsSimple{}}, {ID: FilterLZMA2}},
		{{ID: FilterARMThumb, Options: &OptionsSimple{}}, {ID: FilterLZMA2}},
		{{ID: FilterSPARC, Options: &OptionsSimple{}}, {ID: FilterLZMA2}},
		{{ID: FilterARM64, Options: &OptionsSimple{}}, {ID: FilterLZMA2}},
		{{ID: FilterRISCV, Options: &OptionsSimple{}}, {ID: FilterLZMA2}},
	}
	for _, chain := range chains {
		var opt OptionsLZMA
		LZMAPreset(&opt, 4)
		chain[len(chain)-1].Options = &opt
		chain = append(chain, Filter{ID: VLIUnknown})
		encoded := encodeOneShot(t, func(s *Stream) Ret { return RawEncoder(s, chain) }, input)
		decoded, ret := decodeOneShot(t, func(s *Stream) Ret { return RawDecoder(s, chain) }, encoded, len(input))
		if ret != StreamEnd || !bytes.Equal(decoded, input) {
			t.Fatalf("chain %#x: ret %v decoded %d", chain[0].ID, ret, len(decoded))
		}
	}
}

func decodeTestFile(t *testing.T, path string) (Ret, int) {
	t.Helper()
	input, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s Stream
	if ret := AutoDecoder(&s, 1<<30, Concatenated); ret != OK {
		t.Fatalf("AutoDecoder: %v", ret)
	}
	s.In = input
	total := 0
	for {
		out := make([]byte, 2<<20)
		s.Out = out
		ret := s.Code(Finish)
		used := len(out) - len(s.Out)
		total += used
		if ret != OK {
			return ret, total
		}
	}
}

func TestXZTestFiles(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "third_party", "xz", "tests", "files", "*.xz"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no xz test files")
	}
	for _, path := range files {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			ret, outLen := decodeTestFile(t, path)
			switch {
			case strings.HasPrefix(name, "good-"):
				if ret != StreamEnd {
					t.Fatalf("good file returned %v after %d bytes", ret, outLen)
				}
			case strings.HasPrefix(name, "bad-"):
				if ret == StreamEnd || ret == OK {
					t.Fatalf("bad file decoded successfully")
				}
			case strings.HasPrefix(name, "unsupported-"):
				if name == "unsupported-check.xz" {
					// The check is implementation-defined: this full build
					// reports it unsupported when asked, but the default
					// decoder flags ignore it and decode the stream.
					if ret != StreamEnd && ret != UnsupportedCheck {
						t.Fatalf("unsupported check returned %v", ret)
					}
				} else if ret != OptionsError {
					t.Fatalf("unsupported file returned %v", ret)
				}
			}
		})
	}
}

func TestLZMAAloneTestFiles(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "third_party", "xz", "tests", "files", "*.lzma"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no lzma test files")
	}
	for _, path := range files {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			ret, outLen := decodeTestFile(t, path)
			if strings.HasPrefix(name, "good-") {
				if ret != StreamEnd {
					t.Fatalf("good file returned %v after %d bytes", ret, outLen)
				}
			} else if strings.HasPrefix(name, "bad-") {
				if ret == StreamEnd || ret == OK {
					t.Fatalf("bad file decoded successfully")
				}
			}
		})
	}
}

func TestEveryPresetRoundTrip(t *testing.T) {
	input := make([]byte, 30000)
	for i := range input {
		switch i % 17 {
		case 0, 1:
			input[i] = byte(i)
		case 2:
			input[i] = 'x'
		default:
			input[i] = byte('a' + (i/17)%8)
		}
	}
	presets := make([]uint32, 0, 20)
	for preset := uint32(0); preset <= 9; preset++ {
		presets = append(presets, preset, preset|PresetExtreme)
	}
	for _, preset := range presets {
		encoded := encodeOneShot(t, func(s *Stream) Ret { return EasyEncoder(s, preset, CheckCRC64) }, input)
		decoded, ret := decodeOneShot(t, func(s *Stream) Ret { return StreamDecoder(s, 1<<30, 0) }, encoded, len(input))
		if ret != StreamEnd || !bytes.Equal(decoded, input) {
			t.Fatalf("preset %#x: ret %v decoded %d", preset, ret, len(decoded))
		}
	}
}

func driveActionForTest(t *testing.T, s *Stream, input []byte, action Action, out *[]byte) Ret {
	t.Helper()
	s.In = input
	for {
		buf := make([]byte, 128)
		s.Out = buf
		ret := s.Code(action)
		used := len(buf) - len(s.Out)
		*out = append(*out, buf[:used]...)
		if ret != OK {
			return ret
		}
		if action == Run && len(s.In) == 0 {
			return ret
		}
	}
}

func TestStreamEncoderFlushActions(t *testing.T) {
	chunks := [][]byte{
		bytes.Repeat([]byte("abc"), 1000),
		bytes.Repeat([]byte("def"), 1000),
		bytes.Repeat([]byte("abc"), 1000),
	}
	wantInput := bytes.Join(chunks, nil)
	// These are the byte streams produced by liblzma 5.8.4 for the same input
	// and action sequence. Full flush and full barrier naturally agree here:
	// there is only one stream, so the barrier adds no extra bytes.
	for _, test := range []struct {
		name   string
		action Action
		sha256 string
		size   int
	}{
		{"sync", SyncFlush, "b2eec816dfb8be4886dea4b630c5a5cd3e92071da23b0ad83f1203010d7e031e", 128},
		{"full", FullFlush, "9501cc3c7d3692ba0ce932cfb4f8035a6d4835ba6988ab15e5651589d664ad74", 156},
		{"barrier", FullBarrier, "9501cc3c7d3692ba0ce932cfb4f8035a6d4835ba6988ab15e5651589d664ad74", 156},
	} {
		var opt OptionsLZMA
		LZMAPreset(&opt, 1)
		filters := []Filter{{ID: FilterLZMA2, Options: &opt}, {ID: VLIUnknown}}
		var s Stream
		if ret := StreamEncoder(&s, filters, CheckCRC64); ret != OK {
			t.Fatal(ret)
		}
		var encoded []byte
		for i, action := range []Action{test.action, Run, Run, Finish} {
			input := []byte(nil)
			if i < len(chunks) {
				input = chunks[i]
			}
			if ret := driveActionForTest(t, &s, input, action, &encoded); ret != StreamEnd && (action != Run || ret != OK) {
				t.Fatalf("%s action %v: %v", test.name, action, ret)
			}
		}
		sum := sha256.Sum256(encoded)
		if len(encoded) != test.size || hex.EncodeToString(sum[:]) != test.sha256 {
			t.Fatalf("%s len %d sha256 %x", test.name, len(encoded), sum)
		}
		decoded, ret := decodeOneShot(t, func(s *Stream) Ret { return StreamDecoder(s, 1<<30, 0) }, encoded, len(wantInput))
		if ret != StreamEnd || !bytes.Equal(decoded, wantInput) {
			t.Fatalf("%s decode ret %v equal %v", test.name, ret, bytes.Equal(decoded, wantInput))
		}
	}
}

func TestConcatenatedStreamsAndPadding(t *testing.T) {
	one := encodeOneShot(t, func(s *Stream) Ret { return EasyEncoder(s, 1, CheckCRC64) }, []byte("one"))
	two := encodeOneShot(t, func(s *Stream) Ret { return EasyEncoder(s, 1, CheckCRC64) }, []byte("two"))
	for _, tc := range []struct {
		name    string
		input   []byte
		want    []byte
		wantRet Ret
	}{
		{"concatenated", append(append([]byte(nil), one...), two...), []byte("onetwo"), StreamEnd},
		{"padded", append(append(append([]byte(nil), one...), 0, 0, 0, 0), two...), []byte("onetwo"), StreamEnd},
		{"short-padding", append(append([]byte(nil), one...), 0), nil, DataError},
		{"garbage", append(append([]byte(nil), one...), 'x'), nil, BufError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decoded, ret := decodeOneShot(t, func(s *Stream) Ret { return StreamDecoder(s, 1<<30, Concatenated) }, tc.input, len(tc.want))
			if ret != tc.wantRet {
				t.Fatalf("ret %v, want %v", ret, tc.wantRet)
			}
			if tc.wantRet == StreamEnd && !bytes.Equal(decoded, tc.want) {
				t.Fatalf("decoded %q, want %q", decoded, tc.want)
			}
		})
	}
}

func TestTruncatedAndCorruptStreams(t *testing.T) {
	input := []byte("abcdefghijklmnopqrstuvwxyz012345")
	encoded := encodeOneShot(t, func(s *Stream) Ret { return EasyEncoder(s, 1, CheckCRC64) }, input)
	for _, cut := range []int{0, 1, 5, 10, len(encoded) / 2, len(encoded) - 2, len(encoded) - 1} {
		_, ret := decodeOneShot(t, func(s *Stream) Ret { return StreamDecoder(s, 1<<30, 0) }, encoded[:cut], len(input))
		if ret == StreamEnd {
			t.Fatalf("truncated stream at %d bytes decoded successfully", cut)
		}
	}
	for _, tc := range []struct {
		pos     int
		wantRet Ret
	}{
		{0, FormatError},
		{11, DataError},
		{len(encoded) - 1, DataError},
	} {
		corrupt := append([]byte(nil), encoded...)
		corrupt[tc.pos] ^= 0x40
		_, ret := decodeOneShot(t, func(s *Stream) Ret { return StreamDecoder(s, 1<<30, 0) }, corrupt, len(input))
		if ret != tc.wantRet {
			t.Fatalf("corruption at %d returned %v, want %v", tc.pos, ret, tc.wantRet)
		}
	}
}

func TestPropertiesEncodeDecode(t *testing.T) {
	lzmaOpt := &OptionsLZMA{DictSize: 1 << 20, LC: 3, LP: 0, PB: 2}
	for _, tc := range []struct {
		filter Filter
		props  []byte
	}{
		{Filter{ID: FilterLZMA1, Options: lzmaOpt}, []byte{0x5d, 0x00, 0x00, 0x10, 0x00}},
		{Filter{ID: FilterLZMA2, Options: lzmaOpt}, []byte{0x10}},
		{Filter{ID: FilterDelta, Options: &OptionsDelta{Type: DeltaTypeByte, Dist: 4}}, []byte{3}},
		{Filter{ID: FilterX86, Options: &OptionsSimple{StartOffset: 4}}, []byte{4, 0, 0, 0}},
	} {
		out := make([]byte, 16)
		if ret := PropertiesEncode(&tc.filter, out); ret != OK {
			t.Fatalf("PropertiesEncode %#x: %v", tc.filter.ID, ret)
		}
		size, ret := PropertiesSize(&tc.filter)
		if ret != OK || !bytes.Equal(out[:size], tc.props) {
			t.Fatalf("filter %#x props %x size %d ret %v, want %x", tc.filter.ID, out[:size], size, ret, tc.props)
		}
		decoded, ret := PropertiesDecode(tc.filter.ID, tc.props)
		if ret != OK {
			t.Fatalf("PropertiesDecode %#x: %v", tc.filter.ID, ret)
		}
		roundTrip := Filter{ID: tc.filter.ID, Options: decoded}
		out = make([]byte, 16)
		if ret := PropertiesEncode(&roundTrip, out); ret != OK || !bytes.Equal(out[:len(tc.props)], tc.props) {
			t.Fatalf("round trip %#x: ret %v props %x", tc.filter.ID, ret, out[:len(tc.props)])
		}
	}
	if _, ret := PropertiesDecode(0xdeadbeef, nil); ret != OptionsError {
		t.Fatalf("unknown filter properties ret %v", ret)
	}
}

func TestDecoderMemoryUsageEstimate(t *testing.T) {
	var opt OptionsLZMA
	if LZMAPreset(&opt, 6) {
		t.Fatal("preset 6")
	}
	got := RawDecoderMemusage([]Filter{{ID: FilterLZMA2, Options: &opt}, {ID: VLIUnknown}})
	// This is liblzma 5.8's exact 64-bit estimate for the preset-6 xz
	// filter chain. CPython exposes it through LZMADecompressor(memlimit).
	if got != 8454776 {
		t.Fatalf("preset-6 decoder memory usage %d, want 8454776", got)
	}
}

func TestARM64AndRISCVCoderGeneratedFiles(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("testdata", "bcj-input.bin"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"arm64.xz", "riscv.xz"} {
		input, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		var s Stream
		if ret := AutoDecoder(&s, 1<<30, 0); ret != OK {
			t.Fatal(ret)
		}
		out := make([]byte, len(want))
		s.In = input
		s.Out = out
		if ret := s.Code(Finish); ret != StreamEnd || !bytes.Equal(out, want) {
			t.Fatalf("%s ret %v equal %v", name, ret, bytes.Equal(out, want))
		}
	}
}
