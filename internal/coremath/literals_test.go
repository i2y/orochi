package coremath

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// literalExceptions are the literals that a Go file has and its C file does not
// ("+"), or the C has and the Go does not ("-"), each with its reason: the C's
// code for x86 only, an expression of constants written as its value, and the
// like (doc.go).
var literalExceptions = map[string][]string{}

var (
	hexFloat = regexp.MustCompile(`0[xX][0-9a-fA-F]*\.?[0-9a-fA-F]*[pP][+-]?[0-9]+`)
	hexInt   = regexp.MustCompile(`0[xX][0-9a-fA-F]+`)
	// The comments, and the string and character literals (the C's inline
	// assembly for x86, whose code the Go writes in Go).
	cComment = regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*|"(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])'`)
)

// literals returns the hexadecimal literals of a source text, outside its
// comments and its string and character literals, normalized: the floats by
// their value, the integers without their suffixes and leading zeros.
func literals(src string) []string {
	src = cComment.ReplaceAllString(src, "")
	var out []string
	for _, m := range hexFloat.FindAllString(src, -1) {
		v, err := strconv.ParseFloat(m, 64)
		if err != nil {
			panic(m)
		}
		out = append(out, strconv.FormatFloat(v, 'x', -1, 64))
	}
	src = hexFloat.ReplaceAllString(src, "")
	for _, m := range hexInt.FindAllString(src, -1) {
		v, err := strconv.ParseUint(m[2:], 16, 64)
		if err != nil {
			panic(m)
		}
		out = append(out, "0x"+strconv.FormatUint(v, 16))
	}
	slices.Sort(out)
	return out
}

// TestLiteralsMatchC checks that each translated file has the hexadecimal
// literals of its C file, as many times, but for literalExceptions: the
// literals are most of the tables and the constants, where a mistake of
// transcription gives wrong values that a sample of inputs may miss.
func TestLiteralsMatchC(t *testing.T) {
	root := filepath.Join("..", "..", "third_party", "core-math-src")
	if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
		t.Skipf("CORE-MATH's sources are not in %s (run tools/fetch-core-math.sh)", root)
	}
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		cfile := translatedFrom(t, name)
		if cfile == "" {
			continue
		}
		gsrc, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		csrc, err := os.ReadFile(filepath.Join(root, cfile))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		g, c := literals(string(gsrc)), literals(string(csrc))
		var diff []string
		i, j := 0, 0
		for i < len(g) || j < len(c) {
			switch {
			case j == len(c) || i < len(g) && g[i] < c[j]:
				diff = append(diff, "+"+g[i])
				i++
			case i == len(g) || c[j] < g[i]:
				diff = append(diff, "-"+c[j])
				j++
			default:
				i++
				j++
			}
		}
		want := slices.Clone(literalExceptions[name])
		slices.Sort(diff)
		slices.Sort(want)
		if !slices.Equal(diff, want) {
			t.Errorf("%s: the literals that differ from %s: %v; literalExceptions has %v", name, cfile, diff, want)
		}
	}
}

// translatedFrom returns the C file that a Go file names in its first line,
// "// Translation of src/... of CORE-MATH", or "" for the files of the package
// itself.
func translatedFrom(t *testing.T, name string) string {
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return ""
	}
	rest, ok := strings.CutPrefix(sc.Text(), "// Translation of ")
	if !ok {
		return ""
	}
	cfile, _, ok := strings.Cut(rest, " of CORE-MATH")
	if !ok {
		t.Fatalf("%s: the first line names no C file of CORE-MATH: %q", name, sc.Text())
	}
	return cfile
}
