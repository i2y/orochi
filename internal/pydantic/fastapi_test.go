package pydantic

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestFastAPI runs the applications of testdata/fastapi_cases.json, which
// scripts/fastapi/fuzz.py --record made, and compares the OpenAPI documents and
// the answers with those of the original. It needs FastAPI 0.121.0, Pydantic
// 2.14.4, Starlette 0.49.3 and python-multipart, and no pydantic_core:
//
//	OROCHI_FASTAPI_SITE=/path/to/site-packages go test -run TestFastAPI ./internal/pydantic
func TestFastAPI(t *testing.T) {
	site := os.Getenv("OROCHI_FASTAPI_SITE")
	if site == "" {
		t.Skip("OROCHI_FASTAPI_SITE does not name the folders with FastAPI")
	}
	var paths []string
	for _, path := range filepath.SplitList(site) {
		paths = append(paths, strconv.Quote(path))
	}
	child, err := filepath.Abs("../../scripts/fastapi/fuzz_child.py")
	if err != nil {
		t.Fatal(err)
	}
	cases, err := filepath.Abs("testdata/fastapi_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	got, err := runPython(fmt.Sprintf(`import json, runpy, sys
sys.argv = [%s, json.dumps([%s]), %s]
runpy.run_path(sys.argv[0], run_name='__main__')
`, strconv.Quote(child), strings.Join(paths, ", "), strconv.Quote(cases)))
	if err != nil {
		t.Error(err)
	}
	if n, all, ok := lastCounts(got); !ok || n != all || n == 0 {
		t.Errorf("not as with the original:\n%s", got)
	}
}

// lastCounts reads the last line of fuzz_child.py: "N of M applications are the same".
func lastCounts(text string) (n, all int, ok bool) {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	_, err := fmt.Sscanf(lines[len(lines)-1], "%d of %d applications", &n, &all)
	return n, all, err == nil
}
