package weburl

import (
	"bufio"
	"crypto/sha256"
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"
)

var sweepPrint = flag.String("sweep", "", "print the results of one block of TestIDNASweep, as in -sweep='middle 1000'")

// sweepURL makes the URL that testdata/idna_sweep.py makes.
func sweepURL(context string, r rune) string {
	const hebrew, arabic, mongolian, arabicDigit = "\u05D0", "\u0628", "\u1820", "\u0661"
	const zwnj, zwj = "\u200C", "\u200D"
	c := string(r)
	host := ""
	switch context {
	case "middle":
		host = "a" + c + "b"
	case "first":
		host = "x." + c + "b"
	case "virama":
		host = "a" + c + zwj + "b"
	case "joins-left":
		host = c + zwnj + mongolian
	case "joins-right":
		host = mongolian + zwnj + c
	case "transparent":
		host = mongolian + c + zwnj + c + mongolian
	case "joins-left-rtl":
		host = c + zwnj + arabic
	case "joins-right-rtl":
		host = arabic + zwnj + c
	case "transparent-rtl":
		host = arabic + c + zwnj + c + arabic
	case "is-bidi":
		host = c + ".1a"
	case "bidi-first":
		host = c + "a." + hebrew
	case "bidi-ltr":
		host = "a" + c + "b." + hebrew
	case "bidi-ltr-last":
		host = "a" + c + "." + hebrew
	case "bidi-rtl":
		host = hebrew + c + hebrew
	case "bidi-rtl-last":
		host = hebrew + c
	case "bidi-european":
		host = hebrew + "1" + c + hebrew
	case "bidi-arabic":
		host = hebrew + arabicDigit + c + hebrew
	case "marks":
		host = "a" + c + "\u0301\u0323\u0345"
	case "marks-before":
		host = "e\u0301\u0323" + c
	case "composes":
		host = c + "\u0338"
	case "punycode":
		label, _ := appendPunycode(nil, []rune("a"+c+"b"))
		host = "xn--" + string(label)
	case "opaque":
		return "x://a" + c + "b/" + c + "?" + c + "#" + c
	}
	return "http://" + host + "/"
}

func sweepBlock(context string, start rune) string {
	var b strings.Builder
	for r := start; r < start+4096; r++ {
		if 0xD800 <= r && r < 0xE000 {
			continue
		}
		u, err := Parse(sweepURL(context, r))
		if err != nil {
			fmt.Fprintf(&b, "%X !%v\n", r, err)
		} else {
			fmt.Fprintf(&b, "%X %s\n", r, u)
		}
	}
	return b.String()
}

// TestIDNASweep compares what becomes of hosts with every assigned code point with what pydantic-core 2.50.5 makes of them
// (testdata/idna_sweep.py).
func TestIDNASweep(t *testing.T) {
	if *sweepPrint != "" {
		var context string
		var start rune
		if _, err := fmt.Sscanf(*sweepPrint, "%s %X", &context, &start); err != nil {
			t.Fatal(err)
		}
		fmt.Print(sweepBlock(context, start))
		return
	}
	if testing.Short() {
		t.Skip("takes some seconds")
	}
	f, err := os.Open("testdata/idna_sweep.out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	blocks := map[string][]string{}
	for scanner := bufio.NewScanner(f); scanner.Scan(); {
		context, _, _ := strings.Cut(scanner.Text(), " ")
		blocks[context] = append(blocks[context], scanner.Text())
	}
	if len(blocks) != 22 {
		t.Errorf("%d contexts", len(blocks))
	}
	for context, lines := range blocks {
		t.Run(context, func(t *testing.T) {
			t.Parallel()
			for _, line := range lines {
				var start rune
				var want string
				if _, err := fmt.Sscanf(line, context+" %X %s", &start, &want); err != nil {
					t.Fatal(err)
				}
				if got := fmt.Sprintf("%x", sha256.Sum256([]byte(sweepBlock(context, start))))[:16]; got != want {
					t.Errorf("other results in the block '%s %X'", context, start)
				}
			}
		})
	}
}
