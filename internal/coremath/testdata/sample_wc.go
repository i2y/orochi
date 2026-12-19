//go:build ignore

// sample_wc writes a sample of a file of CORE-MATH's hard cases (src/binary64/*/
// *.wc, inputs whose values are hard to round) for the tests: the comments,
// every entry of the sections of at most -keep entries, and -keep entries
// evenly spaced of each longer section. With -total, at most that many of
// these entries are kept in all, evenly spaced, and only the comments of the
// first section (the file's header): files with many sections, as
// binary32/pow/powf.wc, have a comment of the run that found each, which
// would make most of the sample. Run it from the repository's root:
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
	limit := flag.Int("total", 0, "entries kept in all, if not 0")
	flag.Parse()
	if flag.NArg() != 2 {
		log.Fatal("usage: sample_wc [-keep n] [-total n] in.wc out.wc")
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
	// The entries of each section that -keep keeps, then those of them that -total keeps.
	chosen := make([][]string, len(sections))
	total, n := 0, 0
	for i, s := range sections {
		total += len(s.entries)
		m := len(s.entries)
		for j := 0; j < m; j++ {
			if m <= *keep || j*(*keep)/m != (j+1)*(*keep)/m {
				chosen[i] = append(chosen[i], s.entries[j])
				n++
			}
		}
	}
	if *limit > 0 && n > *limit {
		j := 0
		for i := range chosen {
			var kept []string
			for _, e := range chosen[i] {
				if j*(*limit)/n != (j+1)*(*limit)/n {
					kept = append(kept, e)
				}
				j++
			}
			chosen[i] = kept
		}
	}
	out, err := os.Create(flag.Arg(1))
	if err != nil {
		log.Fatal(err)
	}
	w := bufio.NewWriter(out)
	fmt.Fprintf(w, "# orochi: a sample of %s of CORE-MATH's commit df4d068\n", flag.Arg(0))
	fmt.Fprintf(w, "# (internal/coremath/doc.go), by sample_wc.go: every entry of the sections\n")
	fmt.Fprintf(w, "# of at most %d entries, and %d entries evenly spaced of each longer section", *keep, *keep)
	if *limit > 0 {
		fmt.Fprintf(w, ",\n# and of these %d entries in all, evenly spaced", *limit)
	}
	fmt.Fprintf(w, ".\n")
	kept := 0
	for i, s := range sections {
		if i == 0 || *limit == 0 {
			for _, c := range s.comments {
				fmt.Fprintln(w, c)
			}
		}
		for _, e := range chosen[i] {
			fmt.Fprintln(w, e)
			kept++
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
