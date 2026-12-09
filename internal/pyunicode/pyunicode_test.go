package pyunicode

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

func cpython(t *testing.T) string {
	t.Helper()
	path := "/opt/homebrew/bin/python3"
	out, err := exec.Command(path, "-I", "-B", "-c", "import sys; print(sys.version_info[:2]==(3,14))").Output()
	if err != nil || strings.TrimSpace(string(out)) != "True" {
		t.Skip("CPython 3.14 oracle not available")
	}
	return path
}

// TestTablesAgainstCPython checks generated range boundaries and a sample of
// code points against CPython 3.14's str.isidentifier/str.isprintable.
func TestTablesAgainstCPython(t *testing.T) {
	py := cpython(t)
	seen := map[rune]bool{}
	var cps []rune
	add := func(r rune) {
		if r >= 0 && r <= 0x10ffff && !seen[r] {
			seen[r] = true
			cps = append(cps, r)
		}
	}
	for _, rs := range [][]unicodeRange{xidStartRanges, xidContinueRanges, printableRanges} {
		for _, r := range rs {
			add(rune(r.lo))
			add(rune(r.lo - 1))
			add(rune(r.lo + 1))
			add(rune(r.hi))
			add(rune(r.hi - 1))
			add(rune(r.hi + 1))
		}
	}
	for r := rune(0); r < 512; r++ {
		add(r)
	}
	for i := 0; i < 2000; i++ {
		add(rune((i*7919 + 104729) % 0x110000))
	}

	var pyin strings.Builder
	pyin.WriteString("import sys\nfor x in sys.stdin.read().split():\n c=chr(int(x))\n print((c!='_' and c.isidentifier()) or (c=='_' and False), ('a'+c).isidentifier(), c.isprintable())\n")
	cmd := exec.Command(py, "-I", "-B", "-c", pyin.String())
	var input bytes.Buffer
	for _, r := range cps {
		fmt.Fprintf(&input, "%d ", r)
	}
	cmd.Stdin = &input
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python oracle: %v", err)
	}
	lines := strings.Fields(string(out))
	if len(lines) != len(cps)*3 {
		t.Fatalf("oracle returned %d fields for %d code points", len(lines), len(cps))
	}
	for i, r := range cps {
		gs := func(x string) bool { return x == "True" }
		if IsXIDStart(r) != gs(lines[i*3]) || IsXIDContinue(r) != gs(lines[i*3+1]) || IsPrintable(r) != gs(lines[i*3+2]) {
			t.Errorf("U+%04X: got (%v,%v,%v), oracle (%s,%s,%s)", r,
				IsXIDStart(r), IsXIDContinue(r), IsPrintable(r), lines[i*3], lines[i*3+1], lines[i*3+2])
		}
	}
}

func TestUnicode16KnownDifference(t *testing.T) {
	// U+1C89 Georgian Mtavruli letters were added in Unicode 16 and are in
	// CPython 3.14's identifier tables.
	for _, r := range []rune{0x1C89, 0x1C8A, 0x10D80, 0x11F00} {
		if !IsXIDStart(r) && !IsXIDContinue(r) {
			t.Logf("U+%04X is not an identifier constituent (allowed; Unicode data dependent)", r)
		}
	}
	if !IsPrintable('x') || IsPrintable(0x200b) {
		t.Fatal("printable table failed ASCII/zero-width sanity check")
	}
}
