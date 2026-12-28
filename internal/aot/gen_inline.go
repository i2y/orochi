package aot

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file writes the calls of small functions with their instructions in place
// of the call:
//
//	def is_red(node):
//	    return node is not None and node.color == RED
//
// Only a function without a frame of its own has this form, one that has no loop
// and calls no other, and that does at most one thing that other code can see,
// after which nothing can stop it. So a stop in it goes back to the call, which
// the code then makes: the call is there as well, where hardly anything comes to
// it. What the code has of the objects (gen_held.go) holds on.

const (
	// inlineSize is the most instructions of a function in place, with those that
	// it has in place itself, inlineDepth the most calls in one another, and
	// inlineRoom the most instructions of all calls in one function.
	inlineSize  = 48
	inlineDepth = 3
	inlineRoom  = 1200
)

// smallFunc is what is known of a function that calls can have in place.
type smallFunc struct {
	// asks are the parameters of whose objects it wants to know something, and
	// exit is what the code has of them where the function returns.
	asks map[int]askedObject
	exit map[int]heldView
	// members are what it asks for, by the sites and by the parameters.
	members map[string]map[string]bool
	params  map[int]map[string]bool
	// stores are the names of the attributes that it assigns.
	stores []string
	// done are the instructions after which other code can see what it did, and
	// pure says that nobody can see anything.
	done map[int]bool
	pure bool
	// fields is for an __init__ the number of the attributes that it gives its
	// object, all that it does.
	fields int
	// fresh is the number of the attributes of the object that it returns, when it
	// makes one that nothing else has, or 0, and unmade are the parameters that can
	// have an object that the code has not made (gen_unmade.go).
	fresh  int
	unmade map[int]bool
	size   int // the instructions, with those of the calls that it has in place
	depth  int // of the calls in place
}

// inlined is the call whose instructions a funcGen writes.
type inlined struct {
	of    string      // ends the keys of its own sites (siteKey)
	entry heldObjects // what the code has of the parameters
	// params are the parameters that always have their arguments.
	params []bool
	done   map[int]bool // smallFunc.done
	at     int          // the instruction that is written
	depth  int          // of the calls in place
	stops  bool         // it can stop
	late   bool         // it could stop where that is too late
	// unmade are the arguments that the code need not have made, by the parameters,
	// and result is where the function has the object that it returns, one that the
	// code need not make, or nil.
	unmade map[int]*unmade
	result *unmade
}

// ofCall ends the keys of the sites of a function in place before a call has it.
const ofCall = " of a call"

// addedHere stands in the code of a function in place for the code that finds
// the views of the caller again.
const addedHere = "\x00added\n"

// smallOps are the operations of a function in place that nobody can see, and
// smallCalls the builtins that it can call.
var smallOps = func() map[bytecode.Op]bool {
	m := map[bytecode.Op]bool{}
	for _, op := range ops(bytecode.OpNop, bytecode.OpMove, bytecode.OpLoadConst, bytecode.OpLoadInt, bytecode.OpLoadNone, bytecode.OpLoadCommonConstant,
		bytecode.OpLoadNull, bytecode.OpCheckFast, bytecode.OpLoadGlobal, bytecode.OpLoadAttr, bytecode.OpNegative, bytecode.OpInvert, bytecode.OpNot,
		bytecode.OpLt, bytecode.OpLe, bytecode.OpGt, bytecode.OpGe, bytecode.OpEq, bytecode.OpNe, bytecode.OpIs, bytecode.OpIsNot, bytecode.OpIn, bytecode.OpNotIn,
		bytecode.OpJump, bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone,
		bytecode.OpGetItem, bytecode.OpBuildTuple, bytecode.OpBuildList, bytecode.OpBuildMap, bytecode.OpBuildSet, bytecode.OpReturn) {
		m[op] = true
	}
	for op := bytecode.OpAdd; op <= bytecode.OpXor; op++ {
		m[op] = true
	}
	return m
}()

var smallCalls = map[string]bool{"len": true, "abs": true, "min": true, "max": true, "isinstance": true, "int": true, "float": true, "bool": true, "ord": true, "chr": true}

// small returns what is known of the function gf when calls can have it in
// place, or nil.
func (g *generator) small(gf *genFunc) *smallFunc {
	s, ok := g.smalls[gf]
	if !ok {
		if g.smalls == nil {
			g.smalls = map[*genFunc]*smallFunc{}
		}
		g.smalls[gf] = nil
		s = g.findSmall(gf)
		g.smalls[gf] = s
	}
	return s
}

func (g *generator) findSmall(gf *genFunc) *smallFunc {
	fn := gf.fn
	if !gf.fast || gf.takesFunc || gf.loop != nil || fn.folded != nil || fn.Return.Kind == KindNever || len(fn.Code.Instrs) > 4*inlineSize || fn.Name == "__new__" {
		return nil
	}
	if slices.ContainsFunc(fn.Code.LocalsPlusKinds, func(k byte) bool { return k&(coFastCell|coFastFree) != 0 }) {
		return nil
	}
	fg := newFuncGen(g, gf)
	if fg.analyze() != nil || slices.Contains(fg.flags, true) {
		return nil
	}
	s := &smallFunc{unmade: map[int]bool{}, asks: map[int]askedObject{}, params: map[int]map[string]bool{}, done: map[int]bool{}, pure: true, depth: 1}
	fg.inlined = &inlined{of: ofCall, params: fg.sameParams(), done: s.done, depth: 1}
	if fn.Name == "__init__" {
		if s.fields = fg.onlyFields(); s.fields == 0 {
			return nil
		}
	}
	fg.inlined.unmade = map[int]*unmade{}
	for p, t := range fn.Params {
		if t.Kind == KindInstance && fg.inlined.params[p] {
			fg.inlined.unmade[p] = &unmade{}
		}
	}
	fg.findUnmade()
	for p := range fg.inlined.unmade {
		s.unmade[p] = fg.unmades[-1-p] != nil
	}
	s.fresh = fg.returnsNew()
	for pc, in := range fg.co.Instrs {
		if !fg.reach[pc] {
			continue
		}
		if !fg.isSmall(pc) || slices.ContainsFunc(fg.succs[pc], func(t int) bool { return t <= pc }) {
			return nil
		}
		s.size++
		calls := fg.callsInPlace(pc)
		for _, c := range calls {
			s.size, s.depth = s.size+c.size, max(s.depth, c.depth+1)
		}
		if s.size > inlineSize || s.depth > inlineDepth {
			return nil
		}
		if calls != nil || smallOps[in.Op] || in.Op == bytecode.OpLoadMethod || in.Op == bytecode.OpCall && fg.fn.Instrs[pc].Call.Kind != CallTypeMethod || fg.fieldRuns[pc] != nil {
			continue
		}
		if in.Op == bytecode.OpStoreAttr && fg.unmadeAt != nil && fg.unmadeAt[pc][int(in.A)] > 0 {
			continue // nothing else has the object
		}
		// Others can see what it does.
		s.pure = false
		if in.Op == bytecode.OpStoreAttr {
			s.stores = append(s.stores, fg.co.Names[in.B])
		}
		for work := slices.Clone(fg.succs[pc]); len(work) > 0; {
			q := work[len(work)-1]
			work = work[:len(work)-1]
			if s.done[q] {
				continue
			}
			s.done[q] = true
			if slices.ContainsFunc(fg.fn.Instrs[q].info.Stops, func(k StopKind) bool { return !k.framed() }) {
				return nil
			}
			work = append(work, fg.succs[q]...)
		}
	}
	for pc := range fg.co.Instrs {
		if a, ok := fg.asksObject(pc); ok && fg.reach[pc] && a.reg < len(fn.Params) && fg.inlined.params[a.reg] {
			if s.params[a.reg] == nil {
				s.params[a.reg] = map[string]bool{}
			}
			s.params[a.reg][a.member] = true
			a.loads = a.loads || s.asks[a.reg].loads
			s.asks[a.reg] = a
		}
	}
	s.members = fg.findObjects()
	s.exit = fg.exitViews(fg.objectsAt[len(fg.co.Instrs)])
	return s
}

// onlyFields returns how many attributes an __init__ gives its object, when that
// is all that it does, or 0.
func (fg *funcGen) onlyFields() int {
	if len(fg.labels) > 0 {
		return 0
	}
	fg.findRuns()
	n := 0
	for pc, in := range fg.co.Instrs {
		if !fg.reach[pc] {
			continue
		}
		if run := fg.fieldRuns[pc]; run != nil {
			if n = len(run.pcs); run.n > 0 {
				return 0
			}
			continue
		}
		if reads, _ := bytecode.RegEffects(fg.co, in); in.Op == bytecode.OpStoreAttr || slices.Contains(reads, 0) {
			return 0
		}
	}
	return n
}

// stores returns the instructions that assign attributes.
func (fg *funcGen) stores() []int {
	var pcs []int
	for pc, in := range fg.co.Instrs {
		if in.Op == bytecode.OpStoreAttr && fg.fn.Instrs[pc].Reachable {
			pcs = append(pcs, pc)
		}
	}
	return pcs
}

// roomInside is the Go of the calls that may run inside the code.
func (fg *funcGen) roomInside() string {
	if fg.inlined != nil {
		return fmt.Sprintf("room-%d", fg.inlined.depth)
	}
	return "room"
}

// sameParams returns which parameters no instruction assigns.
func (fg *funcGen) sameParams() []bool {
	same := slices.Repeat([]bool{true}, len(fg.fn.Params))
	for pc, in := range fg.co.Instrs {
		if _, writes := bytecode.RegEffects(fg.co, in); fg.fn.Instrs[pc].Reachable {
			for _, r := range writes {
				if int(r) < len(same) {
					same[r] = false
				}
			}
		}
	}
	return same
}

// isSmall reports whether the function in place can have the instruction pc.
func (fg *funcGen) isSmall(pc int) bool {
	in, ti := fg.co.Instrs[pc], fg.fn.Instrs[pc]
	if fg.callsInPlace(pc) != nil {
		return true
	}
	if ti.info.Class != opTyped || ti.rule == nil || ti.info.Flushes || ti.info.NewNames {
		return false
	}
	switch ti.info.Data.(type) {
	case *boundMethod, *classFunc, *newObject, *operatorCall, *foldSite:
		return false
	}
	switch in.Op {
	case bytecode.OpStoreAttr:
		return fg.storesObject(pc) || fg.fieldRuns[pc] != nil
	case bytecode.OpStoreItem, bytecode.OpLoadMethod:
		return true
	case bytecode.OpCall:
		return ti.Call != nil && (ti.Call.Kind == CallTypeMethod || ti.Call.Kind == CallMath || ti.Call.Kind == CallBuiltin && smallCalls[ti.Call.Name])
	case bytecode.OpLoadGlobal:
		if ti.Global == nil {
			return fg.knownVariable(pc) != nil
		}
		return fg.knownVariable(pc) != nil || ti.Global.Kind == GlobalBuiltin || ti.Global.Kind == GlobalMath || ti.Global.Kind == GlobalMathFunc || ti.Global.Kind == GlobalClass || ti.Global.Kind == GlobalFunc
	}
	return smallOps[in.Op]
}

// exitViews returns the views of held for the objects in the parameters.
func (fg *funcGen) exitViews(held heldObjects) map[int]heldView {
	out := map[int]heldView{}
	for r, h := range held {
		if h.key != "" && r < len(fg.inlined.params) && fg.inlined.params[r] {
			out[r] = h.heldView
		}
	}
	return out
}

// callsInPlace returns the functions that the call at pc has in place, or nil
// when it has not all of them.
func (fg *funcGen) callsInPlace(pc int) []*smallFunc {
	if fns, ok := fg.smalls[pc]; ok {
		return fns
	}
	if fg.smalls == nil {
		fg.smalls = map[int][]*smallFunc{}
	}
	fg.smalls[pc] = nil
	ti := fg.fn.Instrs[pc]
	if fg.g.opts.NoInline || ti.info.Class != opTyped || ti.Call == nil || ti.Call.Kind != CallFunc && ti.Call.Kind != CallMethod && ti.Call.Kind != CallNew ||
		ti.info.NoNext || fg.inPlace(pc) || fg.called[pc] {
		return nil
	}
	n, isNew := ti.info.Data.(*newObject)
	if isNew && n.fields != nil {
		return nil
	}
	size := 0
	var fns []*smallFunc
	for _, f := range ti.Call.Callees() {
		gf := fg.g.byFunc[f]
		if gf == nil || gf == fg.gf {
			return nil
		}
		s := fg.g.small(gf)
		if s == nil || fg.inlined != nil && !s.pure || isNew != (s.fields > 0) || isNew && s.fields != n.values {
			return nil
		}
		fns = append(fns, s)
		size += s.size
	}
	if len(fns) == 0 || len(fns) > 3 || fg.nsmall+size > inlineRoom {
		return nil
	}
	if fg.loop != nil {
		// The frame gets the names that a call uses.
		if used, stored := fg.namesOf(ti.Call); slices.Contains(used, true) || slices.Contains(stored, true) {
			return nil
		}
	}
	fg.nsmall += size
	fg.smalls[pc] = fns
	return fns
}

// argRegs returns the registers with the arguments of the call at pc for the
// parameters of its callee i, or -1 where a parameter gets none of them.
func (fg *funcGen) argRegs(pc, i int) []int {
	in, call, data := fg.co.Instrs[pc], fg.fn.Instrs[pc].Call, fg.fn.Instrs[pc].info.Data
	first := int(in.B) + 2
	if call.Self {
		first--
	}
	reg := func(arg int) int { return first + arg }
	if o, ok := data.(*operatorCall); ok {
		reg = func(arg int) int { return []int{int(o.self), int(o.other)}[arg] }
	} else if _, ok := data.(*boundMethod); ok && in.Op == bytecode.OpLoadAttr {
		reg = func(int) int { return int(in.B) }
	}
	sources := call.Params
	if i > 0 {
		sources = call.Others[i-1].Params
	}
	regs := make([]int, len(call.Callees()[i].Params))
	for p := range regs {
		switch {
		case sources == nil:
			regs[p] = reg(p)
		case sources[p].Kind == SourceArg:
			regs[p] = reg(sources[p].Arg)
		default:
			regs[p] = -1
		}
	}
	return regs
}

// ofCallee ends the keys of the sites of the callee i of the call at pc.
func (fg *funcGen) ofCallee(pc, i int) string {
	of := fmt.Sprintf(" of %d.%d", pc, i)
	if fg.inlined != nil {
		of = fg.inlined.of + of
	}
	return of
}

// callAsks returns the registers of whose objects the functions in place at pc
// want to know something.
func (fg *funcGen) callAsks(pc int) []askedObject {
	var asks []askedObject
	for i, s := range fg.callsInPlace(pc) {
		regs := fg.argRegs(pc, i)
		for _, p := range slices.Sorted(maps.Keys(s.asks)) {
			if a := s.asks[p]; regs[p] >= 0 {
				a.reg = regs[p]
				asks = append(asks, a)
			}
		}
	}
	return asks
}

// afterCallInPlace is objectsAfter for a call that has the functions fns in
// place.
func (fg *funcGen) afterCallInPlace(pc int, fns []*smallFunc, held heldObjects) heldObjects {
	out := maps.Clone(held)
	for _, s := range fns {
		for r, h := range out {
			for name := range h.attrs {
				if slices.Contains(s.stores, fg.co.Names[name]) {
					h.attrs = with(h.attrs, name, heldAttr{})
				}
			}
			if h.from.reg >= 0 && slices.Contains(s.stores, fg.co.Names[h.from.name]) {
				h.from = noAttr
			}
			out[r] = h
		}
	}
	// What the function has asked is there for the code after the call.
	exit, ok := fg.callExits[pc]
	if !ok && len(fns) == 1 {
		exit = map[int]heldView{}
		for p, r := range fg.argRegs(pc, 0) {
			if v, ok := fns[0].exit[p]; ok && r >= 0 {
				v.key = strings.Replace(v.key, ofCall, fg.ofCallee(pc, 0), 1)
				exit[r] = v
			}
		}
	}
	for _, r := range slices.Sorted(maps.Keys(exit)) {
		h, ok := out[r]
		switch v := exit[r]; {
		case !ok:
			out = out.set(r, heldObject{heldView: v, from: noAttr})
		case h.key == "":
			h.heldView = v
			out = out.set(r, h)
		case h.key == v.key && v.loads && !h.loads || ok && h.key != "" && v.loads && !h.loads && v.site == nil:
			h.loads = true
			out = out.set(r, h)
		}
	}
	if out == nil {
		return nil
	}
	fg.forgetWritten(pc, out)
	for r := range out {
		if !fg.needsView(pc+1, r) {
			delete(out, r)
		}
	}
	return inBoth(out, out)
}

// inline writes the call at pc of callee with the Go args of its parameters: the
// instructions of callee, and the call itself, for where they stop. ok is false
// when it has written nothing.
func (fg *funcGen) inline(pc, A int, callee calledFunc, args []string) (ok bool, err error) {
	body, tail := fg.body.Len(), fg.tail.Len()
	defer func() {
		if fg.costs == nil {
			fg.costs = map[int]int{}
		}
		fg.costs[pc] += goNodes(fg.body.String()[body:]) + goNodes(fg.tail.String()[tail:])
	}()
	i := slices.IndexFunc(fg.fn.Instrs[pc].Call.Callees(), func(f *Function) bool { return fg.g.byFunc[f] == callee.gf })
	pre, regs := callee.at("i", pc)+"_", fg.argRegs(pc, i)
	sub := newFuncGen(fg.g, callee.gf)
	sub.viewSites, sub.keepsNone = fg.viewSites, fg.keepsNone
	sub.inlined = &inlined{of: fg.ofCallee(pc, i), params: sub.sameParams(), done: fg.callsInPlace(pc)[i].done, depth: 1}
	if fg.inlined != nil {
		sub.inlined.depth = fg.inlined.depth + 1
	}
	// The object that the call need not make goes to its variables, or to others
	// first, while a register still has the one of the turn before there.
	made := fg.unmadeBy(pc)
	to := made
	if made != nil {
		if fg.inlined == nil || made != fg.inlined.result { // that has variables of the caller
			fg.declareUnmade(made)
		}
		for _, u := range fg.unmadeAt[pc] {
			if u == pc+1 {
				to = fg.newUnmade(pc, made.n, "s")
				fg.declareUnmade(to)
				break
			}
		}
	}
	for p, r := range regs {
		if u := (*unmade)(nil); r >= 0 {
			if u = fg.unmadeIn(pc, r); u != nil {
				if sub.inlined.unmade == nil {
					sub.inlined.unmade = map[int]*unmade{}
				}
				sub.inlined.unmade[p] = u
			}
		}
	}
	take := fg.apart(func() {
		if made != nil && callee.site != "" {
			sub.inlined.stops = true
			run := &fieldRun{pcs: sub.stores()}
			values := fg.declare(pre+run.values(), fmt.Sprintf("*[%d]aotrt.Value", len(run.pcs)))
			fg.line("%s, %s = aotrt.NewPlan(ts, &%s, &%s), &%s", to.plan, values, callee.site, sub.runSite(run).name, to.values)
			forced := ""
			if fg.g.opts.ForceStops {
				forced = "aotForced()"
			}
			fg.line("if %s {\ngoto %s%s\n}", anyOf(forced, to.plan+" == nil"), pre, inlineStopped)
		} else if made != nil {
			sub.inlined.result = to
		} else if callee.site != "" {
			// The object, with the attributes that the function gives it.
			sub.inlined.stops = true
			run := &fieldRun{pcs: sub.stores()}
			values := fg.declare(pre+run.values(), fmt.Sprintf("*[%d]aotrt.Value", len(run.pcs)))
			fg.line("%s, %s = aotrt.NewFields[[%d]aotrt.Value](ts, &%s, &%s)", callee.obj, values, len(run.pcs), callee.site, sub.runSite(run).name)
			forced := ""
			if fg.g.opts.ForceStops {
				forced = "aotForced()"
			}
			fg.line("if %s {\ngoto %s%s\n}", anyOf(forced, values+" == nil"), pre, inlineStopped)
		}
		for p, x := range args {
			k := sub.fn.Params[p].Kind
			if len(layouts[k].vars) == 0 {
				continue // a None
			}
			if sub.inlined.unmade[p] == nil && (made == nil || x != callee.obj) {
				fg.line("%s = %s", fg.declare(pre+sub.localName(p), goType(k)), x)
			}
			if regs[p] < 0 || !sub.inlined.params[p] || !holdsObject(k) {
				continue
			}
			// What the code has of the argument.
			h := fg.objects[regs[p]]
			if h.key == "" {
				continue
			}
			own := heldObject{heldView: h.heldView, from: noAttr}
			copyView := func(to, from attrOf, v heldView) {
				if v.key != "" {
					fg.line("%s = %s", fg.declare(pre+"vw"+to.varOf(), "*aotrt.View"), fg.viewVar(from))
				}
				if v.loads {
					fg.line("%s = %s", fg.declare(pre+"vs"+to.varOf(), "[]aotrt.Value"), fg.valuesVar(from))
				}
			}
			copyView(itself(p), itself(regs[p]), h.heldView)
			for _, name := range slices.Sorted(maps.Keys(h.attrs)) {
				n, a := slices.Index(sub.co.Names, fg.co.Names[name]), h.attrs[name]
				if n < 0 {
					continue
				}
				from, to := attrOf{regs[p], name}, attrOf{p, int32(n)}
				fg.line("%s = %s", fg.declare(pre+"a"+to.varOf()+layouts[a.kind].vars[0].suffix, goType(a.kind)), fg.attrVar(from, a.kind))
				copyView(to, from, a.heldView)
				own.attrs = with(own.attrs, int32(n), a)
			}
			sub.inlined.entry = sub.inlined.entry.set(p, own)
		}
	})
	if err := sub.generate(); err != nil {
		return false, fmt.Errorf("%s in place: %w", callee.gf.fn.QualName, err)
	}
	fg.noRoom = fg.noRoom || sub.noRoom
	if sub.inlined.late || sub.exits.Len() > 0 {
		fg.smalls[pc] = nil
		if fg.inlined != nil {
			fg.inlined.late = true
		}
		return false, nil
	}
	if callee.name != nil || callee.value {
		fg.gf.addCall(callee.gf)
	}
	// Its variables and labels get names of their own.
	own := map[string]bool{inlineReturned: true, inlineStopped: true}
	for name, typ := range sub.vars {
		if name == "views" {
			fg.use(name, typ)
			continue
		}
		own[name] = true
		fg.declare(pre+name, typ)
	}
	for name := range sub.params {
		own[name] = true
	}
	code, stops := sub.head.String()+sub.body.String(), sub.tail.String()
	for _, m := range goLabels.FindAllStringSubmatch(code+stops, -1) {
		own[m[1]] = m[1] != "default"
	}
	held := fg.objects
	added := fg.apart(func() { fg.findViews(pc) }) // an attribute was added to an object
	fg.objects = held
	rename := func(code string) string {
		return strings.ReplaceAll(renameGo(code, func(name string) string {
			if own[name] {
				return pre + name
			}
			return name
		}), addedHere, added)
	}
	fg.body.WriteString(take)
	fg.body.WriteString(rename(code))
	fg.tail.WriteString(rename(stops))
	fg.line("%s%s:", pre, inlineReturned)
	if fg.g.opts.Counters {
		fg.line("aotCountEnter(%d)", callee.gf.index)
	}

	exit := map[int]heldView{}
	if views := sub.exitViews(sub.atLabel(len(sub.co.Instrs))); len(fg.callsInPlace(pc)) == 1 {
		for _, p := range slices.Sorted(maps.Keys(views)) {
			r, v := regs[p], views[p]
			if r < 0 || r == A {
				continue
			}
			h, ok := fg.objects[r]
			if !ok {
				h.from = noAttr
			}
			if !fg.needsView(pc+1, r) && h.from.reg < 0 || h.key != "" && (h.loads || !v.loads || h.site != v.site) {
				continue
			}
			exit[r] = v
			for _, to := range []attrOf{itself(r), h.from} {
				if to.reg < 0 {
					continue
				}
				fg.line("%s = %svw%d", fg.viewVar(to), pre, p)
				if v.loads {
					fg.line("%s = %svs%d", fg.valuesVar(to), pre, p)
				}
			}
		}
	}
	if fg.callExits == nil {
		fg.callExits = map[int]map[int]heldView{}
	}
	fg.callExits[pc] = exit
	k, result := callee.result(), ""
	if made != nil {
		if to != made {
			fg.line("%s, %s = %s, %s", made.plan, made.values, to.plan, to.values)
		}
		fg.bind(A)
	} else if callee.obj != "" {
		result = callee.obj
	} else if len(layouts[k].vars) > 0 {
		result = fg.use(pre+inlineResult, goType(k))
	}
	if made == nil {
		fg.assignResult(pc, A, k, result)
	}
	if !sub.inlined.stops {
		return true, nil
	}
	if fg.inlined != nil {
		fmt.Fprintf(&fg.tail, "%s%s:\n%s\n", pre, inlineStopped, fg.jumpToStop(StopCallLeft, pc))
		return true, nil
	}
	fg.line("%s%s:", pre, inlineCalled)
	slow := fg.apart(func() {
		fg.makeArgs(pc)
		if err = fg.makeCall(pc, A, callee, args); err == nil {
			stop := func() string { return fg.moves(pc, pc+1) + fg.jumpToStop(StopCallResult, pc+1) }
			fg.body.WriteString(fg.takeAgain(pc, fg.objectsAfter(pc, fg.objects), stop))
		}
	})
	fmt.Fprintf(&fg.tail, "%s%s:\n%sgoto %s%s\n", pre, inlineStopped, slow, pre, inlineCalled)
	return true, err
}

// returnInPlace writes the return of a function in place.
func (fg *funcGen) returnInPlace(pc, A int) {
	fg.body.WriteString(fg.provide(len(fg.co.Instrs), fg.objects))
	u := fg.unmadeIn(pc, A)
	if u != nil && u != fg.inlined.result {
		fg.body.WriteString(u.make())
	}
	if k := fg.fn.Return.Kind; len(layouts[k].vars) > 0 && (u == nil || u != fg.inlined.result) {
		x := ""
		if goType(k) == "aotrt.Value" {
			x = fg.box(pc, A)
		} else {
			x = fg.data(pc, A)
		}
		fg.line("%s = %s", fg.declare(inlineResult, goType(k)), x)
	}
	fg.line("goto %s", inlineReturned)
}

// The labels of a call in place: where its instructions return, where they stop,
// and where the call has been made. The result is in inlineResult.
const (
	inlineReturned = "returned"
	inlineStopped  = "stopped"
	inlineCalled   = "called"
	inlineResult   = "result"
)

var goLabels = regexp.MustCompile(`(?m)^(\w+):$`)

// renameGo returns the Go code with the identifiers that are no selectors as name
// returns them.
func renameGo(code string, name func(string) string) string {
	var b strings.Builder
	for i := 0; i < len(code); {
		c, start := code[i], i
		switch {
		case c == '"' || c == '\'' || c == '`':
			for i++; i < len(code) && code[i] != c; i++ {
				if code[i] == '\\' && c != '`' {
					i++
				}
			}
			i++
			b.WriteString(code[start:min(i, len(code))])
		case c == '/' && i+1 < len(code) && code[i+1] == '/':
			for i < len(code) && code[i] != '\n' {
				i++
			}
			b.WriteString(code[start:i])
		case isIdent(c):
			for i < len(code) && isIdent(code[i]) {
				i++
			}
			if x := code[start:i]; start > 0 && code[start-1] == '.' {
				b.WriteString(x)
			} else {
				b.WriteString(name(x))
			}
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
