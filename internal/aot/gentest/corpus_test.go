package gentest_test

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/aot/gentest"
	"github.com/i2y/orochi/internal/bytecode"
)

// pickCorpus returns the modules of the corpus and the picker's report of
// each.
func pickCorpus(t testing.TB) ([]gentest.Module, []*aot.Report) {
	t.Helper()
	mods, err := gentest.Corpus(gentest.RootDir)
	if err != nil {
		t.Fatal(err)
	}
	reports := make([]*aot.Report, len(mods))
	for i, m := range mods {
		r, err := aot.Pick(m.Path, m.Src)
		if err != nil {
			t.Fatalf("picking %s: %v", m.Path, err)
		}
		reports[i] = r
	}
	return mods, reports
}

// TestCorpusAccepted checks that the picker accepts every def of the
// hand-written corpus, so that it is compiled code only. The random module
// is a corpus of its own, whose rejections TestRandomDifferential counts, and
// TestDefs and TestObjects check those of their modules.
func TestCorpusAccepted(t *testing.T) {
	mods, reports := pickCorpus(t)
	for i, r := range reports {
		if mods[i].Name == gentest.RandomModule || mods[i].Name == gentest.DefsModule || mods[i].Name == gentest.ArgsModule || mods[i].Name == gentest.ObjectsModule {
			continue
		}
		for _, v := range r.Verdicts {
			if !v.Accepted {
				t.Errorf("%s: %s (line %d) is rejected: %s: %s (line %d)", mods[i].Path, v.QualName, v.Line, v.Reason, v.Message, v.At)
			}
		}
	}
}

// TestGolden checks that the generated Go of the corpus is up to date.
func TestGolden(t *testing.T) {
	want, err := gentest.Golden(gentest.RootDir, gentest.LibDir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(gentest.Generated)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		g, w := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
		line := 0
		for line < len(g) && line < len(w) && g[line] == w[line] {
			line++
		}
		t.Errorf("%s is stale from line %d: run go generate ./internal/aot/gentest", gentest.Generated, line+1)
	}
}

// TestCorpusCovers checks that the two corpora, the modules and the
// program, have every operation of the picker's table, every stop kind,
// every math function and builtin (range with one, two and three
// arguments, len of a list and of a tuple) and calls of compiled functions
// with a result of each kind,
// in the code that the picker accepted. (TestProgramSites checks that the
// generated code tests each kind, and TestMain that each one fires.)
func TestCorpusCovers(t *testing.T) {
	_, reports := pickCorpus(t)
	prog, _ := theProgram(t)
	for _, m := range prog.Modules {
		reports = append(reports, m.Report)
	}
	ops := make(map[bytecode.Op]bool)
	stops := make(map[aot.StopKind]bool)
	calls := make(map[string]bool)
	for _, r := range reports {
		for _, fn := range r.Accepted() {
			for pc, in := range fn.Instrs {
				if !in.Reachable {
					continue
				}
				ops[fn.Code.Instrs[pc].Op] = true
				for _, s := range slices.Concat(in.Stops, fn.Stops(pc)) {
					stops[s] = true
				}
				if c := in.Call; c != nil {
					switch c.Kind {
					case aot.CallFunc:
						calls["func -> "+c.Result.Kind.String()] = true
					case aot.CallMath:
						calls["math."+c.Name] = true
					case aot.CallBuiltin:
						calls[c.Name] = true
						if c.Name == "range" {
							calls[fmt.Sprintf("range/%d", len(c.Args))] = true
						}
						if c.Name == "len" {
							calls["len/"+c.Args[0].Kind.String()] = true
						}
					}
				}
			}
		}
	}
	for _, o := range aot.AcceptedOps {
		if !ops[o.Op] {
			t.Errorf("no accepted code of the corpus has %s (%s)", o.Op, o.Construct)
		}
	}
	for k := aot.StopUnbound; int(k) < aot.NumStopKinds; k++ {
		if !stops[k] {
			t.Errorf("no accepted code of the corpus has the stop %s", k)
		}
	}
	want := []string{"range/1", "range/2", "range/3", "len/list", "len/tuple"}
	for _, m := range aot.MathFuncs {
		want = append(want, "math."+m.Name)
	}
	want = append(want, aot.Builtins...)
	for _, k := range []aot.Kind{aot.KindInt, aot.KindFloat, aot.KindBool, aot.KindNone, aot.KindNever, aot.KindList, aot.KindTuple} {
		want = append(want, "func -> "+k.String())
	}
	for _, c := range want {
		if !calls[c] {
			t.Errorf("no accepted code of the corpus calls %s", c)
		}
	}
}
