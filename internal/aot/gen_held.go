package aot

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file finds which views of objects, and which of their attributes, the
// code has in variables before an instruction, so that it asks for them once:
// also where ways come together, and in a loop.
//
// What the code has of the object in a register is good until the register gets
// another value or other code can run. An assignment to an attribute can be one
// to the attribute of another register, which can hold the same object.
//
// The generator writes the instructions in their order, and knows what the code
// has as it goes (funcGen.objects). At a label the code has what this analysis
// says (objectsAt): what every way to the label has. A way that has less gets
// the rest where it jumps (provide), so that a mistake of the analysis would
// cost time, but never give a wrong value. The entry of a loop is such a way:
// what each turn of the loop leaves in the variables is there in the first one
// too.

// heldView is a view that the code has in a variable.
type heldView struct {
	// key says which places share a site: those that expect the same class, or,
	// for a class with others in its family, those that ask for the same
	// register too. A place where no class is known has a site of its own. key is
	// "" for no view, and site is nil in the analysis.
	key  string
	site *siteGen
	// loads says that the code has the values of the attributes too.
	loads bool
}

// heldObject is what the code has of the object in a register.
type heldObject struct {
	heldView
	// attrs are the attributes that have a variable, by their names. A map of a
	// heldObject never changes.
	attrs map[int32]heldAttr
	// from is the attribute whose variable has the same object, if any: from.reg
	// is -1 for none.
	from attrOf
}

// heldAttr is an attribute in a variable: the kind that it has there, and what
// the code has of the object that it is.
type heldAttr struct {
	kind Kind
	heldView
}

// heldObjects are the objects by the registers.
type heldObjects map[int]heldObject

// attrOf is an attribute of the object in a register.
type attrOf struct {
	reg  int
	name int32
}

// noAttr is no attribute, and itself the object in the register r.
var noAttr = attrOf{-1, -1}

func itself(r int) attrOf { return attrOf{r, -1} }

// varOf ends the names of the variables of what the code has of the object that
// a is.
func (a attrOf) varOf() string {
	if a.name < 0 {
		return strconv.Itoa(a.reg)
	}
	return fmt.Sprintf("%d_%d", a.reg, a.name)
}

// viewVar and valuesVar are the variables of the view of an object and of the
// values of its attributes, and attrVar that of an attribute.
func (fg *funcGen) viewVar(a attrOf) string   { return fg.use("vw"+a.varOf(), "*aotrt.View") }
func (fg *funcGen) valuesVar(a attrOf) string { return fg.use("vs"+a.varOf(), "[]aotrt.Value") }

func (fg *funcGen) attrVar(a attrOf, k Kind) string {
	return fg.use("a"+a.varOf()+layouts[k].vars[0].suffix, goType(k))
}

// attrKind returns the kind with which a variable has an attribute of kind k,
// or KindNever when no variable has it.
func attrKind(k Kind) Kind {
	switch {
	case k.IsAny():
		return KindObject
	case k == KindNever || k.isStatic() || k.isIter() || len(layouts[k].vars) != 1 || layouts[k].box == "" || layouts[k].as == "":
		return KindNever
	}
	return k
}

// sameVar returns the kind that a variable has where it has the kind a on one
// way and b on another, or KindNever where these are two variables.
func sameVar(a, b Kind) Kind {
	switch {
	case a == b:
		return a
	case goType(a) == "aotrt.Value" && goType(b) == "aotrt.Value":
		return KindObject
	}
	return KindNever
}

// askedObject is what an instruction wants to know of an object.
type askedObject struct {
	reg    int
	member string // what the site has a member for
	loads  bool   // it takes the values
}

// asksObject returns what the instruction pc wants to know of an object. ok is
// false for nothing.
func (fg *funcGen) asksObject(pc int) (a askedObject, ok bool) {
	in, ti := fg.co.Instrs[pc], fg.fn.Instrs[pc]
	if ti.info.Class != opTyped || ti.rule == nil || ti.info.NoNext {
		return a, false
	}
	switch in.Op {
	case bytecode.OpLoadAttr:
		if m, ok := ti.info.Data.(*boundMethod); ok {
			return askedObject{int(in.B), "get " + m.name, false}, true
		}
		return askedObject{int(in.B), "load " + fg.co.Names[in.C], true}, fg.loadsObject(pc)
	case bytecode.OpStoreAttr:
		return askedObject{int(in.A), "store " + fg.co.Names[in.B], true}, fg.storesObject(pc) && fg.fieldRuns[pc] == nil
	case bytecode.OpLoadMethod:
		m, ok := ti.info.Data.(*boundMethod)
		return askedObject{int(in.B), "call " + fg.co.Names[in.C], false}, ok && !m.super && !m.exception
	case bytecode.OpLoadSuperAttr:
		m, ok := ti.info.Data.(*boundMethod)
		return askedObject{int(in.B) + 2, "super " + strconv.Itoa(pc), false}, ok && !m.exception
	case bytecode.OpCall:
		return askedObject{int(in.B) + 2, "isinstance " + strconv.Itoa(pc), false}, fg.testsClass(pc)
	}
	if o, ok := ti.info.Data.(*operatorCall); ok {
		return askedObject{int(o.self), "operator " + in.Op.String(), false}, true
	}
	return a, false
}

// loadsObject reports whether the instruction pc loads an attribute of an object
// whose class has no other form for it (emitObjectLoad).
func (fg *funcGen) loadsObject(pc int) bool {
	in, ti := fg.co.Instrs[pc], fg.fn.Instrs[pc]
	return in.Op == bytecode.OpLoadAttr && ti.info.Class == opTyped && ti.info.Data == nil && ti.Attr == "" && !ti.info.NoNext && holdsObject(fg.kind(pc, int(in.B)))
}

// storesObject is loadsObject for an assignment (emitObjectStore).
func (fg *funcGen) storesObject(pc int) bool {
	in, ti := fg.co.Instrs[pc], fg.fn.Instrs[pc]
	return in.Op == bytecode.OpStoreAttr && ti.info.Class == opTyped && !ti.info.NoNext && holdsObject(fg.kind(pc, int(in.A)))
}

func holdsObject(k Kind) bool { return k == KindInstance || k == KindOptional || k == KindObject }

// testsClass reports whether the instruction pc is a call of isinstance with a
// class of the program (emitIsInstance).
func (fg *funcGen) testsClass(pc int) bool {
	ti := fg.fn.Instrs[pc]
	if ti.Call == nil || ti.Call.Kind != CallBuiltin || ti.Call.Name != "isinstance" {
		return false
	}
	_, builtin := ti.info.Data.(*builtinCall)
	return !builtin && holdsObject(fg.kind(pc, int(fg.co.Instrs[pc].B)+2))
}

// makesObject reports whether the code is that of a function whose first argument
// gets its attributes in it.
func (fg *funcGen) makesObject() bool {
	return fg.loop == nil && (fg.gf.fn.Name == "__init__" || fg.gf.fn.Name == "__new__")
}

// siteKey is the heldObject.key of a place, the instruction pc, that asks for the
// object in register r and finds none held.
func (fg *funcGen) siteKey(pc, r int) string {
	of := ""
	if fg.inlined != nil {
		of = fg.inlined.of
	}
	t := fg.slot(pc, r).Type
	if t.Kind == KindOptional {
		t = *t.Elem
	}
	if t.Kind == KindInstance && !(fg.makesObject() && r == 0) {
		key := t.Name
		switch c := t.class; {
		case c == nil:
			key = fmt.Sprintf("%s in %d%s", key, r, of)
		case len(c.bases)+len(c.subs) > 0:
			// Two registers can have objects of two classes all the time.
			for len(c.bases) > 0 {
				c = c.bases[0]
			}
			key = fmt.Sprintf("%s in %d%s", c.key, r, of)
		}
		if !fg.manyMembers[key] {
			return key
		}
	}
	return fmt.Sprintf("at %d%s", pc, of)
}

// forgetsObjects reports whether the code has nothing of any object after the
// instruction pc, since other code can run in it.
func (fg *funcGen) forgetsObjects(pc int) bool {
	ti := fg.fn.Instrs[pc]
	if fg.callsInPlace(pc) != nil {
		return false
	}
	if ti.info.Class != opTyped || ti.rule == nil || ti.info.Flushes || ti.info.NewNames || ti.info.NoNext {
		return true
	}
	if c := ti.Call; c != nil {
		return c.ref != nil || c.Func != nil || c.Kind == CallFunc || c.Kind == CallMethod
	}
	return ti.info.Call != nil
}

// asksAgain reports whether the instruction pc drops what the code has of the
// objects before it asks: a view can be older than the check of the names.
func (fg *funcGen) asksAgain(pc int) bool {
	return fg.framed() && (fg.co.Instrs[pc].Op == bytecode.OpLoadSuperAttr || fg.testsClass(pc))
}

// objectsAfter returns what the code has after the instruction pc, where it has
// held when it has asked for what the instruction wants to know.
func (fg *funcGen) objectsAfter(pc int, held heldObjects) heldObjects {
	if fns := fg.callsInPlace(pc); fns != nil {
		return fg.afterCallInPlace(pc, fns, held)
	}
	if len(held) == 0 || fg.forgetsObjects(pc) {
		return nil
	}
	in, out := fg.co.Instrs[pc], maps.Clone(held)
	forget := func() { fg.forgetWritten(pc, out) }
	switch {
	case in.Op == bytecode.OpMove:
		h, ok := held[int(in.B)]
		if forget(); ok && fg.needsView(pc+1, int(in.A)) {
			attrs := h.attrs
			h.attrs = nil
			for name, a := range attrs {
				if fg.keeps(h, int(in.A), name) {
					h.attrs = with(h.attrs, name, a)
				}
			}
			if h.from.reg == int(in.A) {
				h.from = noAttr
			}
			out[int(in.A)] = h
		}
	case fg.loadsObject(pc):
		h, k := held[int(in.B)], attrKind(fg.fn.Instrs[pc].info.Writes[0].Type.Kind)
		a, has := h.attrs[in.C]
		if has = has && fits(a.kind, fg.fn.Instrs[pc].info.Writes[0].Type.Kind); !has {
			a = heldAttr{kind: k}
		}
		forget()
		from := attrOf{int(in.B), in.C}
		switch {
		case in.A == in.B:
			from = noAttr
		case !has && (k == KindNever || !fg.keeps(h, from.reg, in.C)):
			from = noAttr
		case !has:
			h := out[from.reg]
			h.attrs = with(h.attrs, in.C, a)
			out[from.reg] = h
		}
		if k == KindObject && (from.reg >= 0 || a.key != "") && fg.needsView(pc+1, int(in.A)) {
			out[int(in.A)] = heldObject{heldView: a.heldView, from: from}
		}
	case in.Op == bytecode.OpStoreAttr:
		if run := fg.fieldRuns[pc]; run != nil {
			if pc == run.pcs[len(run.pcs)-1] && fg.inlined == nil {
				return nil
			}
			break
		}
		if fg.makesObject() {
			return nil // it adds an attribute, as a rule
		}
		for r, h := range out {
			h.attrs = with(h.attrs, in.B, heldAttr{})
			if h.from.name == in.B {
				h.from = noAttr
			}
			out[r] = h
		}
		A, C := int(in.A), int(in.C)
		h := out[A]
		if k := attrKind(fg.kind(pc, C)); k != KindNever && fg.keeps(h, A, in.B) {
			a := heldAttr{kind: k}
			if k == KindObject && C != A {
				value, ok := out[C]
				if a.heldView = value.heldView; ok || fg.needsView(pc+1, C) {
					value.from = attrOf{A, in.B}
					out[C] = value
				}
			}
			h.attrs = with(h.attrs, in.B, a)
			out[A] = h
		}
	default:
		forget()
	}
	return out
}

// forgetWritten takes out of held what the code has of the registers that the
// instruction pc writes.
func (fg *funcGen) forgetWritten(pc int, held heldObjects) {
	_, writes := bytecode.RegEffects(fg.co, fg.co.Instrs[pc])
	for _, w := range fg.fn.Instrs[pc].info.Writes {
		writes = append(writes, w.Reg)
	}
	for _, r := range writes {
		delete(held, int(r))
	}
	for r, h := range held {
		if h.from.reg >= 0 && containsReg(writes, int32(h.from.reg)) {
			h.from = noAttr
			held[r] = h
		}
	}
}

// fits reports whether a variable that has the kind has gives a value of kind k.
func fits(has, k Kind) bool { return has != KindNever && (has == k || k.IsAny()) }

// keeps reports whether the attribute name of the object h in register r gets a
// variable. The site has a member for its load then, or room for one.
func (fg *funcGen) keeps(h heldObject, r int, name int32) bool {
	return !fg.keepsNone && h.key != "" && !strings.HasPrefix(h.key, "at ") && fg.keepsAttr[attrOf{r, name}]
}

// with returns attrs with a for name, or without the name for the zero a.
func with(attrs map[int32]heldAttr, name int32, a heldAttr) map[int32]heldAttr {
	if attrs[name] == a {
		return attrs
	}
	attrs = maps.Clone(attrs)
	if attrs == nil {
		attrs = map[int32]heldAttr{}
	}
	if attrs[name] = a; a.kind == KindNever {
		delete(attrs, name)
	}
	return attrs
}

// and returns the view that the code has where it has v on one way and o on
// another.
func (v heldView) and(o heldView) heldView {
	if v.key != o.key {
		return heldView{}
	}
	v.loads = v.loads && o.loads
	return v
}

// inBoth returns what the code has where it has a on one way and b on another.
func inBoth(a, b heldObjects) heldObjects {
	out := heldObjects{}
	for r, h := range a {
		o, ok := b[r]
		if !ok {
			continue
		}
		if h.from != o.from {
			h.from = noAttr
		}
		if h.heldView = h.and(o.heldView); h.key == "" {
			// The attributes come with the view.
			h.attrs = nil
		}
		for name, x := range h.attrs {
			y := o.attrs[name]
			x.kind, x.heldView = sameVar(x.kind, y.kind), x.and(y.heldView)
			if y.kind == KindNever || x.kind == KindNever {
				x = heldAttr{}
			}
			h.attrs = with(h.attrs, name, x)
		}
		if h.key != "" || h.from.reg >= 0 {
			out[r] = h
		}
	}
	for r, h := range out {
		// The object of an attribute that has no variable any more.
		if h.from.reg >= 0 && out[h.from.reg].attrs[h.from.name].kind == KindNever {
			h.from = noAttr
			if out[r] = h; h.key == "" {
				delete(out, r)
			}
		}
	}
	return out
}

func sameObjects(a, b heldObjects) bool {
	return maps.EqualFunc(a, b, func(x, y heldObject) bool {
		return x.heldView == y.heldView && x.from == y.from && maps.Equal(x.attrs, y.attrs)
	})
}

// ask returns held with the view of the object in register r, which a wants to
// know something of at the instruction pc.
func (fg *funcGen) ask(pc int, a askedObject, held heldObjects) heldObjects {
	h, ok := held[a.reg]
	if ok && h.key != "" && (h.loads || !a.loads) {
		return held
	}
	if !ok {
		h.from = noAttr
	}
	if h.key == "" {
		h.heldView, h.attrs = heldView{key: fg.siteKey(pc, a.reg)}, nil
	}
	h.loads = h.loads || a.loads
	return held.set(a.reg, h)
}

// set returns held with h for register r, whose view the variable of the same
// object has too.
func (held heldObjects) set(r int, h heldObject) heldObjects {
	out := maps.Clone(held)
	if out == nil {
		out = heldObjects{}
	}
	out[r] = h
	if h.from.reg >= 0 {
		of := out[h.from.reg]
		a := of.attrs[h.from.name]
		a.heldView = h.heldView
		of.attrs = with(of.attrs, h.from.name, a)
		out[h.from.reg] = of
	}
	return out
}

// findObjects finds what the code has at its labels, and returns what the code
// asks for, by the keys of the sites.
func (fg *funcGen) findObjects() (members map[string]map[string]bool) {
	if fg.viewSites == nil {
		fg.viewSites = map[string]*siteGen{}
	}
	members = map[string]map[string]bool{}
	add := func(key string, more ...string) {
		if members[key] == nil {
			members[key] = map[string]bool{}
		}
		for _, m := range more {
			members[key][m] = true
		}
	}
	loads := map[attrOf]int{}
	asks := false
	for pc := range fg.co.Instrs {
		if !fg.reach[pc] {
			continue
		}
		for i, s := range fg.callsInPlace(pc) {
			for key, m := range s.members {
				add(strings.Replace(key, ofCall, fg.ofCallee(pc, i), 1), slices.Collect(maps.Keys(m))...)
			}
			for p, r := range fg.argRegs(pc, i) {
				if m := s.params[p]; m != nil && r >= 0 {
					add(fg.siteKey(pc, r), slices.Collect(maps.Keys(m))...)
					asks = true
				}
			}
		}
		a, ok := fg.asksObject(pc)
		if !ok {
			continue
		}
		asks = true
		add(fg.siteKey(pc, a.reg), a.member)
		if fg.loadsObject(pc) && attrKind(fg.fn.Instrs[pc].info.Writes[0].Type.Kind) != KindNever {
			loads[attrOf{a.reg, fg.co.Instrs[pc].C}]++
		} else if fg.storesObject(pc) {
			// The value can be loaded again. Alone it is of no use.
			loads[attrOf{a.reg, fg.co.Instrs[pc].B}] += 0
		}
	}
	if !asks {
		return members
	}
	fg.manyMembers, fg.keepsAttr = map[string]bool{}, map[attrOf]bool{}
	for key, m := range members {
		fg.manyMembers[key] = len(m) > maxSiteMembers
	}
	for a, n := range loads {
		if n > 1 {
			fg.keepsAttr[a] = true
		}
	}
	for pc := range fg.co.Instrs {
		// A load after an assignment.
		if fg.reach[pc] && fg.storesObject(pc) {
			if in := fg.co.Instrs[pc]; loads[attrOf{int(in.A), in.B}] > 0 {
				fg.keepsAttr[attrOf{int(in.A), in.B}] = true
			}
		}
	}
	fg.findNeeds()
	if len(fg.labels) == 0 && fg.inlined == nil {
		return members
	}
	turns, early := fg.loopObjects(), map[int]heldObjects{}
	for {
		at, ways := fg.flowObjects(turns, early)
		fg.objectsAt = at
		again := false
		for way, held := range ways {
			// What a loop has at its start in the first turn has to be there after
			// each other one.
			if first := turns[way[1]]; way[0] >= way[1] && len(first) > 0 {
				if both := inBoth(first, held); !sameObjects(both, first) {
					turns[way[1]], again = both, true
				}
			}
			// A view that is asked for right after a label, and that one way to it
			// has, is asked for on the others instead.
			for r, a := range fg.askedFirst(way[1]) {
				if h := held[r]; h.key == a.key && !(at[way[1]][r].key == a.key && (at[way[1]][r].loads || !a.loads)) && early[way[1]][r].key == "" {
					if early[way[1]] == nil {
						early[way[1]] = heldObjects{}
					}
					early[way[1]][r], again = heldObject{heldView: a, from: noAttr}, true
				}
			}
		}
		if !again {
			break
		}
	}
	for s, held := range fg.objectsAt {
		for r := range held {
			if !fg.needsView(s, r) {
				delete(held, r)
			}
		}
		fg.objectsAt[s] = inBoth(held, held)
	}
	return members
}

// findNeeds finds which objects the code asks something about later on before it
// forgets them or their register gets another value (needsView).
func (fg *funcGen) findNeeds() {
	fg.needs = make([][]uint64, len(fg.co.Instrs))
	words := (fg.nreg + 63) / 64
	for changed := true; changed; {
		changed = false
		for pc := len(fg.co.Instrs) - 1; pc >= 0; pc-- {
			if !fg.reach[pc] {
				continue
			}
			in, need := fg.co.Instrs[pc], make([]uint64, words)
			if !fg.forgetsObjects(pc) {
				for _, s := range fg.succs[pc] {
					for i, w := range fg.needs[s] {
						need[i] |= w
					}
				}
			}
			_, writes := bytecode.RegEffects(fg.co, in)
			moved := in.Op == bytecode.OpMove && need[in.A/64]&(1<<(in.A%64)) != 0
			for _, r := range writes {
				need[r/64] &^= 1 << (r % 64)
			}
			if moved {
				need[in.B/64] |= 1 << (in.B % 64)
			}
			if fg.asksAgain(pc) {
				clear(need)
			} else if a, ok := fg.asksObject(pc); ok {
				need[a.reg/64] |= 1 << (a.reg % 64)
			}
			for _, a := range fg.callAsks(pc) {
				need[a.reg/64] |= 1 << (a.reg % 64)
			}
			if fg.inlined != nil && in.Op == bytecode.OpReturn {
				for r := range fg.inlined.params {
					if fg.needsView(len(fg.co.Instrs), r) {
						need[r/64] |= 1 << (r % 64)
					}
				}
			}
			if !slices.Equal(need, fg.needs[pc]) {
				fg.needs[pc], changed = need, true
			}
		}
	}
}

// needsView reports whether the code asks something about the object in register
// r at the instruction pc or later.
func (fg *funcGen) needsView(pc, r int) bool {
	if fg.inlined != nil && pc == len(fg.co.Instrs) {
		return r < len(fg.inlined.params) && fg.inlined.params[r] // the caller can
	}
	return pc < len(fg.needs) && fg.needs[pc] != nil && fg.needs[pc][r/64]&(1<<(r%64)) != 0
}

// askedFirst returns the views that the code asks for after the label s before
// it jumps, for the objects that the registers have at s.
func (fg *funcGen) askedFirst(s int) map[int]heldView {
	if s == len(fg.co.Instrs) {
		return nil
	}
	if out, ok := fg.firsts[s]; ok {
		return out
	}
	var out map[int]heldView
	var written []int32
	for pc := s; fg.reach[pc] && (pc == s || !fg.labels[pc]); pc++ {
		if a, ok := fg.asksObject(pc); ok && !fg.asksAgain(pc) && !containsReg(written, int32(a.reg)) {
			v, ok := out[a.reg]
			if !ok {
				v.key = fg.siteKey(pc, a.reg)
			}
			if v.loads = v.loads || a.loads; !strings.HasPrefix(v.key, "at ") {
				if out == nil {
					out = map[int]heldView{}
				}
				out[a.reg] = v
			}
		}
		if fg.forgetsObjects(pc) || fg.asksAgain(pc) || !slices.Equal(fg.succs[pc], []int{pc + 1}) {
			break
		}
		_, writes := bytecode.RegEffects(fg.co, fg.co.Instrs[pc])
		written = append(written, writes...)
	}
	if fg.firsts == nil {
		fg.firsts = map[int]map[int]heldView{}
	}
	fg.firsts[s] = out
	return out
}

// loopObjects returns what the code could have at the start of each loop: the
// views of the objects that the loop asks for, and the attributes that it loads
// before anything else.
func (fg *funcGen) loopObjects() map[int]heldObjects {
	last := map[int]int{} // of the instructions that jump back, by where they jump
	for pc := range fg.co.Instrs {
		if fg.reach[pc] {
			for _, s := range fg.succs[pc] {
				if s <= pc {
					last[s] = max(last[s], pc)
				}
			}
		}
	}
	out := map[int]heldObjects{}
	for h, end := range last {
		held := heldObjects{}
		known := func(r int) bool {
			s := fg.slot(h, r)
			return fg.needsView(h, r) && s.Type.Kind == KindInstance && s.Binding == Set
		}
		for pc := h; pc <= end; pc++ {
			if !fg.reach[pc] {
				continue
			}
			asks := fg.callAsks(pc)
			if a, ok := fg.asksObject(pc); ok {
				asks = append(asks, a)
			}
			for _, a := range asks {
				if !known(a.reg) {
					continue
				}
				o, ok := held[a.reg]
				if !ok {
					o.key, o.from = fg.siteKey(pc, a.reg), noAttr
				}
				o.loads = o.loads || a.loads
				held[a.reg] = o
			}
		}
		written := map[int]bool{}
		for pc := h; pc <= end && (pc == h || !fg.labels[pc]) && fg.reach[pc] && !fg.forgetsObjects(pc) && len(fg.succs[pc]) == 1; pc++ {
			in := fg.co.Instrs[pc]
			if in.Op == bytecode.OpStoreAttr {
				break
			}
			if fg.loadsObject(pc) {
				a := attrOf{int(in.B), in.C}
				k := attrKind(fg.fn.Instrs[pc].info.Writes[0].Type.Kind)
				if o, ok := held[a.reg]; ok && !written[a.reg] && in.A != in.B && k != KindNever && !strings.HasPrefix(o.key, "at ") && !fg.keepsNone {
					fg.keepsAttr[a] = true
					o.attrs = with(o.attrs, a.name, heldAttr{kind: k})
					held[a.reg] = o
				}
			}
			_, writes := bytecode.RegEffects(fg.co, in)
			for _, r := range writes {
				written[int(r)] = true
			}
		}
		if len(held) > 0 {
			out[h] = held
		}
	}
	return out
}

// flowObjects returns what the code has at each label, which are turns and early
// at least, and what it has where it jumps there, by the instruction and the
// label.
func (fg *funcGen) flowObjects(turns, early map[int]heldObjects) (at map[int]heldObjects, ways map[[2]int]heldObjects) {
	at, ways = map[int]heldObjects{}, map[[2]int]heldObjects{}
	seen := map[int]bool{}
	var work []int
	come := func(s int, held heldObjects) {
		for _, more := range []heldObjects{turns[s], early[s]} {
			// Where the code has less, it gets the rest (provide).
			for r, first := range more {
				h, ok := held[r]
				if !ok {
					h.from = noAttr
				}
				if h.key != first.key {
					h.heldView, h.attrs = first.heldView, nil
				}
				h.loads = h.loads || first.loads
				for name, a := range first.attrs {
					if h.attrs[name].kind == KindNever {
						h.attrs = with(h.attrs, name, a)
					}
				}
				held = held.set(r, h)
			}
		}
		if seen[s] {
			both := inBoth(at[s], held)
			if sameObjects(both, at[s]) {
				return
			}
			held = both
		}
		if at[s], seen[s] = held, true; !slices.Contains(work, s) {
			work = append(work, s)
		}
	}
	start := 0
	if fg.loop != nil {
		start = fg.loop.Header
	}
	if fg.inlined != nil {
		come(start, fg.inlined.entry)
	} else {
		come(start, nil)
	}
	for len(work) > 0 {
		pc := work[0]
		work = work[1:]
		if pc == len(fg.co.Instrs) {
			continue
		}
		for held := at[pc]; ; pc++ {
			if fg.asksAgain(pc) {
				held = nil
			}
			if a, ok := fg.asksObject(pc); ok {
				held = fg.ask(pc, a, held)
			}
			if fg.inlined != nil && fg.co.Instrs[pc].Op == bytecode.OpReturn {
				// The label behind the code stands for the return.
				at := heldObjects{}
				for r, v := range fg.exitViews(held) {
					at[r] = heldObject{heldView: v, from: noAttr}
				}
				ways[[2]int{pc, len(fg.co.Instrs)}] = at
				come(len(fg.co.Instrs), at)
				break
			}
			held = fg.objectsAfter(pc, held)
			next := false
			for _, s := range fg.succs[pc] {
				if s == pc+1 && !fg.labels[s] {
					next = true
					continue
				}
				ways[[2]int{pc, s}] = held
				come(s, held)
			}
			if !next {
				break
			}
		}
	}
	return at, ways
}

// atLabel returns what the code has at the label s, with the sites.
func (fg *funcGen) atLabel(s int) heldObjects {
	held := fg.objectsAt[s]
	if fg.labelled[s] {
		return held
	}
	site := func(v *heldView) {
		if v.key == "" {
			return
		}
		if v.site = fg.viewSites[v.key]; v.site == nil {
			v.site = fg.g.newSite(fg.gf)
			fg.viewSites[v.key] = v.site
		}
	}
	for _, r := range slices.Sorted(maps.Keys(held)) {
		h := held[r]
		site(&h.heldView)
		for _, name := range slices.Sorted(maps.Keys(h.attrs)) {
			a := h.attrs[name]
			site(&a.heldView)
			h.attrs = with(h.attrs, name, a)
		}
		held[r] = h
	}
	if fg.labelled == nil {
		fg.labelled = map[int]bool{}
	}
	fg.labelled[s] = true
	return held
}

// provide returns the code on a way to the label s, after all else on it, that
// gives the code what it has there. The way has held. An attribute that the
// interpreter has to load stops the code before s.
func (fg *funcGen) provide(s int, held heldObjects) string {
	return fg.provideOr(s, held, func(kind StopKind, cond string) {
		if fg.inlined != nil && len(fg.inlined.done) > 0 {
			fg.inlined.late = true
		}
		fg.stopIf(kind, cond, s)
	})
}

// provideOr is provide with a stop of its own.
func (fg *funcGen) provideOr(s int, held heldObjects, stopIf func(kind StopKind, cond string)) string {
	want := fg.atLabel(s)
	if len(want) == 0 {
		return ""
	}
	return fg.apart(func() {
		view := func(a attrOf, want, has heldView, obj string) {
			if want.key == "" {
				return
			}
			if has.site != want.site {
				fg.askView(a, want.site, obj)
				has.loads = false
			}
			if want.loads && !has.loads {
				fg.takeValues(a, obj)
			}
		}
		for _, r := range slices.Sorted(maps.Keys(want)) {
			w, h := want[r], held[r]
			if w.key == "" {
				continue
			}
			at := s
			if s == len(fg.co.Instrs) {
				at = fg.inlined.at // a return
			}
			obj := fg.box(at, r)
			view(itself(r), w.heldView, h.heldView, obj)
			for _, name := range slices.Sorted(maps.Keys(w.attrs)) {
				a, x, has := attrOf{r, name}, w.attrs[name], h.attrs[name]
				if has.kind == KindNever || sameVar(x.kind, has.kind) != x.kind {
					fg.takeAttr(a, w.site, x.kind, obj, stopIf)
					has = heldAttr{}
				}
				if x.key != "" {
					view(a, x.heldView, has.heldView, fg.attrVar(a, x.kind))
				}
			}
		}
	})
}

// apart returns the code that write writes.
func (fg *funcGen) apart(write func()) string {
	body := fg.body
	fg.body = bytes.Buffer{}
	write()
	fg.body, body = body, fg.body
	return body.String()
}

// takeAgain returns the code that takes everything again that the code has of
// objects in held, before the instruction pc, after other code has run. Where an
// attribute has another type then, the code goes on with stop.
func (fg *funcGen) takeAgain(pc int, held heldObjects, stop func() string) string {
	return fg.apart(func() {
		stopIf := func(_ StopKind, cond string) { fg.line("if %s {\n%s\n}", cond, stop()) }
		for _, r := range slices.Sorted(maps.Keys(held)) {
			h := held[r]
			if h.key == "" || fg.kind(pc, r) == KindNever {
				continue // nothing reads the register any more
			}
			obj := fg.box(pc, r)
			fg.findView(itself(r), h.heldView, obj)
			for _, name := range slices.Sorted(maps.Keys(h.attrs)) {
				a, x := attrOf{r, name}, h.attrs[name]
				same := false // a register has the same object
				for _, h := range held {
					same = same || h.from == a
				}
				if same {
					stopIf(StopAttr, fmt.Sprintf("!aotrt.Is(%s, %s)", fg.loadAttr(a, h.site, obj, stopIf), fg.attrVar(a, x.kind)))
				} else {
					fg.takeAttr(a, h.site, x.kind, obj, stopIf)
				}
				fg.findView(a, x.heldView, fg.attrVar(a, x.kind))
			}
		}
	})
}

// askView writes the code that gets the view of the site for obj, the object
// that a is.
func (fg *funcGen) askView(a attrOf, site *siteGen, obj string) {
	view := fg.viewVar(a)
	if u := fg.unmadeOf[obj]; u != nil {
		fg.line("if %s = aotrt.PlanView(%s, &%s, %s); %s == nil {", view, fg.use("views", "[]*aotrt.View"), site.name, u.plan, view)
		fg.line("%s = aotrt.FindPlanView(ts, &%s, %s, %s, %s[:])", view, site.name, u.plan, obj, u.values)
		fg.line("}")
		return
	}
	fg.line("if %s = aotrt.ViewHit(%s, &%s, %s); %s == nil {", view, fg.use("views", "[]*aotrt.View"), site.name, obj, view)
	fg.line("%s = aotrt.FindView(ts, &%s, %s)", view, site.name, obj)
	fg.line("}")
}

// findView writes the code that looks for the view v again.
func (fg *funcGen) findView(a attrOf, v heldView, obj string) {
	if v.key == "" {
		return
	}
	if u := fg.unmadeOf[obj]; u != nil {
		fg.line("%s = aotrt.FindPlanView(ts, &%s, %s, %s, %s[:])", fg.viewVar(a), v.site.name, u.plan, obj, u.values)
	} else {
		fg.line("%s = aotrt.FindView(ts, &%s, %s)", fg.viewVar(a), v.site.name, obj)
	}
	if v.loads {
		fg.takeValues(a, obj)
	}
}

// copyView writes the code that gives what the code has of the object that from
// is, v, to the variables of to.
func (fg *funcGen) copyView(to, from attrOf, v heldView) {
	if v.key == "" {
		return
	}
	fg.line("%s = %s", fg.viewVar(to), fg.viewVar(from))
	if v.loads {
		fg.line("%s = %s", fg.valuesVar(to), fg.valuesVar(from))
	}
}

// takeValues writes the code that takes the values of the attributes of obj, the
// object that a is, whose view the code has.
func (fg *funcGen) takeValues(a attrOf, obj string) {
	if u := fg.unmadeOf[obj]; u != nil {
		fg.line("if %s = %s[:]; %s == nil {", fg.valuesVar(a), u.values, u.plan)
		defer fg.line("}")
	}
	fg.line("%s = %s.Values(%s)", fg.valuesVar(a), fg.viewVar(a), obj)
}

// loadAttr writes the load of the attribute a of obj, which stops with stopIf
// where the interpreter has to load it, and returns the variable of the Value.
func (fg *funcGen) loadAttr(a attrOf, site *siteGen, obj string, stopIf func(kind StopKind, cond string)) string {
	k, ok := site.member(loadMember(fg.co.Names[a.name]))
	fg.noRoom = fg.noRoom || !ok
	x, of := fg.temp("aotrt.Value"), itself(a.reg)
	fg.line("if %s = %s.Load(%s, %d); %s.IsNULL() {", x, fg.viewVar(of), fg.valuesVar(of), k, x)
	load := fmt.Sprintf("%s, %s = aotrt.LoadMember(ts, &%s, %s, %d, %s)", x, fg.scratch("ok"), site.name, fg.viewVar(of), k, obj)
	if u := fg.unmadeOf[obj]; u != nil {
		load = fmt.Sprintf("if ok = %s == nil; ok {\n%s\n}", u.plan, load)
	}
	fg.line("%s", load)
	stopIf(StopAttr, "!ok")
	fg.line("}")
	return x
}

// takeAttr writes the code that gives the variable of the attribute a, of kind k,
// its value.
func (fg *funcGen) takeAttr(a attrOf, site *siteGen, k Kind, obj string, stopIf func(kind StopKind, cond string)) {
	x := fg.loadAttr(a, site, obj, stopIf)
	if k.IsAny() {
		fg.line("%s = %s", fg.attrVar(a, k), x)
		return
	}
	fg.line("%s, %s = aotrt.%s(%s)", fg.attrVar(a, k), fg.scratch("ok"), layouts[k].as, x)
	stopIf(StopAttrType, "!ok")
}

// moveObject writes the code that gives register A what the Move at pc says that
// the code has of the object in it.
func (fg *funcGen) moveObject(pc int, in bytecode.Instr) {
	A, B := int(in.A), int(in.B)
	h, ok := fg.objectsAfter(pc, fg.objects)[A]
	if !ok || A == B {
		return
	}
	fg.copyView(itself(A), itself(B), h.heldView)
	for _, name := range slices.Sorted(maps.Keys(h.attrs)) {
		to, from, x := attrOf{A, name}, attrOf{B, name}, h.attrs[name]
		fg.line("%s = %s", fg.attrVar(to, x.kind), fg.attrVar(from, x.kind))
		fg.copyView(to, from, x.heldView)
	}
}
