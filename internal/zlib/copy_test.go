package zlib

// Tests of DeflateCopy and InflateCopy, which orochi added to ramune's
// translation: a copy made in the middle of a stream continues as the
// original does, and the two do not share state.

import (
	"bytes"
	"math/rand"
	"testing"
)

// copyTestInput returns compressible input of n bytes.
func copyTestInput(n int, seed int64) []byte {
	rng := rand.New(rand.NewSource(seed))
	words := []string{"alpha ", "beta ", "gamma ", "delta ", "\x00\x01", "zlib ", "copy "}
	var b bytes.Buffer
	for b.Len() < n {
		if rng.Intn(5) == 0 {
			b.WriteByte(byte(rng.Intn(256)))
		} else {
			b.WriteString(words[rng.Intn(len(words))])
		}
	}
	return b.Bytes()[:n]
}

// deflateAll runs deflate over in with flush, collecting the output in
// chunks of outSize bytes.
func deflateAll(t *testing.T, s *Stream, in []byte, flush, outSize int) []byte {
	t.Helper()
	var out []byte
	s.In = in
	for {
		buf := make([]byte, outSize)
		s.Out = buf
		ret := s.Deflate(flush)
		if ret != OK && ret != StreamEnd && ret != BufError {
			t.Fatalf("deflate: %d %q", ret, s.Msg)
		}
		out = append(out, buf[:len(buf)-len(s.Out)]...)
		if len(s.Out) != 0 {
			return out
		}
	}
}

func TestDeflateCopy(t *testing.T) {
	for _, level := range []int{0, 1, 6, 9} {
		for _, wbits := range []int{-15, 9, 15, 31} {
			for _, memLevel := range []int{1, 8, 9} {
				for _, cut := range []int{0, 1, 1000, 40000, 70000} {
					input := copyTestInput(100000, int64(level*7+cut))
					var a Stream
					if ret := a.DeflateInit2(level, Deflated, wbits, memLevel, DefaultStrategy); ret != OK {
						t.Fatalf("deflateInit2: %d", ret)
					}
					head := deflateAll(t, &a, input[:cut], NoFlush, 100)
					var b Stream
					if ret := b.DeflateCopy(&a); ret != OK {
						t.Fatalf("deflateCopy: %d", ret)
					}
					// The same output sizes: deflate_stored sizes its
					// blocks by the output space.
					tailA := deflateAll(t, &a, input[cut:], Finish, 777)
					tailB := deflateAll(t, &b, input[cut:], Finish, 777)
					if !bytes.Equal(tailA, tailB) {
						t.Fatalf("level %d wbits %d memLevel %d cut %d: the copy's output differs", level, wbits, memLevel, cut)
					}
					if a.DeflateEnd() != OK || b.DeflateEnd() != OK {
						t.Fatalf("deflateEnd failed")
					}
					got, ret, msg := inflateOneShot(append(head, tailA...), wbits, len(input)+10)
					if ret != StreamEnd || !bytes.Equal(got, input) {
						t.Fatalf("round trip: %d %q", ret, msg)
					}
				}
			}
		}
	}
	var dest Stream
	if ret := dest.DeflateCopy(&Stream{}); ret != StreamError {
		t.Fatalf("deflateCopy of a stream without state: %d", ret)
	}
}

func TestInflateCopy(t *testing.T) {
	for _, level := range []int{0, 1, 9} {
		for _, wbits := range []int{-15, 15, 31} {
			input := copyTestInput(200000, int64(level))
			comp, ret := deflateOneShot(input, level, wbits, 8, DefaultStrategy)
			if ret != StreamEnd {
				t.Fatalf("deflate: %d", ret)
			}
			for _, cut := range []int{0, 1, 2, 10, 100, len(comp) / 3, len(comp) - 1} {
				var a Stream
				if ret := a.InflateInit2(wbits); ret != OK {
					t.Fatalf("inflateInit2: %d", ret)
				}
				out := make([]byte, len(input)+100)
				a.In = comp[:cut]
				a.Out = out
				if ret := a.Inflate(SyncFlush); ret != OK && ret != BufError {
					t.Fatalf("inflate: %d %q", ret, a.Msg)
				}
				done := len(out) - len(a.Out)
				var b Stream
				if ret := b.InflateCopy(&a); ret != OK {
					t.Fatalf("inflateCopy: %d", ret)
				}
				outB := make([]byte, len(out))
				copy(outB, out[:done])
				b.Out = outB[done:]
				a.In = comp[cut:]
				b.In = comp[cut:]
				retA := a.Inflate(Finish)
				retB := b.Inflate(Finish)
				if retA != StreamEnd || retB != StreamEnd {
					t.Fatalf("level %d wbits %d cut %d: inflate %d %q, copy %d %q", level, wbits, cut, retA, a.Msg, retB, b.Msg)
				}
				if !bytes.Equal(out[:len(input)], input) || !bytes.Equal(outB[:len(input)], input) {
					t.Fatalf("level %d wbits %d cut %d: the output differs", level, wbits, cut)
				}
			}
		}
	}
	var dest Stream
	if ret := dest.InflateCopy(&Stream{}); ret != StreamError {
		t.Fatalf("inflateCopy of a stream without state: %d", ret)
	}
}
