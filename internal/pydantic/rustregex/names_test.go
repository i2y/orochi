package rustregex

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestNames compares the characters of group names, white space and escapes
// with those of the original, at the edges of each range in names.txt.
func TestNames(t *testing.T) {
	text, err := os.ReadFile("testdata/names.txt")
	if err != nil {
		t.Fatal(err)
	}
	check := func(place int, c rune, want bool) {
		pattern := strings.Replace([]string{"(?P<%>x)", "(?P<a%>x)", "(?x)^%x", `\%`}[place], "%", string(c), 1)
		got := false
		if re, err := Compile(pattern); err == nil {
			got = place != 2 || re.MatchString("x")
		}
		if place == 2 && strings.ContainsRune(`()[]{}*+?\|`, c) {
			got = false
		}
		if got != want {
			t.Errorf("%q: %v, want %v", pattern, got, want)
		}
	}
	lines := 0
	for line := range strings.Lines(string(text)) {
		var place, allowed int
		var c rune
		if _, err := fmt.Sscanf(line, "%d %x %d", &place, &c, &allowed); err != nil {
			t.Fatal(line, err)
		}
		check(place, c, allowed == 1)
		if c != 0 && c != 0xe000 && c != 0xe0000 {
			check(place, c-1, allowed == 0)
		}
		lines++
	}
	if lines != 3323 {
		t.Error(lines, "lines")
	}
}
