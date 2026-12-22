package randgen

import (
	"fmt"
	"strings"
)

// combined writes statements that combine what is easily right alone:
// exceptions that leave a constructor, a method or a comprehension, containers
// that attributes and callers share, displays that say nothing about their
// items, and with statements around what compiled code cannot do.
func (g *programGen) combined(depth int) bool {
	switch g.r.intn(8) {
	case 0, 1:
		return g.raisingCalls()
	case 2:
		return g.emptyDisplay(depth)
	case 3:
		return g.mixedKeys()
	case 4:
		return g.shared()
	case 5:
		return g.withStop(depth)
	}
	return g.raisingComprehension()
}

// context writes a context manager of the program, which is compiled too.
func (g *programGen) context() {
	g.line("class Context:")
	g.line("    def __init__(self, keep: bool, log: list) -> None:")
	if g.r.chance(50) {
		g.line("        if len(log) > %d:", 6+g.r.intn(30))
		g.line("            raise Boom(len(log))")
	}
	g.line("        self.keep = keep")
	g.line("        self.log = log")
	g.line("    def __enter__(self) -> list:")
	g.line("        self.log.append('in')")
	g.line("        return self.log")
	g.line("    def __exit__(self, kind: object, value: object, tb: object) -> bool:")
	g.line("        self.log.append(kind is None)")
	g.line("        return self.keep")
	g.line("")
}

// risky returns an expression of x that may raise or overflow an int64.
func (g *programGen) risky(x string) string {
	r := g.r
	switch r.intn(9) {
	case 7:
		return fmt.Sprintf("-9223372036854775807 - %s", x)
	case 8:
		return fmt.Sprintf("9223372036854775800 + %s * %d", x, 1+r.intn(5))
	case 0:
		return fmt.Sprintf("%d // (%s - %d)", r.intn(50), x, r.intn(4))
	case 1:
		return fmt.Sprintf("%s * %d", x, int64(1)<<62+int64(r.intn(9)))
	case 2:
		return fmt.Sprintf("%d %% %s", r.intn(50), x)
	case 3:
		return fmt.Sprintf("1 << (%d - %s)", r.intn(70), x)
	case 4:
		if xs := g.varOf(kList); xs != nil {
			return xs.name + "[" + x + "]"
		}
	case 5:
		if d := g.varOf(kDict); d != nil {
			return d.name + "[" + x + "]"
		}
	}
	return x + " - " + g.leaf(tInt)
}

func (g *programGen) kinds() string {
	return []string{"Boom", "(Boom, ValueError)", "ArithmeticError", "LookupError", "(TypeError, LookupError, ArithmeticError)", "Exception"}[g.r.intn(6)]
}

// after writes the rest of a try statement, which notes in out what happened.
func (g *programGen) after(out string) {
	r := g.r
	caught := r.chance(85)
	if caught {
		if r.chance(60) {
			g.line("except %s as e:", g.kinds())
			g.line("    %s.append(%s)", out, []string{"str(e)", "type(e).__name__", "e.args", "e.__context__ is None"}[r.intn(4)])
		} else {
			g.line("except %s:", g.kinds())
			g.line("    %s.append(%s)", out, g.constant(tInt))
		}
		if r.chance(20) {
			g.line("    raise")
		}
		if r.chance(25) {
			g.line("else:")
			g.line("    %s.append('else')", out)
		}
	}
	if !caught || r.chance(35) {
		g.line("finally:")
		g.line("    %s.append(len(%s))", out, out)
	}
}

// raisingCalls makes objects and calls methods and functions in a try
// statement in a loop.
func (g *programGen) raisingCalls() bool {
	r := g.r
	if !g.has(Exceptions) || g.mult > 100 {
		return false
	}
	out, i, o := g.fresh("v"), g.fresh("i"), g.fresh("v")
	n := 2 + r.intn(6)
	g.line("%s = []", out)
	g.line("for %s in range(%d):", i, n)
	g.ind++
	g.line("try:")
	g.ind++
	g.many(n, func() {
		if len(g.classes) != 0 && g.self == nil {
			c := g.classes[r.intn(len(g.classes))]
			made := g.objOp(&typ{k: kObj, cls: c}, 2)
			methods := c.allMethods()
			var m *function
			if len(methods) != 0 && r.chance(70) {
				m = methods[r.intn(len(methods))]
				if g.mult*(m.cost+1) >= g.limit-g.cost {
					m = nil
				}
			}
			if m == nil {
				g.line("%s = %s", o, made)
			} else {
				g.cost += g.mult * m.cost
				call := &function{name: o + "." + m.name, params: m.params, ret: m.ret}
				if r.chance(40) {
					call.name = made + "." + m.name
				} else {
					g.line("%s = %s", o, made)
				}
				e := g.callWith(call, "", 1)
				g.grew = true
				g.line("%s.append(%s)", out, g.wrapped(m.ret, e))
			}
		} else if call := g.call(nil, 2); call != "" {
			g.line("%s", call)
		}
		if r.chance(60) {
			g.line("%s.append(%s)", out, g.risky(i))
		} else {
			g.line("if %s:", g.expr(tBool, 1))
			g.line("    raise Boom(%s, %s)", i, g.leaf(tInt))
		}
	}, binding{i, tInt, true})
	g.ind--
	g.after(out)
	g.ind--
	g.finish(out)
	return true
}

// emptyDisplay writes displays without items, whose items come later, maybe
// of several types and maybe never.
func (g *programGen) emptyDisplay(depth int) bool {
	r := g.r
	if !g.has(Lists) {
		return false
	}
	v, i := g.fresh("v"), g.fresh("i")
	n := 1 + r.intn(7)
	elem := g.randType(1)
	other := elem
	if g.has(MixedItems) && r.chance(50) {
		other = g.randType(2)
	}
	if !g.has(Dicts) || r.chance(60) {
		g.line("%s = %s", v, []string{"[]", "[]", "list()", "[[]]"}[r.intn(4)])
		g.vars = append(g.vars, binding{v, &typ{k: kList, elem: elem}, true})
		g.line("for %s in range(%d):", i, n)
		g.each(n, depth, func() {
			g.line("if %s:", g.expr(tBool, 1))
			g.line("    %s.append(%s)", v, g.value(elem, 1))
			if r.chance(60) {
				e := g.value(other, 1)
				g.line("else:")
				g.line("    %s", []string{
					v + ".append(" + e + ")",
					v + " += [" + e + "]",
					v + ".insert(0, " + e + ")",
					v + ".extend((" + e + ",))",
					v + ".clear()",
				}[r.intn(5)])
			}
		}, binding{i, tInt, true})
		return true
	}
	key := g.keyType()
	g.line("%s = {}", v)
	g.vars = append(g.vars, binding{v, &typ{k: kDict, key: key, elem: elem}, true})
	g.line("for %s in range(%d):", i, n)
	g.each(n, depth, func() {
		k := i
		if key.k == kStr {
			k = "str(" + i + ")"
		}
		g.line("%s[%s] = %s", v, k, g.value([]*typ{elem, other}[r.intn(2)], 1))
	}, binding{i, tInt, true})
	return true
}

// mixedKeys writes a dict whose keys have several types, some of them equal.
func (g *programGen) mixedKeys() bool {
	r := g.r
	if !g.has(Dicts) {
		return false
	}
	keys := []string{"0", "1", "True", "False", "1.0", "0.0", "-0.0", "2", "2.5", "'1'", "'a'", "''", "None", "(1, 2)", "(1.0, 2)", "()", "(1, 'a')", "2**64", "2.0**64", "frozenset((1, 2))"}
	key := func() string { return keys[r.intn(len(keys))] }
	d, out, i := g.fresh("v"), g.fresh("v"), g.fresh("i")
	t := g.number()
	var parts []string
	for range r.intn(6) {
		parts = append(parts, key()+": "+g.value(t, 1))
	}
	g.line("%s = {%s}", d, strings.Join(parts, ", "))
	g.line("%s = []", out)
	parts = nil
	for range 2 + r.intn(6) {
		parts = append(parts, key())
	}
	g.line("for %s in (%s):", i, strings.Join(parts, ", "))
	g.ind++
	g.many(6, func() {
		g.line("if %s in %s:", i, d)
		g.line("    %s", []string{
			fmt.Sprintf("%s.append((%s, %s[%s]))", out, i, d, i),
			fmt.Sprintf("%s.append(%s.pop(%s))", out, d, i),
			fmt.Sprintf("del %s[%s]", d, i),
			fmt.Sprintf("%s[%s] += %s", d, i, g.constant(t)),
		}[r.intn(4)])
		g.line("else:")
		g.line("    %s", []string{
			fmt.Sprintf("%s[%s] = %s", d, i, g.value(t, 1)),
			fmt.Sprintf("%s.append(%s.get(%s))", out, d, i),
			fmt.Sprintf("%s.append(%s.setdefault(%s, %s))", out, d, i, g.constant(t)),
		}[r.intn(3)])
	})
	g.ind--
	g.line("%s.append(list(%s.items()))", out, d)
	g.finish(out)
	return true
}

// shared gives a list a second name, in an attribute, a list or an argument,
// and changes it through one of them.
func (g *programGen) shared() bool {
	r := g.r
	xs := g.varOf(kList)
	if xs == nil {
		return false
	}
	alias := g.fresh("v")
	where := alias
	switch o := g.varOf(kObj); {
	case o != nil && r.chance(60):
		for _, f := range o.t.cls.fields {
			if same(f.t, xs.t) {
				where = o.name + "." + f.name
			}
		}
		g.line("%s = %s", where, xs.name)
	case r.chance(40):
		g.line("%s = [%s, %s]", alias, xs.name, xs.name)
		where = alias + "[1]"
	default:
		g.line("%s = %s", alias, xs.name)
	}
	item := g.value(xs.t.elem, 1)
	g.line("if len(%s) < 20:", where)
	g.line("    %s", []string{
		where + ".append(" + item + ")",
		where + "[0:1] = [" + item + ", " + item + "]",
		where + ".insert(1, " + item + ")",
		where + " += [" + item + "]",
	}[r.intn(4)])
	for _, f := range g.funcs {
		// A function that has the list and may change it.
		if f == g.fn || f.generator || f.recursive || g.fn != nil && !g.has(Calls) || g.mult*(f.cost+1) >= g.limit-g.cost {
			continue
		}
		for i, p := range f.params {
			if !same(p.t, xs.t) || r.chance(50) {
				continue
			}
			g.cost += g.mult * f.cost
			var args []string
			for j, q := range f.params {
				if i == j {
					args = append(args, q.name+"="+where)
				} else {
					args = append(args, q.name+"="+g.value(q.t, 1))
				}
			}
			g.line("%s(%s)", f.name, strings.Join(args, ", "))
			break
		}
	}
	g.define(g.fresh("v"), &typ{k: kTuple, elems: []*typ{tInt, tBool}}, fmt.Sprintf("(len(%s), %s is %s)", xs.name, where, xs.name))
	return true
}

// withStop writes a with statement in a loop, whose body leaves compiled code
// or the statement in several ways.
func (g *programGen) withStop(depth int) bool {
	r := g.r
	if !g.has(Exceptions) || !g.has(Classes) || depth >= 2 {
		return false
	}
	log, i, w := g.fresh("v"), g.fresh("i"), g.fresh("v")
	n := 1 + r.intn(6)
	g.line("%s = []", log)
	g.line("for %s in range(%d):", i, n)
	g.ind++
	g.many(n, func() {
		context := fmt.Sprintf("Context(%s, %s)", []string{"True", "False", i + " % 2 == 0"}[r.intn(3)], log)
		switch r.intn(4) {
		case 0:
			context += ", Context(" + g.expr(tBool, 1) + ", " + log + ")"
		case 1:
			context += " as " + w
		}
		guard := r.chance(60)
		if guard {
			g.line("try:")
			g.ind++
		}
		g.line("with %s:", context)
		g.ind++
		g.line("%s.append(%s)", log, g.risky(i))
		ways := []string{"break", "continue", "raise Boom(" + i + ")"}
		if g.fn != nil && !g.fn.generator {
			ways = append(ways, "return "+g.expr(g.fn.ret, 1))
		}
		if r.chance(60) {
			g.line("if %s:", g.expr(tBool, 1))
			g.line("    %s", ways[r.intn(len(ways))])
		}
		if r.chance(50) {
			g.line("%s.append(%s)", log, g.risky(i))
		}
		g.ind--
		if guard {
			g.ind--
			g.after(log)
		}
	}, binding{i, tInt, true})
	g.ind--
	g.finish(log)
	return true
}

// raisingComprehension writes a comprehension that an exception may leave,
// maybe with a variable of the function of the same name as its own.
func (g *programGen) raisingComprehension() bool {
	r := g.r
	if !g.has(Exceptions) || !g.has(Comprehensions) {
		return false
	}
	out, x, y := g.fresh("v"), g.fresh("i"), g.fresh("i")
	g.line("%s = []", out)
	if r.chance(40) {
		g.line("%s = %s", x, g.constant(g.randType(2)))
	}
	n := 1 + r.intn(6)
	e, inner := "", ""
	g.many(n, func() {
		inner = g.risky(x)
		if r.chance(40) {
			if call := g.call(nil, 2); call != "" {
				inner = call
			}
		}
	}, binding{x, tInt, true})
	switch r.intn(6) {
	case 0, 1:
		e = fmt.Sprintf("[%s for %s in range(%d)]", inner, x, n)
	case 2:
		e = fmt.Sprintf("{%s: %s for %s in range(%d)}", x, inner, x, n)
	case 3:
		e = fmt.Sprintf("[[%s for %s in range(%d)] for %s in range(3)]", inner, x, n, y)
	case 4:
		e = fmt.Sprintf("[%s for %s in range(%d) if %s]", x, x, n, inner)
	case 5:
		e = fmt.Sprintf("[%s for %s, %s in [(0, 1), (1, 2), (2, %s)]]", inner, x, y, g.leaf(tInt))
		if r.chance(30) {
			e = fmt.Sprintf("[%s for %s, %s in [(0, 1), (1, 2), (3,)]]", x, x, y)
		}
	}
	g.line("try:")
	g.line("    %s.append(%s)", out, e)
	g.after(out)
	g.finish(out)
	return true
}
