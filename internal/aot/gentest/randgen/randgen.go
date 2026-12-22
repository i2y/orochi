// Package randgen turns a seed into a Python module of small numeric
// functions, for the differential tests of package gentest.
package randgen

import (
	"fmt"
	"strings"
)

// The seed and the function count of the corpus that go generate writes in
// testdata/gen/rand.py.
const (
	Seed uint64 = 20261219
	N           = 64
)

// pyType is one of the three annotation types of the grammar.
type pyType uint8

const (
	typeInt pyType = iota
	typeFloat
	typeBool
)

func (t pyType) String() string {
	switch t {
	case typeInt:
		return "int"
	case typeFloat:
		return "float"
	}
	return "bool"
}

// rng is a splitmix64 generator. The corpus does not depend on the
// algorithm of a Go library's random source.
type rng struct {
	state uint64
}

func newRNG(seed uint64) *rng { return &rng{state: seed} }

func (r *rng) next() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (r *rng) intn(n int) int {
	if n <= 0 {
		panic("randgen: intn of a non-positive bound")
	}
	return int(r.next() % uint64(n))
}

func (r *rng) chance(percent int) bool { return r.intn(100) < percent }

type variable struct {
	name string
	typ  pyType
}

type functionInfo struct {
	name   string
	params []pyType
	ret    pyType
}

// scope are the variables that expressions of the function being generated
// may read. protected variables (the counter of a while loop) may be read
// but not assigned.
type scope struct {
	vars      []variable
	protected map[string]bool
}

func (s *scope) ofType(t pyType) []variable {
	var out []variable
	for _, v := range s.vars {
		if v.typ == t {
			out = append(out, v)
		}
	}
	return out
}

func (s *scope) assignable() []variable {
	var out []variable
	for _, v := range s.vars {
		if !s.protected[v.name] {
			out = append(out, v)
		}
	}
	return out
}

func (s *scope) add(v variable) {
	if s.protected == nil {
		s.protected = map[string]bool{}
	}
	s.vars = append(s.vars, v)
}

func (s *scope) drop(name string) {
	for i := len(s.vars) - 1; i >= 0; i-- {
		if s.vars[i].name == name {
			s.vars = append(s.vars[:i], s.vars[i+1:]...)
			return
		}
	}
	delete(s.protected, name)
}

// stmt is a statement tree. cost counts the simple statements plus each
// compound statement's header; it keeps every function to about twelve.
type stmt interface {
	cost() int
	render(b *strings.Builder, indent string)
}

type simpleStmt struct {
	text string
}

func (s simpleStmt) cost() int { return 1 }
func (s simpleStmt) render(b *strings.Builder, indent string) {
	b.WriteString(indent)
	b.WriteString(s.text)
	b.WriteByte('\n')
}

type ifArm struct {
	cond string
	body []stmt
}

type ifStmt struct {
	arms     []ifArm
	elseBody []stmt
	hasElse  bool
}

func (s *ifStmt) cost() int {
	n := 1
	for _, arm := range s.arms {
		n += costOf(arm.body)
	}
	n += costOf(s.elseBody)
	return n
}

func (s *ifStmt) render(b *strings.Builder, indent string) {
	for i, arm := range s.arms {
		keyword := "if"
		if i > 0 {
			keyword = "elif"
		}
		b.WriteString(indent + keyword + " " + arm.cond + ":\n")
		renderBlock(b, arm.body, indent+"    ")
	}
	if s.hasElse {
		b.WriteString(indent + "else:\n")
		renderBlock(b, s.elseBody, indent+"    ")
	}
}

type forStmt struct {
	variable string
	bound    string
	body     []stmt
}

func (s *forStmt) cost() int { return 1 + costOf(s.body) }
func (s *forStmt) render(b *strings.Builder, indent string) {
	fmt.Fprintf(b, "%sfor %s in range(%s):\n", indent, s.variable, s.bound)
	renderBlock(b, s.body, indent+"    ")
}

// whileStmt includes the initialization of its counter. Rendering writes
// both the initialization and the loop, so one whileStmt is two statements
// at its own indentation plus its body.
type whileStmt struct {
	counter string
	limit   int
	body    []stmt
}

func (s *whileStmt) cost() int { return 2 + costOf(s.body) }
func (s *whileStmt) render(b *strings.Builder, indent string) {
	fmt.Fprintf(b, "%s%s = 0\n", indent, s.counter)
	fmt.Fprintf(b, "%swhile %s < %d:\n", indent, s.counter, s.limit)
	renderBlock(b, s.body, indent+"    ")
}

func costOf(stmts []stmt) int {
	n := 0
	for _, s := range stmts {
		n += s.cost()
	}
	return n
}

func renderBlock(b *strings.Builder, stmts []stmt, indent string) {
	for _, s := range stmts {
		s.render(b, indent)
	}
}

type funcGen struct {
	r           *rng
	funcs       []functionInfo
	name        string
	ret         pyType
	params      []variable
	anchor      variable
	floorProbe  string
	scope       *scope
	loopSerial  int
	whileSerial int
	seqTerm     func(t pyType) string // another terminal, or "" (seq.go)
}

// Module returns the source of a module of n functions made from seed.
// Calls are only to functions earlier in the module, so the call graph is
// acyclic.
func Module(seed uint64, n int) []byte {
	r := newRNG(seed)
	g := &funcGen{r: r}
	var b strings.Builder
	b.WriteString("\"\"\"Seeded random numeric functions for the AOT differential test (randgen.Seed, randgen.N).\"\"\"\n\nimport math\n")
	for i := 0; i < n; i++ {
		g.writeFunction(&b, i)
	}
	return []byte(b.String())
}

func (g *funcGen) writeFunction(b *strings.Builder, index int) {
	r := g.r
	name := fmt.Sprintf("rf%03d", index)
	nparams := 1 + r.intn(3)
	params := make([]pyType, nparams)
	vars := make([]variable, nparams)
	for i := range params {
		params[i] = pyType(r.intn(3))
		vars[i] = variable{name: fmt.Sprintf("p%d", i), typ: params[i]}
	}
	g.name = name
	g.ret = pyType(r.intn(3))
	g.params = append([]variable(nil), vars...)
	g.anchor = chooseAnchor(r, g.params, g.ret)
	g.floorProbe = ""
	g.scope = &scope{vars: append([]variable(nil), vars...), protected: map[string]bool{g.anchor.name: true}}
	g.loopSerial = 0
	g.whileSerial = 0

	var sig strings.Builder
	fmt.Fprintf(&sig, "def %s(", name)
	for i, v := range vars {
		if i > 0 {
			sig.WriteString(", ")
		}
		fmt.Fprintf(&sig, "%s: %s", v.name, v.typ)
	}
	fmt.Fprintf(&sig, ") -> %s:\n", g.ret)

	var body strings.Builder
	var stmts []stmt
	var floatParams []variable
	for _, v := range vars {
		if v.typ == typeFloat {
			floatParams = append(floatParams, v)
		}
	}
	nanProbe := len(floatParams) >= 2
	rawMathParam := ""
	rawMathFn := "sin"
	if len(floatParams) > 0 && r.chance(40) {
		// One raw trigonometric call, executed in a local initializer. It is
		// finite for ordinary input but raises ValueError for an infinity, so
		// the math domain stop is part of the corpus without making most calls
		// of the module raise. The generic smaller unguarded share below stays.
		rawMathParam = floatParams[r.intn(len(floatParams))].name
		if r.chance(50) {
			rawMathFn = "cos"
		}
	}
	floorProbe := g.anchor.typ == typeInt && !nanProbe && rawMathParam == ""
	nlocals := 1 + r.intn(2)
	for i := 0; i < nlocals; i++ {
		typ := pyType(r.intn(3))
		if floorProbe && i == 0 {
			typ = typeInt
		} else if (nanProbe || rawMathParam != "") && i == 0 {
			typ = typeFloat
		}
		v := variable{name: fmt.Sprintf("v%d", i), typ: typ}
		var init string
		if floorProbe && i == 0 {
			// Compute Python's floor division before any later operation can
			// stop. The result is protected and recombined with % 2 in the
			// return, so a truncation-instead-of-floor mutation is visible in
			// the result even when a later operation stops.
			init = "(" + g.anchor.name + " // 2)"
			if index%5 == 0 {
				// A small stratified share of the floor probes is also an
				// unguarded division by the input anchor. The zero tuple then
				// exercises ZeroDivisionError and StopZeroDivisor; every other
				// tuple depends on the input instead of raising unconditionally.
				init = "((" + g.anchor.name + " // 2) + (1 % " + g.anchor.name + "))"
			}
		} else if nanProbe && i == 0 {
			// Two distinct float parameters are NaNs in the special tuples of
			// TestRandomDifferential. This arithmetic then has the two-NaN stop.
			init = "(" + floatParams[0].name + " + " + floatParams[1].name + ")"
			if rawMathParam != "" {
				init = "(" + init + " + math." + rawMathFn + "(" + rawMathParam + "))"
			}
		} else if rawMathParam != "" && i == 0 {
			init = "math." + rawMathFn + "(" + rawMathParam + ")"
		} else {
			init = g.expr(v.typ, 1)
		}
		stmts = append(stmts, simpleStmt{fmt.Sprintf("%s = %s", v.name, init)})
		g.scope.add(v)
		if floorProbe && i == 0 {
			g.scope.protected[v.name] = true
			g.floorProbe = v.name
		}
	}
	budget := 2 + r.intn(3)
	if costOf(stmts)+budget+1 > 8 {
		budget = 8 - costOf(stmts) - 1
	}
	if budget > 0 {
		stmts = append(stmts, g.block(budget, 0)...)
	}
	retexpr := g.expr(g.ret, 2)
	if r.chance(78) {
		retexpr = g.dependentReturn()
	}
	stmts = append(stmts, simpleStmt{"return " + retexpr})
	renderBlock(&body, stmts, "    ")

	b.WriteString("\n\n")
	b.WriteString(sig.String())
	b.WriteString(body.String())
	g.funcs = append(g.funcs, functionInfo{name: name, params: params, ret: g.ret})
}

// block returns statements whose cost is at most budget. Compound
// statements nest to depth 2; at that depth their bodies are simple.
func (g *funcGen) block(budget int, depth int) []stmt {
	var out []stmt
	for budget > 0 {
		compound := depth < 2 && budget >= 2 && g.r.chance(42)
		if !compound {
			out = append(out, g.simple())
			budget--
		} else {
			s := g.compound(budget, depth)
			out = append(out, s)
			budget -= s.cost()
		}
		if g.r.chance(18) {
			break
		}
	}
	if len(out) == 0 {
		out = append(out, g.simple())
	}
	return out
}

func (g *funcGen) compound(budget int, depth int) stmt {
	r := g.r
	// Loops do not nest: arithmetic feedback in a doubly nested loop can
	// square a big int often enough to make the interpreted run itself
	// enormous. One loop is bounded and small.
	if depth == 0 {
		if budget >= 4 && r.chance(22) {
			return g.whileLoop(budget, depth)
		}
		if budget >= 2 && r.chance(38) {
			return g.forLoop(budget, depth)
		}
	}
	return g.ifStatement(budget, depth)
}

func (g *funcGen) simple() stmt {
	r := g.r
	targets := g.scope.assignable()
	if len(targets) == 0 {
		return simpleStmt{"pass"}
	}
	v := targets[r.intn(len(targets))]
	if v.typ != typeBool && r.chance(35) {
		var et pyType
		if v.typ == typeInt {
			et = typeInt
			if r.chance(20) {
				et = typeBool
			}
		} else {
			switch r.intn(10) {
			case 0, 1:
				et = typeInt
			case 2:
				et = typeBool
			default:
				et = typeFloat
			}
		}
		return simpleStmt{fmt.Sprintf("%s += %s", v.name, g.expr(et, 2))}
	}
	return simpleStmt{fmt.Sprintf("%s = %s", v.name, g.expr(v.typ, 2))}
}

func (g *funcGen) ifStatement(budget int, depth int) stmt {
	r := g.r
	cond := g.expr(typeBool, 2)
	// Some conditionals are guards that return early. The final return at
	// the end of the function covers every other path.
	if r.chance(18) {
		return &ifStmt{arms: []ifArm{{cond: cond, body: []stmt{simpleStmt{"return " + g.expr(g.ret, 2)}}}}}
	}
	remaining := budget - 1
	bodyCap := 1
	if remaining > 1 {
		bodyCap += r.intn(min(2, remaining))
	}
	body := g.block(bodyCap, depth+1)
	remaining -= costOf(body)
	st := &ifStmt{arms: []ifArm{{cond: cond, body: body}}}
	if remaining > 0 && r.chance(42) {
		elifBody := g.block(1, depth+1)
		st.arms = append(st.arms, ifArm{cond: g.expr(typeBool, 1), body: elifBody})
		remaining -= costOf(elifBody)
	}
	if remaining > 0 && r.chance(72) {
		elseCap := 1
		if remaining > 1 {
			elseCap += r.intn(min(2, remaining))
		}
		st.elseBody = g.block(elseCap, depth+1)
		st.hasElse = true
	}
	return st
}

func (g *funcGen) forLoop(budget int, depth int) stmt {
	r := g.r
	name := fmt.Sprintf("j%d", g.loopSerial)
	g.loopSerial++
	capBody := 1
	if budget > 2 {
		capBody += r.intn(min(2, budget-1))
	}
	v := variable{name: name, typ: typeInt}
	g.scope.add(v)
	body := g.block(capBody, depth+1)
	g.scope.drop(name)
	return &forStmt{variable: name, bound: g.smallRangeBound(), body: body}
}

func (g *funcGen) whileLoop(budget int, depth int) stmt {
	r := g.r
	name := fmt.Sprintf("w%d", g.whileSerial)
	g.whileSerial++
	// The cost is initialization + header + body + the increment. At least
	// one real body statement precedes the increment.
	capBody := 1
	if budget > 4 {
		capBody += r.intn(min(2, budget-3))
	}
	v := variable{name: name, typ: typeInt}
	g.scope.add(v)
	g.scope.protected[name] = true
	body := g.block(capBody, depth+1)
	delete(g.scope.protected, name)
	body = append(body, simpleStmt{name + " += 1"})
	st := &whileStmt{counter: name, limit: 2 + r.intn(3), body: body}
	g.scope.drop(name)
	return st
}

// smallRangeBound is an int expression whose value is from 1 to 4, however
// large or small the operands of abs are.
func (g *funcGen) smallRangeBound() string {
	return "1 + abs(" + g.expr(typeInt, 1) + ") % 3"
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// expr returns an expression of type t. Depth bounds the recursion. Every
// operation of the grammar is typed as the picker's table types it; a few
// math.hypot calls are emitted deliberately, and the picker rejects them.
func (g *funcGen) expr(t pyType, depth int) string {
	if depth <= 0 || g.r.chance(24) {
		return g.terminal(t)
	}
	switch t {
	case typeInt:
		return g.intExpr(depth)
	case typeFloat:
		return g.floatExpr(depth)
	}
	return g.boolExpr(depth)
}

func (g *funcGen) terminal(t pyType) string {
	if g.seqTerm != nil {
		if e := g.seqTerm(t); e != "" {
			return e
		}
	}
	vars := g.scope.ofType(t)
	if len(vars) > 0 && g.r.chance(68) {
		return vars[g.r.intn(len(vars))].name
	}
	switch t {
	case typeInt:
		return g.constInt()
	case typeFloat:
		return g.constFloat()
	}
	if g.r.chance(50) {
		return "True"
	}
	return "False"
}

var intEdges = []string{
	"0", "1", "-1", "(2**31 - 1)", "(2**53 + 1)", "2**62", "(2**63 - 1)", "(-2**63)",
}

func (g *funcGen) constInt() string {
	r := g.r
	if r.chance(46) {
		return intEdges[r.intn(len(intEdges))]
	}
	if r.chance(88) {
		return fmt.Sprintf("%d", r.intn(41)-20)
	}
	v := int64(r.next() & 0x7fffffffffffffff)
	if r.chance(50) {
		v = -v
	}
	return fmt.Sprintf("%d", v)
}

var floatEdges = []string{
	"0.0", "(-0.0)", "1.5", "1e308", "5e-324", "1e-310", "1e309",
}

var floatCommon = []string{
	"0.25", "(-0.5)", "2.0", "(-3.5)", "1e-5", "(-1e5)", "0.1", "100.0", "2.5", "(-7.75)",
}

func (g *funcGen) constFloat() string {
	if g.r.chance(48) {
		return floatEdges[g.r.intn(len(floatEdges))]
	}
	return floatCommon[g.r.intn(len(floatCommon))]
}

func (g *funcGen) intExpr(depth int) string {
	r := g.r
	roll := r.intn(100)
	switch {
	case roll < 34:
		op := []string{"+", "-", "*", "//", "%", "**"}[r.intn(6)]
		left := g.expr(typeInt, depth-1)
		right := g.expr(typeInt, depth-1)
		if op == "//" || op == "%" {
			right = g.intDivisor(depth - 1)
		}
		if op == "**" {
			right = g.smallExponent(depth - 1)
			if r.chance(90) {
				// A nonzero base: zero to a negative exponent is the rare unguarded case.
				left = "(abs(" + left + ") + 1)"
			} else if v := g.riskyVariable(typeInt); v != "" {
				left = v
			}
		}
		return "(" + left + " " + op + " " + right + ")"
	case roll < 44:
		return "(-" + g.expr(typeInt, depth-1) + ")"
	case roll < 58:
		return g.intConversion("int", depth-1)
	case roll < 68:
		if r.chance(50) {
			return "abs(" + g.expr(typeInt, depth-1) + ")"
		}
		fn := "min"
		if r.chance(50) {
			fn = "max"
		}
		return fn + "(" + g.expr(typeInt, depth-1) + ", " + g.expr(typeInt, depth-1) + ")"
	case roll < 79:
		fn := "floor"
		if r.chance(50) {
			fn = "ceil"
		}
		return g.intConversion("math."+fn, depth-1)
	case roll < 92:
		if call := g.callExpr(typeInt, depth); call != "" {
			return call
		}
	}
	return g.terminal(typeInt)
}

func (g *funcGen) floatExpr(depth int) string {
	r := g.r
	roll := r.intn(100)
	switch {
	case roll < 34:
		op := []string{"+", "-", "*", "/", "//", "%", "**"}[r.intn(7)]
		lt, rt := g.numericType(), g.numericType()
		if op != "/" && lt != typeFloat && rt != typeFloat {
			if r.chance(50) {
				lt = typeFloat
			} else {
				rt = typeFloat
			}
		}
		if op != "/" && r.chance(72) {
			lt = typeFloat
		}
		left := g.expr(lt, depth-1)
		right := g.expr(rt, depth-1)
		if op == "/" || op == "//" || op == "%" {
			right = g.floatDivisor(rt, depth-1)
		}
		if op == "**" {
			if r.chance(90) {
				left = positivePowBase(left)
				right = g.smallExponent(depth - 1)
			} else {
				if v := g.riskyVariable(lt); v != "" {
					left = v
				}
				if rt == typeInt {
					right = g.smallExponent(depth - 1)
				}
			}
		}
		return "(" + left + " " + op + " " + right + ")"
	case roll < 43:
		return "(-" + g.expr(typeFloat, depth-1) + ")"
	case roll < 57:
		return "float(" + g.expr(g.numericType(), depth-1) + ")"
	case roll < 68:
		if r.chance(50) {
			return "abs(" + g.expr(typeFloat, depth-1) + ")"
		}
		fn := "min"
		if r.chance(50) {
			fn = "max"
		}
		return fn + "(" + g.expr(typeFloat, depth-1) + ", " + g.expr(typeFloat, depth-1) + ")"
	case roll < 82:
		return g.mathFloat(depth)
	case roll < 93:
		if call := g.callExpr(typeFloat, depth); call != "" {
			return call
		}
	}
	return g.terminal(typeFloat)
}

func (g *funcGen) boolExpr(depth int) string {
	r := g.r
	roll := r.intn(100)
	switch {
	case roll < 52:
		op := []string{"<", "<=", "==", "!=", ">", ">="}[r.intn(6)]
		return "(" + g.expr(g.numericType(), depth-1) + " " + op + " " + g.expr(g.numericType(), depth-1) + ")"
	case roll < 67:
		return "bool(" + g.expr(g.numericType(), depth-1) + ")"
	case roll < 78:
		fn := []string{"isnan", "isinf", "isfinite"}[r.intn(3)]
		return "math." + fn + "(" + g.expr(g.numericType(), depth-1) + ")"
	case roll < 84:
		fn := "min"
		if r.chance(50) {
			fn = "max"
		}
		return fn + "(" + g.expr(typeBool, depth-1) + ", " + g.expr(typeBool, depth-1) + ")"
	case roll < 94:
		if call := g.callExpr(typeBool, depth); call != "" {
			return call
		}
	}
	return g.terminal(typeBool)
}

// numericType chooses int most often, then float, then bool, for arguments
// of math functions and conversions.
func (g *funcGen) numericType() pyType {
	switch x := g.r.intn(10); {
	case x < 5:
		return typeInt
	case x < 9:
		return typeFloat
	}
	return typeBool
}

func (g *funcGen) smallExponent(depth int) string {
	// Most powers have an exponent from 0 to 3. The rest use -3 to 3, so
	// StopNegativeExponent remains part of the corpus without making a large
	// share of int expressions produce floats (or zero-to-negative-power
	// errors) and propagate that type through later statements.
	e := g.expr(typeInt, depth)
	if g.r.chance(76) {
		return "(" + e + " % 4)"
	}
	return "((" + e + " % 7) - 3)"
}

// clampFloat is a finite clamp of e to lo through hi. The order of max's
// arguments is the one of Python's max: a NaN e compares false against lo,
// so the result is lo rather than NaN. Infinity clamps to a bound.
func clampFloat(e, lo, hi string) string {
	return "min(" + hi + ", max(" + lo + ", float(" + e + ")))"
}

// positivePowBase is a positive base in [0.5, 2.5) for finite e. Infinite
// and NaN e become NaN, for which math.pow and float ** return NaN rather
// than raising. The modulo also keeps the power's result in float range.
func positivePowBase(e string) string {
	return "((abs(float(" + e + ")) % 2.0) + 0.5)"
}

// intDivisor is usually nonzero. Its unguarded share, about one in eight,
// uses the protected input anchor, so zero is an input edge rather than a
// constant of the function or a loop counter's first value.
func (g *funcGen) intDivisor(depth int) string {
	e := g.expr(typeInt, depth)
	if g.r.chance(88) {
		return "(abs(" + e + ") + 1)"
	}
	return g.riskyInput(typeInt)
}

// floatDivisor is usually a nonzero float. Converting to float also makes
// the division itself a float operation however the operand was typed.
func (g *funcGen) floatDivisor(t pyType, depth int) string {
	e := g.expr(t, depth)
	if g.r.chance(88) {
		return "(abs(float(" + e + ")) + 1.0)"
	}
	return g.riskyInput(t)
}

// riskyInput is the anchor parameter converted to t. The anchor is never
// assigned, so an intentionally unguarded divisor is zero (or nonzero) because
// of the argument tuple, never because a loop counter is zero on its first
// iteration.
func (g *funcGen) riskyInput(t pyType) string {
	p := g.anchor
	if p.typ == t {
		return p.name
	}
	if t == typeFloat {
		return "float(" + p.name + ")"
	}
	if t == typeInt {
		if p.typ == typeFloat {
			return "int(" + clampFloat(p.name, "(-9e18)", "9e18") + ")"
		}
		return "int(" + p.name + ")"
	}
	return "bool(" + p.name + ")"
}

// riskyVariable returns a parameter of type t when one is available, for an
// intentionally unguarded power base or math argument. A parameter makes the
// exceptional case depend on the argument tuple instead of making every call
// of the function raise.
func (g *funcGen) riskyVariable(t pyType) string {
	var params, vars []variable
	for _, v := range g.params {
		if v.typ == t {
			params = append(params, v)
		}
	}
	if len(params) > 0 && g.r.chance(78) {
		return params[g.r.intn(len(params))].name
	}
	for _, v := range g.scope.vars {
		if v.typ == t {
			vars = append(vars, v)
		}
	}
	if len(vars) > 0 && g.r.chance(55) {
		return vars[g.r.intn(len(vars))].name
	}
	return ""
}

// intConversion emits int(x), math.floor(x) or math.ceil(x). Most float
// arguments are clamped into the int64 range. Of the rest, most are a huge
// finite edge: they exercise StopIntConversion, while the interpreter's
// conversion itself still returns a big int. Raw infinities and NaNs are the
// rare exceptional cases.
func (g *funcGen) intConversion(fn string, depth int) string {
	t := g.numericType()
	e := g.expr(t, depth)
	if t != typeFloat {
		return fn + "(" + e + ")"
	}
	if g.r.chance(70) {
		return fn + "(" + clampFloat(e, "(-9e18)", "9e18") + ")"
	}
	if g.r.chance(78) {
		e = "1e308"
		if g.r.chance(50) {
			e = "(-1e308)"
		}
	} else if v := g.riskyVariable(typeFloat); v != "" {
		e = v
	}
	return fn + "(" + e + ")"
}

// dependentReturn returns an expression of the function's return type whose
// value depends on the anchor parameter. The anchor is protected from
// assignment for the whole function, so later statements cannot overwrite the
// input with a constant. This keeps most functions from answering every
// argument tuple with one value while their bodies stay as random as before.
func (g *funcGen) dependentReturn() string {
	r := g.r
	p := g.anchor
	switch g.ret {
	case typeInt:
		if p.typ == typeInt {
			if g.floorProbe != "" {
				return "((" + g.floorProbe + " * 2) + (" + p.name + " % 2))"
			}
			op := "%"
			if r.chance(75) {
				op = "//"
			}
			return "(" + p.name + " + (" + p.name + " " + op + " (abs(" + g.expr(typeInt, 1) + ") + 1)))"
		}
		if p.typ == typeFloat {
			return "int(" + clampFloat(p.name, "(-9e18)", "9e18") + ")"
		}
		return "int(" + p.name + ")"
	case typeFloat:
		x := p.name
		if p.typ != typeFloat {
			x = "float(" + p.name + ")"
		}
		switch {
		case r.chance(24):
			return "(-" + x + ")"
		case r.chance(55):
			return "(" + x + " + (" + x + " * 0.5))"
		default:
			return "(" + x + " - (" + x + " / 4.0))"
		}
	default:
		switch p.typ {
		case typeBool:
			return "(" + p.name + " != False)"
		case typeFloat:
			if r.chance(65) {
				return "(" + p.name + " != 0.0)"
			}
			return "(" + p.name + " < 1.0)"
		default:
			if r.chance(65) {
				return "(" + p.name + " != 0)"
			}
			return "(" + p.name + " < 1)"
		}
	}
}

// chooseAnchor picks the parameter on which dependentReturn depends. An
// anchor of the return type is preferred; any parameter is convertible to
// every return type, so a function without one uses a random parameter.
func chooseAnchor(r *rng, params []variable, ret pyType) variable {
	var same []variable
	for _, p := range params {
		if p.typ == ret {
			same = append(same, p)
		}
	}
	if len(same) > 0 {
		return same[r.intn(len(same))]
	}
	return params[r.intn(len(params))]
}

// safeMathArg puts e in the finite part of fn's domain. The few unguarded
// calls of mathFloat use e as it is.
func safeMathArg(fn, e string) string {
	// The guards are arithmetic rather than nested min/max calls. Besides
	// keeping the generated Go smaller, they exercise float modulo: finite
	// values wrap into the domain, while an infinity or NaN becomes NaN (or
	// stays NaN), which these math functions return without raising.
	x := "float(" + e + ")"
	switch fn {
	case "acos", "asin":
		return "((" + x + " % 2.0) - 1.0)"
	case "cos", "sin", "tan":
		return "(" + x + " % 3.0)"
	case "cosh", "sinh", "exp", "exp2", "expm1":
		return "((" + x + " % 20.0) - 10.0)"
	case "log", "log10", "log2":
		return "(abs(" + x + ") + 1.0)"
	case "log1p":
		return "abs(" + x + ")"
	case "sqrt":
		return "abs(" + x + ")"
	}
	return e
}

func (g *funcGen) mathFloat(depth int) string {
	r := g.r
	// math.hypot is in the grammar but outside the picker's v1 set. Its few
	// occurrences are the intended rejections of the corpus of Module.
	if r.chance(6) && g.seqTerm == nil {
		return "math.hypot(" + g.expr(g.numericType(), depth-1) + ", " + g.expr(g.numericType(), depth-1) + ")"
	}
	if r.chance(32) {
		fn := []string{"atan2", "copysign", "fmod", "pow"}[r.intn(4)]
		x := g.expr(g.numericType(), depth-1)
		y := g.expr(g.numericType(), depth-1)
		if r.chance(88) {
			switch fn {
			case "fmod":
				x = "(float(" + x + ") % 1000.0)"
				y = "(abs(float(" + y + ")) + 1.0)"
			case "pow":
				x = positivePowBase(x)
				y = "((float(" + y + ") % 4.0) - 2.0)"
			}
		} else {
			if v := g.riskyVariable(g.numericType()); v != "" {
				x = v
			}
		}
		return "math." + fn + "(" + x + ", " + y + ")"
	}
	oneArg := []string{
		"acos", "asin", "atan", "cbrt", "cos", "cosh", "erf", "erfc", "exp", "exp2", "expm1",
		"fabs", "log", "log10", "log1p", "log2", "sin", "sinh", "sqrt", "tan", "tanh",
	}
	fn := oneArg[r.intn(len(oneArg))]
	t := g.numericType()
	x := g.expr(t, depth-1)
	if r.chance(88) {
		x = safeMathArg(fn, x)
	} else if v := g.riskyVariable(t); v != "" {
		x = v
	}
	return "math." + fn + "(" + x + ")"
}

func (g *funcGen) callExpr(ret pyType, depth int) string {
	var candidates []functionInfo
	for _, f := range g.funcs {
		if f.ret == ret {
			candidates = append(candidates, f)
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	f := candidates[g.r.intn(len(candidates))]
	var b strings.Builder
	b.WriteString(f.name)
	b.WriteByte('(')
	for i, t := range f.params {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(g.expr(t, depth-1))
	}
	b.WriteByte(')')
	return b.String()
}
