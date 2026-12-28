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
		switch g.r.intn(56) {
		default:
			wrote = g.combined(depth)
		case 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35:
			wrote = g.varied()
		case 36, 37, 38, 39, 40, 41, 42:
			wrote = g.generatorExpression()
		case 43, 44, 45, 46, 47:
			wrote = g.wideInts()
		case 48, 49, 50:
			wrote = g.dequeIdiom()
		case 51, 52, 53, 54, 55:
			wrote = g.pointIdiom()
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

// The comprehensions of hiddenCell: X and Z are names that functions inside the
// function capture, W is a name of its own, S is something to go over.
var (
	hiding = []string{
		"[1 // X for X in S]", "[1 // X for X in S]", "[X for X in S]", "[X + i for X in S]", "[6 // X + s for X in S]", "[X * 0.5 for X in S]", "{1 // X for X in S}", "{X: 6 // X for X in S}", "{X: X for X in S}", "{i: X for X in S}",
		"[X for X in S if 1 // X]", "[X for X in S if X > 0]", "[i for X in S if X]", "[1 // X for X in S if X != 5 if i >= 0]", "{X for X in S if other(X)}",
		"[1 // X for X in S for W in (1, 2)]", "[1 // X for W in (1, 2) for X in (W, W - 1)]", "[W // X for X in S for W in range(X)]", "[X // Z for X in S for Z in (1, 0)]", "[X + Z for X in S for Z in (X, 1)]", "[(X, Z) for Z, X in ((1, 2), (3, 4))]", "[1 // X for W, X in ((1, 1), (2, 0))]",
		"[[1 // X for X in (W, W - 1)] for W in S]", "[[X // W for W in (1, 2)] for X in S]", "[[1 // X for X in (X, X - 1)] for X in S]", "[{X: 1 // Z for Z in (2, X)} for X in S]", "[[X for X in (1, 2)] + [X] for X in S]", "[sum([X for X in (1, W)]) for W in S]",
		"[(lambda: X) for X in S]", "[(lambda: 1 // X)() for X in S]", "[(lambda W: X + W)(1) for X in S]", "[(lambda: X + Z)() for X in S]", "[(lambda X=X: 1 // X)() for X in S]", "[(X, lambda: X)[0] for X in S if (lambda: X)()]",
		"[(W := 1 // X) for X in S]", "[(W := X) for X in S if X]", "[(Z := X) for X in S]", "[(Z := 1 // X) + Z for X in S]", "[(X := W) for W in S]", "[(X := 1 // W) for W in S if W != 7]",
		"[other(X) for X in S]", "[other(1 // X) for X in S]", "[look(X) for X in S]", "[(X, look(1)) for X in S]", "[change('X', X) for X in S]", "[(change('X', 8), X) for X in S]", "[(change('Z', X), Z) for X in S]", "[(X, get()) for X in S]", "[get() for X in S]", "[1 // X + get() for X in S]", "[(put(X), X)[1] for X in S]",
		"list(1 // X for X in S)", "sum(1 // X for X in S)", "sum([1 // X for X in S])", "[X for X in S][-1]", "max([X for X in S] + [0])", "[*[X for X in S], X]", "[X] + [1 // X for X in S] + [X]", "([1 // X for X in S], X, get())", "[X for X in S] if X else [1 // X for X in S]",
	}
	overs = []string{"(1, 0)", "(1, 0)", "(2, 1)", "[3, 2, 1]", "[1, 2, 0]", "range(1, 4)", "range(3)", "range(2, -1, -1)", "()", "(1, 'a')", "(1.5, 2)", "(2, None)", "(X, X - 1)", "range(X % 9)", "[X, Z]", "it", "it", "it", "(other(1), 0)", "[X for X in it]", "{1: 2, 0: 3}"}
	// Statements around the comprehension.
	around = []string{"out.append(X)", "out.append((X, Z))", "out.append(get())", "X += 1", "X = X + i", "X = i", "Z = X", "X, Z = Z, X", "s += X", "s = s + i * 2", "put(i + 3)", "put(X + 1)", "out.append(other(X))", "other(X)", "look(0)", "change('X', 9)", "change('Z', i)",
		"for X in (4, 5): s += X", "X = 0.5", "X = 3", "if X == 2: X = 6", "del X; X = 7"}
)

// hiddenCell writes a function with comprehensions whose variables have the
// names of variables that functions inside it capture: such a name has a cell
// in the function, and another variable in the comprehension. It calls the
// function with arguments of some types.
func (g *programGen) hiddenCell() {
	r := g.r
	f, x, z, w := g.fresh("hidden"), g.fresh("x"), g.fresh("z"), g.fresh("w")
	over := func() string { return overs[r.intn(len(overs))] }
	pick := func(of []string) string {
		for {
			s := of[r.intn(len(of))]
			if g.has(Frames) || !strings.Contains(s, "look(") && !strings.Contains(s, "change(") {
				return s
			}
		}
	}
	write := func(s string) {
		var b strings.Builder
		for i := 0; i < len(s); i++ {
			// Single capitals that no other letter follows or comes before.
			letter := func(j int) bool {
				return j >= 0 && j < len(s) && (s[j] == '_' || s[j]|32 >= 'a' && s[j]|32 <= 'z')
			}
			if letter(i-1) || letter(i+1) {
				b.WriteByte(s[i])
				continue
			}
			switch s[i] {
			case 'X':
				b.WriteString(x)
			case 'Z':
				b.WriteString(z)
			case 'W':
				b.WriteString(w)
			default:
				b.WriteByte(s[i])
			}
		}
		g.line("%s", b.String())
	}
	comprehension := func() string {
		return strings.ReplaceAll(pick(hiding), "in S", "in "+over())
	}
	hint := func(t string) string {
		if r.chance(50) {
			return ": " + t
		}
		return ""
	}
	// Where the captured names come from: parameters, variables of the
	// function, or a function around it.
	kind := r.intn(4)
	call := f
	switch kind {
	case 0, 1:
		write(fmt.Sprintf("def %s(X%s, n%s, it):", f, hint("int"), hint("int")))
		g.ind++
		write("Z = 1")
	case 2:
		write(fmt.Sprintf("def %s(a%s, n%s, it):", f, hint("int"), hint("int")))
		g.ind++
		write("X = a")
		write("Z = a + 1")
	case 3:
		write(fmt.Sprintf("def %s(X, Z=1):", f))
		g.ind++
		write("def inner(n, it):")
		g.ind++
		write("nonlocal X, Z")
	}
	switch r.intn(3) {
	case 0:
		write("get = lambda: X")
	case 1:
		write("get = lambda: (X, Z)[0]")
	case 2:
		write("def get():")
		write("    return X")
	}
	if r.chance(70) {
		write("def put(v):")
		write("    nonlocal X")
		write("    X = v")
	} else {
		write("put = lambda v: Z")
	}
	write("out = []")
	write("s = 0")
	write("i = 0")
	some := func(most int) {
		for range r.intn(most + 1) {
			write(pick(around))
		}
	}
	some(2)
	loops := 0
	switch r.intn(5) {
	case 0:
	case 1, 2:
		write("for i in range(n):")
		g.ind++
		loops++
	case 3:
		write("while i < n:")
		g.ind++
		write("i += 1")
		loops++
	case 4:
		write("for i in range(n):")
		g.ind++
		write("for j in (1, 2):")
		g.ind++
		loops += 2
	}
	some(2)
	statement := func() {
		c := comprehension()
		switch r.intn(6) {
		case 0:
			write("y = " + c)
			write("out.append(y)")
		case 1:
			write("y = " + c + ", get()")
			write("out.append(y)")
		case 2:
			write("for y in [" + c + "]:")
			write("    out.append((y, X))")
		case 3:
			write("if " + c + ":")
			write("    s += 1")
		default:
			write("out.append(" + c + ")")
		}
	}
	for range 1 + r.intn(2) {
		if r.chance(75) {
			write("try:")
			g.ind++
			statement()
			g.ind--
			write([]string{"except Exception as e:", "except ZeroDivisionError as e:", "except (ZeroDivisionError, TypeError) as e:"}[r.intn(3)])
			write("    out.append((type(e).__name__, X, get()))")
			if r.chance(20) {
				write("finally:")
				write("    s += 1")
			}
		} else {
			statement()
		}
		some(2)
	}
	g.ind -= loops
	some(1)
	write("return [y() if callable(y) else y for y in out], X, Z, get(), s")
	if kind == 3 {
		g.ind--
		write("return inner, lambda: (X, Z)")
	}
	g.ind--
	for range 2 + r.intn(3) {
		x := []string{"1", "2", "5", "0", "2.5", "True", "3"}[r.intn(7)]
		n := []string{"3", "8", "8", "40"}[r.intn(4)]
		it := []string{"(1, 0)", "[2, 1]", "(3, 2, 1)", "[1, 0.5]", "range(1, 3)", "()", "(1, 'b')"}[r.intn(7)]
		g.guarded(func() {
			if kind == 3 {
				g.line("call, get = %s(%s)", call, x)
				g.line("emit(*call(%s, %s))", n, it)
				g.line("emit(*call(%s, %s), get())", n, it)
				return
			}
			g.line("emit(*%s(%s, %s, %s))", call, x, n, it)
		})
	}
}

// hiddenHelpers writes what the functions of hiddenCell call.
func (g *programGen) hiddenHelpers() {
	g.b.WriteString(`import sys
def other(v):
    return v if v != 4 else "four"
def look(v):
    # What the caller has in its variables now.
    return [(k, y) for k, y in sorted(sys._getframe(1).f_locals.items()) if type(y) in (int, float, bool, str)]
def change(name, value):
    names = sys._getframe(1).f_locals
    if name in names:
        names[name] = value
    return value
`)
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
