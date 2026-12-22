package randgen

import (
	"fmt"
	"strings"
)

// idiom writes a few statements that belong together as people write them:
// loops over literal lists of tuples, counting and grouping in a dict, methods
// called in a loop, closures that share a variable, try and finally inside a
// loop, formatted containers. It reports whether it wrote something.
func (g *programGen) idiom(depth int) bool {
	if depth >= 3 || g.loops >= 3 || g.mult > 200 {
		return false
	}
	g.cost += 10 * g.mult
	for range 8 {
		var wrote bool
		switch g.r.intn(36) {
		default:
			wrote = g.combined(depth)
		case 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35:
			wrote = g.varied()
		case 0, 1:
			wrote = g.tupleLoop(depth)
		case 2:
			wrote = g.zipLoop(depth)
		case 3, 4:
			wrote = g.dictIdiom(depth)
		case 5:
			wrote = g.setIdiom()
		case 6, 7:
			wrote = g.comprehension()
		case 8:
			wrote = g.sharedCell()
		case 9, 10:
			wrote = g.finallyLoop(depth)
		case 11:
			wrote = g.methodLoop(depth)
		case 12:
			wrote = g.formatted()
		}
		if wrote {
			return true
		}
	}
	return false
}

// bind runs f while the variables are in scope.
func (g *programGen) bind(f func(), vars ...binding) {
	n := len(g.vars)
	g.vars = append(g.vars, vars...)
	f()
	g.vars = g.vars[:min(n, len(g.vars))]
}

// many runs f, which makes code that runs up to n times in a call without
// being the block of a loop: no recursion there.
func (g *programGen) many(n int, f func(), vars ...binding) {
	mult := g.mult
	g.mult *= n
	g.loops++
	g.bind(f, vars...)
	g.loops--
	g.mult = mult
}

// each writes the body of a loop that runs at most n times: first, and then
// some statements that see the variables.
func (g *programGen) each(n, depth int, first func(), vars ...binding) {
	g.bind(func() {
		g.inLoop(n, func() {
			if first != nil {
				first()
			}
			if first == nil || g.r.chance(50) {
				g.block(1+g.r.intn(2), depth+1)
			}
		})
	}, vars...)
	if g.r.chance(10) {
		g.line("else:")
		g.nested(1, depth+1)
	}
}

// define writes name = e, where e is an expression of type t, and brings name
// into scope.
func (g *programGen) define(name string, t *typ, e string) {
	g.line("%s = %s", name, e)
	g.vars = append(g.vars, binding{name, t, false})
}

// number returns int or float.
func (g *programGen) number() *typ {
	return []*typ{tInt, tInt, tFloat}[g.r.intn(3)]
}

// value returns an expression of type t of depth d that does not grow.
func (g *programGen) value(t *typ, d int) string {
	return g.wrapped(t, g.expr(t, d))
}

// add writes a sum into a new variable: total += e.
func (g *programGen) add(total string, t *typ, e string) {
	if t.k == kInt {
		g.line("%s = (%s + %s) %% %s", total, total, e, g.modulus())
	} else {
		g.line("%s += %s", total, e)
	}
}

// tupleLoop writes a loop over a list of tuples, in the loop or before it.
func (g *programGen) tupleLoop(depth int) bool {
	r := g.r
	t := &typ{k: kTuple}
	var vars []binding
	var names []string
	for range 2 + r.intn(3) {
		e := g.randType(2)
		t.elems = append(t.elems, e)
		name := g.fresh("i")
		names = append(names, name)
		vars = append(vars, binding{name, e, r.chance(70)})
	}
	var rows []string
	n := 2 + r.intn(5)
	for range n {
		var row []string
		for _, e := range t.elems {
			if r.chance(70) {
				row = append(row, g.constant(e))
			} else {
				row = append(row, g.value(e, 1))
			}
		}
		rows = append(rows, "("+strings.Join(row, ", ")+")")
	}
	list := "[" + strings.Join(rows, ", ") + "]"
	if r.chance(25) {
		list = "(" + strings.Join(rows, ", ") + ")"
	} else if r.chance(50) {
		name := g.fresh("v")
		g.define(name, &typ{k: kList, elem: t}, list)
		list = name
		n = 20 // it may grow in the loop
	}
	target := strings.Join(names, ", ")
	switch r.intn(4) {
	case 0:
		index := g.fresh("i")
		target = index + ", (" + target + ")"
		list = "enumerate(" + list + []string{"", ", 1"}[r.intn(2)] + ")"
		vars = append(vars, binding{index, tInt, true})
	case 1:
		target = names[0] + ", *" + g.fresh("i")
		vars = vars[:1]
	}
	g.line("for %s in %s:", target, list)
	g.each(n, depth, nil, vars...)
	return true
}

// zipLoop writes a loop over two lists, or over one from its end.
func (g *programGen) zipLoop(depth int) bool {
	a, b := g.varOf(kList), g.varOf(kList)
	if a == nil {
		return false
	}
	x, y := g.fresh("i"), g.fresh("i")
	if g.r.chance(30) {
		g.line("for %s in reversed(%s):", x, a.name)
		g.each(20, depth, nil, binding{x, a.t.elem, true})
		return true
	}
	second, t := b.name, b.t.elem
	if g.r.chance(30) {
		second, t = fmt.Sprintf("range(%d)", g.r.intn(9)), tInt
	}
	g.line("for %s, %s in zip(%s, %s):", x, y, a.name, second)
	g.each(20, depth, nil, binding{x, a.t.elem, true}, binding{y, t, true})
	return true
}

// dictIdiom counts, groups or sums into a dict, and reads it.
func (g *programGen) dictIdiom(depth int) bool {
	if !g.has(Dicts) {
		return false
	}
	r := g.r
	key := g.keyType()
	d, i := g.fresh("v"), g.fresh("i")
	n := 3 + r.intn(8)
	// The items that are counted.
	source, item := fmt.Sprintf("range(%d)", n), tInt
	if key.k == kStr {
		source, item = "'"+[]string{"a rose is a rose", "to be or not to be", "x"}[r.intn(3)]+"'.split()", tStr
		n = 6
	} else if xs := g.varOf(kList); xs != nil && xs.t.elem.k == kInt {
		source, n = xs.name, 20
	}
	k := i
	if key.k == kInt {
		k = i + " % " + fmt.Sprint(2+r.intn(5))
	} else if r.chance(20) {
		k = i + "[:1]"
	}
	loop := func(elem *typ, first func()) {
		g.vars = append(g.vars, binding{d, &typ{k: kDict, key: key, elem: elem}, true})
		g.line("for %s in %s:", i, source)
		g.each(n, depth, first, binding{i, item, true})
	}
	number := g.number()
	switch r.intn(4) {
	case 0:
		g.line("%s = {}", d)
		loop(tInt, func() { g.line("%s[%s] = %s.get(%s, 0) + 1", d, k, d, k) })
		number = tInt
	case 1:
		g.line("%s = {}", d)
		t := &typ{k: kList, elem: number}
		loop(t, func() {
			if r.chance(60) {
				g.line("%s.setdefault(%s, []).append(%s)", d, k, g.value(number, 1))
				return
			}
			g.line("if %s not in %s:", k, d)
			g.line("    %s[%s] = []", d, k)
			g.line("%s[%s].append(%s)", d, k, g.value(number, 1))
		})
		number = nil
	case 2:
		g.line("%s = {}", d)
		loop(number, func() {
			g.line("if %s in %s:", k, d)
			g.ind++
			if number.k == kInt {
				g.line("%s[%s] = (%s[%s] + %s) %% %s", d, k, d, k, g.expr(tInt, 1), g.modulus())
			} else {
				g.line("%s[%s] += %s", d, k, g.expr(tFloat, 1))
			}
			g.ind--
			g.line("else:")
			g.line("    %s[%s] = %s", d, k, g.value(number, 1))
		})
	case 3:
		var parts []string
		for range r.intn(5) {
			parts = append(parts, g.value(key, 1)+": "+g.value(number, 1))
		}
		if len(parts) != 0 && r.chance(30) {
			parts = append(parts, "**{"+g.constant(key)+": "+g.constant(number)+"}")
		}
		g.line("%s = {%s}", d, strings.Join(parts, ", "))
		g.vars = append(g.vars, binding{d, &typ{k: kDict, key: key, elem: number}, true})
		switch r.intn(4) {
		case 0:
			g.line("%s.update({%s: %s})", d, g.constant(key), g.value(number, 1))
		case 1:
			g.line("%s |= {%s: %s}", d, g.constant(key), g.value(number, 1))
		case 2:
			g.line("%s = %s.copy()", d, d)
		}
	}
	// What is read of it.
	x, y := g.fresh("i"), g.fresh("i")
	switch v := g.fresh("v"); r.intn(6) {
	case 0:
		if number != nil {
			g.define(v, number, g.constant(number))
			g.line("for %s in %s.values():", x, d)
			g.each(12, depth, func() { g.add(v, number, x) }, binding{x, number, true})
		}
	case 1:
		g.define(v, &typ{k: kList, elem: key}, []string{"list(", "sorted("}[r.intn(2)]+d+[]string{"", ".keys()"}[r.intn(2)]+")")
	case 2:
		if number != nil {
			g.define(v, &typ{k: kList, elem: &typ{k: kTuple, elems: []*typ{key, number}}},
				fmt.Sprintf("sorted(%s.items(), key=lambda %s: (%s[1] < 3, %s[0]))", d, x, x, x))
		}
	case 3:
		if number != nil {
			g.define(v, key, fmt.Sprintf("max(%s, key=%s.get, default=%s)", d, d, g.constant(key)))
		}
	case 4:
		if number != nil {
			g.define(v, &typ{k: kDict, key: key, elem: number}, fmt.Sprintf("{%s: %s for %s, %s in %s.items() if %s}", x, y, x, y, d, y))
		}
	case 5:
		g.line("while %s:", d)
		// Nothing else: what adds an item would make it endless.
		g.line("    %s, %s = %s.popitem()", x, y, d)
	}
	return true
}

// setIdiom writes the operations of two sets; a set is read in sorted order.
func (g *programGen) setIdiom() bool {
	if !g.has(Dicts) {
		return false
	}
	r := g.r
	t := &typ{k: kSet, elem: g.keyType()}
	if g.has(WrongTypes) {
		t.elem = tInt // an object in the place of a str has another hash in each run
	}
	a, b, v := g.fresh("v"), g.fresh("v"), g.fresh("v")
	display := func() string {
		var parts []string
		for range 1 + r.intn(5) {
			parts = append(parts, g.value(t.elem, 1))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	g.define(a, t, display())
	g.define(b, t, []string{"set()", display()}[r.intn(2)])
	i := g.fresh("i")
	g.line("for %s in (%s, %s):", i, g.value(t.elem, 1), g.value(t.elem, 1))
	g.ind++
	g.line("if %s in %s:", i, a)
	g.line("    %s.discard(%s)", a, i)
	g.line("else:")
	g.line("    %s.add(%s)", b, i)
	g.ind--
	if r.chance(50) {
		g.define(v, &typ{k: kList, elem: t.elem}, fmt.Sprintf("sorted(%s %s %s)", a, []string{"|", "&", "-", "^"}[r.intn(4)], b))
	} else {
		g.define(v, tBool, fmt.Sprintf("%s %s %s", a, []string{"<=", "==", "<", "!="}[r.intn(4)], b))
	}
	return true
}

// comprehension writes a comprehension of a form that listOp and dictOp do not
// have: two loops, unpacked items, one inside another, a set, a generator
// expression that a function reads.
func (g *programGen) comprehension() bool {
	if !g.has(Comprehensions) {
		return false
	}
	r := g.r
	t := g.number()
	v, x, y := g.fresh("v"), g.fresh("i"), g.fresh("i")
	list := &typ{k: kList, elem: t}
	e := ""
	// in returns an expression that sees the variables of the comprehension.
	in := func(t *typ, d int, vars ...binding) string {
		out := ""
		g.many(20, func() { out = g.value(t, d) }, vars...)
		return out
	}
	xi, yi := binding{x, tInt, true}, binding{y, tInt, true}
	switch r.intn(7) {
	case 0:
		e = fmt.Sprintf("[%s for %s in range(%d) for %s in range(%s)]", in(t, 2, xi, yi), x, 1+r.intn(4), y, []string{x, "3"}[r.intn(2)])
	case 1:
		e = fmt.Sprintf("[%s for %s, %s in [(%s, %s), (%s, %s)] if %s]", in(t, 2, xi, binding{y, t, true}), x, y,
			g.constant(tInt), g.constant(t), g.constant(tInt), g.constant(t), in(tBool, 1, xi))
	case 2:
		e = fmt.Sprintf("[[%s for %s in range(%d)] for %s in range(%d)]", in(t, 1, xi, yi), x, r.intn(4), y, r.intn(4))
		list = &typ{k: kList, elem: list}
	case 3:
		e = fmt.Sprintf("sorted({%s for %s in range(%d)})", in(tInt, 2, xi), x, r.intn(8))
		list.elem = tInt
	case 4:
		if !g.has(Generators) {
			return false
		}
		f := []string{"any", "all"}[r.intn(2)]
		e = fmt.Sprintf("%s(%s for %s in range(%d))", f, in(tBool, 2, xi), x, r.intn(8))
		list = tBool
	case 5:
		if !g.has(Generators) {
			return false
		}
		f := []string{"min", "max"}[r.intn(2)]
		e = fmt.Sprintf("%s((%s for %s in range(%d) if %s), default=%s)", f, in(t, 2, xi), x, r.intn(8), in(tBool, 1, xi), g.constant(t))
		list = t
	case 6:
		xs := g.varOf(kList)
		if xs == nil {
			return false
		}
		e = fmt.Sprintf("[%s for %s, %s in enumerate(%s) if %s]", in(t, 1, xi, binding{y, xs.t.elem, true}), x, y, xs.name, in(tBool, 1, xi))
	}
	g.define(v, list, e)
	return true
}

// sharedCell writes a function that makes closures of one variable, and calls
// them, or a list of closures that a loop makes.
func (g *programGen) sharedCell() bool {
	if !g.has(Closures) {
		return false
	}
	r := g.r
	t := g.number()
	mk, n, q, total := g.fresh("h"), g.fresh("q"), g.fresh("q"), g.fresh("v")
	if r.chance(35) {
		// Closures of a loop: the variable as it is at the end, or a default.
		fs, i := g.fresh("fs"), g.fresh("i")
		held := []string{"", ", " + i + "=" + i}[r.intn(2)]
		g.line("%s = []", fs)
		g.line("for %s in range(%d):", i, 1+r.intn(4))
		body := ""
		g.many(4, func() { body = g.value(t, 1) }, binding{q, tInt, true}, binding{i, tInt, true})
		g.line("    %s.append(lambda %s%s: %s)", fs, q, held, body)
		g.define(total, &typ{k: kList, elem: t}, fmt.Sprintf("[%s(%s) for %s in %s]", mk, g.value(tInt, 1), mk, fs))
		return true
	}
	g.line("def %s(%s):", mk, n)
	g.ind++
	g.line("def step(%s):", q)
	g.ind++
	g.line("nonlocal %s", n)
	g.many(6, func() {
		if r.chance(40) {
			g.line("if %s:", g.expr(tBool, 1))
			g.line("    return %s", n)
		}
		g.add(n, t, g.expr(t, 1))
	}, binding{q, tInt, true}, binding{n, t, true})
	g.line("return %s", n)
	g.ind--
	g.line("return step, lambda: %s", n)
	g.ind--
	a, b := g.fresh("h"), g.fresh("h")
	g.line("%s, %s = %s(%s)", a, b, mk, g.value(t, 1))
	i := g.fresh("i")
	g.line("for %s in range(%d):", i, 1+r.intn(6))
	g.many(6, func() {
		g.ind++
		g.line("%s(%s)", a, g.value(tInt, 1))
		g.ind--
	}, binding{i, tInt, true})
	g.define(total, t, b+"()")
	return true
}

// finallyLoop writes a loop whose body leaves a try statement in every way.
func (g *programGen) finallyLoop(depth int) bool {
	if !g.has(Exceptions) || depth >= 2 {
		return false
	}
	r := g.r
	count, i := g.fresh("v"), g.fresh("i")
	n := 2 + r.intn(7)
	g.define(count, tInt, "0")
	g.vars[len(g.vars)-1].fixed = true
	if r.chance(70) {
		g.line("for %s in range(%d):", i, n)
	} else {
		g.line("%s = -1", i)
		g.line("while (%s := %s + 1) < %d:", i, i, n)
	}
	leave := func() {
		ways := []string{"continue", "break", "raise Boom(" + i + ")", "raise ValueError(" + i + ")"}
		if g.fn != nil && !g.fn.generator {
			ways = append(ways, "return "+g.expr(g.fn.ret, 1))
		}
		way := ways[r.intn(len(ways))]
		g.line("if %s:", g.expr(tBool, 2))
		g.line("    %s", way)
	}
	g.bind(func() {
		g.inLoop(n, func() {
			g.line("try:")
			g.ind++
			leave()
			g.block(1, depth+2)
			if r.chance(50) {
				leave()
			}
			g.ind--
			caught := r.chance(60)
			if caught {
				g.line("except %s:", []string{"Boom", "ValueError", "(Boom, ValueError)", "ArithmeticError"}[r.intn(4)])
				g.ind++
				switch r.intn(4) {
				case 0:
					g.line("raise")
				case 1:
					leave()
				default:
					g.line("%s += 10", count)
				}
				g.ind--
			}
			if !caught || r.chance(70) {
				g.line("finally:")
				g.ind++
				g.line("%s += 1", count)
				if r.chance(40) {
					g.block(1, depth+2)
				}
				g.ind--
			}
		})
	}, binding{i, tInt, true})
	return true
}

// methodLoop calls a method of one object, or of objects of several classes,
// in a loop.
func (g *programGen) methodLoop(depth int) bool {
	r := g.r
	if g.self != nil || len(g.classes) == 0 {
		return false
	}
	c := g.classes[r.intn(len(g.classes))]
	var m *function
	for _, f := range c.allMethods() {
		if 8*g.mult*(f.cost+1) < g.limit-g.cost {
			m = f
		}
	}
	if m == nil {
		return false
	}
	g.cost += 8 * g.mult * m.cost
	t := &typ{k: kObj, cls: c}
	out, o, i := g.fresh("v"), g.fresh("v"), g.fresh("i")
	g.line("%s = []", out)
	call := func(name string) string { // of the method, in the loop
		e := g.callWith(&function{name: name, params: m.params, ret: m.ret}, "", 1)
		g.grew = true
		return g.wrapped(m.ret, e)
	}
	switch r.intn(3) {
	case 0: // objects of several classes
		var parts []string
		for range 2 + r.intn(3) {
			parts = append(parts, g.constant(t))
		}
		g.line("for %s in [%s]:", o, strings.Join(parts, ", "))
		g.each(4, depth, func() { g.line("%s.append(%s)", out, call(o+"."+m.name)) }, binding{o, t, true})
	case 1: // one object
		g.define(o, t, g.constant(t))
		g.line("for %s in range(%d):", i, 1+r.intn(8))
		g.each(8, depth, func() { g.line("%s.append(%s)", out, call(o+"."+m.name)) }, binding{i, tInt, true})
	case 2: // a bound method
		g.define(o, t, g.constant(t))
		f := g.fresh("h")
		g.line("%s = %s.%s", f, o, m.name)
		g.line("for %s in range(%d):", i, 1+r.intn(8))
		g.many(8, func() {
			g.ind++
			g.line("%s.append(%s)", out, call(f))
			g.ind--
		}, binding{i, tInt, true})
	}
	g.vars = append(g.vars, binding{out, &typ{k: kList, elem: m.ret}, true})
	return true
}

// formatted writes an f-string of any variables, containers too.
func (g *programGen) formatted() bool {
	if !g.has(Strings) || len(g.vars) == 0 {
		return false
	}
	r := g.r
	s := "f\""
	for range 1 + r.intn(3) {
		v := g.vars[r.intn(len(g.vars))]
		if v.t.k == kSet && g.has(WrongTypes) {
			continue // its order may be that of addresses
		}
		s += []string{"", "a ", "{{", "}} ", "\\n", "\\u20ac"}[r.intn(6)] + "{" + v.name
		if v.t.k <= kFloat && !g.has(WrongTypes|MixedItems) && r.chance(60) {
			specs := []string{":>8", ":+", ":08.2f", ":,", ":.3e", ":{4 + 5}", "=:^12"}
			if v.t.k == kInt {
				specs = append(specs, ":x", ":#b", ":d", ":_")
			} else {
				specs = append(specs, ":.1%", ":g", ":{7}.{2}f")
			}
			s += specs[r.intn(len(specs))] + "}"
			continue
		}
		s += []string{"", "!r", "!s", "!a", "=", "!r:.12", "!s:>10"}[r.intn(7)] + "}"
	}
	name := g.fresh("v")
	g.define(name, tStr, "("+s+"\")[:200]")
	return true
}
