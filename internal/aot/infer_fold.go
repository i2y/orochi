package aot

import (
	"slices"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the rules of the instructions that stand for what the
// interpreter does around the code of a generator expression in place
// (fold.go), and says which generator expressions stay in place.
//
// The items are taken as sum, min and max take them:
//
//	sum       ints and bools give an int, floats a float. The sum of no items
//	          is the int 0, so that of floats stops without an item. It stops
//	          for a NaN too, whose bits are those of one of the operands. A
//	          function that calls itself for each item gives nothing before the
//	          sum has a type: it starts with that of the 0 (fold.empty).
//	min, max  ints or floats. Without an item they raise.
//
// sorted sorts the list in which the code collects the items.
//
// Items of several types, and all others, are left to the interpreter.

// foldRules are the rules of these instructions. They come first: each of the
// operations has rules of its own.
var foldRules = []rule{
	{ops(bytecode.OpMove), inferFoldGuard, emitNop},
	{ops(bytecode.OpMakeFunction), inferFoldMake, emitNop},
	{ops(bytecode.OpJump), inferFoldEnter, emitFoldEnter},
	{ops(bytecode.OpLoadNull), inferFoldReset, emitFoldReset},
	{ops(bytecode.OpYield), inferFoldStep, emitFoldStep},
	{ops(bytecode.OpYield), inferFoldResult, emitFoldResult},
	{ops(bytecode.OpJumpBackward), inferFoldBack, emitFoldBack},
	{ops(bytecode.OpLoadDeref), inferLoadPlain, emitLoadPlain},
	{ops(bytecode.OpIntrinsic1), inferListToTuple, emitListToTuple},
}

// role returns the place to which the instruction pc is a role, or nil.
func (st *state) role(pc int, role foldRole) *foldSite {
	if r, s := st.a.folded.roleOf(pc); r == role {
		return s
	}
	return nil
}

func inferFoldGuard(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	s := st.role(pc, foldGuard)
	if s == nil {
		return opInfo{}, false
	}
	t := st.typ(in.B)
	if t.Kind != KindBuiltin || t.Name != s.name {
		st.not(ReasonComp, "a generator expression for %s, which is %s", s.name, t)
	}
	return opInfo{Writes: []regType{{in.A, t}}}, true
}

func inferFoldMake(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.role(pc, foldMake) == nil {
		return opInfo{}, false
	}
	return opInfo{Writes: []regType{{in.A, Type{Kind: KindGenexp, Name: strconv.Itoa(pc)}}}}, true
}

// inferFoldEnter is the rule of the call of the generator function: the
// registers have to hold what the code around it was seen to put there.
func inferFoldEnter(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	s := st.role(pc, foldEnter)
	if s == nil {
		return opInfo{}, false
	}
	holds := func(r int32, k Kind, name string) bool {
		t := st.typ(r)
		return t.Kind == k && t.Name == name
	}
	ok := holds(s.callee, KindGenexp, strconv.Itoa(s.at+s.make)) && holds(s.callee+1, KindNull, "")
	switch {
	case s.taker < 0:
	case s.use == foldJoin:
		ok = ok && holds(s.taker, KindMethod, "str.join") && holds(s.taker+1, KindStr, "")
	default:
		ok = ok && holds(s.taker, KindBuiltin, s.name) && holds(s.taker+1, KindNull, "")
	}
	if !ok {
		st.not(ReasonComp, "a generator expression for %s, which is something else", s.name)
		return opInfo{NoNext: true, NoJump: true}, true
	}
	// The generator starts with no variables.
	info := opInfo{Stops: []StopKind{StopGlobal, StopFold, StopCallRoom}, Data: s}
	if s.outer != nil {
		info.Stops = nil // the outer one has made the tests
	}
	for i, v := range s.vars {
		if i > 0 && s.code.LocalsPlusKinds[i]&coFastFree == 0 {
			info.Writes = append(info.Writes, regType{v, Type{Kind: KindNull}})
		}
	}
	return info, true
}

func inferFoldReset(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if st.role(pc, foldReset) == nil {
		return opInfo{}, false
	}
	return opInfo{Writes: []regType{{in.A, Type{}}}}, true
}

func inferFoldStep(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	s := st.role(pc, foldStep)
	if s == nil {
		return opInfo{}, false
	}
	t, ok := st.data(in.B)
	if !ok {
		return opInfo{}, false
	}
	var stops []StopKind
	switch {
	case t.Kind == KindFloat:
	case t.Kind == KindInt && s.use != foldSum:
	case (t.Kind == KindInt || t.Kind == KindBool) && s.use == foldSum:
		t, stops = TypeInt, []StopKind{StopIntOverflow}
	default:
		return st.refuse(ReasonComp, "a generator expression that gives %s to %s", t, s.name)
	}
	if last := st.in[in.A].typ; last.Kind != KindNever && last.Kind != t.Kind {
		return st.refuse(ReasonComp, "a generator expression that gives %s and %s to %s", last, t, s.name)
	}
	return opInfo{Writes: []regType{{in.A, t}}, Stops: stops}, true
}

func inferFoldResult(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	s := st.role(pc, foldResult)
	if s == nil {
		return opInfo{}, false
	}
	t := st.in[in.B].typ
	if t.Kind == KindNever && s.empty {
		t = TypeInt
	}
	if t.Kind == KindNever {
		st.not(ReasonComp, "a generator expression without items for %s", s.name)
		return opInfo{NoNext: true}, true
	}
	info := opInfo{Writes: []regType{{in.A, t}}}
	if s.use == foldSorted {
		if t.Kind != KindList {
			return st.refuse(ReasonComp, "a generator expression for sorted with %s", t)
		}
		info.Stops = []StopKind{StopContainer}
		return info, true
	}
	if s.use != foldSum || t.Kind == KindFloat {
		info.Stops = []StopKind{StopFold}
	}
	return info, true
}

// inferFoldBack is the rule of the jumps back of the loops of a generator
// expression.
func inferFoldBack(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if !st.a.folded.inPlace(pc) {
		return opInfo{}, false
	}
	return opInfo{Stops: []StopKind{StopLoopPending}}, true
}

// inferLoadPlain is the rule of the load of a variable that is in a cell for
// the interpreter only (foldedCode.plain).
func inferLoadPlain(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if !st.a.folded.inCell(int(in.B)) {
		return opInfo{}, false
	}
	v := st.in[in.B]
	if v.unbound && v.typ.Kind == KindNever {
		return opInfo{Stops: []StopKind{StopUnbound}, NoNext: true}, true
	}
	var stops []StopKind
	unbound := v.unbound
	if v.unbound = false; unbound {
		stops = []StopKind{StopUnbound}
	}
	t, ok := v.single()
	if !ok || !t.Kind.IsData() {
		return st.refuse(ReasonMixedLocal, "%s holds %s where it is read", st.a.regName(in.B), st.in[in.B].describe())
	}
	info := opInfo{Writes: []regType{{in.A, t}}, Stops: stops}
	if unbound {
		info.NextIs = []regType{{in.B, v.typ}}
	}
	return info, true
}

// inferListToTuple is the rule of the tuple of a list that only this code has:
// tuple(x for x in xs) makes one, and so does (*xs, y).
func inferListToTuple(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if in.C != intrinsicListToTuple {
		return opInfo{}, false
	}
	t := st.typ(in.B)
	if t.Kind != KindList {
		return st.refuse(ReasonContainer, "the tuple of %s", t)
	}
	return opInfo{Writes: []regType{{in.A, TupleOf(*t.Elem)}}, Stops: []StopKind{StopContainer}}, true
}

// analyzed returns the code of c as the analyses of the whole function and its
// generator see it: with the generator expressions in place that stay there.
func (c *candidate) analyzed() *bytecode.Code {
	if c.folded != nil {
		return c.folded.code
	}
	return c.code
}

// fold puts the generator expressions of c in place that are not refused.
func (c *candidate) fold() {
	c.folded, c.flow = foldCode(c.code, c.folds), nil
}

// plainForm returns f, the typed form of c, with the variables in registers that
// are in cells only for its generator expressions in place, or nil where there
// are none. What it returns is no more than the callers know.
func (c *candidate) plainForm(f *Function) *Function {
	if c.folded == nil {
		return nil
	}
	folded := c.folded.withoutCells()
	if folded == nil {
		return nil
	}
	a := newAnalysisOf(c.unit.mi, c, folded)
	defer a.release()
	if bad, _ := a.badFolds(); len(bad) != 0 || !Join(c.ret, a.ret.bare()).Equal(c.ret) {
		return nil
	}
	res := a.check()
	if res.err != nil {
		return nil
	}
	p := *f
	p.Code, p.folded, p.Locals, p.Instrs, p.Globals, p.Callees = folded.code, folded, res.locals, res.instrs, res.globals, res.callees
	return &p
}

// without returns fc without those in bad of the places in its own code, or nil
// where there are no others.
func (fc *foldedCode) without(bad map[*fold]*rejection) *foldedCode {
	var folds []*fold
	for _, s := range fc.sites {
		if s.outer == nil && bad[s.fold] == nil {
			folds = append(folds, s.fold)
		}
	}
	return foldCode(fc.own, folds)
}

// startFolds puts all generator expressions in place but those that are banned.
// The code of one in place is not analyzed on its own: it is part of the code
// around it.
func startFolds(units []*pickUnit) {
	for _, unit := range units {
		within := map[*bytecode.Code]bool{}
		for _, c := range unit.cands {
			changed := false
			for _, f := range c.folds {
				changed = changed || f.refused != nil && !f.banned
				if f.calls = nil; !f.banned {
					f.refused = nil
				}
				f.expect()
			}
			if changed || c.folded == nil && len(c.folds) > 0 {
				c.fold()
			}
			if c.folded != nil {
				for _, s := range c.folded.sites {
					within[s.code] = true
				}
			}
		}
		for _, c := range unit.cands {
			c.within = within[c.code]
		}
	}
}

// refuseFolds has the interpreter do the generator expressions of c that why has,
// for the reasons there. Their code is analyzed on its own then, with those that
// are in it in place.
func (c *candidate) refuseFolds(why map[*fold]*rejection) {
	for f, err := range why {
		f.refused = err
		if g := c.unit.mi.byCode[f.code]; g != nil {
			g.within = false
		}
	}
	c.fold()
}

// expect has the sums of f and of what is in it wait for an item.
func (f *fold) expect() {
	f.empty = false
	for _, x := range f.inner {
		x.expect()
	}
}

// settleFolds refuses the generator expressions in place that are not typed code
// throughout, or that do something that other code can see, themselves or in the
// functions that they call, and reports whether there are any. Before that it
// gives a sum of which no item is seen to come the type of that of no items: one
// at a time, since others may learn from it.
func (p *picker) settleFolds() bool {
	var refusals []refusal
	for _, unit := range p.units {
		for _, c := range unit.cands {
			if c.folded == nil || c.within || !c.ready() {
				continue
			}
			a := newAnalysis(unit.mi, c)
			bad, waits := a.badFolds()
			a.release()
			if waits != nil {
				waits.empty = true
				p.push(c)
				return true
			}
			if len(bad) > 0 {
				refusals = append(refusals, refusal{c, bad})
			}
		}
	}
	if len(refusals) == 0 {
		refusals = p.unfitFolds()
	}
	for _, r := range refusals {
		r.c.refuseFolds(r.bad)
		p.push(r.c)
		for f := range r.bad {
			if g := r.c.unit.mi.byCode[f.code]; g != nil {
				p.push(g)
			}
		}
	}
	return len(refusals) > 0
}

// refusal says of generator expressions in place of c why they cannot stay there.
type refusal struct {
	c   *candidate
	bad map[*fold]*rejection
}

// unfitFolds returns those that call a function that is no typed code, as far as
// the analyses have come, or that does something that other code can see. The
// verdicts of the defs come later, and can find more of them (banFolds).
func (p *picker) unfitFolds() []refusal {
	bad := unfit(callsOfFolds(p.units), func(c *candidate) *result {
		if c.def.node == nil || c.refused != nil || !c.ready() {
			return nil
		}
		a := newAnalysis(c.unit.mi, c)
		defer a.release()
		a.run()
		return a.check()
	})
	var out []refusal
	for _, unit := range p.units {
		for _, c := range unit.cands {
			if c.folded == nil || c.within {
				continue
			}
			r := refusal{c, map[*fold]*rejection{}}
			for _, s := range c.folded.sites {
				if s.outer == nil && s.callsOneOf(bad) {
					r.bad[s.fold] = s.unfit()
				}
			}
			if len(r.bad) > 0 {
				out = append(out, r)
			}
		}
	}
	return out
}

// callsOneOf reports whether f calls one of the functions in bad.
func (f *fold) callsOneOf(bad map[*candidate]bool) bool {
	return slices.ContainsFunc(f.calls, func(c *candidate) bool { return bad[c] })
}

// unfit returns why the generator expression of s, which calls a function that
// unfit reports, is the interpreter's.
func (s *foldSite) unfit() *rejection {
	return &rejection{reason: ReasonComp, msg: "a generator expression that calls a function that is no pure typed code", pc: s.enter, line: -1}
}

// badFolds runs the analysis a and returns the generator expressions in place
// that cannot stay there, each with the reason. waits is a sum, or nil, that is
// one of them or in one of them for the only reason that no item is seen to come
// (fold.empty). For the others badFolds notes the functions that they call,
// beside those that other analyses have found.
func (a *analysis) badFolds() (bad map[*fold]*rejection, waits *fold) {
	fc := a.folded
	bad = map[*fold]*rejection{}
	entered, left := map[*foldSite]bool{}, map[*foldSite]bool{}
	var sums []*foldSite           // that wait for an item
	spoilt := map[*foldSite]bool{} // for another reason than that no item comes
	visit := func(pc int, in []aval, f *form) {
		s := fc.outermost(pc)
		if s == nil || spoilt[s] {
			return
		}
		if why := a.keepsFold(pc, in, f); why != nil {
			if bad[s.fold] == nil {
				bad[s.fold] = why
			}
			switch role, at := fc.roleOf(pc); {
			case role != foldResult || !f.NoNext:
				spoilt[s] = true
			case at.use == foldSum && !at.empty:
				sums = append(sums, at)
			}
			return
		}
		if bad[s.fold] != nil {
			return
		}
		entered[s] = entered[s] || pc == s.enter
		if !fc.inPlace(pc) {
			return
		}
		target, fall := bytecode.ControlFlow(&a.co.Instrs[pc])
		left[s] = left[s] || target >= 0 && !fc.inPlace(target) && !f.NoJump || fall && !f.NoNext && !fc.inPlace(pc+1)
		if f.Call != nil {
			for _, ref := range f.Call.refs() {
				if ref != nil && ref.cand != nil && !slices.Contains(s.calls, ref.cand) {
					s.calls = append(s.calls, ref.cand)
				}
			}
		}
	}
	a.run()
	a.each(visit)
	for s := range entered {
		if bad[s.fold] == nil && !left[s] {
			bad[s.fold] = a.reject(s.enter, ReasonComp, "a generator expression that does not end")
		}
	}
	for _, s := range sums {
		if !spoilt[fc.outermost(s.start)] {
			return bad, s.fold
		}
	}
	return bad, nil
}

// keepsFold returns why the instruction pc, one of a generator expression in
// place or of the code that calls it, has not the form that it needs, or nil. f
// is its form.
func (a *analysis) keepsFold(pc int, in []aval, f *form) *rejection {
	role, _ := a.folded.roleOf(pc)
	if !a.folded.inPlace(pc) && role != foldGuard && role != foldEnter {
		return nil
	}
	ins := a.co.Instrs[pc]
	switch {
	case f.why != nil:
		return f.why
	case f.rule == nil || f.Class != opTyped:
		return a.reject(pc, ReasonComp, "a generator expression with %s", ins.Op)
	case role == foldNone && !f.pure(ins, func(r int32) Type { return in[r].typ }, true):
		return a.reject(pc, ReasonComp, "a generator expression in which other code can see what %s does", ins.Op)
	}
	return nil
}

// pureOps are the operations that do nothing that other code can see, whatever
// their operands are. A container to which one adds an item is one that the
// same code makes: a display, or a comprehension.
var pureOps = func() map[bytecode.Op]bool {
	m := map[bytecode.Op]bool{}
	for _, list := range [][]bytecode.Op{constOps, unaryOps, comparisons, binaryOps[:slices.Index(binaryOps, bytecode.OpInplaceAdd)], {
		bytecode.OpNop, bytecode.OpMove, bytecode.OpLoadNull, bytecode.OpCheckFast, bytecode.OpReturn,
		bytecode.OpLoadGlobal, bytecode.OpLoadDeref, bytecode.OpLoadAttr, bytecode.OpLoadMethod,
		bytecode.OpNot, bytecode.OpIs, bytecode.OpIsNot,
		bytecode.OpJump, bytecode.OpJumpBackward, bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone,
		bytecode.OpForIter, bytecode.OpGetItem, bytecode.OpBinarySlice, bytecode.OpBuildSlice,
		bytecode.OpBuildTuple, bytecode.OpBuildList, bytecode.OpBuildMap, bytecode.OpBuildSet,
		bytecode.OpListAppend, bytecode.OpSetAdd, bytecode.OpMapAdd,
		bytecode.OpFormatSimple, bytecode.OpFormatWithSpec, bytecode.OpConvertValue, bytecode.OpBuildString,
	}} {
		for _, op := range list {
			m[op] = true
		}
	}
	return m
}()

// pureCalls are the builtins that do nothing that other code can see, but for
// the items that they take: those with true take them from their arguments.
var pureCalls = map[string]bool{
	"abs": false, "bin": false, "bool": false, "chr": false, "deque": true, "divmod": false, "float": false, "hex": false, "int": false, "isinstance": false,
	"len": false, "oct": false, "ord": false, "pow": false, "range": false, "repr": false, "round": false, "str": false,
	"all": true, "any": true, "dict": true, "enumerate": true, "list": true, "max": true, "min": true, "reversed": true, "set": true,
	"sorted": true, "sum": true, "tuple": true, "zip": true,
}

// pureMethods are the methods of containers that change nothing. Those of str,
// bytes and tuple do not either.
var pureMethods = map[string]bool{
	"bytearray.decode": true, "deque.copy": true, "dict.copy": true, "dict.get": true, "dict.items": true, "dict.keys": true, "dict.values": true,
	"list.copy": true, "list.count": true, "list.index": true, "set.copy": true,
}

// pure reports whether the instruction in, of the form info, does nothing that
// other code can see: where compiled code stops in a generator expression in
// place, the interpreter does all of it once more. typ returns the type of a
// register before it, and inPlace says that it is one of the generator
// expression, not of a function that this calls. What the functions of the
// program do that it calls is not looked at.
func (info *opInfo) pure(in bytecode.Instr, typ func(r int32) Type, inPlace bool) bool {
	switch in.Op {
	case bytecode.OpGetIter:
		return again(typ(in.B)) || inPlace && typ(in.B).Kind == KindObject // see emitIterOf
	case bytecode.OpListExtend, bytecode.OpSetUpdate, bytecode.OpDictUpdate:
		return again(typ(in.B))
	case bytecode.OpUnpackSequence:
		return again(typ(in.B)) || typ(in.B).Kind == KindObject
	case bytecode.OpIn, bytecode.OpNotIn:
		return again(typ(in.C)) || typ(in.C).Kind == KindObject
	case bytecode.OpCall, bytecode.OpCallKw:
		return info.Call != nil && info.Call.pure()
	}
	if slices.Contains(binaryOps, in.Op) && !pureOps[in.Op] {
		switch typ(in.B).Kind { // in place, where the object can change
		case KindInt, KindFloat, KindBool, KindStr, KindBytes, KindTuple:
			return true
		}
	}
	return pureOps[in.Op]
}

// pure is opInfo.pure for a call.
func (c *Call) pure() bool {
	switch c.Kind {
	case CallFunc, CallMethod, CallMath:
		return true
	case CallBuiltin:
		takes, ok := pureCalls[c.Name]
		return ok && (!takes || !slices.ContainsFunc(c.Args, func(t Type) bool { return !again(t) && !t.Kind.IsScalar() }))
	case CallTypeMethod:
		owner, name, _ := strings.Cut(c.Name, ".")
		if name == "join" {
			return len(c.Args) == 1 && again(c.Args[0])
		}
		return owner == "str" || owner == "bytes" || owner == "tuple" || pureMethods[c.Name]
	}
	return false
}

// again reports whether a value of the type t gives its items to everyone who
// iterates over it: it is no iterator, or one that the code holds in variables,
// of which each loop has its own.
func again(t Type) bool {
	switch t.Kind {
	case KindList, KindTuple, KindDict, KindSet, KindDeque, KindStr, KindBytes, KindByteArray, KindView, KindPair, KindRange, KindRangeIter, KindEnum, KindZip:
		return true
	}
	return false
}

// banFolds has the interpreter do the generator expressions in place that call a
// function that is no typed code by the verdicts of the defs, or that does
// something that other code can see. It reports whether there are any: the
// analyses have refused most of them already (unfitFolds).
func banFolds(units []*pickUnit) bool {
	bad := unfit(callsOfFolds(units), func(c *candidate) *result {
		if c.refused != nil || c.def.verdict.Reason != "" {
			return nil
		}
		return c.res
	})
	return ban(units, func(s *foldSite) *rejection {
		if s.callsOneOf(bad) {
			return s.unfit()
		}
		return nil
	})
}

// callsOfFolds returns the functions that the generator expressions in place
// call.
func callsOfFolds(units []*pickUnit) []*candidate {
	var called []*candidate
	for _, s := range foldsInPlace(units) {
		called = append(called, s.calls...)
	}
	return called
}

// foldsInPlace returns the generator expressions in place that are in no other
// one.
func foldsInPlace(units []*pickUnit) []*foldSite {
	var out []*foldSite
	for _, unit := range units {
		for _, c := range unit.cands {
			if c.folded == nil || c.within {
				continue
			}
			for _, s := range c.folded.sites {
				if s.outer == nil {
					out = append(out, s)
				}
			}
		}
	}
	return out
}

// ban has the interpreter do the generator expressions in place for which why
// returns a reason, and reports whether there are any.
func ban(units []*pickUnit, why func(s *foldSite) *rejection) bool {
	banned := false
	for _, s := range foldsInPlace(units) {
		if err := why(s); err != nil {
			s.banned, s.refused, banned = true, err, true
		}
	}
	if banned {
		for _, unit := range units {
			for _, c := range unit.cands {
				if slices.ContainsFunc(c.folds, func(f *fold) bool { return f.banned }) {
					c.fold()
				}
			}
		}
	}
	return banned
}

// allowFolds takes back what ban did, after the types have changed.
func allowFolds(units []*pickUnit) {
	for _, unit := range units {
		for _, c := range unit.cands {
			for _, f := range c.folds {
				f.banned = false
			}
		}
	}
}

// unfit returns those of the functions from, and of those that they call, that a
// generator expression in place cannot call: the ones that are no typed code
// throughout, that do something that other code can see, or that call another
// one of these. form returns the typed form of one, or nil.
func unfit(from []*candidate, form func(c *candidate) *result) map[*candidate]bool {
	bad, calls := map[*candidate]bool{}, map[*candidate][]*candidate{}
	for work := slices.Clone(from); len(work) > 0; {
		c := work[len(work)-1]
		work = work[:len(work)-1]
		if _, ok := calls[c]; ok {
			continue
		}
		callees, fits := c.fits(form(c))
		calls[c], bad[c] = callees, !fits
		work = append(work, callees...)
	}
	for changed := true; changed; {
		changed = false
		for c, callees := range calls {
			if !bad[c] && slices.ContainsFunc(callees, func(x *candidate) bool { return bad[x] }) {
				bad[c], changed = true, true
			}
		}
	}
	return bad
}

// fits reports whether the code of c itself, whose typed form is res, is typed
// code throughout that does nothing that other code can see, and returns the
// functions that it calls.
func (c *candidate) fits(res *result) ([]*candidate, bool) {
	if res == nil || res.err != nil {
		return nil, false
	}
	var callees []*candidate
	co := c.analyzed()
	for pc, ti := range res.instrs {
		if !ti.Reachable {
			continue
		}
		if role, _ := c.folded.roleOf(pc); role != foldNone {
			continue
		}
		if ti.info.Class != opTyped || !ti.info.pure(co.Instrs[pc], func(r int32) Type { return ti.In[r].Type }, c.folded.inPlace(pc)) {
			return nil, false
		}
		if ti.info.Call == nil {
			continue
		}
		for _, ref := range ti.info.Call.refs() {
			if ref == nil || ref.cand == nil {
				return nil, false
			}
			callees = append(callees, ref.cand)
		}
	}
	return callees, true
}

// banFramed has the interpreter do the generator expressions that call a
// function that has a frame. It reports whether there are any.
func banFramed(units []*pickUnit) bool {
	framed := func(c *candidate) bool { return c.fn == nil || !c.fn.Frameless }
	bad := map[*fold]bool{}
	for _, unit := range units {
		for _, c := range unit.cands {
			if c.fn == nil || c.fn.folded == nil {
				continue
			}
			for _, s := range c.fn.folded.sites {
				bad[s.fold] = bad[s.fold] || slices.ContainsFunc(s.calls, framed)
			}
		}
	}
	return ban(units, func(s *foldSite) *rejection {
		if !bad[s.fold] {
			return nil
		}
		return &rejection{reason: ReasonComp, msg: "a generator expression that calls a function with a frame", pc: s.enter, line: -1}
	})
}
