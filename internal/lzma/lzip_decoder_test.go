package lzma

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// decodeLzip decodes input with init in one Code(Finish) loop and returns
// the output, the last return value and the input left over.
func decodeLzip(t *testing.T, init func(*Stream) Ret, input []byte) (string, Ret, []byte) {
	t.Helper()
	var s Stream
	if ret := init(&s); ret != OK {
		t.Fatalf("decoder init: %v", ret)
	}
	s.In = input
	var out []byte
	for {
		buf := make([]byte, 4096)
		s.Out = buf
		ret := s.Code(Finish)
		out = append(out, buf[:len(buf)-len(s.Out)]...)
		if ret != OK {
			return string(out), ret, s.In
		}
	}
}

// TestLzipTestFiles decodes the .lz files of the xz test corpus as their
// README describes, with concatenated members (xz's default).
func TestLzipTestFiles(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "third_party", "xz", "tests", "files", "*.lz"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 18 {
		t.Fatalf("%d .lz test files, want 18", len(files))
	}
	for _, path := range files {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			input, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			out, ret, rest := decodeLzip(t, func(s *Stream) Ret { return LzipDecoder(s, 1<<30, Concatenated) }, input)
			switch {
			case strings.HasPrefix(name, "good-"):
				if ret != StreamEnd || out != "Hello\nWorld!\n" {
					t.Fatalf("got %v %q", ret, out)
				}
				// Trailing data is left unconsumed, except the bytes that
				// matched the start of the magic.
				want := ""
				if strings.Contains(name, "trailing") {
					want = "Trailing garbage\n"
				}
				if string(rest) != want {
					t.Fatalf("left %q, want %q", rest, want)
				}
			case strings.HasPrefix(name, "bad-"):
				if ret == StreamEnd || ret == OK {
					t.Fatalf("bad file decoded: %q", out)
				}
			case strings.HasPrefix(name, "unsupported-"):
				if ret != OptionsError {
					t.Fatalf("got %v, want OptionsError", ret)
				}
			}
		})
	}
}

// TestLzipDecoderFlags checks a single member without Concatenated, the
// GetCheck stop of TellAnyCheck, IgnoreCheck and the memory limit.
func TestLzipDecoderFlags(t *testing.T) {
	dir := filepath.Join("..", "..", "third_party", "xz", "tests", "files")
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	two := read("good-2-v1-v1.lz")
	out, ret, rest := decodeLzip(t, func(s *Stream) Ret { return LzipDecoder(s, 1<<30, 0) }, two)
	if ret != StreamEnd || out != "Hello\n" || !strings.HasPrefix(string(rest), "LZIP\x01") {
		t.Fatalf("single member: %v %q left %q", ret, out, rest)
	}

	// The auto decoder hands a leading 0x4C to the lzip decoder and keeps
	// the check it reports.
	var s Stream
	if ret := AutoDecoder(&s, 1<<30, TellAnyCheck); ret != OK {
		t.Fatal(ret)
	}
	s.In = read("good-1-v1.lz")
	buf := make([]byte, 64)
	s.Out = buf
	if ret := s.Code(Run); ret != GetCheck {
		t.Fatalf("first Code: %v, want GetCheck", ret)
	}
	if c := s.GetCheck(); c != CheckCRC32 {
		t.Fatalf("check %v, want CRC32", c)
	}
	if ret := s.Code(Finish); ret != StreamEnd {
		t.Fatalf("second Code: %v", ret)
	}
	if got := string(buf[:len(buf)-len(s.Out)]); got != "Hello\nWorld!\n" {
		t.Fatalf("got %q", got)
	}

	crc := read("bad-1-v1-crc32.lz")
	if _, ret, _ := decodeLzip(t, func(s *Stream) Ret { return LzipDecoder(s, 1<<30, 0) }, crc); ret != DataError {
		t.Fatalf("bad CRC32: %v, want DataError", ret)
	}
	if out, ret, _ := decodeLzip(t, func(s *Stream) Ret { return LzipDecoder(s, 1<<30, IgnoreCheck) }, crc); ret != StreamEnd || out != "Hello\nWorld!\n" {
		t.Fatalf("bad CRC32 with IgnoreCheck: %v %q", ret, out)
	}

	good := read("good-1-v1.lz")
	if _, ret, _ := decodeLzip(t, func(s *Stream) Ret { return LzipDecoder(s, 1, 0) }, good); ret != MemlimitError {
		t.Fatalf("memlimit 1: %v, want MemlimitError", ret)
	}
}

// TestLzipMutationsNeverPanic decodes every one-byte change and every
// truncation of two-member .lz files (version 0 and 1 footers) with the
// lzip and the auto decoders, in several input and output shapes.
func TestLzipMutationsNeverPanic(t *testing.T) {
	decoders := []struct {
		name string
		init func(*Stream) Ret
	}{
		{"lzip", func(s *Stream) Ret { return LzipDecoder(s, 1<<30, Concatenated|TellAnyCheck) }},
		{"auto", func(s *Stream) Ret { return AutoDecoder(s, 1<<30, 0) }},
	}
	shapes := [][2]int{{1 << 20, 1 << 16}, {1, 7}, {5, 1000}}
	for _, name := range []string{"good-2-v0-v1.lz", "good-2-v1-v1.lz"} {
		valid, err := os.ReadFile(filepath.Join("..", "..", "third_party", "xz", "tests", "files", name))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range decoders {
			for pos := range valid {
				for _, delta := range []byte{1, 2, 4, 0x10, 0x80, 0xff, 0x55} {
					m := append([]byte(nil), valid...)
					m[pos] ^= delta
					for _, sh := range shapes {
						decodeNoPanic(t, d.name, d.init, m, sh[0], sh[1])
					}
				}
			}
			for cut := 0; cut <= len(valid); cut++ {
				decodeNoPanic(t, d.name, d.init, valid[:cut], 1<<20, 4096)
				decodeNoPanic(t, d.name, d.init, append(append([]byte(nil), valid[:cut]...), 'L', 'Z', 0, 0), 3, 100)
			}
		}
	}
}
