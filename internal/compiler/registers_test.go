package compiler

import (
	"fmt"
	"strings"
	"testing"
)

// The statements of a function share its registers, whatever else is in it: the
// registers do not grow with the number of the statements, and are about as many
// as the entries of CPython's stack. Before, the function kept a register for
// every value of its statements when it had one of the displays below, whose
// registers the compiler releases early.
func TestRegistersDoNotGrowWithStatements(t *testing.T) {
	items := func(n int, value string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "'k%d': %s, ", i, value)
		}
		return b.String()
	}
	for _, tc := range []struct{ name, src string }{
		{"no display", "pass"},
		{"dict", "d = {" + items(2, "x") + "}"},
		{"dict as argument", "d = g({" + items(2, "x") + "})"},
		{"dict of calls", "d = {" + items(12, "g(x, y)") + "}"},
		{"dict of 16", "d = {" + items(16, "x") + "}"},
		{"dict of 17", "d = {" + items(17, "x") + "}"},
		{"dict of 40", "d = {" + items(40, "g(x)") + "}"},
		{"dict in a dict", "d = {'a': {'b': x, 'c': y}, 'd': z}"},
		{"dict, ** first", "d = {**x, 'a': y}"},
		{"dict, ** in the middle", "d = {'a': y, **x, 'b': z}"},
		{"dict comprehension", "d = {k: v for k, v in x}"},
		{"dict of names", "d = {x: y, z: g}"},
		{"set", "d = {x, y, z}"},
		{"list with *", "d = [*x, y, *z]"},
		{"long list with *", "d = [*x" + strings.Repeat(", g(y)", 40) + "]"},
		{"call with *", "d = g(x, *y, z)"},
		{"call with **", "d = g(x, k=y, **z)"},
		{"call with ** twice", "d = g(k=y, **z, j=x, **y)"},
		{"call with ** of a display", "d = g(**{'a': y, 'b': z})"},
		{"call with 40 keywords and **", "d = g(" + strings.ReplaceAll(strings.ReplaceAll(items(40, "x"), "'", ""), ": ", "=") + "**z)"},
		{"long f-string", "d = f'" + strings.Repeat("{x}, ", 40) + "'"},
		{"match of a mapping", "match x:\n        case {'a': q, 'b': r, **rest}: pass"},
		{"match of a class", "match x:\n        case g(y, k=[1, *q]): pass"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The display is before the statements and among them.
			source := func(statements int) string {
				var b strings.Builder
				fmt.Fprintf(&b, "def f(x, y, z, g):\n    %s\n", tc.src)
				for i := range statements {
					fmt.Fprintf(&b, "    a%d = g(x + %d, y * %d, z - %d)\n", i, i, i, i)
					if i%50 == 9 {
						fmt.Fprintf(&b, "    %s\n", tc.src)
					}
				}
				return b.String() + "    return x\n"
			}
			var few int
			for _, n := range []int{1, 10, 100} {
				src := source(n)
				want, mod := oracleOne(t, src, "exec")
				co, ex := Compile(mod, "<test>", "exec", nil, 0, []byte(src), nil)
				if ex != nil {
					t.Fatalf("%s: %s", ex.Type, ex.Msg)
				}
				got := orochiOracleCode(co)
				if n == 1 {
					few = got.Nested[0].StackSize
				} else if have := got.Nested[0].StackSize; have > few {
					t.Errorf("%d registers with %d statements, %d with one", have, n, few)
				}
				for _, x := range manyRegisters("<module>", want.Codes[0], got) {
					t.Error(x)
				}
			}
		})
	}
}
