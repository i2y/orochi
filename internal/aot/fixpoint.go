package aot

import (
	"cmp"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file runs the analyses of a program's code objects to their common
// fixed point. An analysis reads what others found (the type that a function
// returns, the types that a module's variable is given), and runs again when
// that changes. All of these only grow, so this ends.

// picker is the state of the fixed point.
type picker struct {
	units []*pickUnit
	queue []*candidate
	// users are the candidates whose analysis read a fact.
	users map[any][]*candidate
	// running says that the types still grow.
	running bool
	// trial says that this fixed point is a trial (changeGuesses).
	trial bool
	// analyses counts those of defs.
	analyses int
	// wanted are the places of containers of which code reads an item before
	// any code is seen to store one, and assumed those of which settleItems
	// has said what they hold.
	wanted  []place
	assumed map[place]bool
	// found is what the code that run has come to gives (takeAll).
	found [giftKinds][]gift
}

// uses says that the analysis read the fact what, a pointer that names it:
// when picker.changed is called for it, the code is analyzed again.
func (a *analysis) uses(what any) {
	p, c := a.mod.picker, a.cand
	if p == nil || c.facts[what] {
		return
	}
	if c.facts == nil {
		c.facts = map[any]bool{}
	}
	c.facts[what] = true
	p.users[what] = append(p.users[what], c)
}

// changed has the candidates that read the fact what analyzed again.
func (p *picker) changed(what any) {
	for _, c := range p.users[what] {
		p.push(c)
	}
}

func (p *picker) push(c *candidate) {
	if !c.queued {
		c.queued = true
		p.queue = append(p.queue, c)
	}
}

// analyzePickUnits analyzes all the candidates of the modules and judges the
// defs. The types of parameters that are guessed (params.go) change when a
// call in code that compiles has other ones, or when a def does not compile
// with them. Then the analyses start again from nothing, for what they share
// only grows, and what followed from the types before would stay. Each
// candidate changes a few times at most (guessStep), so this ends.
func analyzePickUnits(units []*pickUnit) {
	analyzeLinked(units, linkClasses(units))
}

// analyzeLinked is analyzePickUnits for units whose classes are linked.
func analyzeLinked(units []*pickUnit, classes *classTable) {
	inferParams(units)
	for work := 0; ; {
		p := fixedPoint(units, classes)
		judge(units)
		work += p.analyses
		for banFolds(units) {
			work += fixedPoint(units, classes).analyses
			judge(units)
		}
		if work > maxAnalyses && !p.trial || !changeGuesses(units) {
			return
		}
		allowFolds(units)
	}
}

// analyzeAgain is analyzeLinked with the types of the parameters that it has
// come to, after some generator expressions were banned.
func analyzeAgain(units []*pickUnit, classes *classTable) {
	for again := true; again; again = banFolds(units) {
		fixedPoint(units, classes)
		judge(units)
	}
}

// maxAnalyses is how many analyses of a def the guesses of a program may take
// (some 0.4 ms each): with more, those that it has count. Only a program of
// thousands of defs comes to it.
const maxAnalyses = 100_000

// fixedPoint runs the analyses of all the candidates until nothing changes
// that they share.
func fixedPoint(units []*pickUnit, classes *classTable) *picker {
	classes.reset()
	startFolds(units)
	p := &picker{units: units, users: map[any][]*candidate{}, assumed: map[place]bool{}}
	for _, unit := range units {
		unit.mi.picker, unit.mi.vars, unit.mi.cells = p, map[string]*variable{}, map[cellKey]*cellVar{}
		for _, c := range unit.cands {
			c.ret, c.handled, c.retHandled, c.facts = Type{}, Type{}, false, nil
			c.begin()
			if c.within {
				continue
			}
			p.trial = p.trial || c.trial
			p.push(c)
		}
	}
	for p.run(); p.settle(true) || p.settleCells() || p.settleVariables() || p.unknownFields(classes) || p.settle(false) || p.settleItems() || p.settleReturns() || p.settleFolds(); {
		p.run()
	}
	return p
}

// settleItems says of a container of which code waits to read an item, and into
// which no code is seen to store one, that it holds any objects. It does so for
// one at a time, since others may learn from it, and reports whether there is
// any.
func (p *picker) settleItems() bool {
	for len(p.wanted) > 0 {
		x := p.wanted[0]
		p.wanted = p.wanted[1:]
		t := x.holds()
		if t.Kind == KindOptional {
			t = *t.Elem
		}
		if p.assumed[x] || t.Elem == nil || t.Elem.Kind != KindNever {
			continue
		}
		p.assumed[x] = true
		var key Type
		if t.Key != nil && t.Key.Kind == KindNever {
			key = TypeObject
		}
		x.assume(p, containerOf(t.Kind, key, TypeObject))
		return true
	}
	return false
}

// settleReturns gives the functions that return only after an exception that
// they handle the type of what they return then. (A function can come to a
// return without one by its control flow only: its calls never return.) It
// reports whether there are any.
func (p *picker) settleReturns() bool {
	settled := false
	for _, unit := range p.units {
		for _, c := range unit.cands {
			if c.ret.Kind == KindNever && c.handled.Kind != KindNever && !c.retHandled {
				c.retHandled, settled = true, true
				p.push(c)
			}
		}
	}
	return settled
}

// settleVariables gives the variables without a type that of any object: one
// that no code that runs gives a value has a value that the analysis does not
// see. It reports whether there are any.
func (p *picker) settleVariables() bool {
	settled := false
	for _, unit := range p.units {
		names := make([]string, 0, len(unit.mi.vars))
		for name := range unit.mi.vars {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			if v := unit.mi.vars[name]; v.typ.Kind == KindNever {
				v.typ = TypeObject
				settled = true
				p.changed(v)
			}
		}
	}
	return settled
}

func (p *picker) run() {
	p.running = true
	defer func() { p.running = false }()
	for len(p.queue) > 0 {
		c := p.queue[0]
		p.queue = p.queue[1:]
		c.queued = false
		if !c.ready() || c.within {
			continue
		}
		a := newAnalysis(c.unit.mi, c)
		found := &p.found
		for i := range found {
			found[i] = found[i][:0]
		}
		a.runAnd(func(pc int, in []aval, f *form) {
			a.gifts(pc, in, f, func(g gift) { found[g.kind] = append(found[g.kind], g) })
		})
		p.analyses++
		c.handled = Join(c.handled, a.handled.bare())
		if t := Join(c.ret, a.ret.bare()); !t.Equal(c.ret) {
			c.ret = t
			p.changed(c)
		}
		p.takeAll(a, found)
		a.items.tell(p)
		a.release()
	}
}

// variable is a global variable of a module, the type of whose values is the
// join of those that the module's code gives it.
type variable struct {
	name     string
	typ      Type
	constant *bytecode.Const // the number that it always has, or nil
}

func (v *variable) holds() Type { return v.typ }

func (v *variable) learn(p *picker, t Type) {
	if t := Join(v.typ, t).cut(maxTypeDepth); !t.Equal(v.typ) {
		v.typ = t
		p.changed(v)
	}
}

func (v *variable) assume(p *picker, t Type) { v.learn(p, t) }

// variable returns the global variable name of the module, or nil when none of
// its code assigns one. What it says is a guess: any code can assign it.
func (mi *moduleInfo) variable(name string) *variable {
	if v := mi.vars[name]; v != nil {
		return v
	}
	if len(mi.writes[name]) == 0 && !mi.otherWrites[name] && (!mi.starImport || builtinNames[name]) {
		return nil
	}
	v := &variable{name: name, constant: mi.constant(name)}
	if mi.starImport {
		v.typ = TypeObject
	}
	mi.vars[name] = v
	return v
}

// A gift is a value of the type typ that the code of an analysis gives a
// variable of the module, a variable in a cell or an attribute.
type gift struct {
	kind giftKind
	typ  Type
	v    *variable
	cell *cellVar
	attr givenAttr
}

type giftKind uint8

const (
	giftVariable giftKind = iota
	giftCell
	giftAttr
	giftKinds
)

// giftOf returns the kind of what the instruction ins of the code of a can
// give, and giftKinds for none.
func (a *analysis) giftOf(ins bytecode.Instr) giftKind {
	switch ins.Op {
	case bytecode.OpStoreGlobal:
		return giftVariable
	case bytecode.OpStoreName:
		if a.co == a.mod.code {
			return giftVariable
		}
	case bytecode.OpStoreDeref:
		return giftCell
	case bytecode.OpStoreAttr, bytecode.OpCall, bytecode.OpCallKw:
		return giftAttr
	}
	return giftKinds
}

// gifts calls give for what the instruction pc gives, which has the form f and
// before which the state is in.
func (a *analysis) gifts(pc int, in []aval, f *form, give func(g gift)) {
	ins := a.co.Instrs[pc]
	switch a.giftOf(ins) {
	case giftVariable:
		give(gift{kind: giftVariable, v: a.mod.variable(a.co.Names[ins.B]), typ: dataType(in[ins.A].typ).seen().bare()})
	case giftCell:
		if v := a.cellVar(ins.B); v != nil {
			give(gift{kind: giftCell, cell: v, typ: dataType(in[ins.A].typ).seen().bare()})
		}
	case giftAttr:
		a.attrGifts(ins, in, f, give)
	}
}

// take joins the type of g into that of what gets it.
func (p *picker) take(table *classTable, g *gift) {
	switch g.kind {
	case giftVariable:
		if t := Join(g.v.typ, g.typ); !t.Equal(g.v.typ) {
			g.v.typ = t
			p.changed(g.v)
		}
	case giftCell:
		g.cell.learn(p, g.typ)
	case giftAttr:
		p.takeAttr(table, g)
	}
}

// tells reports whether g changes what the analyses of c have read.
func (g *gift) tells(c *candidate, table *classTable) bool {
	switch g.kind {
	case giftVariable:
		return c.facts[g.v] && !Join(g.v.typ, g.typ).Equal(g.v.typ)
	case giftCell:
		return c.facts[g.cell] && !Join(g.cell.typ, g.typ).cut(maxTypeDepth).Equal(g.cell.typ)
	}
	return g.tellsAttr(c, table)
}

// takeAll joins what the code of a gives into the types of what gets it: first
// the variables, then those in cells, which get the parameters too, then the
// attributes. found are the gifts as a walk through the code has seen them. As
// soon as one changes what this code reads, the rest is what the code gives with
// that: then it is gone through again.
func (p *picker) takeAll(a *analysis, found *[giftKinds][]gift) {
	c, table := a.cand, a.mod.classes
	for kind := range giftKinds {
		if kind == giftCell {
			for i, t := range c.params {
				if a.isCell(i) {
					p.give(a.cellVar(int32(i)), t)
				}
			}
		}
		if !a.graph.gives[kind] {
			continue
		}
		if !c.queued && !slices.ContainsFunc(found[kind], func(g gift) bool { return g.tells(c, table) }) {
			for i := range found[kind] {
				p.take(table, &found[kind][i])
			}
			continue
		}
		a.quiet = true
		a.each(func(pc int, in []aval, f *form) {
			if a.giftOf(a.co.Instrs[pc]) == kind {
				a.gifts(pc, in, f, func(g gift) { p.take(table, &g) })
			}
		})
		a.quiet = false
	}
}

// otherCode returns the candidates of the code objects of the module that no
// def of unit makes: the module's own, class bodies, lambdas, generator expressions
// and the functions that compute annotations, by their places in the code. Of
// these only the lambdas can be compiled functions.
func (mi *moduleInfo) otherCode(unit *pickUnit) []*candidate {
	seen := map[*bytecode.Code]bool{}
	for _, c := range unit.cands {
		seen[c.code] = true
	}
	var out []*candidate
	add := func(co *bytecode.Code) {
		if seen[co] {
			return
		}
		seen[co] = true
		d := &defInfo{name: co.Name, qualname: co.QualName, line: co.FirstLineNo, where: ctxFunction, sig: codeSignature(co)}
		c := &candidate{unit: unit, def: d, code: co, storePC: -1, params: make([]Type, len(d.sig))}
		for i := range c.params {
			c.params[i] = mi.paramType(d, i)
		}
		c.refused = &rejection{reason: ReasonNested, msg: "code of no def", pc: -1, line: d.line}
		if l := mi.lambdaOf(co); l != nil && len(mi.codes[FuncKey{co.QualName, co.FirstLineNo}]) == 1 {
			d.node, d.sig = l, signature(l.Args)
			d.verdict = &Verdict{Name: d.name, QualName: d.qualname, Line: d.line, At: d.line}
			unit.rep.Verdicts = append(unit.rep.Verdicts, d.verdict)
			c.refused = judgeCode(c)
		}
		d.cand = c
		out = append(out, c)
	}
	add(mi.code)
	var codes []*bytecode.Code
	for _, list := range mi.codes {
		codes = append(codes, list...)
	}
	slices.SortStableFunc(codes, func(x, y *bytecode.Code) int {
		return cmp.Or(cmp.Compare(x.FirstLineNo, y.FirstLineNo), cmp.Compare(x.QualName, y.QualName))
	})
	for _, co := range codes {
		add(co)
	}
	return out
}

// codeSignature returns the parameters of the code object co, without what
// only a def says.
func codeSignature(co *bytecode.Code) []param {
	n := co.ArgCount + co.KwOnlyArgCount
	var sig []param
	for i := range min(n, len(co.LocalsPlusNames)) {
		kind := paramPlain
		switch {
		case i < co.PosOnlyArgCount:
			kind = paramPosOnly
		case i >= co.ArgCount:
			kind = paramKwOnly
		}
		sig = append(sig, param{name: co.LocalsPlusNames[i], kind: kind, line: co.FirstLineNo})
	}
	for _, x := range []struct {
		flag int
		kind paramKind
	}{{coVarargs, paramArgs}, {coVarkeywords, paramKwargs}} {
		if co.Flags&x.flag != 0 && len(sig) < len(co.LocalsPlusNames) {
			sig = append(sig, param{name: co.LocalsPlusNames[len(sig)], kind: x.kind, line: co.FirstLineNo})
		}
	}
	return sig
}
