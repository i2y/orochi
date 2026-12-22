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

// The abstract interpretation of one function. The abstract value of a
// register is the join of the types that it has on the paths, from the
// parameters' types through the instructions; a read needs one type. Edges
// are not pruned by the values of conditions, so every path of the
// control-flow graph is followed, except the normal successors of
// instructions that the compiled code never completes: a CheckFast of a
// local unbound on every path, and a Call of a function whose compiled code
// never returns.

// aval is an abstract value: what the analysis knows of a register.
type aval struct {
	// typ is the join of the types that the paths give the register:
	// KindNever when no path writes it.
	typ Type
	// unbound is set for a local that is unbound (NULL) on a path.
	unbound bool
	// alts are the different types of the paths, when there are several (of
	// which typ is the join), sorted; at most maxAlts of them.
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
	return v.unbound == w.unbound && v.typ.Equal(w.typ) && slices.EqualFunc(v.alts, w.alts, Type.Equal)
}

func (v aval) join(w aval) aval {
	r := aval{typ: Join(v.typ, w.typ), unbound: v.unbound || w.unbound, alts: v.alts}
	switch {
	case w.alts == nil && (w.typ.Kind == KindNever || v.typ.Equal(w.typ)):
	case v.alts == nil && v.typ.Kind == KindNever:
		r.alts = w.alts
	default:
		alts := slices.Clone(v.types())
		for _, t := range w.types() {
			if len(alts) < maxAlts && !slices.ContainsFunc(alts, t.Equal) {
				alts = append(alts, t)
			}
		}
		slices.SortFunc(alts, compareTypes)
		r.alts = nil
		if len(alts) > 1 {
			r.alts = alts
		}
	}
	return r
}

// compareTypes orders types by their kinds, and then by their names.
func compareTypes(t, u Type) int {
	if t.Kind != u.Kind {
		return int(t.Kind) - int(u.Kind)
	}
	return strings.Compare(t.String(), u.String())
}

// single returns the one type of v: one on every path, and never unbound.
func (v aval) single() (Type, bool) {
	if v.unbound || v.alts != nil || v.typ.Kind == KindNever {
		return Type{}, false
	}
	return v.typ, true
}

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

// analysis is the state of the analysis of one function.
type analysis struct {
	mod    *moduleInfo
	cand   *candidate
	co     *bytecode.Code
	nlocal int
	nregs  int
	in     [][]aval // the state before each instruction; nil when unreached
	// widened says that a call made a callee take more types than were
	// guessed, so that all candidates are analyzed again.
	widened bool

	targets []bool // the instructions where a jump or a handler lands
}

// result is the outcome of the analysis of one function.
type result struct {
	err     *rejection
	ret     Type
	instrs  []Instr
	locals  []Type
	globals []Global
	callees []string
}

func (a *analysis) line(pc int) int {
	if pc >= 0 && pc < len(a.co.Positions) {
		return int(a.co.Positions[pc].Line)
	}
	return a.co.FirstLineNo
}

func (a *analysis) reject(pc int, reason Reason, format string, args ...any) *rejection {
	return &rejection{reason: reason, msg: fmt.Sprintf(format, args...), pc: pc, line: a.line(pc)}
}

func (a *analysis) regName(r int32) string {
	if r >= 0 && int(r) < a.nlocal {
		return fmt.Sprintf("the local %s", a.co.LocalsPlusNames[r])
	}
	return fmt.Sprintf("the temporary r%d", r)
}

func (a *analysis) isLocal(r int32) bool { return r >= 0 && int(r) < a.nlocal }

// target reports whether a jump of the code, or a handler, lands at pc.
func (a *analysis) target(pc int) bool {
	if a.targets == nil {
		a.targets = make([]bool, len(a.co.Instrs)+1)
		for i := range a.co.Instrs {
			if t, _ := bytecode.ControlFlow(&a.co.Instrs[i]); t >= 0 {
				a.targets[t] = true
			}
		}
		for _, h := range a.co.Handlers {
			a.targets[h.Target] = true
		}
	}
	return a.targets[pc]
}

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
	add(ReasonAttribute, "an attribute assignment", bytecode.OpStoreAttr)
	add(ReasonAttribute, "an attribute deletion", bytecode.OpDeleteAttr)
	add(ReasonAttribute, "super()", bytecode.OpLoadSuperAttr)
	add(ReasonWith, "with", bytecode.OpLoadSpecial, bytecode.OpWithExceptStart)
	add(ReasonTry, "try", bytecode.OpPushExcInfo, bytecode.OpPopExcept, bytecode.OpCheckExcMatch, bytecode.OpCheckEgMatch, bytecode.OpReraise)
	add(ReasonClosure, "a closure variable", bytecode.OpLoadDeref, bytecode.OpStoreDeref, bytecode.OpDeleteDeref, bytecode.OpMakeCell, bytecode.OpLoadFromDictOrDeref)
	add(ReasonGenerator, "yield", bytecode.OpYield, bytecode.OpSend, bytecode.OpGetYieldFromIter, bytecode.OpCleanupThrow)
	add(ReasonAsync, "await or async for", bytecode.OpGetAwaitable, bytecode.OpGetAIter, bytecode.OpGetANext, bytecode.OpEndAsyncFor)
	add(ReasonComp, "a comprehension", bytecode.OpListAppend, bytecode.OpSetAdd, bytecode.OpMapAdd)
	add(ReasonClass, "a class statement", bytecode.OpLoadBuildClass)
	add(ReasonCallShape, "a call with keyword arguments", bytecode.OpCallKw)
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
		bytecode.OpGtConst, bytecode.OpGeConst, bytecode.OpCallPySimple, bytecode.OpCallLen, bytecode.OpCallNative)
	return m
}()

type rejectedOp struct {
	reason Reason
	what   string
}

// checkOp checks the operation of the instruction at pc, its flags and
// immediates, and then its constant, whatever the types of its operands.
func (a *analysis) checkOp(pc int) *rejection {
	if err := a.checkOpOnly(pc); err != nil {
		return err
	}
	return a.checkConst(pc)
}

// checkOpOnly checks the operation of the instruction at pc, its flags
// and its immediates.
func (a *analysis) checkOpOnly(pc int) *rejection {
	co := a.co
	ins := co.Instrs[pc]
	if ins.Op == bytecode.OpLoadAttr {
		// The rejection of a LoadAttr that no rule compiles is made by its
		// rule, where a module owner can be distinguished: a.b.f without an
		// alias gets a reason that says so. check still rejects a LoadAttr
		// that the abstract states do not reach.
		if ins.Flags != 0 {
			return a.reject(pc, ReasonUnsupportedOp, "%s with flags %#x", ins.Op, ins.Flags)
		}
		return nil
	}
	if len(rulesOf[ins.Op]) == 0 {
		switch ins.Op {
		case bytecode.OpStoreGlobal:
			return a.reject(pc, ReasonGlobalWrite, "writes the global %s", co.Names[ins.B])
		case bytecode.OpDeleteGlobal:
			return a.reject(pc, ReasonGlobalWrite, "deletes the global %s", co.Names[ins.B])
		case bytecode.OpMakeFunction:
			name := "?"
			if c := co.Consts[ins.B]; c.Kind == bytecode.ConstCode && c.Code != nil {
				name = c.Code.Name
				if c.Code.Flags&coOptimized == 0 {
					return a.reject(pc, ReasonClass, "the class statement %s (the MakeFunction of its body)", name)
				}
			}
			switch name {
			case "<lambda>":
				return a.reject(pc, ReasonNested, "a lambda (MakeFunction)")
			case "<genexpr>":
				return a.reject(pc, ReasonComp, "a generator expression (MakeFunction)")
			case "__annotate__":
				return a.reject(pc, ReasonNested, "a nested def (the MakeFunction of its annotations)")
			}
			return a.reject(pc, ReasonNested, "the nested def %s (MakeFunction)", name)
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
		bytecode.OpIs, bytecode.OpIsNot:
		flags &^= bytecode.InstrFlagJumpAfter
	}
	if flags != 0 {
		return a.reject(pc, ReasonUnsupportedOp, "%s with flags %#x", ins.Op, ins.Flags)
	}
	if ins.Op == bytecode.OpIntrinsic1 && ins.C != intrinsicUnaryPositive {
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

// checkConst checks the constant of a LoadConst or a LoadCommonConstant at
// pc.
func (a *analysis) checkConst(pc int) *rejection {
	co := a.co
	ins := co.Instrs[pc]
	if ins.Op == bytecode.OpLoadCommonConstant {
		if _, ok := bytecode.CommonConstantValue(ins.B); !ok {
			return a.reject(pc, ReasonUnsupportedOp, "assert or a builtin constant (%s)", ins.Op)
		}
	}
	if c, ok := loadedConst(co, ins); ok {
		switch {
		case c.Kind == bytecode.ConstInt && c.Big == nil, c.Kind == bytecode.ConstFloat,
			c.Kind == bytecode.ConstBool, c.Kind == bytecode.ConstNone:
		case c.Kind == bytecode.ConstInt && !hasIntLiteral(reflect.ValueOf(a.cand.def.node), c.Big):
			// The result of an operation of constants that the compiler
			// folded: the load stops, as the operation would.
		case c.Kind == bytecode.ConstStr, c.Kind == bytecode.ConstBytes:
			return a.reject(pc, ReasonString, "the constant %s", constText(c))
		case c.Kind == bytecode.ConstTuple, c.Kind == bytecode.ConstFrozenset:
			return a.reject(pc, ReasonContainer, "the constant %s", constText(c))
		default:
			return a.reject(pc, ReasonConst, "the constant %s is not an int in int64, a float, a bool or None", constText(c))
		}
	}
	return nil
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

// cfgReachable marks the instructions that the control flow of co reaches
// from its entry, whatever the values.
func cfgReachable(co *bytecode.Code) []bool {
	n := len(co.Instrs)
	seen := make([]bool, n)
	stack := []int{0}
	push := func(pc int) {
		if pc >= 0 && pc < n && !seen[pc] {
			seen[pc] = true
			stack = append(stack, pc)
		}
	}
	if n == 0 {
		return seen
	}
	seen[0] = true
	for len(stack) > 0 {
		pc := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		in := co.Instrs[pc]
		fall := true
		switch in.Op {
		case bytecode.OpJump, bytecode.OpJumpBackward:
			push(int(in.A))
			fall = false
		case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
			push(int(in.B))
		case bytecode.OpForIter, bytecode.OpSend:
			push(int(in.C))
		case bytecode.OpReturn, bytecode.OpRaise, bytecode.OpReraise:
			fall = false
		}
		if fall {
			push(pc + 1)
		}
		for _, h := range co.Handlers {
			if int(h.Start) <= pc && pc < int(h.End) {
				push(int(h.Target))
			}
		}
	}
	return seen
}

// succ is a successor of an instruction and the state it flows there with.
type succ struct {
	pc    int
	state []aval
}

// flow returns the successors of the instruction at pc, of which its rule
// said info, with the states that it makes of the state in before it.
func (a *analysis) flow(pc int, in []aval, info *opInfo) []succ {
	target, fall := bytecode.ControlFlow(&a.co.Instrs[pc])
	set := func(state []aval, ws ...[]regType) []aval {
		copied := false
		for _, regs := range ws {
			for _, w := range regs {
				if !copied {
					state, copied = slices.Clone(state), true
				}
				state[w.Reg] = avalOf(w.Type)
			}
		}
		return state
	}
	out := set(in, info.Writes)
	var succs []succ
	if target >= 0 && target < len(a.co.Instrs) && !info.NoJump {
		succs = append(succs, succ{target, set(out, info.Taken, info.TakenIs)})
	}
	if fall && pc+1 < len(a.co.Instrs) && !info.NoNext {
		succs = append(succs, succ{pc + 1, set(out, info.Next, info.NextIs)})
	}
	return succs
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

// run analyzes the function: the fixed point of the states, then the
// checks of every reachable instruction against its final state.
func (a *analysis) run() *result {
	co := a.co
	n := len(co.Instrs)
	a.nlocal = len(co.LocalsPlusNames)
	a.nregs = a.nlocal + co.NRegs
	a.in = make([][]aval, n)
	if n == 0 {
		return &result{err: a.reject(-1, ReasonUnsupportedOp, "the function has no instructions")}
	}
	// The operations first, on every instruction that the control flow
	// reaches whatever the values, so that a rejection names the construct
	// rather than a type that follows from it.
	reach := cfgReachable(co)
	for _, check := range []func(int) *rejection{a.checkOpOnly, a.checkConst} {
		for pc, ok := range reach {
			if ok {
				if err := check(pc); err != nil {
					return &result{err: err}
				}
			}
		}
	}
	entry := make([]aval, a.nregs)
	for r := 0; r < a.nlocal; r++ {
		entry[r] = aval{unbound: true}
	}
	for i, t := range a.cand.params {
		entry[i] = avalOf(t)
	}
	a.in[0] = entry
	queued := make([]bool, n)
	queue := []int{0}
	queued[0] = true
	for len(queue) > 0 {
		pc := queue[0]
		queue = queue[1:]
		queued[pc] = false
		if a.checkOp(pc) != nil {
			continue
		}
		info, _, err := a.apply(pc, a.in[pc])
		if err != nil {
			continue
		}
		for _, s := range a.flow(pc, a.in[pc], &info) {
			if a.in[s.pc] == nil {
				a.in[s.pc] = append([]aval(nil), s.state...)
			} else {
				changed := false
				for r := range s.state {
					j := a.in[s.pc][r].join(s.state[r])
					if !j.equal(a.in[s.pc][r]) {
						a.in[s.pc][r] = j
						changed = true
					}
				}
				if !changed {
					continue
				}
			}
			if !queued[s.pc] {
				queued[s.pc] = true
				queue = append(queue, s.pc)
			}
		}
	}
	return a.check()
}

// check runs every reachable instruction once more on its final state,
// collects the typed form and rejects the function at the first
// instruction (in index order) that is not supported.
func (a *analysis) check() *result {
	co := a.co
	n := len(co.Instrs)
	reach := cfgReachable(co)
	res := &result{instrs: make([]Instr, n)}
	live := bytecode.LiveInRegisters(co, a.nlocal)
	liveRegs := func(pc int) []int32 {
		var out []int32
		if pc < 0 || pc >= len(live) {
			return nil
		}
		for r := a.nlocal; r < a.nregs; r++ {
			if live[pc][r/64]&(1<<(uint(r)%64)) != 0 {
				out = append(out, int32(r))
			}
		}
		return out
	}
	var rets aval
	var firstReturn []typeAt // the first Return of each type
	// The types of each local and the first instruction that gave each.
	localKinds := make([]aval, a.nlocal)
	firstWrite := make([][]typeAt, a.nlocal)
	for i, t := range a.cand.params {
		localKinds[i] = avalOf(t)
		firstWrite[i] = []typeAt{{t, -1}}
	}
	globals := map[string]*Global{}
	callees := map[string]bool{}
	mathAttrs := map[string]bool{}
	moduleAttrs := map[string]map[string]*funcRef{}
	for pc := 0; pc < n; pc++ {
		in := a.in[pc]
		if in == nil {
			if reach[pc] && co.Instrs[pc].Op == bytecode.OpLoadAttr {
				res.err = a.reject(pc, ReasonAttribute, "an attribute")
				return res
			}
			continue
		}
		err := a.checkOp(pc)
		if err != nil {
			res.err = err
			return res
		}
		info, rule, err := a.apply(pc, in)
		if err != nil {
			res.err = err
			return res
		}
		ins := co.Instrs[pc]
		ti := &res.instrs[pc]
		ti.Reachable = true
		ti.info, ti.rule = info, rule
		for _, ws := range [][]regType{info.Writes, info.Next} {
			if len(ws) > 0 && ws[0].Reg == ins.A && ti.Result.Kind == KindNever {
				ti.Result = ws[0].Type
			}
		}
		ti.Stops = info.Stops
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
		if info.Global != nil {
			g := globals[info.Global.Name]
			if g == nil {
				g = info.Global
				globals[g.Name] = g
			}
			ti.Global = g
		}
		if info.Call != nil && info.Call.Kind == CallFunc {
			callees[info.Call.Name] = true
		}
		if ins.Op == bytecode.OpCall || info.Class == opGeneric {
			for _, r := range liveRegs(pc + 1) {
				if !slices.ContainsFunc(info.Writes, func(w regType) bool { return w.Reg == r }) && r != ins.A {
					ti.LiveAfter = append(ti.LiveAfter, r)
				}
			}
		}
		if ins.Op == bytecode.OpReturn {
			ret, _ := in[ins.A].single()
			firstReturn = addTypeAt(firstReturn, ret, pc)
			rets = rets.join(avalOf(ret))
		}
		for _, ws := range [][]regType{info.Writes, info.Next, info.Taken} {
			for _, w := range ws {
				if a.isLocal(w.Reg) {
					localKinds[w.Reg] = localKinds[w.Reg].join(avalOf(w.Type))
					firstWrite[w.Reg] = addTypeAt(firstWrite[w.Reg], w.Type, pc)
				}
			}
		}
		// A stop writes the live temporaries back from their types here
		// (after a call: those live after it, with the result as it is).
		if len(info.Stops) > 0 {
			check := append(append([]int32(nil), ti.Live...), ti.LiveAfter...)
			for _, r := range check {
				if _, ok := in[r].single(); !ok {
					res.err = a.reject(pc, ReasonWriteBack, "the live temporary r%d holds %s where the code may stop", r, in[r].describe())
					return res
				}
			}
		}
	}
	// Every local holds one type.
	for r := 0; r < a.nlocal; r++ {
		if _, ok := localKinds[r].single(); ok || localKinds[r].typ.Kind == KindNever {
			continue
		}
		var parts []string
		at := -1
		for _, w := range firstWrite[r] {
			t, pc := w.t, w.pc
			if pc < 0 {
				parts = append(parts, fmt.Sprintf("%s (the parameter's annotation)", t))
				continue
			}
			parts = append(parts, fmt.Sprintf("%s (line %d)", t, a.line(pc)))
			if pc > at {
				at = pc
			}
		}
		res.err = a.reject(at, ReasonMixedLocal, "the local %s holds %s", co.LocalsPlusNames[r], strings.Join(parts, " and "))
		return res
	}
	res.locals = make([]Type, a.nlocal)
	for r := range res.locals {
		if t, ok := localKinds[r].single(); ok {
			res.locals[r] = t
		}
	}
	// One return type.
	if len(firstReturn) != 0 {
		t, ok := rets.single()
		if !ok {
			var parts []string
			at := -1
			for _, r := range firstReturn {
				parts = append(parts, fmt.Sprintf("%s (line %d)", r.t, a.line(r.pc)))
				at = max(at, r.pc)
			}
			res.err = a.reject(at, ReasonMixedReturn, "the function returns %s", strings.Join(parts, " and "))
			return res
		}
		res.ret = t
	}
	// The state of every register of every reachable instruction, and the
	// temporaries live after the calls.
	for pc := 0; pc < n; pc++ {
		in := a.in[pc]
		if in == nil {
			continue
		}
		slots := make([]Slot, a.nregs)
		for r, v := range in {
			slots[r] = slotOf(v)
		}
		res.instrs[pc].In = slots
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

// typeAt is a type and the first instruction that gave it (-1: a
// parameter's annotation).
type typeAt struct {
	t  Type
	pc int
}

// addTypeAt adds t, which the instruction pc gives, to ts, the types in the
// order of their first instructions, unless it is there.
func addTypeAt(ts []typeAt, t Type, pc int) []typeAt {
	if slices.ContainsFunc(ts, func(w typeAt) bool { return w.t.Equal(t) }) {
		return ts
	}
	return append(ts, typeAt{t, pc})
}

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
