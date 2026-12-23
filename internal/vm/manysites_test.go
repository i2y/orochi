package vm

import (
	"fmt"
	"strings"
	"testing"
)

// manySitesSource defines the function many, whose first 66,000 instructions
// with an inline cache leave none of their own to those after them: these load,
// store and call different things by the same operations.
func manySitesSource() string {
	var b strings.Builder
	b.WriteString(`
class O:
    kind = "O"
    def __init__(self, n=0):
        self.first = n
    def __getitem__(self, i): return ("item", i)
    @property
    def prop(self): return "prop"
class S:
    __slots__ = ("s0", "s1")
import math
`)
	const names = 12
	for i := range names {
		fmt.Fprintf(&b, "g%d = 'global %d'\ndef f%d(x, y=%d, *, k=0): return (%d, x, y, k)\ndef e%d(x): return (%d, x)\nO.m%d = lambda self, x: (%d, x)\nO.c%d = %d\n", i, i, i, i, i, i, i, i, i, i, i)
	}
	b.WriteString("def many(o, s, rounds):\n    global w0, w1\n")
	b.WriteString(strings.Repeat("    o.first\n", 66000))
	b.WriteString("    r = []\n    for n in range(rounds):\n")
	for i := range names {
		fmt.Fprintf(&b, "        o.a%d = (n, %d)\n        r.append((o.a%d, o.c%d, g%d, o.m%d(n), e%d(n), f%d(n), f%d(n, k=%d)))\n", i, i, i, i, i, i, i, i, i, i)
	}
	b.WriteString(`        s.s0 = n; s.s1 = -n
        w0 = n; w1 = [n]
        r.append((s.s0, s.s1, w0, w1, o.prop, o[n], len(r), abs(-n), O(n).first, S.s0 is S.s1, O.kind, math.pi, math.floor(2.5)))
        r.append((isinstance(o, O), isinstance(s, O), type(o) is O, str(n), "a,b".split(","), max(n, 3)))
    return r
o = O()
r = many(o, S(), 9)
print(r)
o.__class__ = type("P", (O,), {"c3": "other", "m4": lambda self, x: "other m4"})
g5 = "other global"
len = lambda x: "other len"
print(many(o, S(), 3))
`)
	return b.String()
}

// TestManySites runs a function with more instructions that have an inline cache
// than Instr.Cache can number.
func TestManySites(t *testing.T) {
	checkSameAsCPython(t, manySitesSource())
}

// TestManySitesShareNothing checks that the entry that the sites past the limit
// have in common is empty after they have run, and that no two others have one.
func TestManySitesShareNothing(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, manySitesSource()); err != "" {
		t.Fatal(err)
	}
	co := cast[PyFunctionObject](g.get("many").O).funcCode
	if co.coInline == nil {
		codeReady(nil, co)
	}
	caches := co.inlineCaches()
	if len(caches) != maxSites+1 || caches[maxSites] != (inlineCache{kind: cacheNever}) {
		t.Fatalf("%d caches, the last one with the kind %d", len(caches), caches[len(caches)-1].kind)
	}
	seen := make([]bool, maxSites)
	past := 0
	for pc := range co.code {
		in := &co.code[pc]
		switch {
		case !hasCache(in.Op.Base()):
		case int(in.Cache) == maxSites:
			past++
		case seen[in.Cache]:
			t.Fatalf("instruction %d has the cache %d of another one", pc, in.Cache)
		default:
			seen[in.Cache] = true
		}
	}
	if past < 100 {
		t.Errorf("only %d instructions are past the limit", past)
	}
}
