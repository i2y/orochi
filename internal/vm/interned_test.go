package vm

import (
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unsafe"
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
		interp := &Interpreter{nshared: nstatic}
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
	ts := &ThreadState{interp: &Interpreter{nshared: nstatic}}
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

// TestSharedInternTable adds strs in steps while others look them up: who has begun
// after a step finds the strs of that step and of those before it, and none that came
// later. Few hashes make long searches, some of which go on at the first place.
func TestSharedInternTable(t *testing.T) {
	texts := internTexts(1500)
	for _, hashes := range [][]uint32{{1<<32 - 1}, {1, 2, 1 << 31, 1<<32 - 2, 1<<32 - 1}, nil} {
		texts := texts
		if hashes != nil {
			texts = texts[:300]
		}
		hash := func(i int) uint32 {
			if hashes == nil {
				return internHash(texts[i])
			}
			return hashes[i%len(hashes)]
		}
		var table sharedInternTable
		strs := make([]*StrObject, len(texts))
		for i, text := range texts {
			strs[i] = unicodeFromString(text)
		}
		number := make(map[*StrObject]int) // of the step that adds each
		var ends []int
		for end, step := 0, 1; end < len(texts); step++ {
			from := end
			if end = min(end+step%7*step%50, len(texts)); end != from {
				ends = append(ends, end)
				for _, s := range strs[from:end] {
					number[s] = end
				}
			}
		}
		look := func(n int) {
			for i, text := range texts {
				want := strs[i]
				if number[want] > n {
					want = nil
				}
				if got := table.find(text, hash(i), uint32(n)); got != want {
					t.Errorf("%d hashes: one who has begun with %d strs finds %v for %q, which came with the first %d", len(hashes), n, got, text, number[strs[i]])
					return
				}
			}
		}
		look(0)
		var wg sync.WaitGroup
		added := 0
		for _, end := range ends {
			var from internTable
			for i := added; i < end; i++ {
				from.add(strs[i], hash(i))
			}
			table.add(&from)
			if n := int(table.n.Load()); n != end {
				t.Fatalf("%d strs, want %d", n, end)
			}
			added = end
			wg.Go(func() {
				for range 3 {
					look(end)
				}
			})
		}
		wg.Wait()
		for _, end := range ends {
			look(end)
		}
		if p := table.places.Load(); len(p.slots) < internRoom(len(texts)) || len(p.slots) > 2*internRoom(len(texts)) {
			t.Errorf("%d places for %d strs", len(p.slots), len(texts))
		}
	}
}

// TestSpecializedTable adds the places of code objects while others look them up and
// leave instructions in them: nobody finds those of another code, and nothing is left
// for an encoding that two code objects have.
func TestSpecializedTable(t *testing.T) {
	var table specializedTable
	const steps, each = 40, 100
	codes := make([][]templateObject, steps)
	left := make(map[*byte]*specializedInstrs)
	twice := make(map[*byte]bool)
	for i := range codes {
		var same []templateObject // at the end, long after the first of each two
		for k := range each {
			co := newCodeObject()
			co.setInstrsData(strings.Clone(fmt.Sprintf("instructions %d %d", i, k)))
			encoded := unsafe.StringData(co.instrsData())
			left[encoded] = &specializedInstrs{ncaches: int32(i*each + k)}
			codes[i] = append(codes[i], &templateCode{co: co}, unicode_empty)
			if k%5 == 0 {
				second := newCodeObject()
				second.setInstrsData(co.instrsData())
				same = append(same, &templateCode{co: second})
				twice[encoded] = true
			}
		}
		codes[i] = append(codes[i], same...)
	}
	codes[0] = append(codes[0], &templateCode{co: newCodeObject()}) // without encoded instructions
	look := func(all bool) bool {
		for encoded, made := range left {
			c := table.find(encoded)
			if c == nil {
				if all {
					t.Error("a code object has no place")
					return false
				}
				continue
			}
			if c.encoded != encoded {
				t.Error("the place of another code object")
				return false
			}
			c.leave(made)
			switch got := c.load(); {
			case twice[encoded] && got != nil, got != nil && got != made, all && !twice[encoded] && got == nil:
				t.Errorf("the instructions %v, want %v; the encoding is that of two: %v", got, made, twice[encoded])
				return false
			}
		}
		return true
	}
	look(false)
	var wg sync.WaitGroup
	var added atomic.Bool
	for range 4 {
		wg.Go(func() {
			for !added.Load() && look(false) {
			}
		})
	}
	for _, objects := range codes {
		table.add(objects)
		runtime.Gosched()
	}
	added.Store(true)
	wg.Wait()
	look(true)
	if table.n != len(left) {
		t.Errorf("%d places, want %d", table.n, len(left))
	}
	table.add(slices.Clone(codes[1])) // each encoding is that of two now
	for _, o := range codes[1] {
		if o, ok := o.(*templateCode); ok && table.find(unsafe.StringData(o.co.instrsData())).load() != nil {
			t.Error("the instructions of a code object whose encoding another one has are still there")
		}
	}
	var none *specializedCode
	if none.load() != nil {
		t.Error("a code object without a place has instructions")
	}
}

// TestInternedInGenerations has interpreters of different ages run at once, each of which
// reads the same modules, while new modules become shared: in each there is one interned
// str for each text, the names in its code objects, those of its host and its own.
func TestInternedInGenerations(t *testing.T) {
	inFreshProcess(t, func(t *testing.T) {
		const modules = 12
		var data []string
		maker := startWith(t, func(ts *ThreadState) {})
		for i := range modules {
			var src strings.Builder
			for k := range 300 {
				fmt.Fprintf(&src, "generation_%d_%d.attribute_%d\n", i, k, k*i)
			}
			co := marshalTestCompile(t, maker, src.String(), "module.py")
			data = append(data, PyBytes_AS_STRING(_PyMarshal_WriteObjectToString(maker, co.value(), Py_MARSHAL_VERSION, 1, nil)))
		}
		Py_FinalizeEx(maker)
		one := func(ts *ThreadState, m int) {
			for range 2 {
				for _, v := range asCode(readOfLibrary(ts, data[m])).coNames.ObItem {
					s, key := asStr(v), PyUnicode_AsUTF8(asStr(v))
					if PyUnicode_InternFromString(ts, key) != s || PyUnicode_InternMortal(ts, unicodeFromString(key)) != s {
						t.Errorf("module %d: another interned str %q", m, key)
						return
					}
				}
			}
			if shared := codeTemplateOf(ts, data[m]) != nil; shared != (sharedStrOf(ts.interp, fmt.Sprintf("generation_%d_7", m)) != nil) {
				t.Errorf("module %d: the interpreter has the template: %v, and not so its strs", m, shared)
			}
		}
		var wg sync.WaitGroup
		for m := range modules {
			ts := startWith(t, func(ts *ThreadState) {})
			for k := range m {
				if codeTemplateOf(ts, data[k]) == nil {
					t.Errorf("interpreter %d has no template of module %d, which was read twice before", m, k)
				}
			}
			one(ts, m) // reads it twice
			wg.Go(func() {
				defer Py_FinalizeEx(ts)
				for k := range modules {
					one(ts, k)
				}
				PyUnicode_InternFromString(ts, fmt.Sprintf("host_name_%d", m))
				internedAge(ts.interp)
				runtime.GC()
				for k := range modules {
					one(ts, k)
				}
			})
		}
		wg.Wait()
		last := startWith(t, func(ts *ThreadState) {})
		defer Py_FinalizeEx(last)
		for m := range modules {
			if codeTemplateOf(last, data[m]) == nil || internedLookup(last.interp, fmt.Sprintf("host_name_%d", m)) != nil {
				t.Errorf("module %d: no template for the last interpreter, or a name of a host", m)
			}
		}
		if n := sharedCounts(); n[1] > int(last.interp.nshared) || len(sharedStrs.places.Load().slots) > 3*n[1] {
			t.Errorf("%d places for %d strs", len(sharedStrs.places.Load().slots), n[1])
		}
	})
}
