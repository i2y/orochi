package tokenizer

import (
	"bytes"
	"io"
	"strings"
	"testing"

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
