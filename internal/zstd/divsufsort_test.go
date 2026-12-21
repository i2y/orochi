package zstd

import (
	"bytes"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

// checkSuffixArray compares divsufsort with a plain sort of the suffixes. A
// string has one suffix array, so the plain sort is a full oracle.
func checkSuffixArray(t *testing.T, name string, T []byte) {
	t.Helper()
	SA := make([]int32, len(T))
	if r := divsufsort(T, SA); r != 0 {
		t.Fatalf("%s: divsufsort of %d bytes = %d", name, len(T), r)
	}
	want := make([]int32, len(T))
	for i := range want {
		want[i] = int32(i)
	}
	slices.SortFunc(want, func(a, b int32) int { return bytes.Compare(T[a:], T[b:]) })
	if !slices.Equal(SA, want) {
		t.Fatalf("%s: divsufsort of %d bytes differs from the sorted suffixes", name, len(T))
	}
}

func TestDivsufsort(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	random := func(n, alphabet int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rng.Intn(alphabet))
		}
		return b
	}
	for n := 0; n < 200; n++ {
		for _, alphabet := range []int{1, 2, 3, 26, 256} {
			checkSuffixArray(t, "short", random(n, alphabet))
		}
	}
	for _, n := range []int{1000, 5000, 60000} {
		for _, alphabet := range []int{2, 4, 26, 256} {
			checkSuffixArray(t, "random", random(n, alphabet))
		}
	}
	// Few distinct two-byte prefixes give the substring sort groups larger
	// than its block, and repeated units give the tandem repeat sort work.
	checkSuffixArray(t, "zeros", make([]byte, 5000))
	for _, unit := range []int{1, 2, 3, 7, 100, 1000} {
		u := random(unit, 4)
		checkSuffixArray(t, "periodic", bytes.Repeat(u, 12000/unit))
		noisy := bytes.Repeat(u, 60000/unit)
		for range 40 {
			noisy[rng.Intn(len(noisy))] ^= 1
		}
		checkSuffixArray(t, "nearly periodic", noisy)
	}
	fib := []byte{0}
	for prev := []byte{1}; len(fib) < 8000; {
		fib, prev = append(slices.Clone(fib), prev...), fib
	}
	checkSuffixArray(t, "fibonacci", fib)
	words := strings.Fields("the quick brown fox jumps over a lazy dog and the other foxes")
	var text []byte
	for len(text) < 100000 {
		text = append(text, words[rng.Intn(len(words))]...)
		text = append(text, ' ')
	}
	checkSuffixArray(t, "text", text)
}
