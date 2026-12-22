package rustregex

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestOracle compares with what the crate said (testdata/oracle.py).
// OROCHI_REGEX_ORACLE names another file of this form, for longer runs.
func TestOracle(t *testing.T) {
	files := []string{"testdata/oracle.jsonl"}
	if f := os.Getenv("OROCHI_REGEX_ORACLE"); f != "" {
		files = append(files, f)
	}
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		lines := bufio.NewScanner(f)
		lines.Buffer(nil, 1<<26)
		patterns, texts, errors, bad := 0, 0, 0, 0
		for lines.Scan() && bad < 40 {
			var pattern, results string
			var want *string
			var hay []string
			if err := json.Unmarshal(lines.Bytes(), &[]any{&pattern, &want, &hay, &results}); err != nil {
				t.Fatal(err)
			}
			patterns++
			re, err := Compile(pattern)
			if want != nil {
				errors++
				if err == nil {
					bad++
					t.Errorf("%q: no error, want %s", pattern, *want)
				} else if err.Error() != *want {
					bad++
					t.Errorf("%q:\n%s\nwant:\n%s", pattern, err, *want)
				}
				continue
			}
			if err != nil {
				bad++
				t.Errorf("%q: %v", pattern, err)
				continue
			}
			for i, h := range hay {
				texts++
				if got, want := re.MatchString(h), results[i] == '1'; got != want {
					bad++
					t.Errorf("%q in %q: %v, want %v", pattern, h, got, want)
				}
				if re.dfa == nil {
					continue
				}
				// The same without states.
				got, _ := re.dfa.simulate(h, re.dfa.startState(), nil)
				if want := results[i] == '1'; got != want {
					bad++
					t.Errorf("%q in %q, simulated: %v, want %v", pattern, h, got, want)
				}
			}
		}
		if err := lines.Err(); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d patterns, %d with an error; %d searches", name, patterns, errors, texts)
	}
}

func FuzzCompile(f *testing.F) {
	for _, s := range []string{`(?i)[^a-z&&\w]{2,3}|\b{start}x$`, `[[:alpha:]--b]`, `(?P<n>.)\p{sc=Greek}`} {
		f.Add(s, "ab")
	}
	f.Fuzz(func(t *testing.T, pattern, s string) {
		if re, err := Compile(pattern); err == nil && len(s) < 1000 {
			re.MatchString(strings.ToValidUTF8(s, ""))
		}
	})
}
