package randgen

import (
	"fmt"
	"strings"
)

// generatorExpression writes code in which builtins read generator expressions to
// their ends, which compiled code has in place of the calls: with the variables of
// the function, of a loop or of a comprehension around them, in conditions, in
// other expressions, and where an exception is handled.
func (g *programGen) generatorExpression() bool {
	if !g.has(Generators) {
		return false
	}
	r := g.r
	v, i := g.fresh("v"), g.fresh("i")
	switch r.intn(8) {
	default:
		e, t := g.consumed(2)
		g.define(v, t, e)
	case 3:
		if !g.has(Comprehensions) {
			return false
		}
		e, t := "", tInt
		g.many(4, func() { e, t = g.consumed(1) }, binding{i, tInt, true})
		g.define(v, &typ{k: kList, elem: t}, fmt.Sprintf("[%s for %s in range(%d)]", e, i, 1+r.intn(4)))
	case 4:
		e, _ := g.consumed(1)
		t := g.number()
		g.line("%s = %s", v, g.constant(t))
		g.line("%s %s:", []string{"if", "if not"}[r.intn(2)], e)
		g.line("    %s = %s", v, g.value(t, 1))
		g.vars = append(g.vars, binding{v, t, false})
	case 5:
		t := g.number()
		g.define(v, t, g.constant(t))
		g.line("for %s in range(%d):", i, 1+r.intn(5))
		g.ind++
		g.many(5, func() {
			e := ""
			for range 4 {
				if x, u := g.consumed(1); same(t, u) {
					e = x
					break
				}
			}
			if e == "" {
				e = "sum(" + i + " for _ in (1, 2))"
			}
			g.add(v, t, e)
		}, binding{i, tInt, true})
		g.ind--
	case 6:
		// The exception comes in the generator expression, or from the builtin.
		t := g.number()
		g.line("%s = %s", v, g.constant(t))
		g.line("try:")
		g.line("    %s(%s // (%s - %d) for %s in range(4))", []string{"list", "sum", "tuple"}[r.intn(3)], g.value(tInt, 1), i, r.intn(6), i)
		g.line("    %s = max(%s for %s in range(%d))", v, g.constant(t), i, r.intn(3))
		g.line("except (ZeroDivisionError, ValueError):")
		g.line("    %s = %s", v, g.constant(t))
		g.vars = append(g.vars, binding{v, t, false})
	}
	return true
}

// ofItself returns call, a call of the function that it is in, which returns a t:
// sometimes as the item of a generator expression, whose builtin gives a t too.
func (g *programGen) ofItself(t *typ, call string) string {
	r := g.r
	if !g.has(Generators) || !r.chance(30) || t.k != kInt && t.k != kFloat && t.k != kBool {
		return call
	}
	name := []string{"sum", "sum", "sum", "max"}[r.intn(4)]
	if t.k == kBool {
		name = []string{"any", "all"}[r.intn(2)]
	}
	return fmt.Sprintf("%s(%s for %s in %s)", name, call, g.fresh("i"), []string{"(0,)", "range(1)"}[r.intn(2)])
}

// source returns what a generator expression goes over, a few items, with its
// target and the variables of that.
func (g *programGen) source() (target, src string, vars []binding) {
	r := g.r
	x, y := g.fresh("i"), g.fresh("i")
	xs, d := g.varOf(kList), g.varOf(kDict)
	n := 1 + r.intn(8)
	switch k := r.intn(12); {
	case k <= 1 && xs != nil:
		return x, xs.name, []binding{{x, xs.t.elem, true}}
	case k == 2 && xs != nil:
		return x + ", " + y, "enumerate(" + xs.name + ")", []binding{{x, tInt, true}, {y, xs.t.elem, true}}
	case k == 3 && xs != nil:
		return x + ", " + y, fmt.Sprintf("zip(%s, range(%d))", xs.name, n), []binding{{x, xs.t.elem, true}, {y, tInt, true}}
	case k == 4 && d != nil:
		return x + ", " + y, d.name + ".items()", []binding{{x, d.t.key, true}, {y, d.t.elem, true}}
	case k == 5 && d != nil:
		return x, d.name, []binding{{x, d.t.key, true}}
	case k <= 7:
		t := g.number()
		var items []string
		for range 1 + r.intn(4) {
			items = append(items, g.constant(t))
		}
		if r.chance(15) {
			items = append(items, g.constant([]*typ{tFloat, tBool, tNone}[r.intn(3)]))
		}
		return x, []string{"(%s,)", "[%s]", "iter([%s])"}[r.intn(3)], []binding{{x, t, true}, {strings.Join(items, ", "), nil, true}}
	case k == 8 && g.has(Strings):
		return x, g.constant(tStr), []binding{{x, tStr, true}}
	}
	return x, fmt.Sprintf([]string{"range(%d)", "range(%d, -2, -1)", "reversed(range(%d))"}[r.intn(3)], n), []binding{{x, tInt, true}}
}

// ofItem returns an expression of type t with the item v of a generator
// expression, or "".
func (g *programGen) ofItem(t *typ, v binding) string {
	r := g.r
	op := func(ops ...string) string { return ops[r.intn(len(ops))] }
	number := v.t.k <= kBool
	switch {
	case t.k == kInt && v.t.k == kInt:
		return fmt.Sprintf("(%s %s %s) %% %s", v.name, op("+", "-", "*", "*", "|"), g.value(tInt, 1), g.modulus())
	case t.k == kFloat && number:
		return fmt.Sprintf("%s %s %s", v.name, op("*", "+", "-"), g.value(tFloat, 1))
	case t.k == kInt && v.t.k == kStr:
		return fmt.Sprintf("len(%s) - %s", v.name, g.value(tInt, 1))
	case t.k == kBool && (number || v.t.k == kStr):
		return fmt.Sprintf("%s %s %s", v.name, op("<", "==", ">=", "!="), g.value(v.t, 1))
	case same(t, v.t):
		return v.name
	}
	return ""
}

// consumed returns the call of a builtin that reads a generator expression, whose
// items are expressions of depth d, and the type of its result.
func (g *programGen) consumed(d int) (string, *typ) {
	r := g.r
	target, src, vars := g.source()
	if last := vars[len(vars)-1]; last.t == nil {
		src = fmt.Sprintf(src, last.name) // the items of a display
		vars = vars[:len(vars)-1]
	}
	in := func(t *typ, d int) (e string) {
		g.many(8, func() {
			if d > 0 && r.chance(15) {
				if x, u := g.consumed(d - 1); same(t, u) {
					e = x
					return
				}
			}
			if e = ""; r.chance(65) {
				e = g.ofItem(t, vars[r.intn(len(vars))])
			}
			if e == "" {
				e = g.value(t, d)
			}
		}, vars...)
		return e
	}
	cond := ""
	if r.chance(35) {
		cond = " if " + in(tBool, 1)
	}
	of := func(t *typ) string { return in(t, d) + " for " + target + " in " + src + cond }
	t := g.number()
	switch r.intn(12) {
	default:
		return "sum(" + of(t) + ")", t
	case 3:
		return "any(" + of(tBool) + ")", tBool
	case 4:
		return "all(" + of(tBool) + ")", tBool
	case 5:
		if cond == "" && strings.HasPrefix(src, "range") {
			return []string{"min(", "max("}[r.intn(2)] + of(t) + ")", t
		}
		return "sum(1 for " + target + " in " + src + cond + ")", tInt
	case 6:
		return "list(" + of(t) + ")", &typ{k: kList, elem: t}
	case 7:
		return "sorted(" + of(t) + ")", &typ{k: kList, elem: t}
	case 8:
		return "len(tuple(" + of(t) + "))", tInt
	case 9:
		return "sorted(set(" + of(tInt) + "))", &typ{k: kList, elem: tInt}
	case 10:
		if g.has(Strings) {
			return "'-'.join(str(" + in(t, d) + ") for " + target + " in " + src + cond + ")", tStr
		}
		return "len(set(" + of(t) + "))", tInt
	}
}
