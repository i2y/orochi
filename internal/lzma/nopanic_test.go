package lzma

import (
	"bytes"
	"math/rand"
	"testing"
)

// decodeNoPanic feeds input in pieces of the given size and drains with an output
// buffer of the given size. It reports a panic as a test failure.
func decodeNoPanic(t *testing.T, what string, init func(*Stream) Ret, input []byte, inStep, outSize int) (out []byte, ret Ret) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s: panic %v (input %d bytes, in step %d, out size %d)", what, r, len(input), inStep, outSize)
		}
	}()
	var s Stream
	if r := init(&s); r != OK {
		return nil, r
	}
	defer s.End()
	buf := make([]byte, outSize)
	for pos := 0; ; {
		end := min(pos+inStep, len(input))
		s.In = input[pos:end]
		for {
			s.Out = buf
			ret = s.Code(Run)
			out = append(out, buf[:len(buf)-len(s.Out)]...)
			if ret != OK {
				return out, ret
			}
			if len(s.In) == 0 && len(s.Out) != 0 {
				break
			}
			if len(out) > 1<<24 {
				return out, ret
			}
		}
		pos = end
		if pos >= len(input) {
			// One more call with no input finishes or reports truncation.
			s.In = nil
			s.Out = buf
			ret = s.Code(Finish)
			out = append(out, buf[:len(buf)-len(s.Out)]...)
			return out, ret
		}
	}
}

// TestEverySingleByteMutationNeverPanics decodes every one-byte change of
// small valid streams of each container, with several input and output
// shapes.
func TestEverySingleByteMutationNeverPanics(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	input := append(bytes.Repeat([]byte("abcdefgh"), 20), func() []byte { b := make([]byte, 60); r.Read(b); return b }()...)
	var opt OptionsLZMA
	LZMAPreset(&opt, 1)
	rawFilters := []Filter{{ID: FilterDelta, Options: &OptionsDelta{Type: DeltaTypeByte, Dist: 2}}, {ID: FilterX86, Options: &OptionsSimple{}}, {ID: FilterLZMA2, Options: &opt}, {ID: VLIUnknown}}
	var aopt OptionsLZMA
	LZMAPreset(&aopt, 2)
	type container struct {
		name string
		enc  func(*Stream) Ret
		dec  func(*Stream) Ret
	}
	containers := []container{
		{"xz-crc64", func(s *Stream) Ret { return EasyEncoder(s, 1, CheckCRC64) }, func(s *Stream) Ret { return StreamDecoder(s, 1<<40, Concatenated) }},
		{"xz-sha256", func(s *Stream) Ret { return EasyEncoder(s, 0, CheckSHA256) }, func(s *Stream) Ret { return AutoDecoder(s, 1<<40, 0) }},
		{"xz-none", func(s *Stream) Ret { return EasyEncoder(s, 0, CheckNone) }, func(s *Stream) Ret { return StreamDecoder(s, 1<<40, TellAnyCheck|TellNoCheck) }},
		{"alone", func(s *Stream) Ret { return AloneEncoder(s, &aopt) }, func(s *Stream) Ret { return AloneDecoder(s, 1<<40) }},
		{"alone-auto", func(s *Stream) Ret { return AloneEncoder(s, &aopt) }, func(s *Stream) Ret { return AutoDecoder(s, 1<<40, 0) }},
		{"raw", func(s *Stream) Ret { return RawEncoder(s, rawFilters) }, func(s *Stream) Ret { return RawDecoder(s, rawFilters) }},
	}
	shapes := [][2]int{{1 << 20, 1 << 16}, {1, 7}, {5, 1000}}
	for _, c := range containers {
		valid := encodeOneShot(t, c.enc, input)
		for pos := 0; pos < len(valid); pos++ {
			for _, delta := range []byte{1, 2, 4, 0x10, 0x80, 0xff, 0x55} {
				m := append([]byte(nil), valid...)
				m[pos] ^= delta
				for _, sh := range shapes {
					decodeNoPanic(t, c.name, c.dec, m, sh[0], sh[1])
				}
			}
		}
		// Truncations and trailing garbage.
		for cut := 0; cut <= len(valid); cut++ {
			decodeNoPanic(t, c.name, c.dec, valid[:cut], 1<<20, 4096)
			decodeNoPanic(t, c.name, c.dec, append(append([]byte(nil), valid[:cut]...), 0xaa, 0, 0, 0), 3, 100)
		}
	}
}

// TestRandomInputNeverPanics runs the raw decoders of random filter chains on
// random bytes and on random prefixes of valid streams.
func TestRandomInputNeverPanics(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	for i := 0; i < 30000; i++ {
		var opt OptionsLZMA
		LZMAPreset(&opt, uint32(r.Intn(4)))
		opt.LC, opt.LP, opt.PB = uint32(r.Intn(5)), 0, uint32(r.Intn(5))
		if opt.LC > 4 {
			opt.LC = 4
		}
		id := FilterLZMA2
		if r.Intn(3) == 0 {
			id = FilterLZMA1
		}
		chain := []Filter{{ID: id, Options: &opt}, {ID: VLIUnknown}}
		switch r.Intn(4) {
		case 0:
			chain = append([]Filter{{ID: FilterDelta, Options: &OptionsDelta{Type: DeltaTypeByte, Dist: uint32(1 + r.Intn(255))}}}, chain...)
		case 1:
			ids := []uint64{FilterX86, FilterPowerPC, FilterIA64, FilterARM, FilterARMThumb, FilterSPARC, FilterARM64, FilterRISCV}
			chain = append([]Filter{{ID: ids[r.Intn(len(ids))], Options: &OptionsSimple{StartOffset: uint32(r.Intn(3) * 4)}}}, chain...)
		}
		data := make([]byte, r.Intn(3000))
		r.Read(data)
		if r.Intn(2) == 0 && len(data) > 3 {
			// Make the start plausible: an LZMA2 chunk header.
			data[0] = byte(0xe0 | r.Intn(32))
		}
		decodeNoPanic(t, "random-raw", func(s *Stream) Ret { return RawDecoder(s, chain) }, data, 1+r.Intn(500), 1+r.Intn(3000))
	}
}

// TestFastDecoderMatchesResumable decodes the same streams with the whole
// input at once (the non-resumable mode runs wherever 21 bytes of input are
// left) and one byte at a time (only the resumable mode can run), and wants
// the same output and return code, for valid and for corrupted input.
func TestFastDecoderMatchesResumable(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	var text bytes.Buffer
	for text.Len() < 300000 {
		switch r.Intn(5) {
		case 0:
			b := make([]byte, r.Intn(200)+1)
			r.Read(b)
			text.Write(b)
		case 1:
			text.Write(bytes.Repeat([]byte{byte(r.Intn(256))}, r.Intn(400)+1))
		case 2, 3:
			if text.Len() > 1000 {
				s := r.Intn(text.Len() - 600)
				text.Write(text.Bytes()[s : s+r.Intn(500)+2])
			}
		default:
			text.WriteString("func (c *lzma1Decoder) decodeFast(d *dict, in []byte, fastEnd int) int {\n")
		}
	}
	for _, tc := range []struct {
		name string
		opt  func(*OptionsLZMA)
	}{
		{"lc3lp0pb2", func(o *OptionsLZMA) {}},
		{"lc0lp0pb0", func(o *OptionsLZMA) { o.LC, o.LP, o.PB = 0, 0, 0 }},
		{"lc4lp0pb4", func(o *OptionsLZMA) { o.LC, o.LP, o.PB = 4, 0, 4 }},
		{"lc0lp4pb1", func(o *OptionsLZMA) { o.LC, o.LP, o.PB = 0, 4, 1 }},
		{"fast-mode", func(o *OptionsLZMA) { o.Mode = ModeFast; o.MF = MFHC4 }},
	} {
		var opt OptionsLZMA
		LZMAPreset(&opt, 4)
		tc.opt(&opt)
		alone := opt
		valid := encodeOneShot(t, func(s *Stream) Ret { return AloneEncoder(s, &alone) }, text.Bytes())
		rawFilters := []Filter{{ID: FilterLZMA2, Options: &opt}, {ID: VLIUnknown}}
		validRaw := encodeOneShot(t, func(s *Stream) Ret { return RawEncoder(s, rawFilters) }, text.Bytes())
		type decoder struct {
			name  string
			init  func(*Stream) Ret
			input []byte
		}
		for _, dec := range []decoder{
			{"alone", func(s *Stream) Ret { return AloneDecoder(s, 1<<40) }, valid},
			{"raw-lzma2", func(s *Stream) Ret { return RawDecoder(s, rawFilters) }, validRaw},
		} {
			inputs := [][]byte{dec.input}
			for i := 0; i < 12; i++ {
				m := append([]byte(nil), dec.input...)
				for k := 0; k < 1+r.Intn(3); k++ {
					m[13+r.Intn(len(m)-13)] ^= byte(1 << r.Intn(8))
				}
				inputs = append(inputs, m)
			}
			for i, in := range inputs {
				wholeOut, wholeRet := decodeNoPanic(t, dec.name, dec.init, in, len(in)+1, 1<<20)
				for _, step := range []int{1, 5} {
					out, ret := decodeNoPanic(t, dec.name, dec.init, in, step, 1<<20)
					if ret != wholeRet || !bytes.Equal(out, wholeOut) {
						t.Fatalf("%s/%s input %d step %d: ret %v/%d bytes, whole input gives %v/%d bytes",
							tc.name, dec.name, i, step, ret, len(out), wholeRet, len(wholeOut))
					}
				}
				if i == 0 && (wholeRet != StreamEnd || !bytes.Equal(wholeOut, text.Bytes())) {
					t.Fatalf("%s/%s: valid stream: ret %v, %d bytes", tc.name, dec.name, wholeRet, len(wholeOut))
				}
			}
		}
	}
}
