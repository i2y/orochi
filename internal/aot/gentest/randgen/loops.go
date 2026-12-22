package randgen

import (
	"fmt"
	"strings"
)

// loopCase writes a loop whose state is hard to keep right: one that ends in
// every way, whose variables change their type or are deleted, that a callee
// or the reader of a frame changes, or whose operands have any type.
func (g *programGen) loopCase(depth int) bool {
	if depth >= 3 || g.loops >= 2 || g.mult > 60 {
		return false
	}
	g.cost += 20 * g.mult
	switch g.r.intn(12) {
	case 0, 1, 2:
		return g.exits()
	case 3, 4:
		return g.retyped()
	case 5:
		return g.sharedGlobal()
	case 6, 7:
		return g.deleted()
	case 8, 9:
		return g.anyOperands()
	case 10:
		return g.long()
	}
	return g.watched()
}

// loopHelpers writes what the loops need: a global that a function changes, and
// a class with operators.
func (g *programGen) loopHelpers() {
	r := g.r
	g.line("TICKS = 0")
	g.line("def tick(k):")
	g.line("    global TICKS")
	g.line("    TICKS += k")
	if r.chance(50) {
		g.line("    if TICKS %% %d == 0:", 3+r.intn(5))
		g.line("        TICKS = %s", []string{"TICKS / 2", "TICKS + 2**62", "float(TICKS)", "1"}[r.intn(4)])
	}
	g.line("    return TICKS")
	g.line("")
	g.line("class Num:")
	g.line("    def __init__(self, n):")
	g.line("        self.n = n")
	g.line("    def __repr__(self) -> str:")
	g.line("        return '<Num>'")
	for _, op := range [][2]string{{"add", "+"}, {"sub", "-"}, {"mul", "*"}, {"mod", "%"}, {"floordiv", "//"}} {
		if r.chance(75) {
			g.line("    def __%s__(self, other):", op[0])
			g.line("        if isinstance(other, Num):")
			g.line("            return Num((self.n %s other.n) %% 1000)", op[1])
			g.line("        return %s", []string{"NotImplemented", "self.n", "Num(self.n)", "'" + op[0] + "'"}[r.intn(4)])
		}
		if r.chance(40) {
			g.line("    def __r%s__(self, other):", op[0])
			g.line("        return %s", []string{"other", "self", "'r" + op[0] + "'"}[r.intn(3)])
		}
	}
	if r.chance(70) {
		g.line("    def __lt__(self, other):")
		g.line("        return %s", []string{"self.n < other.n", "NotImplemented", "self.n"}[r.intn(3)])
	}
	if r.chance(50) {
		g.line("    def __eq__(self, other):")
		g.line("        return isinstance(other, Num) and self.n == other.n")
	}
	if r.chance(40) {
		g.line("    def __bool__(self):")
		g.line("        return self.n > 2")
	}
	g.line("")
	g.line("def combine(a, b):")
	g.line("    return a %s b", []string{"+", "*", "-", "<", "==", "%"}[r.intn(6)])
	g.line("")
}

// outcome writes the except clause of what surrounds a loop: the exception
// with its line, or its whole traceback with the locals.
func (g *programGen) outcome(out string) {
	g.line("except Exception as e:")
	if g.mult <= 8 && g.r.chance(50) {
		g.line("    oops(e)")
		return
	}
	g.line("    %s.append((str(e), e.__traceback__.tb_lineno))", out)
}

// exits writes nested loops that break, continue, return, raise and end.
func (g *programGen) exits() bool {
	r := g.r
	out := g.result()
	i, j, s := g.fresh("i"), g.fresh("i"), g.fresh("v")
	n, m := 1+r.intn(7), r.intn(6)
	t := g.number()
	g.line("%s = %s", s, g.constant(t))
	guard := g.has(Exceptions) && r.chance(65)
	if guard {
		g.line("try:")
		g.ind++
	}
	head := func(v string, n int) {
		if r.chance(65) {
			g.line("for %s in range(%s):", v, []string{fmt.Sprint(n), fmt.Sprintf("%d, -1, -1", n), fmt.Sprintf("0, %d, 2", 2*n)}[r.intn(3)])
			return
		}
		g.line("%s = %d", v, n)
		g.line("while %s > 0:", v)
		g.line("    %s -= 1", v)
	}
	leave := func(loop string) {
		ways := []string{"break", "continue", "continue", "break"}
		if g.has(Exceptions) {
			ways = append(ways, "raise Boom("+i+", "+s+")", s+" = 1 // ("+loop+" - "+loop+")")
		}
		if g.fn != nil && !g.fn.generator {
			ways = append(ways, "return "+g.expr(g.fn.ret, 1))
		}
		g.line("if %s:", []string{loop + " == 2", s + " > 9", g.expr(tBool, 1)}[r.intn(3)])
		g.line("    %s", ways[r.intn(len(ways))])
	}
	head(i, n)
	g.ind++
	g.many(2*n+2, func() {
		g.add(s, t, g.expr(t, 1))
		leave(i)
		head(j, m)
		g.ind++
		g.many(2*m+2, func() {
			leave(j)
			g.add(s, t, []string{i, j, g.expr(t, 1)}[r.intn(3)])
			if r.chance(40) {
				leave(j)
			}
		}, binding{j, tInt, true})
		g.ind--
		if r.chance(40) {
			g.line("else:")
			g.line("    %s.append((%s, %s))", out, i, s)
		}
		if r.chance(40) {
			g.line("%s.append(%s)", out, j) // maybe not bound
		}
	}, binding{i, tInt, true})
	g.ind--
	if r.chance(40) {
		g.line("else:")
		g.line("    %s.append(%s)", out, g.value(tInt, 1))
	}
	if guard {
		g.ind--
		g.outcome(out)
	}
	g.line("%s.append(%s)", out, s)
	g.finish(out)
	return true
}

// anything returns the display of a list of values of any types.
func (g *programGen) anything(n int) string {
	values := []string{"1", "0", "7", "-3", "True", "False", "2.5", "-0.0", "NAN", "2**70", "-2**63", "2**63 - 1", "'s'", "''", "None", "[1]", "(1, 2)", "Num(3)", "Num(1)", "1e308"}
	var parts []string
	for range n {
		parts = append(parts, values[g.r.intn(len(values))])
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// retyped writes a loop whose variables have a value of another type after
// some turns.
func (g *programGen) retyped() bool {
	r := g.r
	out := g.result()
	x, v := g.fresh("i"), g.fresh("v")
	source, n := g.anything(3+r.intn(6)), 9
	if r.chance(40) {
		n = 3 + r.intn(8)
		source = fmt.Sprintf("range(%d)", n)
	}
	g.line("%s = %s", v, g.constant(g.plainType()))
	g.line("for %s in %s:", x, source)
	g.ind++
	g.many(n, func() {
		g.line("if %s:", []string{x + " == 1", "len(" + out + ") == 2", "len(" + out + ") % 3 == 1"}[r.intn(3)])
		g.line("    %s = %s", []string{x, v, v}[r.intn(3)], g.value(g.plainType(), 1))
		if g.has(Exceptions) {
			g.line("try:")
			g.line("    %s = %s", v, []string{v + " + " + x, x + " + " + v, v + " - 1", x + " * 2", "-" + v}[r.intn(5)])
			g.line("except TypeError:")
			g.line("    %s = %s", v, []string{x, "0", "None"}[r.intn(3)])
		} else {
			g.line("%s = %s", v, x)
		}
		g.line("%s.append(%s)", out, []string{v, "(" + v + ", " + x + ")", v + " == " + x}[r.intn(3)])
	})
	g.ind--
	g.line("%s.append(%s)", out, v)
	g.finish(out)
	return true
}

// sharedGlobal writes a loop that reads and writes a global which the function
// that it calls writes too.
func (g *programGen) sharedGlobal() bool {
	r := g.r
	g.ticks = true
	out := g.result()
	i := g.fresh("i")
	g.line("for %s in range(%d):", i, 2+r.intn(9))
	g.ind++
	lines := []string{
		"TICKS += 1",
		"tick(" + i + ")",
		out + ".append(TICKS)",
		out + ".append(tick(1) + TICKS)",
		out + ".append(TICKS + tick(2))",
		"TICKS = " + []string{"0", "TICKS * 2 % 1001", "TICKS + 0.5", i}[r.intn(4)],
	}
	for range 3 + r.intn(3) {
		if r.chance(25) {
			g.line("if %s %% 2:", i)
			g.line("    %s", lines[r.intn(len(lines))])
			continue
		}
		g.line("%s", lines[r.intn(len(lines))])
	}
	g.ind--
	g.line("%s.append(TICKS)", out)
	g.finish(out)
	return true
}

// deleted writes a loop that unbinds a variable and binds it again.
func (g *programGen) deleted() bool {
	r := g.r
	if !g.has(Exceptions) {
		return false
	}
	out := g.result()
	v, i := g.fresh("v"), g.fresh("i")
	t := g.plainType()
	n := 2 + r.intn(7)
	if r.chance(60) {
		g.line("%s = %s", v, g.constant(t))
	}
	outside := r.chance(40)
	if outside {
		g.line("try:")
		g.ind++
	}
	g.line("for %s in range(%d):", i, n)
	g.ind++
	g.many(n, func() {
		if !outside {
			g.line("try:")
			g.ind++
		}
		g.line("if %s:", []string{i + " == 1", i + " % 3 == 2", g.expr(tBool, 1)}[r.intn(3)])
		g.line("    del %s", []string{v, v, v, i}[r.intn(4)])
		g.line("elif %s:", []string{i + " > 3", i + " == 0", g.expr(tBool, 1)}[r.intn(3)])
		g.line("    %s = %s", v, g.value(t, 1))
		g.line("%s.append(%s)", out, []string{v, i, "(" + i + ", " + v + ")"}[r.intn(3)])
		if !outside {
			g.ind--
			g.line("except NameError as e:")
			g.line("    %s.append(str(e))", out)
			if r.chance(50) {
				g.line("    %s = %s", v, g.constant(t))
			}
		}
	}, binding{i, tInt, true})
	g.ind--
	if outside {
		g.ind--
		g.outcome(out)
	}
	g.finish(out)
	return true
}

// anyOperands writes an operation on each pair of values of any types.
func (g *programGen) anyOperands() bool {
	r := g.r
	if !g.has(Exceptions) || g.mult > 12 {
		return false
	}
	out := g.result()
	xs, a, b := g.fresh("v"), g.fresh("i"), g.fresh("i")
	n := 2 + r.intn(6)
	g.line("%s = %s", xs, g.anything(n))
	g.cost += 10 * n * n * g.mult
	g.line("for %s in %s:", a, xs)
	g.ind++
	if r.chance(70) {
		g.line("for %s in %s:", b, xs)
	} else {
		g.line("for %s in %s:", b, []string{"(2, 0.5)", "[3, 2**64]", "range(3)", "('a', 'b')"}[r.intn(4)])
	}
	g.ind++
	g.line("try:")
	op := []string{"+", "+", "-", "*", "//", "%", "/", "<", ">=", "==", "!=", "&", "|", "is", "and", "or"}[r.intn(16)]
	e := a + " " + op + " " + b
	switch r.intn(8) {
	case 0:
		e = "combine(" + a + ", " + b + ")"
	case 1:
		e = []string{"-" + a, "+" + a, "not " + a, "abs(" + a + ")", "len(" + a + ")", "int(" + a + ")", "float(" + a + ")"}[r.intn(7)]
	case 2:
		e = []string{"min(", "max("}[r.intn(2)] + a + ", " + b + ")"
	case 3:
		e = a + "[" + b + "]"
	case 4:
		e = "(1 if " + a + " " + []string{"<", "==", "<="}[r.intn(3)] + " " + b + " else 2)"
	}
	g.line("    %s.append(%s)", out, e)
	g.line("except (TypeError, ArithmeticError, ValueError, LookupError, MemoryError) as e:")
	g.line("    %s.append(%s)", out, []string{"str(e)", "type(e).__name__"}[r.intn(2)])
	g.ind -= 2
	g.finish(out)
	return true
}

// long writes a loop of some hundred or thousand turns, which is entered in
// the middle and in which a limit or a cancellation falls.
func (g *programGen) long() bool {
	r := g.r
	if g.mult > 1 || g.fn != nil && g.fn.recursive {
		return false
	}
	out := g.result()
	i, s := g.fresh("i"), g.fresh("v")
	n := 200 + r.intn(3000)
	g.cost += 200
	g.line("%s = %s", s, []string{"0", "1", "0.0"}[r.intn(3)])
	g.line("for %s in range(%d):", i, n)
	switch r.intn(5) {
	case 0:
		g.line("    %s = (%s * 31 + %s) %% 1000003", s, s, i)
	case 1:
		g.line("    %s += %s %% 7 * 0.5", s, i)
		g.line("    if %s %% 100 == 99:", i)
		g.line("        %s.append(%s)", out, s)
	case 2:
		g.line("    %s = %s + 1 if %s & 1 else %s", s, s, i, s)
	case 3:
		g.line("    if %s == %d:", i, r.intn(n+20))
		g.line("        %s = float(%s)", s, s)
		g.line("        continue")
		g.line("    %s += 1", s)
	case 4:
		g.line("    %s.append(%s)", out, i)
		g.line("    if len(%s) > 50:", out)
		g.line("        %s.clear()", out)
		g.line("        %s += 1", s)
	}
	g.line("%s.append((%s, %s))", out, i, s)
	g.finish(out)
	return true
}

// watched writes a loop whose variables a callee reads and writes.
func (g *programGen) watched() bool {
	r := g.r
	if !g.has(Frames) || g.mult > 4 || g.fn == nil {
		return false
	}
	out := g.result()
	i, v := g.fresh("i"), g.fresh("v")
	n := 2 + r.intn(5)
	g.line("%s = %s", v, g.constant(g.number()))
	g.line("for %s in range(%d):", i, n)
	g.line("    %s += %s", v, []string{"1", "0.5", i}[r.intn(3)])
	g.line("    if %s == %d:", i, r.intn(n))
	g.line("        %s", []string{"peek()", fmt.Sprintf("poke(%q, %s)", v, g.constant(g.number())), fmt.Sprintf("poke(%q, 7)", i)}[r.intn(3)])
	g.line("    %s.append(%s)", out, v)
	g.finish(out)
	return true
}
