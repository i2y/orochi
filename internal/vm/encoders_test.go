package vm

import (
	"os"
	"strings"
	"testing"
)

// TestEncodersOfLongStrs runs testdata/encoders.py: what the encoders make of strs
// whose output is below and above the size from which the memory limit is asked, with
// each error handler, and with handlers that return much or go back.
func TestEncodersOfLongStrs(t *testing.T) {
	src, err := os.ReadFile("testdata/encoders.py")
	if err != nil {
		t.Fatal(err)
	}
	checkSameAsCPython(t, string(src))
}

// TestEscapedSize: the size that escapedSize counts is that of what the encoders of
// the escapes make.
func TestEscapedSize(t *testing.T) {
	ts := newInitializedThreadState(t)
	for _, chars := range []string{"abc", "a\\\n\t\r\x00\x1f\x7f~ ", "a\\\u00e9\u00ff\u0080", "a\n\u00e9\u0100\u3042\uffff", "a\\\u00e9\u3042\U00010000\U0010ffff"} {
		s := PyUnicode_FromString(strings.Repeat(chars, 7))
		u := asStr(s)
		if n, size := PyBytes_GET_SIZE(PyUnicode_AsUnicodeEscapeString(ts, s)), escapedSize(u, false); n != size {
			t.Errorf("unicode_escape of %q: %d bytes, counted %d", chars, n, size)
		}
		if n, size := PyBytes_GET_SIZE(PyUnicode_AsRawUnicodeEscapeString(ts, s)), escapedSize(u, true); n != size {
			t.Errorf("raw_unicode_escape of %q: %d bytes, counted %d", chars, n, size)
		}
	}
}

// TestEncodersNearALimit: an encoder whose output is much smaller than it may be for
// a str of that length does not ask for more than there is.
func TestEncodersNearALimit(t *testing.T) {
	ts := newInitializedThreadState(t)
	const n = 10 << 20
	narrow, wide := PyUnicode_FromString(strings.Repeat("x", n)), PyUnicode_FromString(strings.Repeat("x", n)+"\u3042")
	limitMemory(t, 32<<20)
	for _, test := range []struct {
		name string
		size int
		f    func() Value
	}{
		{"unicode_escape", n, func() Value { return PyUnicode_AsUnicodeEscapeString(ts, narrow) }},
		{"unicode_escape of a wide str", n + 6, func() Value { return PyUnicode_AsUnicodeEscapeString(ts, wide) }},
		{"raw_unicode_escape of a wide str", n + 6, func() Value { return PyUnicode_AsRawUnicodeEscapeString(ts, wide) }},
		{"UTF-7", n, func() Value { return _PyUnicode_EncodeUTF7(ts, narrow, 0, 0, cstring{}) }},
	} {
		if v := test.f(); v.IsNULL() {
			t.Errorf("%s: %s", test.name, marshalTestError(ts))
		} else if PyBytes_GET_SIZE(v) != test.size {
			t.Errorf("%s: %d bytes, want %d", test.name, PyBytes_GET_SIZE(v), test.size)
		}
	}
}

// TestUTF7NearALimit: an ASCII str that UTF-7 leaves as it is needs one buffer of
// its length.
func TestUTF7NearALimit(t *testing.T) {
	ts := newInitializedThreadState(t)
	const n = 10 << 20
	str := PyUnicode_FromString(strings.Repeat("x", n))
	limitMemory(t, n+n/4)
	if v := _PyUnicode_EncodeUTF7(ts, str, 0, 0, cstring{}); v.IsNULL() {
		t.Error(marshalTestError(ts))
	} else if PyBytes_GET_SIZE(v) != n {
		t.Errorf("%d bytes, want %d", PyBytes_GET_SIZE(v), n)
	}
}

// TestBytesRoomNearALimit: a buffer that grows by a few bytes at a time is copied a
// few times only, also when the limit refuses the usual growth.
func TestBytesRoomNearALimit(t *testing.T) {
	ts := newInitializedThreadState(t)
	const most = 40 // each copy has a sixteenth more
	for _, start := range []int{24 << 10, 512 << 10} {
		for quarters := 1; quarters < 16; quarters += 2 {
			limitMemory(t, int64(start*quarters/4))
			b := bytesRoom(ts, nil, start)
			copies := 0
			for b != nil && len(b) < 4*start && copies <= most {
				if cap(b)-len(b) < 8 {
					copies++
				}
				if b = bytesRoom(ts, b, 8); b != nil {
					b = b[:len(b)+8]
				}
			}
			if copies > most {
				t.Errorf("room for %d/4 of %d bytes: more than %d copies, the last with %d bytes", quarters, start, most, len(b))
			}
			PyErr_Clear(ts)
		}
	}
}
