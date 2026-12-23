package tokenizer

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

type rawToken struct {
	typ     int
	str     string
	lineno  int
	col     int
	endline int
	endcol  int
}

func collectRawTokens(st *State) []rawToken {
	var out []rawToken
	for i := 0; i < 10000; i++ {
		var tok Token
		typ := st.Get(&tok)
		s := ""
		if tok.Start >= 0 && tok.End >= tok.Start && tok.End <= len(st.Buf) {
			s = string(st.Buf[tok.Start:tok.End])
		}
		out = append(out, rawToken{typ, s, tok.Lineno, tok.ColOffset, tok.EndLineno, tok.EndColOffset})
		if typ == ENDMARKER || typ == ERRORTOKEN {
			break
		}
	}
	return out
}

func tokenTypes(tokens []rawToken) []int {
	out := make([]int, len(tokens))
	for i, tok := range tokens {
		out[i] = tok.typ
	}
	return out
}

func TestFromStringEncodingDetection(t *testing.T) {
	t.Run("BOM", func(t *testing.T) {
		st := FromString([]byte("\xef\xbb\xbf# coding: utf-8\nx=1\n"), true, false, nil)
		if st.Err != nil || st.Encoding != "utf-8" {
			t.Fatalf("Err=%v Encoding=%q", st.Err, st.Encoding)
		}
		if bytes.HasPrefix(st.Buf, []byte("\xef\xbb\xbf")) {
			t.Fatal("BOM was not removed from the tokenization buffer")
		}
	})
	t.Run("cookie first line latin-1", func(t *testing.T) {
		st := FromString([]byte("# coding: latin-1\nx='\xe9'\n"), true, false, nil)
		if st.Err != nil || st.Encoding != "iso-8859-1" {
			t.Fatalf("Err=%v Encoding=%q", st.Err, st.Encoding)
		}
		tokens := collectRawTokens(st)
		if len(tokens) < 4 || tokens[2].typ != STRING || tokens[2].str != "'\xc3\xa9'" {
			t.Fatalf("latin-1 source was not recoded to UTF-8: %#v", tokens)
		}
	})
	t.Run("cookie second line latin-1", func(t *testing.T) {
		st := FromString([]byte("#!/usr/bin/env python\n# coding: iso_latin_1\nx='\xe9'\n"), true, false, nil)
		if st.Err != nil || st.Encoding != "iso-8859-1" {
			t.Fatalf("Err=%v Encoding=%q", st.Err, st.Encoding)
		}
	})
	t.Run("BOM conflict", func(t *testing.T) {
		st := FromString([]byte("\xef\xbb\xbf# coding: latin-1\n"), true, false, nil)
		if st.Err == nil || st.Err.Type != "SyntaxError" || st.Err.Msg != "encoding problem: iso-8859-1 with BOM" {
			t.Fatalf("Err=%v", st.Err)
		}
		if st.Done != E_DECODE {
			t.Fatalf("Done=%d, want E_DECODE", st.Done)
		}
	})
	t.Run("ascii decode error", func(t *testing.T) {
		st := FromString([]byte("# coding: ascii\n\xe9\n"), true, false, nil)
		if st.Err == nil || st.Err.Type != "UnicodeDecodeError" ||
			st.Err.Msg != "'ascii' codec can't decode byte 0xe9 in position 16: ordinal not in range(128)" {
			t.Fatalf("Err=%v", st.Err)
		}
	})
	t.Run("unknown encoding", func(t *testing.T) {
		st := FromString([]byte("# coding: foo\n"), true, false, nil)
		if st.Err == nil || st.Err.Type != "SyntaxError" || st.Err.Msg != "unknown encoding: foo" || !st.Err.Located || st.Err.Lineno != 0 || st.Err.Offset != -1 {
			t.Fatalf("Err=%v", st.Err)
		}
	})
	t.Run("invalid utf-8", func(t *testing.T) {
		st := FromString([]byte("\xe9\n"), true, false, nil)
		if st.Err == nil || st.Err.Type != "SyntaxError" ||
			!strings.HasPrefix(st.Err.Msg, "Non-UTF-8 code starting with '\\xe9' on line 1,") {
			t.Fatalf("Err=%v", st.Err)
		}
	})
}

func TestNewlineTranslationAndExecInput(t *testing.T) {
	plain := collectRawTokens(FromString([]byte("x=1\r\n"), true, false, nil))
	if len(plain) < 4 || plain[3].typ != NEWLINE || plain[3].str != "" {
		t.Fatalf("CRLF was not translated to LF: %#v", plain)
	}
	preserved := collectRawTokens(FromString([]byte("x=1\r\n"), true, true, nil))
	if len(preserved) < 4 || preserved[3].typ != NEWLINE || preserved[3].str != "\r" {
		t.Fatalf("CRLF was not preserved: %#v", preserved)
	}
	noFinalNL := collectRawTokens(FromString([]byte("x=1"), true, false, nil))
	if len(noFinalNL) < 4 || noFinalNL[3].typ != NEWLINE {
		t.Fatalf("exec input did not get a final NEWLINE: %#v", noFinalNL)
	}
	noExec := collectRawTokens(FromString([]byte("x=1"), false, false, nil))
	if len(noExec) < 4 || noExec[3].typ != ENDMARKER {
		t.Fatalf("single input without exec_input should end without a NEWLINE: %#v", noExec)
	}
}

func TestFromUTF8Basics(t *testing.T) {
	st := FromUTF8("x='é'\n", true, false)
	if st.Err != nil || st.Encoding != "utf-8" || st.DecodingState != STATE_NORMAL {
		t.Fatalf("Err=%v Encoding=%q state=%d", st.Err, st.Encoding, st.DecodingState)
	}
	tokens := collectRawTokens(st)
	if len(tokens) < 4 || tokens[2].typ != STRING || tokens[2].str != "'é'" {
		t.Fatalf("unexpected tokens: %#v", tokens)
	}
}

func sameRawTokens(a, b []rawToken) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestFromUTF8MatchesReadlineCorpus compares the two constructors on the
// corpus after the same Unicode decoding used by TestLibCorpus. CRLF-bearing
// files are allowed to differ because _PyTokenizer_translate_newlines is part
// of FromUTF8 but not of the readline underflow path.
func TestFromUTF8MatchesReadlineCorpus(t *testing.T) {
	root := "../../third_party/cpython-src/Lib"
	compared, different, skipped := 0, 0, 0
	var examples []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".py") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		enc := "utf-8"
		if bytes.Contains(data, []byte("coding: latin-1")) || bytes.Contains(data, []byte("coding=latin-1")) || bytes.Contains(data, []byte("coding: iso-8859-1")) {
			enc = "iso-8859-1"
		}
		if bytes.Contains(data, []byte("coding: koi8-r")) {
			skipped++
			return nil
		}
		var text string
		if enc == "iso-8859-1" {
			text = latin1Decode(data)
		} else {
			text = string(data)
		}
		a := collectRawTokens(FromUTF8(text, true, false))
		b := collectRawTokens(FromReadline(stringIOReadline(text), "", true, true))
		if sameRawTokens(a, b) {
			compared++
		} else {
			different++
			if len(examples) < 8 {
				examples = append(examples, path)
			}
			if !bytes.Contains(data, []byte{'\r'}) && !strings.HasSuffix(path, "tokenizedata/badsyntax_pep3120.py") {
				t.Errorf("unexplained non-CRLF difference between FromUTF8 and FromReadline: %s", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Skipf("CPython Lib not available: %v", err)
	}
	t.Logf("FromUTF8/FromReadline raw token comparison: %d same, %d different, %d skipped; examples %v",
		compared, different, skipped, examples)
	t.Log("allowed differences: CR/CRLF input is newline-translated only by FromUTF8 (_PyTokenizer_translate_newlines in utf8_tokenizer.c), and badsyntax_pep3120.py is not valid UTF-8 while FromUTF8's contract already requires UTF-8; the readline path validates UTF-8 in tok_underflow_readline")
}

func TestFromFileAndFindEncoding(t *testing.T) {
	st := FromFile(bytes.NewReader([]byte("# coding: latin-1\nx='\xe9'\n")), "", nil, nil, nil)
	tokens := collectRawTokens(st)
	if st.Err != nil || st.Encoding != "iso-8859-1" || len(tokens) < 4 || tokens[2].typ != STRING || tokens[2].str != "'\xc3\xa9'" {
		t.Fatalf("Err=%v Encoding=%q tokens=%#v", st.Err, st.Encoding, tokens)
	}
	if got := FindEncodingFilename(bytes.NewReader([]byte("# coding: latin-1\nx=1\n")), "", nil); got != "iso-8859-1" {
		t.Fatalf("FindEncodingFilename latin-1=%q", got)
	}
	if got := FindEncodingFilename(bytes.NewReader([]byte("x=1\n")), "", nil); got != "" {
		t.Fatalf("FindEncodingFilename default=%q", got)
	}
}

// TestDecodeUTF8ReplaceSameAsCPython compares DecodeUTF8Replace with
// bytes.decode("utf-8", "replace") of CPython on byte strings made of the
// bytes that start, continue and break UTF-8 sequences: each maximal invalid
// subpart is one U+FFFD.
func TestDecodeUTF8ReplaceSameAsCPython(t *testing.T) {
	py := oraclePython(t)
	alphabet := []byte{'a', 0x7f, 0x80, 0x8f, 0x90, 0x9f, 0xa0, 0xbf, 0xc0, 0xc1, 0xc2, 0xdf, 0xe0, 0xe1, 0xec, 0xed, 0xee, 0xef, 0xf0, 0xf1, 0xf3, 0xf4, 0xf5, 0xff}
	var inputs [][]byte
	seed := uint32(12345)
	next := func() uint32 { seed = seed*1664525 + 1013904223; return seed >> 8 }
	for i := 0; i < 3000; i++ {
		n := int(next() % 9)
		b := make([]byte, n)
		for j := range b {
			b[j] = alphabet[int(next())%len(alphabet)]
		}
		inputs = append(inputs, b)
	}
	var in strings.Builder
	for _, b := range inputs {
		fmt.Fprintf(&in, "%x\n", b)
	}
	cmd := cpytest.Child(t, py, "-I", "-B", "-c", `
import sys
for line in sys.stdin:
    print(bytes.fromhex(line.strip()).decode("utf-8", "replace").encode("utf-8").hex())
`)
	cmd.Stdin = strings.NewReader(in.String())
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(want) != len(inputs) {
		t.Fatalf("%d results for %d inputs", len(want), len(inputs))
	}
	for i, b := range inputs {
		if got := fmt.Sprintf("%x", DecodeUTF8Replace(b)); got != want[i] {
			t.Fatalf("% x: got %s, CPython %s", b, got, want[i])
		}
	}
}
