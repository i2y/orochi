package zlib

import (
	"math/rand"
	"slices"
	"testing"
)

// TestSlideTable compares slideTable with the loop over single entries, for every
// entry and window size, at each place in a word.
func TestSlideTable(t *testing.T) {
	for bits := 8; bits <= 15; bits++ {
		wsize := 1 << bits
		for shift := range 5 {
			table := make([]uint16, shift+1<<16)
			want := make([]uint16, len(table))
			for i := range table {
				table[i] = uint16(i - shift)
				if int(table[i]) >= wsize {
					want[i] = table[i] - uint16(wsize)
				}
			}
			slideTable(table, uint16(wsize))
			if i := slices.Compare(table, want); i != 0 {
				t.Errorf("window of %d, first entry %d: the tables differ", wsize, -shift)
			}
		}
	}
	// Neighbors of every kind.
	r := rand.New(rand.NewSource(1))
	edges := []uint16{0, 1, 255, 256, 257, 4095, 4096, 4097, 32767, 32768, 32769, 65535}
	for range 20000 {
		wsize := uint16(1) << (8 + r.Intn(8))
		table := make([]uint16, r.Intn(14))
		for i := range table {
			table[i] = edges[r.Intn(len(edges))]
		}
		want := slices.Clone(table)
		for i, m := range want {
			want[i] = 0
			if m >= wsize {
				want[i] = m - wsize
			}
		}
		got := slices.Clone(table)
		slideTable(got, wsize)
		if !slices.Equal(got, want) {
			t.Fatalf("%d of %v: %v, want %v", wsize, table, got, want)
		}
	}
}

// TestInsertStrings compares insertStrings with that many calls of insertString.
func TestInsertStrings(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	state := func() *deflateState {
		return &deflateState{wSize: 256, wMask: 255, window: make([]byte, 512), prev: make([]uint16, 256),
			head: make([]uint16, 512), hashSize: 512, hashMask: 511, hashShift: 3}
	}
	for range 2000 {
		one, all := state(), state()
		letters := 1 + r.Intn(4)
		for i := range one.window {
			one.window[i] = byte('a' + r.Intn(letters))
		}
		copy(all.window, one.window)
		for str := 0; str < 300; {
			n := r.Intn(200)
			for i := range n {
				insertString(one, str+i)
			}
			insertStrings(all, str, n)
			str += n
			if one.insH != all.insH || !slices.Equal(one.head, all.head) || !slices.Equal(one.prev, all.prev) {
				t.Fatalf("the tables differ after %d strings up to %d", n, str)
			}
		}
	}
}
