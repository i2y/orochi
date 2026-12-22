package lzma

import (
	"bytes"
	"math/rand"
	"runtime"
	"sync"
	"testing"
	"unsafe"
)

// resetRecycled forgets every cached array.
func resetRecycled() {
	recycledArrays.mu.Lock()
	defer recycledArrays.mu.Unlock()
	clear(recycledArrays.byteData)
	clear(recycledArrays.u32Data)
}

// poisonRecycled overwrites every cached array with pseudo-random bytes, as
// the stale contents a reused array could have. liblzma leaves window,
// binary-tree and dictionary bytes uninitialized, so no output may depend on
// them. It returns the number of arrays it found.
func poisonRecycled(r *rand.Rand) int {
	recycledArrays.mu.Lock()
	defer recycledArrays.mu.Unlock()
	n := 0
	for size, p := range recycledArrays.byteData {
		if v := p.Value(); v != nil {
			r.Read(unsafe.Slice(v, size))
			n++
		}
	}
	for size, p := range recycledArrays.u32Data {
		if v := p.Value(); v != nil {
			data := unsafe.Slice(v, size)
			for i := range data {
				data[i] = r.Uint32()
			}
			n++
		}
	}
	return n
}

type recycleCase struct {
	name    string
	encInit func(*Stream) Ret
	decInit func(*Stream) Ret
	actions []Action // action of each chunk before the final Finish
	input   []byte
	chunks  int
}

func recycleInputs() map[string][]byte {
	r := rand.New(rand.NewSource(7))
	random := make([]byte, 150000)
	r.Read(random)
	text := bytes.Repeat([]byte("the quick brown fox jumps over the lazy dog\n"), 3000)
	mixed := make([]byte, 0, 200000)
	for len(mixed) < 200000 {
		switch r.Intn(3) {
		case 0:
			b := make([]byte, r.Intn(300)+1)
			r.Read(b)
			mixed = append(mixed, b...)
		case 1:
			mixed = append(mixed, bytes.Repeat([]byte{byte(r.Intn(256))}, r.Intn(500)+1)...)
		default:
			if len(mixed) > 10 {
				s := r.Intn(len(mixed) - 5)
				mixed = append(mixed, mixed[s:s+r.Intn(200)+5]...)
			}
		}
	}
	return map[string][]byte{"random": random, "text": text, "mixed": mixed, "empty": nil, "one": {42}}
}

func recycleEncode(t *testing.T, c *recycleCase) []byte {
	t.Helper()
	var s Stream
	if ret := c.encInit(&s); ret != OK {
		t.Fatalf("%s: encoder init %v", c.name, ret)
	}
	defer s.End()
	var out []byte
	n := max(c.chunks, 1)
	size := (len(c.input) + n - 1) / n
	pos := 0
	for i := 0; ; i++ {
		action := Run
		last := pos >= len(c.input) || i >= n
		if last {
			action = Finish
		} else if i < len(c.actions) {
			action = c.actions[i]
		}
		if !last {
			end := min(pos+size, len(c.input))
			s.In = c.input[pos:end]
			pos = end
		} else {
			s.In = c.input[pos:]
			pos = len(c.input)
		}
		for {
			buf := make([]byte, 4096)
			s.Out = buf
			ret := s.Code(action)
			out = append(out, buf[:len(buf)-len(s.Out)]...)
			if ret == StreamEnd {
				if action == Finish {
					return out
				}
				break
			}
			if ret != OK {
				t.Fatalf("%s: encode ret %v", c.name, ret)
			}
			if action == Run && len(s.In) == 0 {
				break
			}
		}
	}
}

// recycleDecode decodes in small steps and returns the output and the final
// return code. Corrupt input must give the same output before the error and
// the same code whatever the recycled dictionary held.
func recycleDecode(init func(*Stream) Ret, input []byte) ([]byte, Ret) {
	var s Stream
	if ret := init(&s); ret != OK {
		return nil, ret
	}
	defer s.End()
	var out []byte
	s.In = input
	for {
		buf := make([]byte, 1000)
		s.Out = buf
		ret := s.Code(Finish)
		out = append(out, buf[:len(buf)-len(s.Out)]...)
		if ret != OK {
			return out, ret
		}
	}
}

func TestRecycledArraysDoNotChangeOutput(t *testing.T) {
	inputs := recycleInputs()
	var cases []*recycleCase
	for name, input := range inputs {
		for _, preset := range []uint32{0, 1, 3, 6 | PresetExtreme} {
			cases = append(cases, &recycleCase{
				name:    "easy/" + name,
				encInit: func(s *Stream) Ret { return EasyEncoder(s, preset, CheckCRC64) },
				decInit: func(s *Stream) Ret { return StreamDecoder(s, 1<<40, Concatenated) },
				input:   input, chunks: 5,
			})
		}
		for _, mf := range []MatchFinder{MFHC3, MFHC4, MFBT2, MFBT3, MFBT4} {
			for _, mode := range []Mode{ModeFast, ModeNormal} {
				var opt OptionsLZMA
				LZMAPreset(&opt, 2)
				opt.MF, opt.Mode, opt.DictSize, opt.LC, opt.LP, opt.PB = mf, mode, 1<<16+4096, 1, 2, 1
				filters := []Filter{{ID: FilterDelta, Options: &OptionsDelta{Type: DeltaTypeByte, Dist: 3}}, {ID: FilterLZMA2, Options: &opt}, {ID: VLIUnknown}}
				cases = append(cases, &recycleCase{
					name:    "raw-chain/" + name,
					encInit: func(s *Stream) Ret { return RawEncoder(s, filters) },
					decInit: func(s *Stream) Ret { return RawDecoder(s, filters) },
					input:   input, chunks: 3,
				})
				alone := opt
				cases = append(cases, &recycleCase{
					name:    "alone/" + name,
					encInit: func(s *Stream) Ret { return AloneEncoder(s, &alone) },
					decInit: func(s *Stream) Ret { return AloneDecoder(s, 1<<40) },
					input:   input, chunks: 1,
				})
				withDict := opt
				withDict.PresetDict = bytes.Repeat([]byte("the quick"), 500)
				withDict.PresetDictSize = uint32(len(withDict.PresetDict))
				dictFilters := []Filter{{ID: FilterLZMA2, Options: &withDict}, {ID: VLIUnknown}}
				cases = append(cases, &recycleCase{
					name:    "raw-presetdict/" + name,
					encInit: func(s *Stream) Ret { return RawEncoder(s, dictFilters) },
					decInit: func(s *Stream) Ret { return RawDecoder(s, dictFilters) },
					input:   input, chunks: 2,
				})
			}
		}
		// Flush actions end blocks and reuse the coder within one stream.
		var opt OptionsLZMA
		LZMAPreset(&opt, 1)
		filters := []Filter{{ID: FilterLZMA2, Options: &opt}, {ID: VLIUnknown}}
		for _, actions := range [][]Action{
			{SyncFlush, SyncFlush, Run, SyncFlush},
			{FullFlush, Run, FullFlush, Run},
			{FullBarrier, FullFlush, SyncFlush, Run},
		} {
			cases = append(cases, &recycleCase{
				name:    "flush/" + name,
				encInit: func(s *Stream) Ret { return StreamEncoder(s, filters, CheckCRC32) },
				decInit: func(s *Stream) Ret { return StreamDecoder(s, 1<<40, 0) },
				actions: actions,
				input:   input, chunks: 5,
			})
		}
	}

	r := rand.New(rand.NewSource(99))
	for _, c := range cases {
		resetRecycled()
		want := recycleEncode(t, c)
		wantDec, wantRet := recycleDecode(c.decInit, want)
		if wantRet != StreamEnd || !bytes.Equal(wantDec, c.input) {
			t.Fatalf("%s: clean round trip failed: ret %v, equal %v", c.name, wantRet, bytes.Equal(wantDec, c.input))
		}
		// Variants whose decoding fails or ends early.
		variants := [][]byte{want}
		if len(want) > 4 {
			variants = append(variants, want[:len(want)/2], want[:len(want)-1])
			flipped := append([]byte(nil), want...)
			flipped[r.Intn(len(flipped))] ^= 0x40
			variants = append(variants, flipped)
			flipped2 := append([]byte(nil), want...)
			flipped2[len(flipped2)/2] ^= 1
			variants = append(variants, flipped2)
		}
		clean := make([]struct {
			out []byte
			ret Ret
		}, len(variants))
		for i, v := range variants {
			resetRecycled()
			clean[i].out, clean[i].ret = recycleDecode(c.decInit, v)
		}

		for round := 0; round < 3; round++ {
			// The first stream leaves its arrays in the cache; fill them
			// with garbage and run again.
			resetRecycled()
			recycleEncode(t, c)
			// An encoder without data makes no arrays.
			if poisonRecycled(r) == 0 && len(c.input) > 0 {
				t.Fatalf("%s: nothing was recycled", c.name)
			}
			got := recycleEncode(t, c)
			if !bytes.Equal(got, want) {
				t.Fatalf("%s: round %d: output with recycled arrays differs (%d vs %d bytes)", c.name, round, len(got), len(want))
			}
			for i, v := range variants {
				resetRecycled()
				recycleDecode(c.decInit, want)
				poisonRecycled(r)
				out, ret := recycleDecode(c.decInit, v)
				if ret != clean[i].ret || !bytes.Equal(out, clean[i].out) {
					t.Fatalf("%s: variant %d round %d: decode with recycled arrays gives ret %v, %d bytes; clean gives %v, %d bytes",
						c.name, i, round, ret, len(out), clean[i].ret, len(clean[i].out))
				}
			}
		}
	}
}

// TestRecycledArraysConcurrent runs compressions and decompressions on
// several goroutines against the shared cache. Every stream must see only
// arrays no other stream holds.
func TestRecycledArraysConcurrent(t *testing.T) {
	inputs := recycleInputs()
	type job struct {
		c    *recycleCase
		want []byte
	}
	var jobs []job
	for _, name := range []string{"text", "mixed", "random"} {
		for _, preset := range []uint32{0, 2, 4} {
			c := &recycleCase{
				name:    "easy/" + name,
				encInit: func(s *Stream) Ret { return EasyEncoder(s, preset, CheckCRC64) },
				decInit: func(s *Stream) Ret { return StreamDecoder(s, 1<<40, 0) },
				input:   inputs[name], chunks: 3,
			}
			resetRecycled()
			jobs = append(jobs, job{c, recycleEncode(t, c)})
		}
	}
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 12; i++ {
				j := jobs[(g*5+i)%len(jobs)]
				var s Stream
				if ret := j.c.encInit(&s); ret != OK {
					errs <- "init"
					return
				}
				var got []byte
				s.In = j.c.input
				for {
					buf := make([]byte, 8192)
					s.Out = buf
					ret := s.Code(Finish)
					got = append(got, buf[:len(buf)-len(s.Out)]...)
					if ret == StreamEnd {
						break
					}
					if ret != OK {
						errs <- "encode"
						return
					}
				}
				s.End()
				if !bytes.Equal(got, j.want) {
					errs <- j.c.name + ": concurrent output differs"
					return
				}
				dec, ret := recycleDecode(j.c.decInit, got)
				if ret != StreamEnd || !bytes.Equal(dec, j.c.input) {
					errs <- j.c.name + ": concurrent decode differs"
					return
				}
				if g == 0 && i%4 == 3 {
					resetRecycled()
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

// TestRecycledArraysAreNotRetained checks that the cache keeps nothing alive:
// an array nobody takes is reclaimed by the next collection.
func TestRecycledArraysAreNotRetained(t *testing.T) {
	resetRecycled()
	c := &recycleCase{
		name:    "retain",
		encInit: func(s *Stream) Ret { return EasyEncoder(s, 1, CheckCRC64) },
		decInit: func(s *Stream) Ret { return StreamDecoder(s, 1<<40, 0) },
		input:   bytes.Repeat([]byte("abcdefgh"), 5000), chunks: 1,
	}
	recycleEncode(t, c)
	count := func() int {
		recycledArrays.mu.Lock()
		defer recycledArrays.mu.Unlock()
		n := 0
		for _, p := range recycledArrays.byteData {
			if p.Value() != nil {
				n++
			}
		}
		for _, p := range recycledArrays.u32Data {
			if p.Value() != nil {
				n++
			}
		}
		return n
	}
	if count() == 0 {
		t.Fatal("nothing was recycled")
	}
	// A second stream takes and returns them: still there.
	recycleEncode(t, c)
	if count() == 0 {
		t.Fatal("arrays were not returned by the second stream")
	}
	runtime.GC()
	if n := count(); n != 0 {
		t.Fatalf("%d arrays survived a collection", n)
	}
	// The next stream allocates afresh and works.
	got := recycleEncode(t, c)
	if len(got) == 0 {
		t.Fatal("no output")
	}
}

// TestArraysGrowWithData checks that an encoder of a large dictionary, and
// a decoder of a stream whose header asks for one, allocate for the data
// that they get, not for the dictionary.
func TestArraysGrowWithData(t *testing.T) {
	allocated := func(f func()) uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		f()
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	resetRecycled()
	if n := allocated(func() {
		var s Stream
		if ret := EasyEncoder(&s, 9, CheckCRC64); ret != OK {
			t.Fatal(ret)
		}
		s.End()
	}); n > 4<<20 {
		t.Errorf("an encoder of preset 9 without data allocates %d bytes", n)
	}
	// The .lzma header: lc/lp/pb, a dictionary of 4 GiB - 1, no size.
	input := append([]byte{0x5d, 0xff, 0xff, 0xff, 0xff}, bytes.Repeat([]byte{0xff}, 8)...)
	input = append(input, 0, 0x3c, 0x6e, 0x9f, 0x07, 0xff, 0xff, 0xff)
	if n := allocated(func() {
		recycleDecode(func(s *Stream) Ret { return AloneDecoder(s, 1<<40) }, input)
	}); n > 4<<20 {
		t.Errorf("a decoder of a dictionary of 4 GiB allocates %d bytes for %d bytes of input", n, len(input))
	}
}
