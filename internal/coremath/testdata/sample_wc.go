//go:build ignore

// sample_wc writes a sample of a file of CORE-MATH's hard cases (src/binary64/*/
// *.wc, inputs whose values are hard to round) for the tests: the comments,
// every entry of the sections of at most -keep entries, and -keep entries
// evenly spaced of each longer section. Run it from the repository's root:
//
//	go run internal/coremath/testdata/sample_wc.go \
//	    third_party/core-math-src/src/binary64/exp/exp.wc internal/coremath/testdata/exp.wc
package main

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
)

func main() {
	keep := flag.Int("keep", 500, "entries kept of each section")
	flag.Parse()
	if flag.NArg() != 2 {
		log.Fatal("usage: sample_wc [-keep n] in.wc out.wc")
	}
	in, err := os.ReadFile(flag.Arg(0))
	if err != nil {
		log.Fatal(err)
	}
	// Sections: a run of comment lines, then the entries up to the next comment.
	type section struct{ comments, entries []string }
	var sections []section
	cur := section{}
	for _, line := range strings.Split(strings.TrimRight(string(in), "\n"), "\n") {
		if strings.HasPrefix(line, "#") {
			if len(cur.entries) > 0 {
				sections = append(sections, cur)
				cur = section{}
			}
			cur.comments = append(cur.comments, line)
			continue
		}
		if strings.TrimSpace(line) != "" {
			cur.entries = append(cur.entries, line)
		}
	}
	sections = append(sections, cur)
	out, err := os.Create(flag.Arg(1))
	if err != nil {
		log.Fatal(err)
	}
	w := bufio.NewWriter(out)
	fmt.Fprintf(w, "# orochi: a sample of %s of CORE-MATH's commit df4d068\n", flag.Arg(0))
	fmt.Fprintf(w, "# (internal/coremath/doc.go), by sample_wc.go: every entry of the sections\n")
	fmt.Fprintf(w, "# of at most %d entries, and %d entries evenly spaced of each longer section.\n", *keep, *keep)
	total, kept := 0, 0
	for _, s := range sections {
		for _, c := range s.comments {
			fmt.Fprintln(w, c)
		}
		total += len(s.entries)
		n := len(s.entries)
		for j := 0; j < n; j++ {
			if n <= *keep || j*(*keep)/n != (j+1)*(*keep)/n {
				fmt.Fprintln(w, s.entries[j])
				kept++
			}
		}
	}
	if err := w.Flush(); err != nil {
		log.Fatal(err)
	}
	if err := out.Close(); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s: kept %d of %d entries\n", flag.Arg(1), kept, total)
}
