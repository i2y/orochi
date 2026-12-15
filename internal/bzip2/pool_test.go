package bzip2

import (
	"math/rand"
	"testing"
)

// The pooled arrays (pool.go) hold whatever the last stream left in them,
// as C's malloc'd arrays do: neither the compressed bytes nor the decoded
// bytes or errors may depend on it.

func dirtyTT(bs int32, fill func(i int) uint32) {
	tt := make([]uint32, int(bs)*100000)
	for i := range tt {
		tt[i] = fill(i)
	}
	putTT(bs, tt)
}

func dirtyComp(bs int, fill func(i int) uint32) {
	n := 100000 * bs
	b := &compBuffers{
		arr1: make([]uint32, n),
		arr2: make([]uint32, n+BZ_N_OVERSHOOT),
		ftab: make([]uint32, 65537),
	}
	for _, a := range [][]uint32{b.arr1, b.arr2, b.ftab} {
		for i := range a {
			a[i] = fill(i)
		}
	}
	putCompBuffers(bs, b)
}

func TestPooledArraysDirty(t *testing.T) {
	fills := []func(i int) uint32{
		func(i int) uint32 { return 0 },
		func(i int) uint32 { return 0xffffffff },
		func(i int) uint32 { return uint32(i)*2654435761 + 12345 },
	}
	rng := rand.New(rand.NewSource(7))
	var inputs [][]byte
	for _, n := range []int{0, 1, 5, 1000, 20000, 150000, 250000} {
		b := make([]byte, n)
		rng.Read(b)
		inputs = append(inputs, b)
		inputs = append(inputs, make([]byte, n))
		txt := make([]byte, n)
		for i := range txt {
			txt[i] = "abcab cabab "[i%12]
		}
		inputs = append(inputs, txt)
	}
	for ii, in := range inputs {
		for _, level := range []int{1, 2, 9} {
			var ref []byte
			for fi, fill := range fills {
				dirtyComp(level, fill)
				got, ret := compressBuff(t, in, level, 30)
				if ret != BZ_OK {
					t.Fatal(ret)
				}
				if fi == 0 {
					ref = got
				} else if string(got) != string(ref) {
					t.Fatalf("input %d level %d: compressed bytes depend on the pooled arrays (fill %d)", ii, level, fi)
				}
			}
			for fi, fill := range fills {
				dirtyTT(int32(level), fill)
				out, ret := decompressBuff(t, ref, len(in)+10, 0)
				if ret != BZ_OK || string(out) != string(in) {
					t.Fatalf("input %d level %d fill %d: decompress ret %d", ii, level, fi, ret)
				}
			}
		}
	}
}

func TestPooledTTCorruptStreams(t *testing.T) {
	n := fuzzCount(300) / 3
	rng := rand.New(rand.NewSource(fuzzSeed(5)))
	fills := []func(i int) uint32{
		func(i int) uint32 { return 0 },
		func(i int) uint32 { return 0xffffffff },
		func(i int) uint32 { return uint32(i)*2654435761 + 12345 },
	}
	for it := 0; it < n; it++ {
		var data []byte
		if it%2 == 0 {
			data = synthStream(rng)
		} else {
			comp, ret := compressBuff(t, fuzzInput(rng), 1+rng.Intn(2), 30)
			if ret != BZ_OK {
				t.Fatal(ret)
			}
			data = mutate(rng, comp)
		}
		ic := inChunks[rng.Intn(len(inChunks))]
		oc := outChunks[rng.Intn(len(outChunks))]
		var ref []traceRec
		for fi, fill := range fills {
			dirtyTT(1, fill)
			dirtyTT(2, fill)
			tr := decodeTrace(data, ic, oc, false, false)
			if fi == 0 {
				ref = tr
			} else if i, ok := equalTraces(ref, tr); !ok {
				t.Fatalf("stream %d: decoding depends on the pooled tt (fill %d) at call %d: %v against %v", it, fi, i, tail(ref, i), tail(tr, i))
			}
		}
	}
}
