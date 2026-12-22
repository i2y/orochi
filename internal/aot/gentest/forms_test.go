package gentest_test

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/aot/gentest"
)

var update = flag.Bool("update", false, "write testdata/forms/forms.go.golden again")

// TestForms compares the generated Go of testdata/forms/forms.py, a function
// for each form of the generated code, with forms.go.golden next to it, which
// is there to read: a change of the generator shows in it. To write it again:
//
//	go test ./internal/aot/gentest -run TestForms -update
func TestForms(t *testing.T) {
	dir := filepath.Join(gentest.RootDir, "forms")
	src, err := os.ReadFile(filepath.Join(dir, "forms.py"))
	if err != nil {
		t.Fatal(err)
	}
	mods, err := gentest.Program([]gentest.Module{{Name: "forms", Path: "forms.py", Src: src}}, gentest.LibDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range mods[0].Report.Verdicts {
		if !v.Accepted {
			t.Errorf("%s (line %d) is rejected: %s (line %d)", v.QualName, v.Line, v.Message, v.At)
		}
	}
	got, err := aot.Generate(mods, aot.GenOptions{Package: "forms"})
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join(dir, "forms.go.golden")
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("the generated Go of forms.py is not forms.go.golden (look at the change, then run this test with -update):\n%s", firstDifference(string(got), string(want)))
	}
}
