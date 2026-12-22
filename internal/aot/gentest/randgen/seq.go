package randgen

import (
	"fmt"
	"strings"
)

// SequencesSeed and SequencesN are the seed and the function count of the
// corpus of functions of lists and tuples that go generate writes in
// testdata/gen/randseq.py. Of 150 seeds, this one gives the generated Go
// the most kinds of lines that the rest of the corpus does not have, for
// its size.
const (
	SequencesSeed = 1061146
	SequencesN    = 12
)

// seqType is the type list[elem] or tuple[elem, ...].
type seqType struct {
	list bool
	elem pyType
}

func (t seqType) String() string {
	if t.list {
		return "list[" + t.elem.String() + "]"
	}
	return "tuple[" + t.elem.String() + ", ...]"
}

// valueType is the type of a parameter or of a result: scalar, or seq when
// isSeq.
type valueType struct {
	isSeq  bool
	scalar pyType
	seq    seqType
}

func (t valueType) String() string {
	if t.isSeq {
		return t.seq.String()
	}
	return t.scalar.String()
}

type seqVariable struct {
	name string
	typ  seqType
}

type seqFunction struct {
	name   string
	params []valueType
	ret    valueType
}

// blockStmt is a compound statement of one body and an optional else.
type blockStmt struct {
	header   string
	body     []stmt
	elseBody []stmt
}

func (s *blockStmt) cost() int { return 1 + costOf(s.body) + costOf(s.elseBody) }
func (s *blockStmt) render(b *strings.Builder, indent string) {
	b.WriteString(indent + s.header + ":\n")
	renderBlock(b, s.body, indent+"    ")
	if len(s.elseBody) > 0 {
		b.WriteString(indent + "else:\n")
		renderBlock(b, s.elseBody, indent+"    ")
	}
}

// seqGen generates functions of lists and tuples. Its expressions are those
// of funcGen, whose terminals are also items and lengths (seqTerm).
type seqGen struct {
	*funcGen
	seqs   []seqVariable // in scope
	sfuncs []seqFunction // that a function may call
	serial int
	nested int // of seqTerm in index
	inLoop bool
}

// Sequences returns the source of a module of n functions of lists, tuples
// and scalars made from seed. As in Module, the calls are only of functions
// earlier in the module.
func Sequences(seed uint64, n int) []byte {
	g := newSeqGen(seed)
	var b strings.Builder
	b.WriteString("\"\"\"Seeded random functions of lists and tuples for the AOT differential test (randgen.SequencesSeed, randgen.SequencesN).\"\"\"\n\nimport math\n")
	for i := 0; i < n; i++ {
		g.writeFunction(&b, fmt.Sprintf("rs%03d", i))
	}
	return []byte(b.String())
}

// Program returns the files of a program of three modules made from seed:
// m1 is Module, m2 is Sequences with calls of m1, and app has functions that
// call both modules, m2 and some of its functions imported lazily. The
// caller adds the driver to app.
func Program(seed uint64, n int) map[string][]byte {
	files := make(map[string][]byte)
	scalars := &funcGen{r: newRNG(seed)}
	var b strings.Builder
	b.WriteString("import math\n")
	for i := 0; i < n; i++ {
		scalars.writeFunction(&b, i)
	}
	files["m1.py"] = []byte(b.String())

	g := newSeqGen(seed ^ 0x5bd1e995)
	b.Reset()
	b.WriteString("import math\nimport m1\n")
	g.funcs = importFunctions(g.r, &b, "m1", "m1", scalars.funcs)
	for i := 0; i < n; i++ {
		g.writeFunction(&b, fmt.Sprintf("rs%03d", i))
	}
	files["m2.py"] = []byte(b.String())

	a := newSeqGen(seed ^ 0x1b873593)
	b.Reset()
	b.WriteString("import math\nlazy import m2 as seqs\nimport m1 as k\n")
	a.funcs = importFunctions(a.r, &b, "m1", "k", scalars.funcs)
	for _, f := range g.sfuncs {
		if a.r.chance(30) {
			lazy := ""
			if a.r.chance(50) {
				lazy = "lazy "
			}
			fmt.Fprintf(&b, "%sfrom m2 import %s\n", lazy, f.name)
		} else {
			f.name = "seqs." + f.name
		}
		a.sfuncs = append(a.sfuncs, f)
	}
	for i := 0; i < n; i++ {
		a.writeFunction(&b, fmt.Sprintf("ra%03d", i))
	}
	files["app.py"] = []byte(b.String())
	return files
}

// importFunctions writes the from-imports of some of the functions of the
// module and returns all of them, by their name or as an attribute of the
// module, which the importing module calls attr.
func importFunctions(r *rng, b *strings.Builder, module, attr string, funcs []functionInfo) []functionInfo {
	out := make([]functionInfo, len(funcs))
	for i, f := range funcs {
		out[i] = f
		if r.chance(30) {
			fmt.Fprintf(b, "from %s import %s\n", module, f.name)
		} else {
			out[i].name = attr + "." + f.name
		}
	}
	return out
}

func newSeqGen(seed uint64) *seqGen {
	g := &seqGen{funcGen: &funcGen{r: newRNG(seed)}}
	g.funcGen.seqTerm = g.seqTerm
	return g
}

func (g *seqGen) seqType() seqType {
	return seqType{list: g.r.chance(62), elem: pyType(g.r.intn(3))}
}

func (g *seqGen) writeFunction(b *strings.Builder, name string) {
	r := g.r
	g.name = name
	g.seqs, g.serial, g.nested, g.inLoop = nil, 0, 0, false
	g.params = nil
	g.scope = &scope{protected: map[string]bool{}}
	fn := seqFunction{name: name}
	nparams := 2 + r.intn(2)
	scalarAt := r.intn(nparams)
	var sig strings.Builder
	for i := 0; i < nparams; i++ {
		pname := fmt.Sprintf("p%d", i)
		t := valueType{isSeq: true, seq: g.seqType()}
		if i == scalarAt || i != (scalarAt+1)%nparams && r.chance(35) {
			t = valueType{scalar: pyType(r.intn(3))}
			v := variable{name: pname, typ: t.scalar}
			g.params = append(g.params, v)
			g.scope.add(v)
		} else {
			g.seqs = append(g.seqs, seqVariable{pname, t.seq})
		}
		fn.params = append(fn.params, t)
		if i > 0 {
			sig.WriteString(", ")
		}
		fmt.Fprintf(&sig, "%s: %s", pname, t)
	}
	g.anchor = g.params[0]
	g.scope.protected[g.anchor.name] = true
	fn.ret = valueType{scalar: pyType(r.intn(3))}
	if r.chance(30) {
		fn.ret = valueType{isSeq: true, seq: g.seqs[r.intn(len(g.seqs))].typ}
	}
	g.ret = fn.ret.scalar

	var stmts []stmt
	for i := 0; i < 2; i++ {
		v := variable{name: fmt.Sprintf("v%d", i), typ: pyType(r.intn(3))}
		stmts = append(stmts, simpleStmt{v.name + " = " + g.expr(v.typ, 1)})
		g.scope.add(v)
	}
	stmts = append(stmts, g.stmts(3+r.intn(5), 0)...)
	stmts = append(stmts, g.returnStmt(fn.ret))

	fmt.Fprintf(b, "\n\ndef %s(%s) -> %s:\n", name, sig.String(), fn.ret)
	renderBlock(b, stmts, "    ")
	g.sfuncs = append(g.sfuncs, fn)
}

func (g *seqGen) returnStmt(t valueType) stmt {
	if t.isSeq {
		return simpleStmt{"return " + g.seqExpr(t.seq)}
	}
	return simpleStmt{"return " + g.expr(t.scalar, 2)}
}

// seqTerm returns an item or a length for a terminal of type t, or "".
func (g *seqGen) seqTerm(t pyType) string {
	if len(g.seqs) == 0 || g.nested > 1 || !g.r.chance(35) {
		return ""
	}
	if t == typeInt && g.r.chance(35) {
		return "len(" + g.seqs[g.r.intn(len(g.seqs))].name + ")"
	}
	var of []seqVariable
	for _, s := range g.seqs {
		if s.typ.elem == t {
			of = append(of, s)
		}
	}
	if len(of) == 0 {
		return ""
	}
	return g.item(of[g.r.intn(len(of))])
}

// item is xs[i], where i is in the range of a list that is not empty in
// most cases.
func (g *seqGen) item(s seqVariable) string {
	g.nested++
	defer func() { g.nested-- }()
	switch x := g.r.intn(100); {
	case x < 55:
		return s.name + "[" + g.terminal(typeInt) + " % len(" + s.name + ")]"
	case x < 85:
		return fmt.Sprintf("%s[%d]", s.name, g.r.intn(5)-2)
	}
	return s.name + "[" + g.terminal(typeInt) + "]"
}

// seqExpr returns a list or a tuple of type t: a variable, a display or
// the result of a call.
func (g *seqGen) seqExpr(t seqType) string {
	if g.r.chance(50) {
		var same []string
		for _, s := range g.seqs {
			if s.typ == t {
				same = append(same, s.name)
			}
		}
		if len(same) > 0 {
			return same[g.r.intn(len(same))]
		}
	}
	if g.r.chance(40) {
		if call := g.seqCall(func(r valueType) bool { return r.isSeq && r.seq == t }); call != "" {
			return call
		}
	}
	items := make([]string, 1+g.r.intn(4))
	for i := range items {
		items[i] = g.expr(t.elem, 1)
	}
	// The compiler folds a display of constants to a constant tuple, which
	// the picker rejects: the first item is a variable or an operation.
	if v := g.scope.ofType(t.elem); len(v) > 0 {
		items[0] = v[g.r.intn(len(v))].name
	} else {
		items[0] = t.elem.String() + "(" + g.anchor.name + ")"
		if t.elem == typeInt {
			items[0] = "len(" + g.seqs[0].name + ")"
		}
	}
	if t.list {
		return "[" + strings.Join(items, ", ") + "]"
	}
	if len(items) == 1 {
		return "(" + items[0] + ",)"
	}
	return "(" + strings.Join(items, ", ") + ")"
}

// seqCall returns a call of a function whose result ok accepts, or "". A
// loop has none: calls whose functions loop would multiply.
func (g *seqGen) seqCall(ok func(valueType) bool) string {
	if g.inLoop {
		return ""
	}
	var of []seqFunction
	for _, f := range g.sfuncs {
		if ok(f.ret) {
			of = append(of, f)
		}
	}
	if len(of) == 0 {
		return ""
	}
	f := of[g.r.intn(len(of))]
	args := make([]string, len(f.params))
	for i, p := range f.params {
		if p.isSeq {
			var same []string
			for _, s := range g.seqs {
				if s.typ == p.seq {
					same = append(same, s.name)
				}
			}
			if len(same) == 0 {
				return ""
			}
			args[i] = same[g.r.intn(len(same))]
		} else {
			args[i] = g.expr(p.scalar, 1)
		}
	}
	return f.name + "(" + strings.Join(args, ", ") + ")"
}

// assign assigns to v. In a loop, an int stays small enough that no loop
// makes it grow without bound.
func (g *seqGen) assign(v variable) stmt {
	r := g.r
	var e string
	switch x := r.intn(100); {
	case x < 14:
		e = "(" + g.expr(v.typ, 1) + " if " + g.expr(typeBool, 1) + " else " + g.expr(v.typ, 1) + ")"
	case x < 24:
		e = "(" + g.expr(v.typ, 1) + " " + []string{"and", "or"}[r.intn(2)] + " " + g.expr(v.typ, 1) + ")"
	case x < 40 && v.typ == typeInt:
		op := []string{"&", "|", "^", "<<", ">>"}[r.intn(5)]
		right := g.expr(typeInt, 1)
		if op == "<<" || op == ">>" {
			right = "(" + right + " % 40)"
		}
		e = "(" + g.expr(typeInt, 1) + " " + op + " " + right + ")"
	case x < 46 && v.typ == typeInt:
		e = "(~" + g.expr(typeInt, 1) + ")"
	case x < 60 && v.typ == typeBool:
		ops := []string{"<", "<=", "==", "!=", ">", ">="}
		e = "(" + g.expr(g.numericType(), 1) + " " + ops[r.intn(6)] + " " + g.expr(g.numericType(), 1) + " " + ops[r.intn(6)] + " " + g.expr(g.numericType(), 1) + ")"
	case x < 70 && v.typ == typeBool:
		e = "(not " + g.expr(g.numericType(), 1) + ")"
	case x < 74 && v.typ == typeBool:
		e = "(" + g.expr(typeBool, 1) + " " + []string{"&", "|", "^"}[r.intn(3)] + " " + g.expr(typeBool, 1) + ")"
	case x < 90:
		if e = g.seqCall(func(t valueType) bool { return !t.isSeq && t.scalar == v.typ }); e != "" {
			break
		}
		fallthrough
	default:
		if v.typ != typeBool && r.chance(35) {
			op := []string{"+", "-", "*"}[r.intn(3)]
			if g.inLoop && v.typ == typeInt {
				op = []string{"+", "-"}[r.intn(2)]
			}
			return simpleStmt{v.name + " " + op + "= " + g.expr(v.typ, 1)}
		}
		e = g.expr(v.typ, 2)
	}
	if g.inLoop && v.typ == typeInt {
		e += " % 1000000007"
	}
	return simpleStmt{v.name + " = " + e}
}

func (g *seqGen) stmts(budget, depth int) []stmt {
	var out []stmt
	for budget > 0 {
		s := g.stmt(budget, depth)
		out = append(out, s)
		budget -= s.cost()
	}
	return out
}

func (g *seqGen) newName(prefix string) string {
	g.serial++
	return fmt.Sprintf("%s%d", prefix, g.serial)
}

func (g *seqGen) stmt(budget, depth int) stmt {
	r := g.r
	compound := budget >= 2 && depth < 3
	switch x := r.intn(100); {
	case x < 16:
		// xs[i] = e
		var lists []seqVariable
		for _, s := range g.seqs {
			if s.typ.list {
				lists = append(lists, s)
			}
		}
		if len(lists) == 0 {
			break
		}
		s := lists[r.intn(len(lists))]
		op := "="
		if s.typ.elem != typeBool && r.chance(30) {
			op = []string{"+=", "-="}[r.intn(2)]
		}
		e := g.expr(s.typ.elem, 1)
		if g.inLoop && s.typ.elem == typeInt && op == "=" {
			e += " % 1000000007"
		}
		return simpleStmt{g.item(s) + " " + op + " " + e}
	case x < 42 && compound && depth < 2:
		return g.loop(budget, depth)
	case x < 50 && depth == 0:
		// A new list or tuple, or an alias of one.
		s := seqVariable{g.newName("s"), g.seqType()}
		st := simpleStmt{s.name + " = " + g.seqExpr(s.typ)}
		g.seqs = append(g.seqs, s)
		return st
	case x < 55:
		// A list or tuple variable, not a parameter, bound again.
		s := g.seqs[r.intn(len(g.seqs))]
		return simpleStmt{s.name + " = " + g.seqExpr(s.typ)}
	case x < 64:
		// a, b = xs
		s := g.seqs[r.intn(len(g.seqs))]
		names := make([]string, 2+r.intn(2))
		for i := range names {
			names[i] = g.newName("u")
		}
		unpack := simpleStmt{strings.Join(names, ", ") + " = " + s.name}
		if depth == 0 && r.chance(25) {
			for _, n := range names {
				g.scope.add(variable{n, s.typ.elem})
			}
			return unpack
		}
		vars := g.scope.assignable()
		use := simpleStmt{"pass"}
		for _, v := range vars {
			if v.typ == s.typ.elem {
				use = simpleStmt{v.name + " = " + names[r.intn(len(names))]}
			}
		}
		return &blockStmt{header: fmt.Sprintf("if len(%s) == %d", s.name, len(names)), body: []stmt{unpack, use}}
	case x < 78 && compound:
		n := len(g.seqs)
		st := &blockStmt{header: "if " + g.expr(typeBool, 2), body: g.stmts(1+r.intn(min(3, budget-1)), depth+1)}
		if r.chance(45) {
			st.elseBody = g.stmts(1+r.intn(2), depth+1)
		}
		g.seqs = g.seqs[:n]
		return st
	case x < 82 && g.inLoop:
		return &blockStmt{header: "if " + g.expr(typeBool, 1), body: []stmt{simpleStmt{[]string{"break", "continue"}[r.intn(2)]}}}
	}
	vars := g.scope.assignable()
	if len(vars) == 0 {
		return simpleStmt{"pass"}
	}
	return g.assign(vars[r.intn(len(vars))])
}

// loop returns a loop over a list or a tuple, over its indexes, or over a
// range with a step. Its variable is in scope in the body only: it may be
// unbound after the loop, and one function in ten reads it there.
func (g *seqGen) loop(budget, depth int) stmt {
	r := g.r
	s := g.seqs[r.intn(len(g.seqs))]
	v := variable{name: g.newName("i"), typ: typeInt}
	var header string
	switch x := r.intn(100); {
	case x < 50:
		v = variable{name: g.newName("x"), typ: s.typ.elem}
		header = "for " + v.name + " in " + s.name
	case x < 80:
		header = "for " + v.name + " in range(len(" + s.name + "))"
	case x < 90:
		header = fmt.Sprintf("for %s in range(%d, %d, %d)", v.name, r.intn(9)-4, r.intn(9)-4, []int{1, 2, 3, -1, -2}[r.intn(5)])
	default:
		header = "for " + v.name + " in range(" + g.terminal(typeInt) + " % 5)"
	}
	was := g.inLoop
	g.inLoop = true
	g.scope.add(v)
	body := g.stmts(1+r.intn(min(4, budget-1)), depth+1)
	g.scope.drop(v.name)
	g.inLoop = was
	st := &blockStmt{header: header, body: body}
	if r.chance(12) {
		st.elseBody = g.stmts(1, depth+1)
	}
	if r.chance(10) {
		g.scope.add(v)
	}
	return st
}
