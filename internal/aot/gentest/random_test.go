package gentest_test

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/aot/gentest"
	"github.com/i2y/orochi/internal/aot/gentest/randgen"
)

// randomPrelude is the part of TestRandomDifferential's program that makes
// exactly 30 argument tuples for a function. The int and float pools are 30
// values long and begin with the edge values, so the cycle below uses every
// edge in every parameter position once; the rest are seeded random values.
// Functions with two or more float parameters replace their last four tuples
// with two all-NaN tuples (different payloads and signs) and two tuples of
// infinities and signed zeroes. run30 also counts the outcomes whose floors
// TestRandomDifferential enforces.
const randomPrelude = `
rrng = random.Random(20261220)
RANDINTS = [0, 1, -1, 2**31 - 1, 2**53 + 1, 2**62, 2**63 - 1, -2**63, 2**64, -2**70]
RANDINTS += [rrng.randrange(m, M + 1) for _ in range(12)]
RANDINTS += [rrng.randrange(-1000, 1001) for _ in range(8)]
RANDFLOATS = [0.0, -0.0, 1.5, 1e308, 5e-324, 1e-310, 1e309, float('inf'), -float('inf'),
              F(0x7ff8000000000000), F(0xfff8000000000000)]
RANDFLOATS += [rrng.uniform(-1e6, 1e6) for _ in range(8)]
RANDFLOATS += [F(rrng.getrandbits(64)) for _ in range(8)]
RANDFLOATS += [10.0 ** rrng.uniform(-320.0, 308.0) * rrng.choice((1, -1)) for _ in range(3)]
RANDBOOLS = [False, True]
RANDPOOLS = {'i': RANDINTS, 'f': RANDFLOATS, 'b': RANDBOOLS}

OUTCOME_CALLS = 0
OUTCOME_RETURNED = 0
OUTCOME_RAISES = {}
OUTCOME_FUNCS = {}

def arglists30(kinds, salt):
    lists = []
    for j in range(30):
        args = []
        for i, k in enumerate(kinds):
            pool = RANDPOOLS[k]
            args.append(pool[(j + i * 7 + salt * 11) % len(pool)])
        lists.append(tuple(args))
    fpos = [i for i, k in enumerate(kinds) if k == 'f']
    if len(fpos) < 2:
        return lists
    special = []
    nanbits = [0x7ff8000000000001, 0xfff80000deadbeef, 0x7ff8000000000002]
    for shift in range(2):
        args = list(lists[26 + shift])
        for j, pos in enumerate(fpos):
            args[pos] = F(nanbits[(j + shift) % len(nanbits)])
        special.append(tuple(args))
    patterns = [
        [float('inf'), -float('inf'), -0.0, 0.0],
        [-0.0, 0.0, float('inf'), -float('inf')],
    ]
    for shift in range(2):
        args = list(lists[28 + shift])
        values = patterns[shift]
        for j, pos in enumerate(fpos):
            args[pos] = values[j % len(values)]
        special.append(tuple(args))
    return lists[:26] + special

def run30(name, kinds, salt):
    global OUTCOME_CALLS, OUTCOME_RETURNED
    f = getattr(mod, name)
    call = caller(f, len(kinds))
    tuples = 0
    tuples_raise = 0
    values = []
    for args in arglists30(kinds, salt):
        tuples += 1
        r1 = result(lambda: call(*args))
        r2 = result(lambda: next(map(f, *[[a] for a in args])))
        print(name, ' '.join(fmt(a) for a in args), r1, r2)
        OUTCOME_CALLS += 1
        if r1.startswith('raises '):
            typ = r1.split(' ', 2)[1]
            OUTCOME_RAISES[typ] = OUTCOME_RAISES.get(typ, 0) + 1
            if r2.startswith('raises '):
                tuples_raise += 1
        else:
            OUTCOME_RETURNED += 1
            values.append(r1)
    OUTCOME_FUNCS[name] = (tuples_raise, len(set(values)), tuples)

def outcome_summary():
    always = 0
    varied = 0
    for raises, nvalues, total in OUTCOME_FUNCS.values():
        if raises == total:
            always += 1
        if nvalues >= 2:
            varied += 1
    print('OUTCOME calls %d returned %d' % (OUTCOME_CALLS, OUTCOME_RETURNED))
    for typ in sorted(OUTCOME_RAISES):
        print('OUTCOME raise %s %d' % (typ, OUTCOME_RAISES[typ]))
    print('OUTCOME functions %d always_raise %d varied %d' % (len(OUTCOME_FUNCS), always, varied))
`

// TestRandomStaleness checks the part of go generate that writes the random
// corpora: the files in the tree are the output of the seed. TestGolden
// checks the generated Go package against the same files.
func TestRandomStaleness(t *testing.T) {
	for name, want := range map[string][]byte{
		gentest.RandomModule:    randgen.Module(randgen.Seed, randgen.N),
		gentest.SequencesModule: randgen.Sequences(randgen.SequencesSeed, randgen.SequencesN),
	} {
		file := filepath.Join(gentest.RootDir, gentest.CorpusDir, name+".py")
		got, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			g, w := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
			line := 0
			for line < len(g) && line < len(w) && g[line] == w[line] {
				line++
			}
			t.Errorf("%s is stale from line %d: run go generate ./internal/aot/gentest", file, line+1)
		}
	}
}

// TestRandomDifferential calls every accepted function of the random corpus
// interpreted and compiled on the same 30 argument tuples, at a positional
// call site and through map, and leaves the comparison of the results,
// exceptions and tracebacks to kernelCompare.
func TestRandomDifferential(t *testing.T) {
	mods, reports := pickCorpus(t)
	index := -1
	for i, m := range mods {
		if m.Name == gentest.RandomModule {
			index = i
			break
		}
	}
	if index < 0 {
		t.Fatalf("no module %s in the corpus", gentest.RandomModule)
	}
	report := reports[index]
	generated := len(report.Verdicts)
	accepted := report.Accepted()
	rejected := make(map[aot.Reason]int)
	for _, v := range report.Verdicts {
		if !v.Accepted {
			rejected[v.Reason]++
		}
	}
	if len(accepted)*3 < generated {
		t.Errorf("only %d of %d generated functions are accepted, less than a third", len(accepted), generated)
	}

	var prog strings.Builder
	fmt.Fprintf(&prog, "import %s as mod\n%s\n%s\n", gentest.RandomModule, diffPrelude, randomPrelude)
	for i, fn := range accepted {
		fmt.Fprintf(&prog, "run30(%q, %q, %d)\n", fn.Name, diffRandomKinds(fn), i)
	}
	prog.WriteString("outcome_summary()\n")
	out, c := kernelCompare(t, prog.String())
	outcomes := parseRandomOutcomes(t, out)
	for _, fn := range accepted {
		if c.entries[funcIndex(gentest.RandomModule+"."+fn.QualName)] == 0 {
			t.Errorf("the compiled code of %s.%s did not run", gentest.RandomModule, fn.QualName)
		}
	}
	kinds := make(map[aot.StopKind]int64)
	for _, ks := range c.kinds {
		for k, n := range ks {
			if n != 0 {
				kinds[aot.StopKind(k)] += n
			}
		}
	}
	checkRandomFloors(t, outcomes, len(accepted), kinds)
	raised := outcomes.calls - outcomes.returned
	t.Logf("outcomes: %d calls, %d returned (%.2f%%), %d raised", outcomes.calls, outcomes.returned, 100*float64(outcomes.returned)/float64(outcomes.calls), raised)
	for _, typ := range sortedKeys(outcomes.raises) {
		t.Logf("raises %s: %d", typ, outcomes.raises[typ])
	}
	t.Logf("functions: %d accepted, %d always raise, %d with two or more distinct results", outcomes.functions, outcomes.alwaysRaise, outcomes.varied)
	t.Logf("generated %d, accepted %d, rejected %d; rejections: %s; calls compared %d; stops: %s; %v",
		generated, len(accepted), generated-len(accepted), formatReasons(rejected), len(accepted)*30*2, formatStopCounts(kinds), c.total())
}

// randomOutcomes are the counts that outcome_summary prints in the program.
type randomOutcomes struct {
	calls, returned                int
	raises                         map[string]int
	functions, alwaysRaise, varied int
}

// parseRandomOutcomes reads the outcome lines of kernelCompare's output. The
// lines are part of the compared output: the interpreted and compiled runs
// already agree that they are the same.
func parseRandomOutcomes(t *testing.T, out string) randomOutcomes {
	t.Helper()
	o := randomOutcomes{raises: make(map[string]int)}
	var haveCalls, haveFunctions bool
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "OUTCOME calls ") {
			if n, err := fmt.Sscanf(line, "OUTCOME calls %d returned %d", &o.calls, &o.returned); err != nil || n != 2 {
				t.Fatalf("malformed outcome line %q: %v", line, err)
			}
			haveCalls = true
			continue
		}
		if strings.HasPrefix(line, "OUTCOME raise ") {
			var typ string
			var count int
			if n, err := fmt.Sscanf(line, "OUTCOME raise %s %d", &typ, &count); err != nil || n != 2 {
				t.Fatalf("malformed outcome line %q: %v", line, err)
			}
			o.raises[typ] = count
			continue
		}
		if strings.HasPrefix(line, "OUTCOME functions ") {
			if n, err := fmt.Sscanf(line, "OUTCOME functions %d always_raise %d varied %d", &o.functions, &o.alwaysRaise, &o.varied); err != nil || n != 3 {
				t.Fatalf("malformed outcome line %q: %v", line, err)
			}
			haveFunctions = true
		}
	}
	if !haveCalls || !haveFunctions {
		t.Fatalf("the output has no outcome summary:\n%s", out)
	}
	return o
}

// checkRandomFloors enforces the floors that keep the random corpus strong.
func checkRandomFloors(t *testing.T, o randomOutcomes, accepted int, kinds map[aot.StopKind]int64) {
	t.Helper()
	if o.calls != accepted*30 {
		t.Errorf("%d outcome calls, want %d", o.calls, accepted*30)
	}
	if o.functions != accepted {
		t.Errorf("outcomes cover %d functions, want %d", o.functions, accepted)
	}
	if o.returned*10 < o.calls*7 {
		t.Errorf("only %d of %d calls returned (%.2f%%), less than 70%%", o.returned, o.calls, 100*float64(o.returned)/float64(o.calls))
	}
	if o.alwaysRaise*10 > o.functions {
		t.Errorf("%d of %d functions raise on every tuple, more than 10%%", o.alwaysRaise, o.functions)
	}
	if o.varied*2 < o.functions {
		t.Errorf("only %d of %d functions have two or more distinct results, less than half", o.varied, o.functions)
	}
	for _, k := range []aot.StopKind{
		aot.StopIntOverflow,
		aot.StopZeroDivisor,
		aot.StopNegativeExponent,
		aot.StopIntConversion,
		aot.StopMathError,
		aot.StopNaNOperands,
	} {
		if kinds[k] == 0 {
			t.Errorf("the semantic stop %s did not fire", k)
		}
	}
}

func sortedKeys(counts map[string]int) []string {
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// diffRandomKinds returns the argument pool letters of fn's parameters.
func diffRandomKinds(fn *aot.Function) string {
	var b strings.Builder
	for _, p := range fn.Params {
		switch p.Kind {
		case aot.KindFloat:
			b.WriteByte('f')
		case aot.KindBool:
			b.WriteByte('b')
		default:
			b.WriteByte('i')
		}
	}
	return b.String()
}

func formatReasons(counts map[aot.Reason]int) string {
	if len(counts) == 0 {
		return "none"
	}
	keys := make([]aot.Reason, 0, len(counts))
	for r := range counts {
		keys = append(keys, r)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	parts := make([]string, len(keys))
	for i, r := range keys {
		parts[i] = fmt.Sprintf("%s %d", r, counts[r])
	}
	return strings.Join(parts, ", ")
}

func formatStopCounts(counts map[aot.StopKind]int64) string {
	if len(counts) == 0 {
		return "none"
	}
	keys := make([]aot.StopKind, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s %d", k, counts[k])
	}
	return strings.Join(parts, ", ")
}
