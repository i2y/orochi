package symtable_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestLibCorpus compares orochi's tables with CPython's tables for every
// Python file under CPython's Lib tree.
func TestLibCorpus(t *testing.T) {
	root := filepath.Join("..", "..", "third_party", "cpython-src", "Lib")
	if _, err := os.Stat(root); err != nil {
		t.Skip("CPython's source is needed: run tools/fetch-cpython.sh")
	}
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".py") {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	if testing.Short() {
		files = files[:min(len(files), 200)]
	}

	cases := make([]oracleCase, 0, len(files))
	sources := make([]string, 0, len(files))
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		cases = append(cases, oracleCase{Name: file, Source: string(src), Filename: file, Mode: "exec"})
		sources = append(sources, string(src))
	}

	var parseRejected, symtableRejected, compared, mismatches int
	runOracle(t, "symtable-libcorpus.jsonl", cases, func(i int, r *oracleReply) {
		c := cases[i]
		if r.ParseError != nil {
			parseRejected++
			return
		}
		if r.Error != nil {
			symtableRejected++
		}
		_, diff := buildAndCompare(t, c, r)
		if diff != "" {
			mismatches++
			if mismatches <= 30 {
				t.Errorf("%s:\n%s", c.Name, diff)
			}
			return
		}
		compared++
	})
	t.Logf("%d files: %d matching outcomes (%d successful tables, %d matching errors), %d parser-rejected, %d mismatches",
		len(cases), compared, compared-symtableRejected, symtableRejected, parseRejected, mismatches)
	if mismatches != 0 {
		t.Fatalf("%d mismatches", mismatches)
	}
}
