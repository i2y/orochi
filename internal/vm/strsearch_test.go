package vm

import (
	"math/rand"
	"slices"
	"strings"
	"testing"
	"unsafe"
)

// TestStrSearch compares the searches of strsearch.go with a search that looks
// at each position, over strings of few characters (many near matches) and of
// all bytes, at all lengths around the word size and past the vector limits.
func TestStrSearch(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	alphabets := []string{"ab", "abc", "\x00\x01", "\x7f\x80\xff\x00", "abcdefghijklmnopqrstuvwxyz ", ""}
	text := func(alphabet string, n int) string {
		b := make([]byte, n)
		for i := range b {
			if alphabet == "" {
				b[i] = byte(r.Intn(256))
			} else {
				b[i] = alphabet[r.Intn(len(alphabet))]
			}
		}
		return string(b)
	}
	naive := func(s, sub string) (first, last, count int) {
		first, last = -1, -1
		next := 0
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				if first < 0 {
					first = i
				}
				last = i
				if i >= next {
					count++
					next = i + len(sub)
				}
			}
		}
		return first, last, count
	}
	for round := range 60000 {
		alphabet := alphabets[round%len(alphabets)]
		n := r.Intn(40)
		if round%16 == 0 {
			n = r.Intn(3000)
		}
		s := text(alphabet, n)
		sub := text(alphabet, 1+r.Intn(6))
		switch round / 7 % 5 {
		case 0: // a piece of s, sometimes long
			if n > 0 {
				i := r.Intn(n)
				sub = s[i : i+1+r.Intn(n-i)]
			}
		case 1: // rare characters in a run of one
			b := []byte(strings.Repeat("a", n))
			for range r.Intn(4) {
				if n > 0 {
					b[r.Intn(n)] = 'b'
				}
			}
			s = string(b)
			sub = strings.Repeat("a", r.Intn(20)) + "b" + strings.Repeat("a", r.Intn(20))
		}
		first, last, count := naive(s, sub)
		if got := indexStr(s, sub); got != first {
			t.Fatalf("indexStr(%q, %q) = %d, want %d", s, sub, got, first)
		}
		if got := lastIndexStr(s, sub); got != last {
			t.Fatalf("lastIndexStr(%q, %q) = %d, want %d", s, sub, got, last)
		}
		if got := countStr(s, sub, maxSsize); got != count {
			t.Fatalf("countStr(%q, %q) = %d, want %d", s, sub, got, count)
		}
		if most := 1 + r.Intn(3); countStr(s, sub, most) != min(count, most) {
			t.Fatalf("countStr(%q, %q, %d) = %d of %d", s, sub, most, countStr(s, sub, most), count)
		}
		first, last, count = naive(s, sub[:1])
		if indexChar(s, sub[0]) != first || lastIndexChar(s, sub[0]) != last || countChar(s, sub[0]) != count {
			t.Fatalf("the searches of %q in %q: %d %d %d, want %d %d %d", sub[:1], s,
				indexChar(s, sub[0]), lastIndexChar(s, sub[0]), countChar(s, sub[0]), first, last, count)
		}
	}
}

// TestStrRoom checks that a str of each length and kind has aligned memory of
// its own that holds all its characters, in its object up to strInlineMost.
func TestStrRoom(t *testing.T) {
	for _, kind := range []int{1, 2, 4} {
		for size := 1; size*kind <= strInlineMost+16; size++ {
			s, next := newStrAlloc(size, kind, kind == 1), newStrAlloc(size, kind, kind == 1)
			n := size * kind
			start := uintptr(unsafe.Pointer(unsafe.StringData(s.data)))
			inside := start == uintptr(unsafe.Pointer(&s.inlineData[0]))
			if len(s.data) != n || start%8 != 0 || inside != (n <= strInlineMost) {
				t.Fatalf("a str of %d bytes: %d bytes, inside %v", n, len(s.data), inside)
			}
			if inside {
				room := writerCapacity(s, size) * kind
				if room < n || room-n >= 32 {
					t.Fatalf("room for %d bytes for %d", room, n)
				}
				all := unsafe.Slice(unsafe.StringData(s.data), room)
				for i := range all {
					all[i] = 0xff
				}
			}
			if next.ObType != &PyUnicode_Type || next.hash != -1 || strings.Trim(next.data, "\x00") != "" {
				t.Fatalf("a str of %d bytes reaches into another object", n)
			}
		}
	}
}

// TestStrMatches compares the places that strMatches finds, and what count,
// replace and split make of them, with a search for each place on its own, for
// texts of few different characters, where matches are dense, overlap or are
// almost right, and for matches far from each other.
func TestStrMatches(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	ts := newInitializedThreadState(t)
	for range 20000 {
		letters := "ab, x\x80\xff\x00"[:2+r.Intn(7)]
		text := make([]byte, r.Intn([]int{12, 40, 300, 3000}[r.Intn(4)]))
		rare := r.Intn(3) == 0
		for i := range text {
			text[i] = letters[r.Intn(len(letters))]
			if rare && r.Intn(100) != 0 {
				text[i] = '.'
			}
		}
		s := string(text)
		sub := string(text[:min(len(text), 1+r.Intn(4))])
		if r.Intn(4) == 0 && len(s) > 0 {
			k := r.Intn(len(s))
			sub = s[k:min(len(s), k+1+r.Intn(20))]
		}
		if sub == "" {
			sub = "ab"
		}
		var want []int
		for at := 0; ; {
			k := strings.Index(s[at:], sub)
			if k < 0 {
				break
			}
			want = append(want, at+k)
			at += k + len(sub)
		}
		m, got := newStrMatches(s, sub, 0), []int(nil)
		places := make([]int, 1+r.Intn(40))
		for n := len(places); n == len(places); {
			n = m.fill(places)
			got = append(got, places[:n]...)
		}
		if !slices.Equal(got, want) || m.fill(places) != 0 {
			t.Fatalf("places of %q in %q: %v, want %v", sub, s, got, want)
		}
		most := 1 + r.Intn(40)
		if n := countStr(s, sub, most); n != min(most, len(want)) {
			t.Fatalf("count of %q in %q up to %d: %d", sub, s, most, n)
		}
		to := []string{"", "y", "yz", "<longer>"}[r.Intn(4)]
		self, old, new := newStrPiece(s, false), newStrPiece(sub, false), newStrPiece(to, true)
		v := asStr(mustOK(t, ts, replace(ts, self.value(), old.value(), new.value(), most)))
		if w := strings.Replace(s, sub, to, most); v.data != w {
			t.Fatalf("%q.replace(%q, %q, %d) = %q, want %q", s, sub, to, most, v.data, w)
		}
		list := asList(mustOK(t, ts, strSplit(ts, self, sub, most)))
		for i, w := range strings.SplitN(s, sub, most+1) {
			if i >= len(list.ObItem) || asStr(list.ObItem[i]).data != w {
				t.Fatalf("%q.split(%q, %d): piece %d is not %q", s, sub, most, i, w)
			}
		}
	}
}
