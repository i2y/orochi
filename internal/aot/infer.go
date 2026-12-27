package aot

import (
	"fmt"
	"math/big"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
)

// The abstract interpretation of one code object. The abstract value of a
// register is the join of the types that it has on the paths, from the
// parameters' types through the instructions. Edges are not pruned by the
// values of conditions, so every path of the control-flow graph is followed,
// except the normal successors of instructions that the compiled code never
// completes: a CheckFast of a local unbound on every path, and a Call of a
// function that never returns. (flow.go has the paths and the fixed point.)
//
// Nothing is rejected on the way: every instruction has a form (form), and
// what no rule compiles goes on with what the interpreter's own code of the
// instruction gives (fallback.go). check says whether the code is typed code
// throughout.

// aval is an abstract value: what the analysis knows of a register.
type aval struct {
	// typ is the join of the types that the paths give the register:
	// KindNever when no path writes it.
	typ Type
	// unbound is set for a local that is unbound (NULL) on a path.
	unbound bool
	// alts are the different types of the paths, when there are several (of
	// which typ is the join), sorted; at most maxAlts of them. The register
	// holds a Value then (funcGen.moves).
	alts []Type
}

// maxAlts is the most types that an aval keeps for its messages.
const maxAlts = 6

func avalOf(t Type) aval { return aval{typ: t} }

// types returns the different types of v.
func (v aval) types() []Type {
	switch {
	case v.alts != nil:
		return v.alts
	case v.typ.Kind == KindNever:
		return nil
	}
	return []Type{v.typ}
}

func (v aval) equal(w aval) bool {
	return v.unbound == w.unbound && v.typ.Equal(w.typ) && v.typ.none == w.typ.none && slices.EqualFunc(v.alts, w.alts, Type.Equal)
}

// same reports whether v and w have the same fields: joining one into the other
// changes nothing.
func (v *aval) same(w *aval) bool {
	t, u := &v.typ, &w.typ
	return t.Kind == u.Kind && v.unbound == w.unbound && t.Elem == u.Elem && t.Key == u.Key && t.site == u.site && t.class == u.class &&
		t.none == u.none && t.num == u.num && t.Name == u.Name && sameSlice(t.Items, u.Items) && sameSlice(v.alts, w.alts)
}

func sameSlice(x, y []Type) bool {
	return len(x) == len(y) && (x == nil) == (y == nil) && (len(x) == 0 || &x[0] == &y[0])
}

// add joins w into v, and reports whether v is another one then.
func (v *aval) add(w *aval) bool {
	j := v.join(*w)
	if j.equal(*v) {
		return false
	}
	*v = j
	return true
}

func (v aval) join(w aval) aval {
	r := aval{typ: Join(v.typ, w.typ), unbound: v.unbound || w.unbound, alts: v.alts}
	switch {
	case w.alts == nil && (w.typ.Kind == KindNever || v.alts == nil && v.typ.Equal(w.typ)):
	case v.alts == nil && v.typ.Kind == KindNever:
		r.alts = w.alts
	default:
		alts := slices.Clone(v.types())
		for _, t := range w.types() {
			alts = addAlt(alts, t)
		}
		slices.SortFunc(alts, compareTypes)
		r.alts = nil
		if len(alts) > 1 {
			r.alts = alts
		}
	}
	return r
}

// addAlt adds t to the different types alts. Two containers of one kind are
// not different: what their items are is a hint, and one type says it of both.
func addAlt(alts []Type, t Type) []Type {
	for i, u := range alts {
		switch {
		case u.Equal(t):
			return alts
		case u.Kind == t.Kind && t.Elem != nil:
			alts[i] = Join(u, t)
			return alts
		}
	}
	if len(alts) < maxAlts {
		alts = append(alts, t)
	}
	return alts
}

// compareTypes orders types by their kinds, and then by their names.
func compareTypes(t, u Type) int {
	if t.Kind != u.Kind {
		return int(t.Kind) - int(u.Kind)
	}
	return strings.Compare(t.String(), u.String())
}

// single returns the type of v, which is bound on every path. Different types
// on different paths are one, their join, when all of them are data; it is a
// type that any object can have (Kind.IsAny).
func (v aval) single() (Type, bool) {
	if v.unbound || v.typ.Kind == KindNever || slices.ContainsFunc(v.alts, func(t Type) bool { return !t.Kind.IsData() }) {
		return Type{}, false
	}
	return v.typ, true
}

// null reports whether v is NULL on every path.
func (v aval) null() bool { return v.unbound && v.alts == nil && v.typ.Kind == KindNever }

func (v aval) describe() string {
	var parts []string
	for _, t := range v.types() {
		parts = append(parts, t.String())
	}
	if v.unbound {
		parts = append(parts, "unbound")
	}
	if len(parts) == 0 {
		return "no value"
	}
	return strings.Join(parts, " or ")
}

// rejection is why a function is rejected.
type rejection struct {
	reason Reason
	msg    string
	pc     int // the instruction, or -1
	line   int
}

// someRejection stands for every rejection while the reasons do not matter
// (analysis.quiet).
var someRejection rejection

// analysis is the state of the analysis of one code object.
type analysis struct {
	mod    *moduleInfo
	cand   *candidate
	co     *bytecode.Code
	folded *foldedCode // of co, nil where it has no generator expression in place
	nlocal int
	nregs  int
	graph  *graph
	// ret is the join of the types of the values that the code returns, and
	// KindNever when it does not return; handled is that of the values that it
	// returns after an exception that it handles.
	ret, handled Type
	// quiet is set while the reasons of rejections do not matter.
	quiet bool
	// solved says that the types of the registers no longer grow.
	solved bool

	items itemSites // what the containers that the code makes hold
	// names are the values that the registers of names have before the first
	// instruction. The analysis of a loop starts at the instruction from, with
	// the state in.
	names []aval
	from  int
	in    []aval
	// space is the memory of the states, cur the one before the instruction that
	// walk has come to, and normal and ends are what normalPath has found.
	space  *space
	cur    []aval
	normal []bool
	ends   map[int32][]aval

	// loop is set in the analysis of a loop. In it and in the one that it
	// starts from, the registers from firstName on are those of names (loop.go).
	loop      *loopScope
	firstName int
	// ofLoops is set in both of them: where the types say too little, the
	// interpreter's code can do an instruction, and the loop goes on.
	ofLoops bool
	// mixed is set in the analysis of a function in which the interpreter's code
	// does some of the instructions (mixed.go).
	mixed *mixedScope
}

// result is the typed form of a code object.
type result struct {
	// err is why it is not typed code throughout, with one type in each
	// register; construct says that an operation or a constant is the reason,
	// whatever the types.
	err       *rejection
	construct bool
	instrs    []*Instr
	locals    []Type
	globals   []Global
	callees   []string
}

// maxSlots is the largest number of the instructions of a function times its
// registers: check makes a state of all registers before each instruction. Code
// that a program has written can have thousands of locals.
const maxSlots = 2_000_000

func newAnalysis(mi *moduleInfo, c *candidate) *analysis { return newAnalysisOf(mi, c, c.folded) }

// newAnalysisOf is newAnalysis for the code of c with the generator expressions
// in place that folded has.
func newAnalysisOf(mi *moduleInfo, c *candidate, folded *foldedCode) *analysis {
	a := &analysis{mod: mi, cand: c, co: c.code, folded: folded, nlocal: len(c.code.LocalsPlusNames)}
	if folded != nil {
		a.co = folded.code
	}
	a.nregs = a.nlocal + a.co.NRegs
	a.firstName = a.nregs
	return a
}

func (a *analysis) line(pc int) int { return lineAt(a.co, pc) }

// lineAt returns the line of the instruction pc of co.
func lineAt(co *bytecode.Code, pc int) int {
	if pc >= 0 && pc < len(co.Positions) {
		return int(co.Positions[pc].Line)
	}
	return co.FirstLineNo
}

func (a *analysis) reject(pc int, reason Reason, format string, args ...any) *rejection {
	if a.quiet {
		return &someRejection
	}
	return &rejection{reason: reason, msg: fmt.Sprintf(format, args...), pc: pc, line: a.line(pc)}
}

func (a *analysis) regName(r int32) string {
	if r >= 0 && int(r) < a.nlocal {
		return fmt.Sprintf("the local %s", a.co.LocalsPlusNames[r])
	}
	if int(r) >= a.firstName {
		return "a variable of the module"
	}
	return fmt.Sprintf("the temporary r%d", r)
}

func (a *analysis) isLocal(r int32) bool {
	return r >= 0 && int(r) < a.nlocal || int(r) >= a.firstName && int(r) < a.nregs
}

// target reports whether a jump of the code, or a handler, lands at pc.
func (a *analysis) target(pc int) bool { return a.graph.targets[pc] }

// opRejection is the reason and the construct of each operation outside
// the supported set, for the report.
var opRejection = func() map[bytecode.Op]rejectedOp {
	m := map[bytecode.Op]rejectedOp{}
	add := func(reason Reason, what string, ops ...bytecode.Op) {
		for _, op := range ops {
			m[op] = rejectedOp{reason, what}
		}
	}
	add(ReasonContainer, "a list display", bytecode.OpListExtend)
	add(ReasonContainer, "a dict display", bytecode.OpBuildMap, bytecode.OpDictUpdate, bytecode.OpDictMerge)
	add(ReasonContainer, "a set display", bytecode.OpBuildSet, bytecode.OpSetUpdate)
	add(ReasonContainer, "a subscript", bytecode.OpGetItemConst)
	add(ReasonContainer, "an item deletion", bytecode.OpDeleteItem)
	add(ReasonContainer, "a slice", bytecode.OpBinarySlice, bytecode.OpBuildSlice)
	add(ReasonContainer, "a slice assignment", bytecode.OpStoreSlice)
	add(ReasonContainer, "unpacking", bytecode.OpUnpackEx)
	add(ReasonContainer, "in or not in", bytecode.OpIn, bytecode.OpNotIn)
	add(ReasonString, "an f-string", bytecode.OpBuildString, bytecode.OpFormatSimple, bytecode.OpFormatWithSpec, bytecode.OpConvertValue)
	add(ReasonString, "a t-string", bytecode.OpBuildInterpolation, bytecode.OpBuildTemplate)
	add(ReasonAttribute, "an attribute deletion", bytecode.OpDeleteAttr)
	add(ReasonAttribute, "super()", bytecode.OpLoadSuperAttr)
	add(ReasonWith, "with", bytecode.OpLoadSpecial, bytecode.OpWithExceptStart)
	add(ReasonTry, "try", bytecode.OpPushExcInfo, bytecode.OpPopExcept, bytecode.OpCheckExcMatch, bytecode.OpCheckEgMatch, bytecode.OpReraise)
	add(ReasonClosure, "a closure variable", bytecode.OpMakeCell, bytecode.OpLoadFromDictOrDeref)
	add(ReasonGenerator, "yield", bytecode.OpYield, bytecode.OpSend, bytecode.OpGetYieldFromIter, bytecode.OpCleanupThrow)
	add(ReasonAsync, "await or async for", bytecode.OpGetAwaitable, bytecode.OpGetAIter, bytecode.OpGetANext, bytecode.OpEndAsyncFor)
	add(ReasonComp, "a comprehension", bytecode.OpListAppend, bytecode.OpSetAdd, bytecode.OpMapAdd)
	add(ReasonClass, "a class statement", bytecode.OpLoadBuildClass)
	add(ReasonCallShape, "a call with * or ** arguments", bytecode.OpCallEx)
	add(ReasonUnsupportedOp, "raise or assert", bytecode.OpRaise)
	add(ReasonUnsupportedOp, "del of a local", bytecode.OpDeleteFast)
	add(ReasonUnsupportedOp, "import", bytecode.OpImportName, bytecode.OpImportFrom)
	add(ReasonUnsupportedOp, "@", bytecode.OpMatrixMultiply, bytecode.OpInplaceMatrixMultiply)
	add(ReasonUnsupportedOp, "match", bytecode.OpMatchClass, bytecode.OpMatchMapping, bytecode.OpMatchSequence, bytecode.OpMatchKeys, bytecode.OpGetLen)
	add(ReasonUnsupportedOp, "a name of a class body or of the module", bytecode.OpLoadName, bytecode.OpStoreName,
		bytecode.OpDeleteName, bytecode.OpLoadLocals, bytecode.OpSetupAnnotations, bytecode.OpLoadFromDictOrGlobals)
	add(ReasonUnsupportedOp, "a specialized instruction, not the compiler's", bytecode.OpAddConst, bytecode.OpSubtractConst,
		bytecode.OpMultiplyConst, bytecode.OpLtConst, bytecode.OpLeConst, bytecode.OpEqConst, bytecode.OpNeConst,
		bytecode.OpGtConst, bytecode.OpGeConst, bytecode.OpCallPySimple, bytecode.OpCallPyGeneral, bytecode.OpCallLen, bytecode.OpCallNative)
	return m
}()

type rejectedOp struct {
	reason Reason
	what   string
}

// checkOp checks the operation of the instruction at pc, its flags and its
// immediates: no rule compiles one that it rejects.
func (a *analysis) checkOp(pc int) *rejection {
	co := a.co
	ins := co.Instrs[pc]
	if role, _ := a.folded.roleOf(pc); role != foldNone {
		return nil
	}
	if ins.Op == bytecode.OpLoadAttr {
		// The rejection of a LoadAttr that no rule compiles is made by its
		// rule, where a module owner can be distinguished: a.b.f without an
		// alias gets a reason that says so.
		if ins.Flags != 0 {
			return a.reject(pc, ReasonUnsupportedOp, "%s with flags %#x", ins.Op, ins.Flags)
		}
		return nil
	}
	if ins.Op == bytecode.OpMakeFunction {
		return a.checkMakeFunction(pc)
	}
	if len(rulesOf[ins.Op]) == 0 || ins.Op == bytecode.OpYield {
		switch ins.Op {
		case bytecode.OpStoreGlobal:
			return a.reject(pc, ReasonGlobalWrite, "writes the global %s", co.Names[ins.B])
		case bytecode.OpDeleteGlobal:
			return a.reject(pc, ReasonGlobalWrite, "deletes the global %s", co.Names[ins.B])
		}
		for i := pc; i <= pc+2 && i < len(co.Instrs); i++ {
			// The level and the names of an import are loaded before it.
			if co.Instrs[i].Op == bytecode.OpImportName {
				return a.reject(pc, ReasonUnsupportedOp, "an import statement (%s)", co.Instrs[i].Op)
			}
		}
		r, ok := opRejection[ins.Op]
		if !ok {
			r = rejectedOp{ReasonUnsupportedOp, "an operation outside the supported set"}
		}
		return a.reject(pc, r.reason, "%s (%s)", r.what, ins.Op)
	}
	flags := ins.Flags
	switch ins.Op {
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		// These are for monitoring only.
		flags &^= bytecode.InstrFlagJumpAfterTaken | bytecode.InstrFlagJumpAfterNotTaken
	case bytecode.OpEq, bytecode.OpNe, bytecode.OpLt, bytecode.OpLe, bytecode.OpGt, bytecode.OpGe,
		bytecode.OpIs, bytecode.OpIsNot, bytecode.OpIn, bytecode.OpNotIn:
		flags &^= bytecode.InstrFlagJumpAfter
	}
	if ins.Op == bytecode.OpLoadSuperAttr {
		flags &^= 1 | 2 // the load of a method, and super with arguments
	}
	if flags != 0 {
		return a.reject(pc, ReasonUnsupportedOp, "%s with flags %#x", ins.Op, ins.Flags)
	}
	if ins.Op == bytecode.OpIntrinsic1 && ins.C != intrinsicUnaryPositive && ins.C != intrinsicListToTuple {
		return a.reject(pc, ReasonUnsupportedOp, "the intrinsic %d", ins.C)
	}
	return nil
}

// loadedConst returns the constant that the instruction ins loads, when it
// is a LoadConst, a LoadInt, a LoadNone or the LoadCommonConstant of a value
// (None, the empty str, True, False or -1).
func loadedConst(co *bytecode.Code, ins bytecode.Instr) (bytecode.Const, bool) {
	switch ins.Op {
	case bytecode.OpLoadNone:
		return bytecode.Const{Kind: bytecode.ConstNone}, true
	case bytecode.OpLoadConst:
		return co.Consts[ins.B], true
	case bytecode.OpLoadInt:
		return bytecode.Const{Kind: bytecode.ConstInt, Int: int64(ins.B)}, true
	case bytecode.OpLoadCommonConstant:
		return bytecode.CommonConstantValue(ins.B)
	}
	return bytecode.Const{}, false
}

// hasIntLiteral reports whether the literal x is in the syntax tree node.
func hasIntLiteral(node reflect.Value, x *big.Int) bool {
	switch node.Kind() {
	case reflect.Pointer, reflect.Interface:
		if node.IsNil() {
			return false
		}
		if k, ok := node.Interface().(*ast.Constant); ok {
			v, ok := k.Value.(*big.Int)
			return ok && v.Cmp(x) == 0
		}
		return hasIntLiteral(node.Elem(), x)
	case reflect.Slice:
		for i := range node.Len() {
			if hasIntLiteral(node.Index(i), x) {
				return true
			}
		}
	case reflect.Struct:
		for i := range node.NumField() {
			if hasIntLiteral(node.Field(i), x) {
				return true
			}
		}
	}
	return false
}

func constText(c bytecode.Const) string {
	switch c.Kind {
	case bytecode.ConstInt:
		if c.Big != nil {
			return c.Big.String()
		}
	case bytecode.ConstStr:
		return fmt.Sprintf("%q", c.Str)
	case bytecode.ConstBytes:
		return fmt.Sprintf("b%q", c.Str)
	case bytecode.ConstTuple:
		return "a tuple"
	case bytecode.ConstFrozenset:
		return "a frozenset"
	case bytecode.ConstComplex:
		return "a complex"
	case bytecode.ConstEllipsis:
		return "..."
	case bytecode.ConstSlice:
		return "a slice"
	case bytecode.ConstCode:
		return "a code object"
	}
	return "?"
}

// run finds the states before the instructions, and ret.
func (a *analysis) run() { a.runAnd(func(int, []aval, *form) {}) }

// runAnd is run, which calls visit as each does.
func (a *analysis) runAnd(visit func(pc int, in []aval, f *form)) {
	flow := a.cand.flow
	if own := a.folded == a.cand.folded; flow == nil || !own {
		flow = a.newCodeFlow()
		if own {
			a.cand.flow = flow
		}
	}
	a.start(flow)
	if len(a.co.Instrs) == 0 {
		return
	}
	a.quiet = true
	a.solve()
	a.solved = true
	a.each(func(pc int, in []aval, f *form) {
		if ins := a.co.Instrs[pc]; ins.Op == bytecode.OpReturn {
			ret := &a.ret
			if a.graph.blocks[a.graph.at[pc]].rare {
				ret = &a.handled
			}
			*ret = Join(*ret, dataType(in[ins.A].typ))
		}
		visit(pc, in, f)
	})
	// What the code returns after an exception is of no interest where it can
	// return without one: the interpreter returns it, and compiled code tests
	// what comes from there.
	if a.cand.retHandled || !a.graph.returns {
		a.ret = Join(a.ret, a.handled)
	}
	a.quiet = false
}

// entry returns the state before the first instruction: the arguments are in
// their registers, and the cells, which the call makes, in theirs.
func (a *analysis) entry() (entry []aval, learns []learned) {
	entry = make([]aval, a.nregs)
	for r := range a.nlocal {
		switch {
		case a.isCell(r):
			entry[r] = avalOf(Type{Kind: KindCell})
		case r < len(a.cand.params):
			t, ls := a.items.shared(-1-r, paramOf{a.cand, r}, a.cand.params[r])
			entry[r], learns = avalOf(t), append(learns, ls...)
		default:
			entry[r] = aval{unbound: true}
		}
	}
	copy(entry[a.firstName:], a.names)
	return entry, learns
}

// growing reports whether the types of the program still grow.
func (a *analysis) growing() bool { return a.mod.picker != nil && a.mod.picker.running }

// dataType returns t as the type of a value outside its register: what is no
// data is any object there.
func dataType(t Type) Type {
	if t.Kind == KindNever || t.Kind.IsData() {
		return t
	}
	return TypeObject
}

// check makes the typed form after run, and finds the first reason why the
// normal path of the code (normalPath) is not typed code throughout: an
// operation that no rule compiles, then a constant, and then the first
// instruction, by its index, that is not.
//
// It is a rejection where the states would take more than maxSlots.
func (a *analysis) check() *result {
	co := a.co
	n := len(co.Instrs)
	res := &result{instrs: make([]*Instr, n)}
	for pc := range res.instrs {
		res.instrs[pc] = &unreached
	}
	reject := func(err *rejection) {
		if res.err == nil {
			res.err = err
		}
	}
	if n == 0 {
		reject(a.reject(-1, ReasonUnsupportedOp, "the function has no instructions"))
		return res
	}
	// The operations come first, so that a rejection names the construct
	// rather than a type that follows from it.
	normal, ends := a.normalPath()
	for pc := range co.Instrs {
		if normal[a.graph.at[pc]] && a.mixed == nil {
			reject(a.checkOp(pc))
		}
	}
	for pc := range co.Instrs {
		if a.mixed != nil {
			break
		}
		if _, isConst := loadedConst(co, co.Instrs[pc]); normal[a.graph.at[pc]] && (isConst || co.Instrs[pc].Op == bytecode.OpLoadCommonConstant) {
			reject(a.apply(pc, nil).why)
		}
	}
	res.construct = res.err != nil
	if a.loop == nil && n*a.nregs > maxSlots {
		reject(a.reject(-1, ReasonUnsupportedOp, "the function has %d instructions and %d registers", n, a.nregs))
	}
	liveRegs := a.graph.liveTemps
	var rets aval
	// The types of each local.
	localKinds := make([]aval, a.nregs)
	for r := range a.nlocal {
		if a.isCell(r) {
			localKinds[r] = avalOf(Type{Kind: KindCell})
		}
	}
	for i, t := range a.cand.params {
		if a.isCell(i) {
			continue
		}
		localKinds[i] = avalOf(t)
	}
	globals := map[string]*Global{}
	callees := map[string]bool{}
	mathAttrs := map[string]bool{}
	moduleAttrs := map[string]map[string]*funcRef{}
	// The states of a large program are most of what its analysis holds: the
	// instructions before which the registers are the same share one, two states
	// share the registers that are the same in both, and those of a rejected
	// function have none.
	state := make([]*Slot, a.nregs)
	for r := range state {
		state[r] = &noSlot
	}
	shared := true // an instruction has state
	visit := func(pc int, in []aval, f *form) {
		reject(f.why)
		info := &f.opInfo
		ins := co.Instrs[pc]
		ti := &Instr{Reachable: true}
		res.instrs[pc] = ti
		ti.info, ti.rule = *info, f.rule
		for _, ws := range [][]regType{info.Writes, info.Next} {
			if len(ws) > 0 && ws[0].Reg == ins.A && ti.Result.Kind == KindNever {
				ti.Result = ws[0].Type
			}
		}
		ti.Stops = info.Stops
		generic := info.Class == opGeneric && f.rule == nil
		if generic && (a.loop != nil || a.mixed != nil) {
			// After it, the code takes the names, the iterators, the locals and
			// the results again, which have to be of their types.
			ti.Stops = append(slices.Clone(info.Stops), StopCallResult, StopCallLocals)
			if a.mixed != nil {
				ti.Stops = append(ti.Stops, StopCallBreaker)
			}
		}
		if pc == 0 {
			// The function's entry: RESUME's check of the eval breaker,
			// whose pending work the compiled code does before the first
			// instruction, which is the NOP that stands for RESUME, or the
			// body's own when the body is on the line of the def.
			ti.Stops = append(slices.Clone(info.Stops), StopPendingLocals, StopPendingBreaker)
		}
		ti.Call = info.Call
		if load, ok := info.Data.(*attrLoad); ok {
			ti.Attr = load.name
			if load.owner == "" {
				mathAttrs[load.name] = true
			} else {
				attrs := moduleAttrs[load.owner]
				if attrs == nil {
					attrs = map[string]*funcRef{}
					moduleAttrs[load.owner] = attrs
				}
				attrs[load.name] = load.ref
			}
		}
		ti.Live = liveRegs(pc)
		if h := a.graph.blocks[a.graph.at[pc]].handler; h != nil {
			for _, r := range liveRegs(int(h.Target)) {
				if r != h.Reg && !(h.Lasti && r == h.Reg+1) {
					ti.LiveRaised = append(ti.LiveRaised, r)
				}
			}
		}
		if info.Global != nil {
			g := globals[info.Global.Name]
			if g == nil {
				g = info.Global
				globals[g.Name] = g
			}
			ti.Global = g
		}
		if info.Call != nil {
			for _, ref := range info.Call.refs() {
				callees[ref.key] = true
			}
		}
		if ins.Op == bytecode.OpCall || ins.Op == bytecode.OpCallKw || info.Call != nil || info.Class == opGeneric {
			for _, r := range liveRegs(pc + 1) {
				if !slices.ContainsFunc(info.Writes, func(w regType) bool { return w.Reg == r }) && r != ins.A {
					ti.LiveAfter = append(ti.LiveAfter, r)
				}
			}
		}
		if ins.Op == bytecode.OpReturn {
			t := dataType(in[ins.A].typ)
			rets = rets.join(avalOf(t))
		}
		for _, ws := range [][]regType{info.Writes, info.Next, info.Taken} {
			for _, w := range ws {
				if a.isLocal(w.Reg) && w.Type.Kind != KindNever {
					localKinds[w.Reg] = localKinds[w.Reg].join(avalOf(w.Type))
				}
			}
		}
		// A stop writes the live temporaries back from their types here
		// (after a call: those live after it, with the result as it is), and
		// an exception those of its handler.
		//
		// Not in a generator expression in place: a stop there goes on at the
		// call of its function. Nothing stops where that is made.
		if (len(info.Stops) > 0 || len(ti.LiveRaised) > 0 || a.mixed != nil && generic) && !a.folded.inPlace(pc) && !a.folded.skips(pc) {
			for _, regs := range [][]int32{ti.Live, ti.LiveAfter} {
				for _, r := range regs {
					if s := slotOf(in[r]); s.Binding == Unset && !in[r].null() {
						reject(a.reject(pc, ReasonWriteBack, "the live temporary r%d holds %s where the code may stop", r, in[r].describe()))
					}
				}
			}
		}
		if res.err != nil && a.loop == nil {
			return
		}
		for r, v := range in {
			s := slotOf(v)
			if a.loop != nil && v.typ.Kind != KindNever {
				s = Slot{Type: v.typ, Binding: Set}
			}
			if s.Equal(*state[r]) {
				continue
			}
			if shared {
				state, shared = slices.Clone(state), false
			}
			state[r] = &noSlot
			if !s.Equal(noSlot) {
				state[r] = new(Slot)
				*state[r] = s
			}
		}
		ti.In, shared = state, true
	}
	for i := range a.graph.blocks {
		b := &a.graph.blocks[i]
		if normal[i] {
			a.walk(b, visit)
		} else if in := ends[int32(i)]; in != nil {
			visit(b.start, a.enter(b, in), &raises)
			a.leave(b)
		}
	}
	if res.err != nil && a.loop == nil { // a loop leaves what it has no Go for to the interpreter
		for pc := range res.instrs {
			// Whom it calls before the reason is all that is asked of it
			// (rejectedCallee).
			if ti := res.instrs[pc]; pc < res.err.pc && (ti.Global != nil || ti.Call != nil || ti.info.Data != nil) {
				ti.In = nil
			} else {
				res.instrs[pc] = &unreached
			}
		}
	}
	res.locals = make([]Type, a.nlocal)
	for r := range res.locals {
		if t, ok := localKinds[r].single(); ok {
			res.locals[r] = t
		} else if co.LocalsPlusKinds[r]&coFastFree != 0 {
			res.locals[r] = TypeObject // the cell
		}
	}
	names := make([]string, 0, len(globals))
	for name := range globals {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		g := *globals[name]
		switch g.Kind {
		case GlobalMath:
			for attr := range mathAttrs {
				g.Attrs = append(g.Attrs, attr)
			}
			sort.Strings(g.Attrs)
		case GlobalModule:
			if g.moduleRef != nil {
				attrs := moduleAttrs[g.moduleRef.key]
				g.attrRefs = attrs
				for attr := range attrs {
					g.Attrs = append(g.Attrs, attr)
				}
				sort.Strings(g.Attrs)
				g.AttrFuncs = make([]*Function, len(g.Attrs))
			}
		}
		res.globals = append(res.globals, g)
	}
	for name := range callees {
		res.callees = append(res.callees, name)
	}
	sort.Strings(res.callees)
	return res
}

// unreached is the form of an instruction that no code comes to, and noSlot the
// state of a register that holds nothing.
var (
	unreached Instr
	noSlot    Slot
)

// slotOf converts an abstract value to the typed form's Slot.
func slotOf(v aval) Slot {
	if v.unbound {
		v.unbound = false
		if t, ok := v.single(); ok {
			return Slot{Type: t, Binding: MaybeSet}
		}
		return Slot{}
	}
	if t, ok := v.single(); ok {
		return Slot{Type: t, Binding: Set}
	}
	return Slot{}
}
