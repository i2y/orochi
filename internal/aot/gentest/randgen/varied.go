package randgen

import "strings"

// varied writes statements whose variables, results and attributes have
// values of several types: None first and something else later, an int that
// becomes a float in a loop, one type for each path.
func (g *programGen) varied() bool {
	switch g.r.intn(6) {
	case 0, 1:
		return g.noneFirst()
	case 2:
		return g.intToFloat()
	case 3:
		return g.byPath()
	case 4:
		return g.severalResults()
	}
	return g.holderCalls()
}

// keepValue appends a variable to a list of the module, which prints it at the
// end: what a function only computes is seen, and nothing is called for it.
func (g *programGen) keepValue(name string) {
	if g.has(Idioms) && g.r.chance(60) {
		g.line("if len(LOG) < 300:")
		g.line("    LOG.append(%s)", name)
	}
}

// plainType returns a type of values without a container, or an object.
func (g *programGen) plainType() *typ {
	r := g.r
	if len(g.classes) != 0 && r.chance(20) {
		return &typ{k: kObj, cls: g.classes[r.intn(len(g.classes))]}
	}
	if g.has(Strings) && r.chance(25) {
		return tStr
	}
	return []*typ{tInt, tInt, tFloat, tBool}[r.intn(4)]
}

// use returns an expression of a variable of type t that some other types
// have too, or refuse.
func (g *programGen) use(v string, t *typ) string {
	r := g.r
	switch t.k {
	case kInt, kBool:
		return []string{v + " + 1", v + " * 3 % 1000", v + " // 2", v + " > 2", "-" + v, v + " / 4", v + " * 0.5"}[r.intn(7)]
	case kFloat:
		return []string{v + " + 1", v + " / 2 + 1", v + " > 2", "-" + v, v + " * 0.25 + 3", v + " // 1"}[r.intn(6)]
	case kStr:
		return []string{v + "[:3]", v + " + 'b'", "len(" + v + ")", v + " < 'h'", v + ".upper()"}[r.intn(5)]
	case kObj:
		if fields := t.cls.fields; len(fields) != 0 {
			return v + "." + fields[r.intn(len(fields))].name
		}
	}
	return v + " is None"
}

// result returns a new list for what a statement computes.
func (g *programGen) result() string {
	out := g.fresh("v")
	g.line("%s = []", out)
	return out
}

func (g *programGen) finish(out string) {
	g.keepValue(out)
	g.vars = append(g.vars, binding{out, &typ{k: kList, elem: tInt}, true})
}

// noneFirst writes a variable that is None at first, or again, in a loop.
func (g *programGen) noneFirst() bool {
	r := g.r
	t := g.plainType()
	out := g.result()
	v, i := g.fresh("v"), g.fresh("i")
	n := 2 + r.intn(7)
	g.line("%s = None", v)
	g.line("for %s in range(%d):", i, n)
	g.ind++
	g.many(n, func() {
		g.line("if %s %s:", v, []string{"is None", "is None", "== None", "is None or " + i + " == 3"}[r.intn(4)])
		g.line("    %s = %s", v, g.value(t, 1))
		if r.chance(70) {
			g.line("elif %s:", g.expr(tBool, 1))
			g.line("    %s = None", v)
		}
		if r.chance(70) {
			g.line("else:")
			g.line("    %s.append(%s)", out, g.use(v, t))
			if t.k == kInt || t.k == kFloat {
				g.line("    %s = %s", v, []string{v + " + 1", v + " / 2", v + " - " + i}[r.intn(3)])
			}
		}
		if r.chance(40) {
			g.line("%s.append(%s if %s is not None else %s)", out, g.use(v, t), v, g.constant(tInt))
		}
	}, binding{i, tInt, true})
	g.ind--
	g.line("%s.append(%s)", out, v)
	g.finish(out)
	return true
}

// intToFloat writes a number that is an int until some turn of a loop.
func (g *programGen) intToFloat() bool {
	r := g.r
	out := g.result()
	v, i := g.fresh("v"), g.fresh("i")
	n := 2 + r.intn(8)
	g.line("%s = %s", v, g.constant(tInt))
	g.line("for %s in range(%d):", i, n)
	g.ind++
	g.many(n, func() {
		change := []string{v + " /= 2", v + " += 0.5", v + " = float(" + v + ")", v + " = " + v + " * " + g.expr(tFloat, 1), v + " = int(" + v + ") + 1"}
		if r.chance(70) {
			g.line("if %s:", []string{i + " == 2", i + " % 3 == 1", g.expr(tBool, 1)}[r.intn(3)])
			g.line("    %s", change[r.intn(len(change))])
			if r.chance(50) {
				g.line("else:")
				g.line("    %s = %s * 3 %% 1000", v, v)
			}
		} else {
			g.line("%s", change[r.intn(4)])
		}
		if r.chance(60) {
			g.line("%s.append(%s)", out, g.use(v, tInt))
		}
		if r.chance(25) {
			g.line("%s = 0", v)
		}
	}, binding{i, tInt, true})
	g.ind--
	g.line("%s.append((%s, type(%s) is int))", out, v, v)
	g.finish(out)
	return true
}

// byPath writes a variable that has one type on each path.
func (g *programGen) byPath() bool {
	r := g.r
	out := g.result()
	v, i := g.fresh("v"), g.fresh("i")
	n := 2 + r.intn(5)
	g.line("for %s in range(%d):", i, n)
	g.ind++
	var first *typ
	g.many(n, func() {
		first = g.plainType()
		second := g.plainType()
		g.line("if %s:", []string{i + " % 2 == 0", i + " < 2", g.expr(tBool, 1)}[r.intn(3)])
		g.line("    %s = %s", v, g.value(first, 1))
		if r.chance(40) {
			g.line("elif %s == 1:", i)
			g.line("    %s = %s", v, []string{"None", "(" + i + ", 'x')", "[" + i + "]"}[r.intn(3)])
		}
		g.line("else:")
		g.line("    %s = %s", v, g.value(second, 1))
		switch r.intn(4) {
		case 0:
			g.line("if isinstance(%s, (int, float)):", v)
			g.line("    %s.append(%s + 1)", out, v)
			g.line("elif isinstance(%s, str):", v)
			g.line("    %s.append(len(%s))", out, v)
		case 1:
			if g.has(Exceptions) {
				g.line("try:")
				g.line("    %s.append(%s)", out, g.use(v, first))
				g.line("except (TypeError, AttributeError) as e:")
				g.line("    %s.append(str(e))", out)
			}
		case 2:
			g.line("%s.append(%s == %s)", out, v, g.leaf(second))
		case 3:
			g.line("%s.append(1 if %s else 0)", out, v)
		}
		g.line("%s.append(%s)", out, v)
	}, binding{i, tInt, true})
	g.ind--
	g.finish(out)
	return true
}

// severalTypes writes a function whose result has one type for each path, and
// a class whose attributes start as None or empty.
func (g *programGen) severalTypes() {
	r := g.r
	f := &function{name: g.fresh("u"), params: []param{{name: "p0", t: tInt}, {name: "p1", t: g.plainType()}}, ret: g.plainType(), cost: 40}
	notes := []string{"", ""}
	if !g.has(Unannotated) || r.chance(50) {
		notes = []string{": int", ": " + f.params[1].t.String()}
	}
	g.line("def %s(p0%s, p1%s):", f.name, notes[0], notes[1])
	g.ind++
	feat := g.feat
	g.feat &^= Calls
	g.fn = f
	g.vars = []binding{{"p0", tInt, true}, {"p1", f.params[1].t, true}}
	for k := range 1 + r.intn(3) {
		t := g.plainType()
		if k == 0 {
			t = f.ret
		}
		g.line("if p0 %% %d == %d:", 2+r.intn(3), r.intn(3))
		g.line("    return %s", g.value(t, 2))
	}
	switch r.intn(5) {
	case 0:
		g.line("return None")
	case 1:
		g.line("pass")
	case 2:
		g.line("return p0, p1")
	case 3:
		g.line("return [p0]")
	case 4:
		g.line("return p1")
	}
	g.vars, g.fn, g.feat = nil, nil, feat
	g.ind--
	g.line("")
	g.several = append(g.several, f)

	if !g.has(Classes) {
		return
	}
	t := g.plainType()
	h := &holder{name: g.fresh("H"), t: t}
	note := func(t string) string {
		if g.has(Unannotated) {
			return ""
		}
		return ": " + t
	}
	g.line("class %s:", h.name)
	g.line("    def __init__(self):")
	g.line("        self.last = None")
	g.line("        self.rows = {}")
	g.line("        self.count = 0")
	g.line("        self.best = %s", []string{"None", "0", "[]", "''"}[r.intn(4)])
	g.line("    def __repr__(self) -> str:")
	g.line("        return '<%s>'", h.name)
	g.line("    def add(self, key%s, x%s):", note("int"), note(t.String()))
	switch r.intn(3) {
	case 0:
		g.line("        self.rows.setdefault(key, []).append(x)")
	case 1:
		g.line("        if key not in self.rows:")
		g.line("            self.rows[key] = []")
		g.line("        self.rows[key].append(x)")
	case 2:
		g.line("        row = self.rows.get(key)")
		g.line("        if row is None:")
		g.line("            row = self.rows[key] = []")
		g.line("        row.append(x)")
	}
	g.line("        old = self.last")
	g.line("        self.last = x")
	g.line("        self.count += %s", []string{"1", "1", "0.5", "key"}[r.intn(4)])
	g.line("        if old is not None and old %s x:", []string{"==", "<", "is"}[r.intn(3)])
	g.line("            self.best = old")
	g.line("        return old")
	g.line("    def total(self):")
	g.line("        n = 0")
	g.line("        for key in self.rows:")
	g.line("            for x in self.rows[key]:")
	g.line("                n += %s", []string{"1", "key", "x", "x if x else 1"}[r.intn(4)])
	g.line("        return n if n else self.last")
	g.line("")
	g.holders = append(g.holders, h)
}

// holder is a class of severalTypes; t is the type that add takes.
type holder struct {
	name string
	t    *typ
}

// severalResults calls a function of severalTypes in a loop.
func (g *programGen) severalResults() bool {
	r := g.r
	if len(g.several) == 0 {
		return false
	}
	f := g.several[r.intn(len(g.several))]
	out := g.result()
	v, i := g.fresh("v"), g.fresh("i")
	n := 2 + r.intn(6)
	g.cost += n * g.mult * f.cost
	if r.chance(50) {
		g.line("%s = %s", v, []string{"None", "0"}[r.intn(2)])
	}
	g.line("for %s in range(%d):", i, n)
	g.ind++
	g.many(n, func() {
		g.line("%s = %s(%s, %s)", v, f.name, i, g.value(f.params[1].t, 1))
		if r.chance(40) {
			g.line("if %s is None:", v)
			g.line("    %s", []string{"continue", "break", v + " = " + i, "pass"}[r.intn(4)])
		}
		switch use := g.use(v, f.ret); {
		case r.chance(30):
			g.line("if type(%s) is %s:", v, []string{"int", "float", "str", "bool"}[r.intn(4)])
			g.line("    %s.append(%s)", out, use)
		case g.has(Exceptions):
			g.line("try:")
			g.line("    %s.append(%s)", out, use)
			g.after(out)
		}
		g.line("%s.append(%s)", out, v)
	}, binding{i, tInt, true})
	g.ind--
	g.finish(out)
	return true
}

// holderCalls fills an object whose attributes start as None or empty.
func (g *programGen) holderCalls() bool {
	r := g.r
	if len(g.holders) == 0 {
		return false
	}
	h := g.holders[r.intn(len(g.holders))]
	out := g.result()
	o, i := g.fresh("v"), g.fresh("i")
	n := 1 + r.intn(8)
	g.cost += n * g.mult * 30
	g.line("%s = %s()", o, h.name)
	if r.chance(30) {
		g.line("%s.append(%s.total())", out, o)
	}
	g.line("for %s in range(%d):", i, n)
	g.ind++
	g.many(n, func() {
		t := h.t
		if g.has(MixedItems) && r.chance(30) {
			t = g.plainType()
		}
		g.line("%s.append(%s.add(%s %% %d, %s))", out, o, i, 1+r.intn(4), g.value(t, 1))
		if r.chance(20) {
			g.line("%s.last = None", o)
		}
	}, binding{i, tInt, true})
	g.ind--
	parts := []string{o + ".last", o + ".best", o + ".count", o + ".rows"}
	if r.chance(60) || !g.has(Exceptions) {
		g.line("%s.append((%s))", out, strings.Join(parts[:2+r.intn(3)], ", "))
	} else {
		g.line("try:")
		g.line("    %s.append(%s.total())", out, o)
		g.after(out)
	}
	g.finish(out)
	return true
}

// showLog prints what the statements of the program kept.
func (g *programGen) showLog() {
	x := g.fresh("x")
	g.line("for %s in LOG:", x)
	g.line("    emit(%s)", x)
}
