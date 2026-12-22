package zstd

import (
	"bytes"
	"math/rand"
	"testing"
)

// rawFrame is a frame of raw blocks of 1000 bytes without the size of the
// content, literalsFrame one of blocks with nothing but raw literals, which go
// through the memory that contexts share.
func rawFrame(content []byte, literals bool) []byte {
	b := []byte{0x28, 0xB5, 0x2F, 0xFD, 0, 0} // a window of 1 KB
	for {
		block := content[:min(1000, len(content))]
		content = content[len(block):]
		size, last := len(block)<<3, 0
		if len(content) == 0 {
			last = 1
		}
		if literals {
			size = (len(block)+4)<<3 | 2<<1
		}
		b = append(b, byte(size|last), byte(size>>8), byte(size>>16))
		if literals {
			b = append(b, byte(3<<2|len(block)<<4), byte(len(block)>>4), byte(len(block)>>12))
		}
		b = append(b, block...)
		if literals {
			b = append(b, 0) // no sequences
		}
		if last == 1 {
			return b
		}
	}
}

// streamStep gives n bytes of src to dctx and appends the output to out.
func streamStep(t *testing.T, dctx *DCtx, in *InBuffer, src []byte, n int, out []byte) []byte {
	t.Helper()
	in.Src = src[:min(len(src), in.Pos+n)]
	var buf [3000]byte
	o := OutBuffer{Dst: buf[:]}
	if _, err := dctx.DecompressStream(&o, in); err != nil {
		t.Fatal(err)
	}
	return append(out, buf[:o.Pos]...)
}

// A context which is freed twice, or used after Free, does not disturb those
// which got its memory.
func TestFreedContext(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	var content, frame [3][]byte
	for i := range frame {
		content[i] = make([]byte, 9000)
		r.Read(content[i])
		frame[i] = rawFrame(content[i], true)
	}
	for round := range 20 {
		freed := CreateDCtx()
		var in [3]InBuffer
		var out [3][]byte
		streamStep(t, freed, &in[2], frame[2], 2000, nil)
		freed.Free()
		freed.Free()
		in[2] = InBuffer{}
		dctx := [3]*DCtx{CreateDCtx(), CreateDCtx(), freed}
		for in[0].Pos < len(frame[0]) || in[1].Pos < len(frame[1]) || in[2].Pos < len(frame[2]) {
			for i := range dctx {
				out[i] = streamStep(t, dctx[i], &in[i], frame[i], 1+r.Intn(700), out[i])
			}
		}
		for i := range dctx {
			for len(out[i]) < len(content[i]) {
				before := len(out[i])
				if out[i] = streamStep(t, dctx[i], &in[i], frame[i], 1, out[i]); len(out[i]) == before {
					break
				}
			}
			if !bytes.Equal(out[i], content[i]) {
				t.Fatalf("round %d: the output of context %d is wrong", round, i)
			}
			dctx[i].Free()
		}
	}
}

// Positions below 0 are as wrong as those behind the end: C has no sign for them.
func TestNegativePosition(t *testing.T) {
	frame := rawFrame([]byte("content"), false)
	dctx := CreateDCtx()
	defer dctx.Free()
	if _, err := dctx.DecompressStream(&OutBuffer{Dst: make([]byte, 10)}, &InBuffer{Src: frame, Pos: -1}); err != Error_srcSize_wrong {
		t.Errorf("input position -1: %v", err)
	}
	if _, err := dctx.DecompressStream(&OutBuffer{Dst: make([]byte, 10), Pos: -1}, &InBuffer{Src: frame}); err != Error_dstSize_tooSmall {
		t.Errorf("output position -1: %v", err)
	}
}
