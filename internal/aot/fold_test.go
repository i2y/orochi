package aot

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyimports"
)

// pickedUnit picks the module src and returns what the picker knows of it.
func pickedUnit(t *testing.T, src string) *pickUnit {
	t.Helper()
	m, code, err := pyimports.Compile("t.py", []byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	unit := preparePickUnit("t.py", m, code, nil, nil)
	units := []*pickUnit{unit}
	classes := linkClasses(units)
	analyzeLinked(units, classes)
	choose(units, classes, func(units []*pickUnit) { acceptMixed(units, false) })
	return unit
}

// foldsOf returns the builtins of the generator expressions in place in the
// function name of unit, and why others are not, as "sum, any" or
// "sum, any: why".
func foldsOf(t *testing.T, unit *pickUnit, name string) string {
	t.Helper()
	c := unit.mi.byQual[name]
	if c == nil {
		t.Fatalf("no function %s", name)
	}
	var out []string
	var add func(folds []*fold, inPlace bool)
	add = func(folds []*fold, inPlace bool) {
		for _, f := range folds {
			switch {
			case f.refused != nil:
				out = append(out, f.name+": "+f.refused.msg)
			case !inPlace:
				out = append(out, f.name+": not in place")
			default:
				out = append(out, f.name)
			}
			add(f.inner, inPlace && f.refused == nil)
		}
	}
	add(c.folds, c.folded != nil)
	return strings.Join(out, ", ")
}

// TestFolds checks which generator expressions stand in place of their calls.
func TestFolds(t *testing.T) {
	const pure = "a generator expression that calls a function that is no pure typed code"
	for _, test := range []struct{ name, src, want string }{
		{"sum", "def f(xs: list[int]):\n    return sum(x * 2 for x in xs if x)\n", "sum"},
		{"others", "def f(xs: list[int]):\n    return min(x for x in xs), max(x for x in xs), sorted(x for x in xs), any(x for x in xs), all(x for x in xs)\n", "min, max, sorted, any, all"},
		{"containers", "def f(xs: list[int]):\n    return list(x for x in xs), tuple(x for x in xs), set(x for x in xs), ','.join(str(x) for x in xs)\n", "list, tuple, set, join"},
		{"nested", "def f(xs: list[list[int]]):\n    return sum(max(y + 1 for y in x) for x in xs if any(y for y in x))\n", "sum, any, max"},
		{"captured", "def f(xs: list[int], k: int):\n    k += 1\n    return sum(x * k for x in xs)\n", "sum"},
		{"of-a-comprehension", "def f(xs: list[int]):\n    return [sum(x * i for x in xs) for i in range(3)]\n", "sum"},
		{"unknown-items", "def f(xs):\n    return sum(1 for x in xs)\n", "sum"},
		{"calls", "def g(x: int):\n    return x + 1\ndef f(xs: list[int]):\n    return sum(g(x) for x in xs)\n", "sum"},

		{"calls-itself", "def f(n: int):\n    return 1 + sum(f(n - 1) for _ in range(n))\n", "sum"},
		{"calls-itself-with-a-float", "def f(n: int):\n    return 0.5 + sum(f(n - 1) for _ in range(n))\n", "sum"},
		{"calls-itself-in-another", "def f(n: int):\n    return 1 + max(sum(f(n - 1) for _ in range(n)) for _ in range(2))\n", "max, sum"},

		{"calls-itself-without-a-first", "def f(n: int):\n    return min(f(n - 1) for _ in range(n))\n", "min: a generator expression without items for min"},
		{"calls-with-an-effect", "LOG = []\ndef g(x: int):\n    LOG.append(x)\n    return x\ndef f(xs: list[int]):\n    return sum(g(x) for x in xs)\n", "sum: " + pure},
		{"calls-with-an-effect-further-on", "LOG = []\ndef h(x: int):\n    LOG.append(x)\n    return x\ndef g(x: int):\n    return h(x)\ndef f(xs: list[int]):\n    return sum(g(x) for x in xs)\n", "sum: " + pure},
		{"effect", "def f(xs: list[int], ys: list[int]):\n    return sum(ys.pop() for x in xs)\n", "sum: a generator expression in which other code can see what Call does"},
		{"print", "def f(xs: list[int]):\n    return any(print(x) for x in xs)\n", "any: the global print is not an accepted function, math or a supported builtin"},
		{"two-types", "def f(xs: list[int]):\n    return sum(x if x > 1 else 0.5 for x in xs)\n", "sum: a generator expression that gives object to sum"},
		{"tuples", "def f(xs: list[int]):\n    return max((x, 1) for x in xs)\n", "max: a generator expression that gives tuple[int, int] to max"},

		// Other calls, and other generator expressions.
		{"start", "def f(xs: list[int]):\n    return sum((x for x in xs), 5)\n", ""},
		{"default", "def f(xs: list[int]):\n    return max((x for x in xs), default=5)\n", ""},
		{"kept", "def f(xs: list[int]):\n    g = (x for x in xs)\n    return sum(g)\n", ""},
		{"walrus", "def f(xs: list[int]):\n    y = 0\n    r = any((y := x) > 2 for x in xs)\n    return r, y\n", ""},
		{"function", "def f(xs: list[int]):\n    return sum((lambda: x)() for x in xs)\n", ""},
		{"own-builtin", "def sum(it):\n    return 5\ndef f(xs: list[int]):\n    return sum(x for x in xs)\n", "sum: a generator expression for sum, which is something else"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := foldsOf(t, pickedUnit(t, test.src), "f"); got != test.want {
				t.Errorf("in place:\n%s\nwant:\n%s", got, test.want)
			}
		})
	}
}

// TestFoldedCode checks the code of the functions of the test programs with the
// generator expressions in place.
func TestFoldedCode(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("testdata", "gen", "folds.py"))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range pickedUnit(t, string(src)).cands {
		if c.folded == nil {
			continue
		}
		n++
		checkFolded(t, c.def.qualname, c.folded)
		if plain := c.folded.withoutCells(); plain != nil {
			checkFolded(t, c.def.qualname+" without cells", plain)
		}
	}
	if n < 66 {
		t.Errorf("%d functions with generator expressions in place", n)
	}
}

func checkFolded(t *testing.T, name string, fc *foldedCode) {
	own, code := fc.own, fc.code
	if len(fc.role) != len(code.Instrs) || len(fc.site) != len(code.Instrs) || len(code.Positions) != len(code.Instrs) {
		t.Errorf("%s: %d instructions, %d roles, %d sites, %d positions", name, len(code.Instrs), len(fc.role), len(fc.site), len(code.Positions))
		return
	}
	order := fc.order(len(code.Instrs))
	if sorted := slices.Sorted(slices.Values(order)); len(sorted) != len(code.Instrs) || !slices.Equal(sorted, slices.Compact(slices.Clone(sorted))) {
		t.Errorf("%s: %d of %d instructions in the order", name, len(sorted), len(code.Instrs))
	}
	for pc, in := range code.Instrs {
		inPlace := pc >= len(own.Instrs)
		if fc.inPlace(pc) != inPlace {
			t.Errorf("%s: inPlace(%d) = %t", name, pc, !inPlace)
		}
		// The compiler's tests of the names are left out, and code without cells
		// moves values.
		role, _ := fc.roleOf(pc)
		if !inPlace && role == foldNone && in != own.Instrs[pc] && in.Op != bytecode.OpNop && (fc.plain == nil || in.Op != bytecode.OpMove) {
			t.Errorf("%s: %d is %v, and %v in the code of the interpreter", name, pc, in, own.Instrs[pc])
		}
		reads, writes := bytecode.RegEffects(code, in)
		for _, r := range slices.Concat(reads, writes) {
			if int(r) >= len(own.LocalsPlusNames)+code.NRegs {
				t.Errorf("%s: %d (%v) uses the register %d of %d", name, pc, in, r, len(own.LocalsPlusNames)+code.NRegs)
			}
			// The code in place changes no variable of the code around it but the
			// one that gets the result.
			if inPlace && role != foldResult && int(r) < len(own.LocalsPlusNames) && slices.Contains(writes, r) {
				t.Errorf("%s: %d (%v) writes the variable %s", name, pc, in, own.LocalsPlusNames[r])
			}
		}
		if !inPlace {
			continue
		}
		s := fc.outermost(pc)
		if home := fc.home(pc); home != s.at+s.make && home != s.at+s.enter {
			t.Errorf("%s: a stop at %d goes back to %d, not to %d", name, pc, home, s.at+s.enter)
		}
		target, fall := bytecode.ControlFlow(&code.Instrs[pc])
		for _, to := range []int{target, pc + 1} {
			if to < 0 || to == pc+1 && !fall {
				continue
			}
			if to >= len(own.Instrs) && fc.outermost(to) != s {
				t.Errorf("%s: %d goes on at %d, in another generator expression", name, pc, to)
			}
			if to < len(own.Instrs) && to <= s.at+s.enter {
				t.Errorf("%s: %d goes on at %d, before the call", name, pc, to)
			}
		}
	}
}
