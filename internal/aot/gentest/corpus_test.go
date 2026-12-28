package gentest_test

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/aot/gentest"
	"github.com/i2y/orochi/internal/bytecode"
)

// pickCorpus returns the modules of the corpus and the picker's report of
// each.
func pickCorpus(t testing.TB) ([]gentest.Module, []*aot.Report) {
	t.Helper()
	return pickCorpusWith(t, aot.Pick)
}

// pickCorpusWith is pickCorpus with the picker pick: aot.PickEvery for the
// functions of the package mixed.
func pickCorpusWith(t testing.TB, pick func(path string, src []byte) (*aot.Report, error)) ([]gentest.Module, []*aot.Report) {
	t.Helper()
	mods, err := gentest.Corpus(gentest.RootDir)
	if err != nil {
		t.Fatal(err)
	}
	reports := make([]*aot.Report, len(mods))
	for i, m := range mods {
		r, err := pick(m.Path, m.Src)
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
// TestDefs and TestObjects check those of their modules. The functions in
// rejected have a parameter of which nothing is known, for the calls of the others.
func TestCorpusAccepted(t *testing.T) {
	rejected := map[string]bool{"gen/deques.py total": true, "gen/deques.py loose": true, "gen/wide.py digits": true}
	mods, reports := pickCorpus(t)
	for i, r := range reports {
		if mods[i].Name == gentest.RandomModule || mods[i].Name == gentest.DefsModule || mods[i].Name == gentest.ArgsModule || mods[i].Name == gentest.ObjectsModule || mods[i].Name == gentest.ClosuresModule {
			continue
		}
		for _, v := range r.Verdicts {
			if !v.Accepted && !rejected[mods[i].Path+" "+v.QualName] {
				t.Errorf("%s: %s (line %d) is rejected: %s: %s (line %d)", mods[i].Path, v.QualName, v.Line, v.Reason, v.Message, v.At)
			}
		}
	}
}

// TestCorpusCovers checks that the two corpora, the modules and the
// program, have every operation of the picker's table, every stop kind,
// every math function and builtin (range with one, two and three
// arguments, len of a list and of a tuple), every method of a builtin type that
// compiled code calls, calls of classes and of methods of the program, and
// calls of compiled functions with a result of each kind, in the code that the
// picker accepted. (TestProgramSites checks that the
// generated code tests each kind, and TestMain that each one fires.) The Go of
// genericPrograms has the calls that a generic instruction first tries without
// the frame.
func TestCorpusCovers(t *testing.T) {
	_, reports := pickCorpus(t)
	prog, _ := theProgram(t)
	for _, m := range prog.Modules {
		reports = append(reports, m.Report)
	}
	aot.FramelessLoops(reports...) // Function.Stops has the stops of code without a frame then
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
				if fn.Code.Instrs[pc].Op == bytecode.OpLoadSuperAttr {
					calls["super"] = true // the call has no instruction of its own
				}
				if c := in.Call; c != nil {
					switch c.Kind {
					case aot.CallTypeMethod:
						calls[c.Name] = true
					case aot.CallMethod:
						calls["method"] = true
						if len(c.Others) != 0 {
							calls["method of several classes"] = true
						}
					case aot.CallNew:
						calls["class"] = true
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
	// Of a call with an object of any type, a generic instruction without a Call,
	// the picker does not say that the code first tries isinstance or id without the
	// frame. The Go does. (id has no other form.)
	for name, src := range genericPrograms {
		text := genericGo(t, name, src)
		for call, fn := range map[string]string{"isinstance with an object of any type": "aotrt.IsInstanceOf(", "id": "aotrt.ID("} {
			calls[call] = calls[call] || bytes.Contains(text, []byte(fn))
		}
	}
	want := []string{"range/1", "range/2", "range/3", "len/list", "len/tuple", "class", "method", "method of several classes", "isinstance with an object of any type"}
	for _, m := range aot.MathFuncs {
		want = append(want, "math."+m.Name)
	}
	want = append(want, aot.Builtins...)
	want = append(want, aot.MethodNames()...)
	for _, k := range []aot.Kind{aot.KindInt, aot.KindFloat, aot.KindBool, aot.KindNone, aot.KindNever, aot.KindList, aot.KindTuple} {
		want = append(want, "func -> "+k.String())
	}
	for _, c := range want {
		if !calls[c] {
			t.Errorf("no accepted code of the corpus calls %s", c)
		}
	}
}

// genericGo returns the Go of the program src with every function compiled.
func genericGo(t *testing.T, name, src string) []byte {
	t.Helper()
	r, err := aot.PickEvery(name+".py", []byte(src))
	if err != nil {
		t.Fatalf("picking %s: %v", name, err)
	}
	m := aot.GenModule{Name: "__main__", Path: name + ".py", Report: r, Hashes: make(map[aot.FuncKey][32]byte)}
	for _, fn := range r.Accepted() {
		m.Hashes[aot.FuncKey{QualName: fn.QualName, FirstLineNo: fn.FirstLineNo}] = [32]byte{}
	}
	for _, l := range r.Loops {
		m.Hashes[l.Key] = [32]byte{}
	}
	text, err := aot.Generate([]aot.GenModule{m}, aot.GenOptions{Package: "gen"})
	if err != nil {
		t.Fatalf("generating the Go of %s: %v", name, err)
	}
	return text
}
