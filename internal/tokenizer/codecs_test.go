package tokenizer

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/pyerr"
)

// fakeCodecs knows one encoding, "x-swap", which decodes by exchanging the
// case of ASCII letters, and records what the tokenizer asks of it.
type fakeCodecs struct {
	decodes []string // "encoding/errors/utf8" of each Decode
	opened  []byte   // the data of the last OpenReadline
}

func swapCase(b []byte) string {
	out := make([]byte, len(b))
	for i, c := range b {
		switch {
		case 'a' <= c && c <= 'z':
			c -= 'a' - 'A'
		case 'A' <= c && c <= 'Z':
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return string(out)
}

func (f *fakeCodecs) Decode(encoding, errors string, data []byte, utf8 bool) (string, *pyerr.Exception) {
	f.decodes = append(f.decodes, encoding+"/"+errors+"/"+map[bool]string{false: "no", true: "utf8"}[utf8])
	if encoding != "x-swap" {
		return "", pyerr.New("LookupError", "unknown encoding: "+encoding)
	}
	return swapCase(data), nil
}

func (f *fakeCodecs) OpenReadline(encoding string, data []byte) (ReadlineFunc, *pyerr.Exception) {
	if encoding != "x-swap" {
		return nil, pyerr.New("LookupError", "unknown encoding: "+encoding)
	}
	f.opened = append([]byte(nil), data...)
	// The first readline discards the byte that C seeks back to.
	rest := bytes.NewBuffer(data)
	if _, err := rest.ReadBytes('\n'); err != nil {
		return nil, pyerr.New("OSError", "no first line")
	}
	return func() ([]byte, error) {
		line, err := rest.ReadBytes('\n')
		if len(line) == 0 && err == io.EOF {
			return nil, io.EOF
		}
		return []byte(swapCase(line)), nil
	}, nil
}

// TestCodecsDecodeAnEncodingOfItsOwn is a source in an encoding that the
// tokenizer does not decode itself, which its Codecs decode, from a string
// (decode_str: PyUnicode_Decode, strictly, of the whole source) and from a
// file (fp_setreadl: a stream over the rest of the file, from the byte that
// the line of the cookie ended with).
func TestCodecsDecodeAnEncodingOfItsOwn(t *testing.T) {
	const src = "# coding: x-swap\nX = 'ABC'\n"
	t.Run("string", func(t *testing.T) {
		codecs := &fakeCodecs{}
		st := FromString([]byte(src), true, false, codecs)
		if st.Err != nil || st.Encoding != "" && st.Encoding != "x-swap" {
			t.Fatalf("Err=%v Encoding=%q", st.Err, st.Encoding)
		}
		// The whole source is decoded once, with the cookie's encoding, by
		// decode_str (the decode with a BOM's encoding does not happen).
		if len(codecs.decodes) != 1 || codecs.decodes[0] != "x-swap/strict/utf8" {
			t.Fatalf("decodes = %q", codecs.decodes)
		}
		var strs []string
		for _, tok := range collectRawTokens(st) {
			if tok.typ == STRING || tok.typ == NAME {
				strs = append(strs, tok.str)
			}
		}
		if strings.Join(strs, " ") != "x 'abc'" {
			t.Fatalf("tokens %q", strs)
		}
	})
	t.Run("file", func(t *testing.T) {
		codecs := &fakeCodecs{}
		st := FromFile(strings.NewReader(src), "", nil, nil, codecs)
		var strs []string
		for _, tok := range collectRawTokens(st) {
			if tok.typ == STRING || tok.typ == NAME {
				strs = append(strs, tok.str)
			}
		}
		if st.Err != nil || st.Encoding != "x-swap" || strings.Join(strs, " ") != "x 'abc'" {
			t.Fatalf("Err=%v Encoding=%q tokens %q", st.Err, st.Encoding, strs)
		}
		if string(codecs.opened) != "\nX = 'ABC'\n" {
			t.Fatalf("OpenReadline data = %q", codecs.opened)
		}
	})
	t.Run("file with an unknown encoding", func(t *testing.T) {
		st := FromFile(strings.NewReader("# coding: nope\nx = 1\n"), "", nil, nil, &fakeCodecs{})
		collectRawTokens(st)
		if st.Err == nil || st.Err.Type != "SyntaxError" || st.Err.Msg != "unknown encoding: nope" {
			t.Fatalf("Err=%v", st.Err)
		}
	})
	t.Run("without Codecs", func(t *testing.T) {
		st := FromString([]byte(src), true, false, nil)
		if st.Err == nil || st.Err.Msg != "unknown encoding: x-swap" {
			t.Fatalf("Err=%v", st.Err)
		}
	})
}

// TestCanonicalEncodingFollowsCodecLookup compares the codecs that the
// tokenizer decodes itself with the ones that the codec registry of CPython
// finds for the same names.
func TestCanonicalEncodingFollowsCodecLookup(t *testing.T) {
	names := []string{
		"utf-8", "UTF-8", "utf_8", "utf8", "UTF8", "u8", "utf", "csutf8", "CSUTF8", "CsUtf8", "cp65001",
		"utf-8-sig", "utf-8-unix", "utf--8", "-utf-8", "utf-8-", "Utf 8", "utf 8",
		"latin-1", "Latin-1", "latin_1", "latin1", "Latin 1", "l1", "latin", "iso-8859-1", "ISO-8859-1",
		"iso_8859_1", "iso8859-1", "iso 8859 1", "8859", "cp819", "ibm819", "csisolatin1", "iso-ir-100",
		"ascii", "ASCII", "us-ascii", "US ASCII", "us_ascii", "646", "ansi_x3.4-1968", "ansi_x3.4_1968",
		"cp367", "csascii", "iso646-us", "iso-ir-6", "latin-10", "cp1252", "nope", "", "a.b", "x\ty",
	}
	var script strings.Builder
	script.WriteString("import codecs, json, sys\nout = []\nfor n in json.loads(sys.stdin.read()):\n" +
		"    try:\n        out.append(codecs.lookup(n).name)\n    except LookupError:\n        out.append(None)\n" +
		"print(json.dumps(out))\n")
	in, _ := json.Marshal(names)
	cmd := cpytest.Command(t, "-I", "-B", "-c", script.String())
	cmd.Stdin = bytes.NewReader(in)
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var want []*string
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	for i, name := range names {
		got := canonicalEncoding(name)
		native := map[string]bool{"utf-8": true, "ascii": true, "iso-8859-1": true}
		w := ""
		if want[i] != nil {
			w = *want[i]
		}
		switch w {
		case "utf-8", "ascii", "iso8859-1":
			if w == "iso8859-1" {
				w = "iso-8859-1"
			}
			if got != w {
				t.Errorf("canonicalEncoding(%q) = %q, want %q", name, got, w)
			}
		default:
			if native[got] {
				t.Errorf("canonicalEncoding(%q) = %q, but CPython finds %v", name, got, want[i])
			}
		}
	}
}

// TestCodingCookieOfTheCodecsTheTokenizerKnows is a source with a cookie
// that names UTF-8 in a way that only the codec registry resolves; with no
// Codecs the tokenizer must decode it itself.
func TestCodingCookieOfTheCodecsTheTokenizerKnows(t *testing.T) {
	for _, name := range []string{"csutf8", "CSUTF8", "utf8", "U8"} {
		src := "# coding: " + name + "\nx = 1\n"
		st := FromString([]byte(src), true, false, nil)
		if st.Err != nil {
			t.Errorf("%q: %v", name, st.Err)
		}
	}
}
