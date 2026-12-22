package rustregex

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestSuite runs the crate's own tests (testdata/suite.py; the crate is
// Copyright (c) 2014 The Rust Project Developers, MIT or Apache-2.0).
func TestSuite(t *testing.T) {
	f, err := os.Open("testdata/suite.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 1<<20)
	n := 0
	for lines.Scan() {
		var name, pattern, text, options string
		var want *bool
		if err := json.Unmarshal(lines.Bytes(), &[]any{&name, &pattern, &text, &want, &options}); err != nil {
			t.Fatal(err)
		}
		n++
		if options != "" {
			pattern = "(?" + options + ")" + pattern
		}
		re, err := Compile(pattern)
		if want == nil {
			if err == nil {
				t.Errorf("%s: %q is no error", name, pattern)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := re.MatchString(text); got != *want {
			t.Errorf("%s: %q in %q: %v", name, pattern, text, got)
		}
	}
	if err := lines.Err(); err != nil || n < 400 {
		t.Fatalf("%d tests, %v", n, err)
	}
}

// TestSizeLimit has the largest patterns that the crate takes, and the next
// ones. The numbers are the crate's.
func TestSizeLimit(t *testing.T) {
	for _, c := range []struct{ fits, tooBig string }{
		{`^a{327674}$`, `^a{327675}$`},
		{`a{327673}`, `a{327674}`},
		{`^\w{209}$`, `^\w{210}$`},
		{`(?:\w{7}z){29}`, `(?:\w{7}z){30}`},
		{`\w{0,209}`, `\w{0,210}`},
		{`^\D{822}$`, `^\D{823}$`},
		{`(?:\D{7}z){117}`, `(?:\D{7}z){118}`},
		{`\D{0,819}`, `\D{0,820}`},
		{`^\s{15419}$`, `^\s{15420}$`},
		{`(?:\s{7}z){2184}`, `(?:\s{7}z){2185}`},
		{`\s{0,14530}`, `\s{0,14531}`},
		{`^\p{Han}{2890}$`, `^\p{Han}{2891}$`},
		{`(?:\p{Han}{7}z){412}`, `(?:\p{Han}{7}z){413}`},
		{`\p{Han}{0,2858}`, `\p{Han}{0,2859}`},
		{`^(?:foo|foobar|fob|bar|x){14018}$`, `^(?:foo|foobar|fob|bar|x){14019}$`},
		{`(?:(?:foo|foobar|fob|bar|x){7}z){1990}`, `(?:(?:foo|foobar|fob|bar|x){7}z){1991}`},
		{`(?:foo|foobar|fob|bar|x){0,13306}`, `(?:foo|foobar|fob|bar|x){0,13307}`},
		{`^(?:(?:a|)*b){37448}$`, `^(?:(?:a|)*b){37449}$`},
		{`(?:(?:(?:a|)*b){7}z){5263}`, `(?:(?:(?:a|)*b){7}z){5264}`},
		{`(?:(?:a|)*b){0,32767}`, `(?:(?:a|)*b){0,32768}`},
		{`^(?:a{0,3}b){33607}$`, `^(?:a{0,3}b){33608}$`},
		{`(?:(?:a{0,3}b){7}z){4731}`, `(?:(?:a{0,3}b){7}z){4732}`},
		{`(?:a{0,3}b){0,29788}`, `(?:a{0,3}b){0,29789}`},
		{`^(?:a|b|cd|){43689}$`, `^(?:a|b|cd|){43690}$`},
		{`(?:(?:a|b|cd|){7}z){6124}`, `(?:(?:a|b|cd|){7}z){6125}`},
		{`(?:a|b|cd|){0,37448}`, `(?:a|b|cd|){0,37449}`},
		{`^(?i:abc){43689}$`, `^(?i:abc){43690}$`},
		{`(?:(?i:abc){7}z){6124}`, `(?:(?i:abc){7}z){6125}`},
		{`(?i:abc){0,37448}`, `(?i:abc){0,37449}`},
		{`^[\w.-]{209}$`, `^[\w.-]{210}$`},
		{`(?:[\w.-]{7}z){29}`, `(?:[\w.-]{7}z){30}`},
		{`[\w.-]{0,209}`, `[\w.-]{0,210}`},
		{`^.{10485}$`, `^.{10486}$`},
		{`(?:.{7}z){1491}`, `(?:.{7}z){1492}`},
		{`.{0,10082}`, `.{0,10083}`},
		{`^é{163837}$`, `^é{163838}$`},
		{`(?:é{7}z){21844}`, `(?:é{7}z){21845}`},
		{`é{0,100822}`, `é{0,100823}`},
	} {
		if _, err := Compile(c.fits); err != nil {
			t.Errorf("%s: %v", c.fits, err)
		}
		if _, err := Compile(c.tooBig); err != error(errTooBig) {
			t.Errorf("%s: %v", c.tooBig, err)
		}
	}
	for _, s := range []string{`a{4294967295}`, `[a&&b]{4294967295}`, `(?:(?:a|b?){9999}){9999}`, `(?:a{4294967295}){4294967295}`,
		strings.Repeat("a", 400_000)} {
		if _, err := Compile(s); err != error(errTooBig) {
			t.Errorf("%.40s: %v", s, err)
		}
	}
	for _, s := range []string{`(?:){4294967295}`, `(?:^|$){4294967295}`, `(){4294967295,}`} {
		if re, err := Compile(s); err != nil || !re.MatchString("a") {
			t.Errorf("%s: %v", s, err)
		}
	}
}

// Deep patterns are errors, or at least do not end the process.
func TestDeep(t *testing.T) {
	const n = 1_000_000
	for _, s := range []string{
		strings.Repeat("(", n), strings.Repeat("(", n) + strings.Repeat(")", n), strings.Repeat("[", n),
		strings.Repeat("[a", n) + strings.Repeat("]", n), "a" + strings.Repeat("*", n), strings.Repeat("(a|", n) + strings.Repeat(")", n),
	} {
		if _, err := Compile(s); err == nil {
			t.Errorf("%.20s: no error", s)
		}
	}
	re, err := Compile("[a" + strings.Repeat("&&a", n) + "]")
	if err != nil || !re.MatchString("a") || re.MatchString("b") {
		t.Errorf("a chain of operators: %v", err)
	}
	if _, err := Compile("(?i)" + strings.Repeat(`[\w&&\pL]`, 2000)); err != nil && err != error(errTooBig) {
		t.Error(err)
	}
}

// randomBits are zeros and ones without a pattern, so that nearly every
// character leads to a new set of states.
func randomBits(n int) string {
	b := make([]byte, n)
	x := uint32(1)
	for i := range b {
		x = (x*1103515245 + 12345) % (1 << 31)
		b[i] = '0' + byte(x>>16&1)
	}
	return string(b)
}

// TestLinear has patterns that are slow for a search that goes back, or
// that need more states than are kept. The answers are the crate's.
func TestLinear(t *testing.T) {
	as := strings.Repeat("a", 200_000)
	bits := randomBits(100_000)
	for _, c := range []struct {
		pattern, text string
		want          bool
	}{
		{`(?:a*)*b`, as, false},
		{`(?:a?){100}a{100}$`, as, true},
		{`(?:a|aa|a*)+c`, as + "b", false},
		// Too many sets of states to remember.
		{`1[01]{300}2`, bits, false},
		{`(?:0|1)*1(?:0|1){301}$`, bits, false},
		{`(?:0|1)*1(?:0|1){303}$`, bits, true},
		{`\w{200}\b.{200}x$`, as + " " + as, false},
		{`.{1000}é.{1000}é`, strings.Repeat("aé日", 20_000), false},
		{`.{1000}é.{1001}é`, strings.Repeat("aé日", 20_000), true},
	} {
		re, err := Compile(c.pattern)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if got := re.MatchString(c.text); got != c.want {
			t.Errorf("%s: %v", c.pattern, got)
		}
		d := time.Since(start)
		if re.dfa.bytes > dfaBudget {
			t.Errorf("%s: %d bytes of states", c.pattern, re.dfa.bytes)
		}
		t.Logf("%s: %v", c.pattern, d)
	}
}

func TestPoll(t *testing.T) {
	stop := errors.New("stop")
	for _, c := range []struct{ pattern, text string }{
		{`a+b`, strings.Repeat("a", 10_000_000)},
		{`1[01]{300}2`, randomBits(500_000)},
	} {
		re, err := Compile(c.pattern)
		if err != nil {
			t.Fatal(err)
		}
		calls := 0
		if _, err := re.Match(c.text, func() error {
			if calls++; calls == 5 {
				return stop
			}
			return nil
		}); err != stop || calls != 5 {
			t.Errorf("%s: %v after %d calls", c.pattern, err, calls)
		}
	}
}

func TestConcurrent(t *testing.T) {
	// Small enough for a race detector, and with more states than fit.
	re, err := Compile(`(?:0|1)*1(?:0|1){40}\b.x`)
	if err != nil {
		t.Fatal(err)
	}
	text := randomBits(20_000)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for range 3 {
				if !re.MatchString(text[i:]+" x") || re.MatchString(text[i:]+" y") {
					t.Error("wrong answer")
				}
			}
		})
	}
	wg.Wait()
}

func benchmarks() []struct{ name, pattern, text string } {
	return []struct{ name, pattern, text string }{
		{"email", `^[a-zA-Z0-9_.+-]+@[a-zA-Z0-9-]+\.[a-zA-Z0-9-.]+$`, "john.smith+tag@mail.example.com"},
		{"slug", `^[a-z0-9]+(?:-[a-z0-9]+)*$`, "a-long-slug-of-a-page-2026"},
		{"digits", `^\d+$`, "1234567890"},
		{"words", `^\w+$`, "日本語のとても長い名前"},
		{"boundary", `\bfox\b`, "the quick brown fox jumps over the lazy dog"},
		{"long", `[a-z]+\d$`, strings.Repeat("lorem ipsum ", 1000)},
	}
}

func BenchmarkMatch(b *testing.B) {
	for _, c := range benchmarks() {
		re, err := Compile(c.pattern)
		if err != nil {
			b.Fatal(err)
		}
		std := regexp.MustCompile(c.pattern)
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				re.MatchString(c.text)
			}
		})
		b.Run(c.name+"/go", func(b *testing.B) {
			for b.Loop() {
				std.MatchString(c.text)
			}
		})
	}
}

func BenchmarkCompile(b *testing.B) {
	for _, c := range benchmarks() {
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				if _, err := Compile(c.pattern); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
