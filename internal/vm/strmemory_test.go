package vm

import (
	"strings"
	"testing"
)

// TestStrPartMemory checks the note of the memory that a part of a str keeps.
func TestStrPartMemory(t *testing.T) {
	text := _PyUnicode_FromASCII(strings.Repeat("0123456789", 100))
	if got := strMemory(text); got != 1000 || text.isPart() {
		t.Fatalf("a text: memory %d, part %v", got, text.isPart())
	}
	half := PyUnicode_Substring(text, 100, 600)
	if got := strMemory(half); got != 1000 || !half.isPart() {
		t.Errorf("a half: memory %d, part %v", got, half.isPart())
	}
	less := PyUnicode_Substring(text, 100, 599)
	if got := strMemory(less); got != 499 || less.isPart() {
		t.Errorf("less than a half: memory %d, part %v", got, less.isPart())
	}
	part := PyUnicode_Substring(half, 1, 500)
	if got := strMemory(part); got != 499 || part.isPart() || part.data != text.data[101:600] {
		t.Errorf("a part of the half: memory %d, part %v", got, part.isPart())
	}
	same := _PyUnicode_Copy(half)
	if got := strMemory(same); got != 1000 {
		t.Errorf("a copy of the half: memory %d", got)
	}
	// The characters of a short str are in its object: they are no note.
	short := PyUnicode_Substring(text, 0, 24)
	if got := strMemory(short); got != 24 || short.isPart() || !short.dataInside() {
		t.Errorf("a short str: memory %d, part %v", got, short.isPart())
	}
}

// TestStrDataMovesOut has strs whose characters are in the object first and
// elsewhere then, by each way that there is: the old characters are no note of
// a memory size.
func TestStrDataMovesOut(t *testing.T) {
	ts := newTestThreadState(t)
	short, more := "abcde", strings.Repeat("0123456789", 5)
	for _, first := range []string{short, "abcdefghijklmnopqrstuvwx"} {
		all := first + more
		moved := map[string]*StrObject{}

		// The buffer of a writer that grows.
		var w PyUnicodeWriter
		_PyUnicodeWriter_Init(&w)
		w.WriteASCII(ts, first)
		w.WriteASCII(ts, first)
		w.WriteASCII(ts, more)
		w.WriteASCII(ts, more)
		moved["writer"] = asStr(w.Finish(ts))

		// One that grows and has a wider character then.
		_PyUnicodeWriter_Init(&w)
		w.WriteASCII(ts, first)
		w.WriteASCII(ts, more)
		w.WriteChar(ts, 0xe9)
		moved["wider writer"] = asStr(w.Finish(ts))

		// resize_compact of a str being made.
		s := newStrPiece(first, true)
		s = resize_compact(ts, s, len(all))
		copy(PyUnicode_1BYTE_DATA(s), all)
		moved["resize_compact"] = s

		// Concatenations, the second of which makes a buffer.
		s = unicodeConcatStrs(ts, newStrPiece(first, true), newStrPiece("xy", true))
		s = unicodeConcatStrs(ts, s, _PyUnicode_FromASCII(more))
		moved["concatenation"] = s
		moved["its copy"] = _PyUnicode_Copy(s)
		moved["concatenation in place"] = unicodeConcatStrs(ts, s, newStrPiece("z", true))

		for name, s := range moved {
			n := PyUnicode_GET_LENGTH(s)
			if m := strMemory(s); m < len(s.data) || m > 3*len(s.data)+strInlineMost {
				t.Errorf("%s of %q: %d bytes have a memory of %d", name, first, len(s.data), m)
			}
			want := s.goString()
			for _, cut := range []int{1, n/2 - 1, n - 26} {
				if got := PyUnicode_Substring(s, cut, n).goString(); got != string([]rune(want)[cut:]) {
					t.Errorf("%s of %q from %d on: %q", name, first, cut, got)
				}
			}
		}
	}

	// A copy or an instance of a subclass has the characters of a short str
	// in the object of that str.
	inside := newStrPiece("abcdefghijkl", true)
	if c := _PyUnicode_Copy(inside); c.dataInside() || c.isPart() || strMemory(c) != 12 {
		t.Errorf("a copy of a short str: inside %v, part %v, memory %d", c.dataInside(), c.isPart(), strMemory(c))
	}
}
