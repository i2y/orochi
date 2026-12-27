package aot

import (
	"math"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestConstants checks which variables of the modules of a program are
// constants, and what they hold.
func TestConstants(t *testing.T) {
	integer := func(x int64) *bytecode.Const { return &bytecode.Const{Kind: bytecode.ConstInt, Int: x} }
	float := func(x float64) *bytecode.Const { return &bytecode.Const{Kind: bytecode.ConstFloat, Float: x} }
	boolean := func(x bool) *bytecode.Const { return &bytecode.Const{Kind: bytecode.ConstBool, Bool: x} }
	files := map[string]string{
		"main.py": `
import cfg
from cfg import W as WIDTH
from cfg import CHANGED

A = 5
B = -3
C = A * B + 1
D = 1 << 40
E = 7 // 2 % 3
F = 0.1
G = F * 3
G2 = A / 2
YES = True
NO = False
NEG = -A
TOO_WIDE = 2**63
WIDE = 2**62 * 2
TEXT = "a"
NOTHING = None
TWICE = 1
TWICE = 2
OWN = 1
OWN += 1
if A:
    EITHER = 1
else:
    EITHER = 2
ONE_OF = 1 if A else 2
IN_IF = 0
if A:
    IN_IF2 = 6
for i in range(3):
    IN_LOOP = 4
BY_FUNC = 9
GONE = 3
del GONE
ZERO = A - 5
BAD = A // ZERO
SHIFTED = A << B
FROM = cfg.W
cfg.BY_OTHER = 5
cfg.sub.DEEP = 1


def writes():
    global BY_FUNC
    BY_FUNC = 1


def by_import():
    import cfg as c
    c.BY_LOCAL = 2


def f(x: int) -> float:
    return (x + A + B + C + D + E + F + G + G2 + YES + NO + NEG + TOO_WIDE + WIDE + len(TEXT) + TWICE + OWN + EITHER + ONE_OF + IN_IF + IN_IF2
            + IN_LOOP + BY_FUNC + ZERO + BAD + SHIFTED + WIDTH + CHANGED + FROM + cfg.W + cfg.BY_OTHER + cfg.BY_LOCAL + cfg.DEEP + cfg.KEPT)


def g(x: int) -> int:
    return x % WIDTH + cfg.W + cfg.BY_OTHER


class K:
    KEPT = 1

    def __init__(self):
        self.KEPT = 2


f(1)
g(1)
writes()
by_import()
`,
		"cfg.py": "W = 80\nBY_OTHER = 1\nBY_LOCAL = 1\nDEEP = 1\nKEPT = 11\nCHANGED = 1\n\n\ndef set(x: int) -> None:\n    global CHANGED\n    CHANGED = x\n",
	}
	prog, gen := genProgram(t, files)
	mods := map[string]*moduleInfo{}
	for _, m := range prog.Modules {
		mods[m.Path] = m.Report.Accepted()[0].mod
	}
	for file, want := range map[string]map[string]*bytecode.Const{
		"main.py": {
			"A": integer(5), "B": integer(-3), "C": integer(-14), "D": integer(1 << 40), "E": integer(0), "F": float(0.1), "G": float(0.30000000000000004),
			"G2": float(2.5), "YES": boolean(true), "NO": boolean(false), "NEG": integer(-5), "IN_IF": integer(0), "IN_IF2": integer(6), "ZERO": integer(0),
			"TOO_WIDE": nil, "WIDE": nil, "TEXT": nil, "NOTHING": nil, "TWICE": nil, "OWN": nil, "EITHER": nil, "ONE_OF": nil, "IN_LOOP": nil, "BY_FUNC": nil, "GONE": nil,
			"BAD": nil, "SHIFTED": nil, "FROM": nil, "i": nil, "writes": nil, "K": nil, "cfg": nil, "unknown": nil,
		},
		"cfg.py": {"W": integer(80), "KEPT": integer(11), "BY_OTHER": nil, "BY_LOCAL": nil, "DEEP": nil, "CHANGED": nil},
	} {
		for name, x := range want {
			got := mods[file].constant(name)
			if (got == nil) != (x == nil) || got != nil && (got.Kind != x.Kind || got.Int != x.Int || got.Bool != x.Bool || math.Float64bits(got.Float) != math.Float64bits(x.Float)) {
				t.Errorf("%s of %s is %+v, want %+v", name, file, got, x)
			}
		}
	}
	src, err := Generate(gen, GenOptions{Package: "gen", NoLoops: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		`aotrt.Global{Kind: aotrt.GlobalInt, Path: "main.py", Name: "WIDTH", Int: 80}`,
		`Name: "W", Int: 80, Of: &aotG_`,
		`aotrt.Global{Kind: aotrt.GlobalVar, Name: "BY_OTHER", Of: &aotG_`,
	} {
		if !strings.Contains(string(src), s) {
			t.Errorf("the code has no %s:\n%s", s, src)
		}
	}
}
