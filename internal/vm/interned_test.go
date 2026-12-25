package vm

import (
	"fmt"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
	"weak"
)

// internTexts returns n texts in UTF-8 of all the kinds of strs.
func internTexts(n int) []string {
	texts := []string{"\x00", "a\x00", "\xed\xa0\x80", "\xed\xa0\x80\xed\xb0\x80", "é", "éa", "aé"}
	for i := len(texts); i < n; i++ {
		texts = append(texts, []string{"name_%d", "naïve_%d", "名前_%d", "%d_𝒳", "%d_\xed\xa0\x80", strings.Repeat("long", 40) + "%d"}[i%6])
		texts[i] = fmt.Sprintf(texts[i], i)
	}
	return texts
}

// TestInternTable compares the tables with a map: few hashes for many texts, some
// of which begin at the last place, so that a search goes on at the first.
func TestInternTable(t *testing.T) {
	texts := internTexts(3000)
	for _, hashes := range [][]uint32{{1}, {1<<32 - 1}, {1, 2, 1 << 31, 1<<32 - 2, 1<<32 - 1}, nil} {
		texts := texts
		if hashes != nil {
			texts = texts[:300]
		}
		hash := func(text string) uint32 {
			if hashes == nil {
				return internHash(text)
			}
			return hashes[len(text)%len(hashes)]
		}
		var table internTable
		model := make(map[string]*StrObject)
		same := func() {
			for _, text := range texts {
				h := hash(text)
				if got := table.find(text, h); got != model[text] {
					t.Fatalf("%d hashes, %d strs: find(%q) = %v, want %v", len(hashes), len(model), text, got, model[text])
				}
				if s := model[text]; s != nil && !table.has(s, h) || table.has(unicodeFromString(text+"x"), h) {
					t.Fatalf("%d hashes, %d strs: has(%q) is wrong", len(hashes), len(model), text)
				}
			}
			if table.n != len(model) || len(table.hashes) != 0 && len(table.hashes) < internRoom(table.n) {
				t.Fatalf("%d strs in %d places, want %d", table.n, len(table.hashes), len(model))
			}
		}
		same()
		for i, text := range texts {
			s := unicodeFromString(text)
			table.add(s, hash(text))
			model[text] = s
			if i%(len(texts)/10) == 0 {
				same()
			}
		}
		same()
		room := internRoom(2 * len(texts))
		old := internOldTable{hashes: make([]uint32, room), strs: make([]weak.Pointer[StrObject], room)}
		for range 2 { // the second time changes nothing
			for text, s := range model {
				old.put(weak.Make(s), hash(text))
			}
		}
		if old.n != len(model) {
			t.Fatalf("%d hashes: %d old strs, want %d", len(hashes), old.n, len(model))
		}
		for _, text := range texts {
			if got := old.find(text, hash(text)); got != model[text] {
				t.Fatalf("%d hashes: %q is %v among the old strs, want %v", len(hashes), text, got, model[text])
			}
			if old.find(text+"x", hash(text)) != nil {
				t.Fatalf("%d hashes: %q is an old str", len(hashes), text+"x")
			}
		}
		runtime.KeepAlive(model)
	}
}

// TestInternedIs compares internedIs with the UTF-8 of the strs.
func TestInternedIs(t *testing.T) {
	texts := append(internTexts(40), "", "é", "e", "名", "名前", "\xed\xa0\x80", "\xff", "\xed")
	for _, a := range texts {
		s := unicodeFromString(a)
		for _, b := range texts {
			if got, want := internedIs(s, b), PyUnicode_AsUTF8(s) == b; got != want {
				t.Errorf("internedIs(%q, %q) = %v", a, b, got)
			}
		}
	}
}

// TestInternedRandomly interns, drops and ages strs in any order, with
// collections between: a str that something holds is the only one of its text, and the
// size counts each text once.
func TestInternedRandomly(t *testing.T) {
	initStaticTypes()
	texts := internTexts(2000)
	for seed := range uint64(4) {
		rnd := rand.New(rand.NewPCG(seed, 1))
		interp := &Interpreter{sharedInterned: staticInterned}
		ts := &ThreadState{interp: interp}
		static := make(map[string]bool)
		held, ever := make(map[string]*StrObject), make(map[string]bool)
		for step := range 60_000 {
			text := texts[rnd.IntN(len(texts))]
			switch k := rnd.IntN(10_000); {
			case k < 2:
				runtime.GC()
			case k < 12:
				internedAge(interp)
			case k < 3000:
				delete(held, text)
			default:
				var s *StrObject
				if k%2 == 0 {
					s = PyUnicode_InternFromString(ts, text)
				} else {
					s = PyUnicode_InternMortal(ts, unicodeFromString(text))
				}
				if PyUnicode_AsUTF8(s) != text || s.interned == SSTATE_NOT_INTERNED {
					t.Fatalf("seed %d, step %d: %q interned is %q, state %d", seed, step, text, PyUnicode_AsUTF8(s), s.interned)
				}
				if held[text] != nil && held[text] != s {
					t.Fatalf("seed %d, step %d: two interned strs %q", seed, step, text)
				}
				if s.interned == SSTATE_INTERNED_IMMORTAL_STATIC {
					static[text] = true
				} else {
					held[text], ever[text] = s, true
				}
			}
			if step%5000 == 0 {
				if n := internedSize(interp); n < len(held) || n > len(ever) {
					t.Fatalf("seed %d, step %d: size %d, want %d to %d", seed, step, n, len(held), len(ever))
				}
			}
		}
		if len(static) == 0 {
			t.Error("no text is that of a static str")
		}
		// All that nothing holds is freed, and the size is exact.
		internedAge(interp)
		for range 2 {
			runtime.GC()
		}
		if n := internedSize(interp); n != len(held) {
			t.Errorf("seed %d: size %d after a collection, want %d", seed, n, len(held))
		}
		for text, s := range held {
			if internedLookup(interp, text) != nil {
				t.Fatalf("seed %d: %q is not old", seed, text)
			}
			if PyUnicode_InternFromString(ts, text) != s {
				t.Fatalf("seed %d: another str %q in place of the old one", seed, text)
			}
		}
		if n := internedSize(interp); n != len(held) {
			t.Errorf("seed %d: size %d with all of them young again, want %d", seed, n, len(held))
		}
	}
}

// TestInternInvalidUTF8: a Go string that is not valid is interned as the str that is
// made of it, under the text of that str.
func TestInternInvalidUTF8(t *testing.T) {
	initStaticTypes()
	ts := &ThreadState{interp: &Interpreter{sharedInterned: staticInterned}}
	s := PyUnicode_InternFromString(ts, "wrong \xff byte")
	for _, text := range []string{"wrong \xff byte", "wrong � byte"} {
		if got := PyUnicode_InternFromString(ts, text); got != s {
			t.Errorf("%q gives another str than before", text)
		}
	}
	if got := PyUnicode_InternMortal(ts, unicodeFromString("wrong � byte")); got != s {
		t.Error("the str of the same text is another one")
	}
}
