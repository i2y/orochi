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
// register is the set of the kinds it may hold, from the parameters'
// annotated types through the instructions, joined (united) where paths
// meet; a read needs exactly one kind. Edges are not pruned by the values
// of conditions, so every path of the control-flow graph is followed,
// except the normal successors of instructions that the compiled code
// never completes: a CheckFast of a local unbound on every path, and a
// Call of a function whose compiled code never returns.

// aval is an abstract value: a set of kinds as bits (1 << Kind), with
// bitUnbound for a local that may be unbound (NULL) and bitConflict for two
// different objects of the named kinds, or two sequences of different item
// kinds; name is the object's name for the named kinds (KindFunc,
// KindMathFunc, KindModule, KindBuiltin), elem the item kind for the
// sequence kinds (KindList, KindTuple and their iterators).
type aval struct {
	bits uint32
	name string
	elem Kind
}

const (
	bitUnbound  uint32 = 1 << 30
	bitConflict uint32 = 1 << 31
	namedBits          = 1<<KindFunc | 1<<KindMathFunc | 1<<KindModule | 1<<KindBuiltin
	seqBits            = 1<<KindList | 1<<KindTuple | 1<<KindListIter | 1<<KindTupleIter
	kindBits           = 1<<30 - 1
)

func avalOf(t Type) aval { return aval{bits: 1 << t.Kind, name: t.Name, elem: t.Elem} }

// unbound returns v without its bit of an unbound local.
func (v aval) unbound() aval { return aval{bits: v.bits &^ bitUnbound, name: v.name, elem: v.elem} }

func (v aval) join(w aval) aval {
	r := aval{bits: v.bits | w.bits}
	vs, ws := v.bits&seqBits != 0, w.bits&seqBits != 0
	switch {
	case vs && ws:
		r.elem = v.elem
		if v.elem != w.elem {
			r.bits |= bitConflict
		}
	case vs:
		r.elem = v.elem
	case ws:
		r.elem = w.elem
	}
	vn, wn := v.bits&namedBits != 0, w.bits&namedBits != 0
	switch {
	case vn && wn:
		r.name = v.name
		if v.name != w.name {
			r.bits |= bitConflict
		}
	case vn:
		r.name = v.name
	case wn:
		r.name = w.name
	}
	return r
}

// kinds returns the kinds of v, in increasing order.
func (v aval) kinds() []Kind {
	var ks []Kind
	for k := KindInt; k <= lastKind; k++ {
		if v.bits&(1<<k) != 0 {
			ks = append(ks, k)
		}
	}
	return ks
}

// single returns the one type of v: one kind, no unbound, no conflict.
func (v aval) single() (Type, bool) {
	if v.bits&(bitUnbound|bitConflict) != 0 {
		return Type{}, false
	}
	ks := v.kinds()
	if len(ks) != 1 || v.bits&kindBits != 1<<ks[0] {
		return Type{}, false
	}
	t := Type{Kind: ks[0]}
	if v.bits&namedBits != 0 {
		t.Name = v.name
	}
	if v.bits&seqBits != 0 {
		t.Elem = v.elem
	}
	return t, true
}

func (v aval) describe() string {
	var parts []string
	for _, k := range v.kinds() {
		if k.IsSeq() && v.bits&bitConflict == 0 {
			parts = append(parts, Type{Kind: k, Elem: v.elem}.String())
			continue
		}
		if k.IsSeq() {
			parts = append(parts, k.String()+" of several item types")
			continue
		}
		parts = append(parts, k.String())
	}
	if v.bits&bitUnbound != 0 {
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

// succ is a successor of an instruction and the state it flows there with.
type succ struct {
	pc    int
	state []aval
}

// stepResult is what an instruction does to the abstract state.
type stepResult struct {
	result    Type
	ret       Type // the type a Return returns
	stops     []StopKind
	succs     []succ
	call      *Call
	global    *Global
	attr      string
	attrOwner string // the module key of a module attribute; empty for math
	attrRef   *funcRef
	err       *rejection
	// writes are the locals written, with their types, for the check that
	// every local has one type.
	writes []localWrite
}

type localWrite struct {
	reg int32
	t   Type
}

// analysis is the state of the analysis of one function.
type analysis struct {
	mod    *moduleInfo
	cand   *candidate
	co     *bytecode.Code
	nlocal int
	nregs  int
	in     [][]aval // the state before each instruction; nil when unreached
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

// read returns the type of the register r that the instruction at pc
// reads: one type, set on every path.
func (a *analysis) read(pc int, in []aval, r int32) (Type, *rejection) {
	if r < 0 || int(r) >= a.nregs {
		return Type{}, a.reject(pc, ReasonUnsupportedOp, "register r%d outside the frame", r)
	}
	v := in[r]
	if v.bits&bitUnbound != 0 {
		return Type{}, a.reject(pc, ReasonUnboundRead, "%s may be unbound where it is read without a check", a.regName(r))
	}
	if v.bits&kindBits == 0 {
		return Type{}, a.reject(pc, ReasonUnsupportedOp, "%s is read before it is written", a.regName(r))
	}
	t, ok := v.single()
	if !ok {
		reason := ReasonMixedType
		if a.isLocal(r) {
			reason = ReasonMixedLocal
		}
		return Type{}, a.reject(pc, reason, "%s holds %s where it is read", a.regName(r), v.describe())
	}
	return t, nil
}

// readData is read for an operand that must be data: int, float, bool,
// None, a list or a tuple.
func (a *analysis) readData(pc int, in []aval, r int32) (Type, *rejection) {
	t, err := a.read(pc, in, r)
	if err != nil {
		return t, err
	}
	if !t.Kind.IsData() {
		return t, a.reject(pc, ReasonOperandTypes, "%s holds %s, not a number, a bool, None, a list or a tuple", a.regName(r), t)
	}
	return t, nil
}

// readScalar is read for an operand that must be int, float, bool or None.
func (a *analysis) readScalar(pc int, in []aval, r int32) (Type, *rejection) {
	t, err := a.read(pc, in, r)
	if err != nil {
		return t, err
	}
	if !t.Kind.IsScalar() {
		return t, a.reject(pc, ReasonOperandTypes, "%s holds %s, not a number, a bool or None", a.regName(r), t)
	}
	return t, nil
}

// write sets register r of out to t, checking that a local holds data.
func (a *analysis) write(pc int, out []aval, r int32, t Type, res *stepResult) *rejection {
	if r < 0 || int(r) >= a.nregs {
		return a.reject(pc, ReasonUnsupportedOp, "register r%d outside the frame", r)
	}
	if a.isLocal(r) {
		if !t.Kind.IsData() {
			return a.reject(pc, ReasonOperandTypes, "%s would hold %s; locals hold only int, float, bool or None", a.regName(r), t)
		}
		res.writes = append(res.writes, localWrite{reg: r, t: t})
	}
	out[r] = avalOf(t)
	return nil
}

func isNum(k Kind) bool { return k == KindInt || k == KindFloat || k == KindBool }

// inplaceBase maps each accepted in-place operation to its binary one.
var inplaceBase = map[bytecode.Op]bytecode.Op{
	bytecode.OpInplaceAdd:         bytecode.OpAdd,
	bytecode.OpInplaceSubtract:    bytecode.OpSubtract,
	bytecode.OpInplaceMultiply:    bytecode.OpMultiply,
	bytecode.OpInplaceTrueDivide:  bytecode.OpTrueDivide,
	bytecode.OpInplaceFloorDivide: bytecode.OpFloorDivide,
	bytecode.OpInplaceRemainder:   bytecode.OpRemainder,
	bytecode.OpInplacePower:       bytecode.OpPower,
	bytecode.OpInplaceLshift:      bytecode.OpLshift,
	bytecode.OpInplaceRshift:      bytecode.OpRshift,
	bytecode.OpInplaceAnd:         bytecode.OpAnd,
	bytecode.OpInplaceOr:          bytecode.OpOr,
	bytecode.OpInplaceXor:         bytecode.OpXor,
}

// binaryBase returns the binary operation of an in-place one, and any other
// operation itself.
func binaryBase(op bytecode.Op) bytecode.Op {
	if b, ok := inplaceBase[op]; ok {
		return b
	}
	return op
}

// binaryType returns the type of l op r with Python's semantics, and the
// stop conditions of the compiled path.
func binaryType(op bytecode.Op, l, r Kind) (Kind, []StopKind, bool) {
	if !isNum(l) || !isNum(r) {
		return 0, nil, false
	}
	float := l == KindFloat || r == KindFloat
	switch binaryBase(op) {
	case bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply:
		if float {
			return KindFloat, nil, true
		}
		return KindInt, []StopKind{StopIntOverflow}, true
	case bytecode.OpTrueDivide:
		if float {
			return KindFloat, []StopKind{StopZeroDivisor}, true
		}
		return KindFloat, []StopKind{StopZeroDivisor, StopWideDivide}, true
	case bytecode.OpFloorDivide:
		if float {
			return KindFloat, []StopKind{StopZeroDivisor}, true
		}
		return KindInt, []StopKind{StopZeroDivisor, StopIntOverflow}, true
	case bytecode.OpRemainder:
		if float {
			return KindFloat, []StopKind{StopZeroDivisor}, true
		}
		return KindInt, []StopKind{StopZeroDivisor}, true
	case bytecode.OpPower:
		if float {
			return KindFloat, []StopKind{StopFloatPow}, true
		}
		return KindInt, []StopKind{StopNegativeExponent, StopIntOverflow}, true
	case bytecode.OpLshift:
		if float {
			return 0, nil, false
		}
		return KindInt, []StopKind{StopNegativeShift, StopIntOverflow}, true
	case bytecode.OpRshift:
		if float {
			return 0, nil, false
		}
		return KindInt, []StopKind{StopNegativeShift}, true
	case bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor:
		if float {
			return 0, nil, false
		}
		if l == KindBool && r == KindBool {
			return KindBool, nil, true
		}
		return KindInt, nil, true
	}
	return 0, nil, false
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
		// LoadAttr is never accepted, but its rejection is made in step,
		// where a module owner can be distinguished: a.b.f without an alias
		// gets a reason that says so. check still rejects a LoadAttr that
		// the abstract states do not reach.
		if ins.Flags != 0 {
			return a.reject(pc, ReasonUnsupportedOp, "%s with flags %#x", ins.Op, ins.Flags)
		}
		return nil
	}
	if !acceptedOp[ins.Op] {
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
// is a LoadConst or the LoadCommonConstant of a value (None, the empty
// str, True, False or -1).
func loadedConst(co *bytecode.Code, ins bytecode.Instr) (bytecode.Const, bool) {
	switch ins.Op {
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

// step computes what the instruction at pc does to the state in.
func (a *analysis) step(pc int, in []aval) (res stepResult) {
	co := a.co
	ins := co.Instrs[pc]
	next := func(out []aval) {
		if pc+1 < len(co.Instrs) {
			res.succs = append(res.succs, succ{pc + 1, out})
		}
	}
	clone := func() []aval { return append([]aval(nil), in...) }
	fail := func(err *rejection) stepResult { return stepResult{err: err} }

	if err := a.checkOp(pc); err != nil {
		return fail(err)
	}

	switch op := ins.Op; op {
	case bytecode.OpNop:
		next(in)

	case bytecode.OpMove:
		t, err := a.read(pc, in, ins.B)
		if err != nil {
			return fail(err)
		}
		out := clone()
		if err := a.write(pc, out, ins.A, t, &res); err != nil {
			return fail(err)
		}
		res.result = t
		next(out)

	case bytecode.OpLoadConst, bytecode.OpLoadInt, bytecode.OpLoadCommonConstant:
		var t Type
		c, _ := loadedConst(co, ins)
		switch c.Kind {
		case bytecode.ConstInt:
			t = TypeInt
			if c.Big != nil {
				// The compiled code always stops here, as the operation that
				// the compiler folded into the constant would (checkConst). The code after
				// it is typed as if it went on, so that the function and its
				// callers have their types.
				res.stops = []StopKind{StopIntOverflow}
			}
		case bytecode.ConstFloat:
			t = TypeFloat
		case bytecode.ConstBool:
			t = TypeBool
		case bytecode.ConstNone:
			t = TypeNone
		}
		out := clone()
		if err := a.write(pc, out, ins.A, t, &res); err != nil {
			return fail(err)
		}
		res.result = t
		next(out)

	case bytecode.OpLoadNone:
		t := TypeNone
		out := clone()
		if err := a.write(pc, out, ins.A, t, &res); err != nil {
			return fail(err)
		}
		res.result = t
		next(out)

	case bytecode.OpLoadNull:
		if a.isLocal(ins.A) {
			return fail(a.reject(pc, ReasonUnsupportedOp, "clears %s (an inlined comprehension)", a.regName(ins.A)))
		}
		out := clone()
		if err := a.write(pc, out, ins.A, Type{Kind: KindNull}, &res); err != nil {
			return fail(err)
		}
		res.result = Type{Kind: KindNull}
		next(out)

	case bytecode.OpCheckFast:
		if !a.isLocal(ins.A) {
			return fail(a.reject(pc, ReasonUnsupportedOp, "CheckFast of a temporary"))
		}
		v := in[ins.A]
		if v.bits&bitUnbound == 0 {
			if _, err := a.readData(pc, in, ins.A); err != nil {
				return fail(err)
			}
			next(in)
			break
		}
		res.stops = []StopKind{StopUnbound}
		bound := v.unbound()
		if bound.bits == 0 {
			// Unbound on every path: the compiled code always stops here.
			break
		}
		t, ok := bound.single()
		if !ok || !t.Kind.IsData() {
			return fail(a.reject(pc, ReasonMixedLocal, "%s holds %s where it is read", a.regName(ins.A), v.describe()))
		}
		out := clone()
		out[ins.A] = bound
		next(out)

	case bytecode.OpLoadGlobal:
		name := co.Names[ins.B]
		t, g, err := a.mod.resolve(a, pc, name)
		if err != nil {
			return fail(err)
		}
		out := clone()
		if err := a.write(pc, out, ins.A, t, &res); err != nil {
			return fail(err)
		}
		res.result = t
		res.global = g
		res.stops = []StopKind{StopGlobal}
		next(out)

	case bytecode.OpLoadAttr:
		attr := co.Names[ins.C]
		if owner, ok := in[ins.B].single(); ok && owner.Kind == KindModule {
			return fail(a.reject(pc, ReasonAttribute, "%s.%s is a nested module attribute: a.b.f(...) without an alias is not accepted; use import a.b as G and call G.f(...)", owner.Name, attr))
		}
		return fail(a.reject(pc, ReasonAttribute, "an attribute"))

	case bytecode.OpLoadMethod:
		owner, err := a.read(pc, in, ins.B)
		if err != nil {
			return fail(err)
		}
		attr := co.Names[ins.C]
		if a.isLocal(ins.A) || a.isLocal(ins.A+1) {
			return fail(a.reject(pc, ReasonUnsupportedOp, "LoadMethod into a local"))
		}
		var t Type
		switch owner.Kind {
		case KindMathModule:
			if mathFuncs[attr] == nil {
				return fail(a.reject(pc, ReasonMathAttr, "math.%s is not an accepted function of math", attr))
			}
			t = Type{Kind: KindMathFunc, Name: attr}
			res.stops = []StopKind{StopMathAttr}
		case KindModule:
			mref := a.mod.moduleRefs[owner.Name]
			if mref == nil || mref.file == nil || mref.file.unit == nil {
				return fail(a.reject(pc, ReasonModuleAttr, "%s.%s does not resolve to a function of a module of the program", owner.Name, attr))
			}
			ref, state := a.mod.prog.functionExport(mref.file, attr, map[string]bool{})
			if state != exportFunc {
				return fail(a.reject(pc, ReasonModuleAttr, "%s.%s is not an accepted function of the module", owner.Name, attr))
			}
			if rej := rejectCallee(a, pc, ref); rej != nil {
				return fail(rej)
			}
			a.mod.funcRefs[ref.key] = ref
			t = Type{Kind: KindFunc, Name: ref.key}
			res.attrOwner = mref.key
			res.attrRef = ref
			res.stops = []StopKind{StopModuleAttr}
		default:
			return fail(a.reject(pc, ReasonAttribute, "a method call on %s (.%s)", owner, attr))
		}
		out := clone()
		if err := a.write(pc, out, ins.A, t, &res); err != nil {
			return fail(err)
		}
		if err := a.write(pc, out, ins.A+1, Type{Kind: KindNull}, &res); err != nil {
			return fail(err)
		}
		res.result = t
		res.attr = attr
		next(out)

	case bytecode.OpNegative, bytecode.OpIntrinsic1, bytecode.OpInvert:
		t, err := a.readData(pc, in, ins.B)
		if err != nil {
			return fail(err)
		}
		var r Type
		switch {
		case op == bytecode.OpInvert && t.Kind == KindInt:
			r = TypeInt
		case op == bytecode.OpInvert && t.Kind == KindBool:
			return fail(a.reject(pc, ReasonOperandTypes, "~ of a bool, which is deprecated and warns"))
		case op == bytecode.OpInvert:
			return fail(a.reject(pc, ReasonOperandTypes, "~ of %s", t))
		case t.Kind == KindFloat:
			r = TypeFloat
		case t.Kind == KindInt:
			r = TypeInt
			if op == bytecode.OpNegative {
				res.stops = []StopKind{StopIntOverflow}
			}
		case t.Kind == KindBool:
			r = TypeInt
		default:
			return fail(a.reject(pc, ReasonOperandTypes, "a unary operation on %s", t))
		}
		out := clone()
		if err := a.write(pc, out, ins.A, r, &res); err != nil {
			return fail(err)
		}
		res.result = r
		next(out)

	case bytecode.OpNot:
		if _, err := a.readScalar(pc, in, ins.B); err != nil {
			return fail(err)
		}
		out := clone()
		if err := a.write(pc, out, ins.A, TypeBool, &res); err != nil {
			return fail(err)
		}
		res.result = TypeBool
		next(out)

	case bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply, bytecode.OpTrueDivide,
		bytecode.OpFloorDivide, bytecode.OpRemainder, bytecode.OpPower, bytecode.OpLshift,
		bytecode.OpRshift, bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor,
		bytecode.OpInplaceAdd, bytecode.OpInplaceSubtract, bytecode.OpInplaceMultiply,
		bytecode.OpInplaceTrueDivide, bytecode.OpInplaceFloorDivide, bytecode.OpInplaceRemainder,
		bytecode.OpInplacePower, bytecode.OpInplaceLshift, bytecode.OpInplaceRshift,
		bytecode.OpInplaceAnd, bytecode.OpInplaceOr, bytecode.OpInplaceXor:
		l, err := a.readData(pc, in, ins.B)
		if err != nil {
			return fail(err)
		}
		r, err := a.readData(pc, in, ins.C)
		if err != nil {
			return fail(err)
		}
		k, stops, ok := binaryType(op, l.Kind, r.Kind)
		if !ok {
			return fail(a.reject(pc, ReasonOperandTypes, "%s of %s and %s", op, l, r))
		}
		if l.Kind == KindFloat && r.Kind == KindFloat && ins.B != ins.C {
			// Two NaNs, tested where the generated code tests them: before
			// float_pow, after the zero divisor of the others.
			if binaryBase(op) == bytecode.OpPower {
				stops = append([]StopKind{StopNaNOperands}, stops...)
			} else {
				stops = append(append([]StopKind(nil), stops...), StopNaNOperands)
			}
		}
		out := clone()
		t := Type{Kind: k}
		if err := a.write(pc, out, ins.A, t, &res); err != nil {
			return fail(err)
		}
		res.result = t
		res.stops = stops
		next(out)

	case bytecode.OpLt, bytecode.OpLe, bytecode.OpGt, bytecode.OpGe, bytecode.OpEq, bytecode.OpNe,
		bytecode.OpIs, bytecode.OpIsNot:
		l, err := a.readData(pc, in, ins.B)
		if err != nil {
			return fail(err)
		}
		r, err := a.readData(pc, in, ins.C)
		if err != nil {
			return fail(err)
		}
		ok := false
		switch op {
		case bytecode.OpLt, bytecode.OpLe, bytecode.OpGt, bytecode.OpGe:
			ok = isNum(l.Kind) && isNum(r.Kind)
		case bytecode.OpEq, bytecode.OpNe:
			// Not of a list or a tuple, whose comparison compares items.
			ok = l.Kind.IsScalar() && r.Kind.IsScalar()
		case bytecode.OpIs, bytecode.OpIsNot:
			// Only identities that do not depend on how values are
			// represented: None is a singleton, and so are True and False.
			ok = l.Kind == KindNone || r.Kind == KindNone || (l.Kind == KindBool && r.Kind == KindBool)
		}
		if !ok {
			return fail(a.reject(pc, ReasonOperandTypes, "%s of %s and %s", op, l, r))
		}
		if op != bytecode.OpIs && op != bytecode.OpIsNot && compareCountsRecursion(l.Kind, r.Kind) {
			res.stops = []StopKind{StopCRecursion}
		}
		out := clone()
		if err := a.write(pc, out, ins.A, TypeBool, &res); err != nil {
			return fail(err)
		}
		res.result = TypeBool
		next(out)

	case bytecode.OpJump:
		res.succs = append(res.succs, succ{int(ins.A), in})

	case bytecode.OpJumpBackward:
		res.stops = []StopKind{StopPendingLocals, StopPendingBreaker}
		res.succs = append(res.succs, succ{int(ins.A), in})

	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		// The truth of a list or a tuple is its length's: not accepted.
		// Whether one is None is known.
		read := a.readScalar
		if op == bytecode.OpJumpIfNone || op == bytecode.OpJumpIfNotNone {
			read = a.readData
		}
		if _, err := read(pc, in, ins.A); err != nil {
			return fail(err)
		}
		res.succs = append(res.succs, succ{int(ins.B), in})
		next(in)

	case bytecode.OpGetIter:
		t, err := a.read(pc, in, ins.B)
		if err != nil {
			return fail(err)
		}
		var it Type
		switch t.Kind {
		case KindRange:
			it = Type{Kind: KindRangeIter}
			res.stops = []StopKind{StopLongRange}
		case KindList:
			// list_iter, which neither fails nor counts the recursion.
			it = Type{Kind: KindListIter, Elem: t.Elem}
		case KindTuple:
			it = Type{Kind: KindTupleIter, Elem: t.Elem}
		default:
			return fail(a.reject(pc, ReasonUnsupportedOp, "iteration over %s (only for ... in range(...), a list or a tuple)", t))
		}
		out := clone()
		if err := a.write(pc, out, ins.A, it, &res); err != nil {
			return fail(err)
		}
		res.result = it
		next(out)

	case bytecode.OpForIter:
		t, err := a.read(pc, in, ins.B)
		if err != nil {
			return fail(err)
		}
		item := TypeInt
		switch t.Kind {
		case KindRangeIter:
		case KindListIter, KindTupleIter:
			item = Type{Kind: t.Elem}
			res.stops = []StopKind{StopItemType}
		default:
			return fail(a.reject(pc, ReasonUnsupportedOp, "iteration over %s (only for ... in range(...), a list or a tuple)", t))
		}
		out := clone()
		if err := a.write(pc, out, ins.A, item, &res); err != nil {
			return fail(err)
		}
		res.result = item
		next(out)
		// Exhaustion jumps to C without writing A.
		res.succs = append(res.succs, succ{int(ins.C), in})

	case bytecode.OpGetItem:
		seq, err := a.read(pc, in, ins.B)
		if err != nil {
			return fail(err)
		}
		if seq.Kind != KindList && seq.Kind != KindTuple {
			return fail(a.reject(pc, ReasonContainer, "a subscript of %s (only of a list or a tuple)", seq))
		}
		index, err := a.read(pc, in, ins.C)
		if err != nil {
			return fail(err)
		}
		if index.Kind != KindInt {
			return fail(a.reject(pc, ReasonContainer, "a subscript of %s by %s (only by an int)", seq, index))
		}
		item := Type{Kind: seq.Elem}
		out := clone()
		if err := a.write(pc, out, ins.A, item, &res); err != nil {
			return fail(err)
		}
		res.result = item
		res.stops = []StopKind{StopIndex, StopItemType}
		next(out)

	case bytecode.OpStoreItem:
		seq, err := a.read(pc, in, ins.A)
		if err != nil {
			return fail(err)
		}
		if seq.Kind != KindList {
			return fail(a.reject(pc, ReasonContainer, "an item assignment of %s (only of a list)", seq))
		}
		index, err := a.read(pc, in, ins.B)
		if err != nil {
			return fail(err)
		}
		if index.Kind != KindInt {
			return fail(a.reject(pc, ReasonContainer, "an item assignment of %s by %s (only by an int)", seq, index))
		}
		if _, err := a.readData(pc, in, ins.C); err != nil {
			return fail(err)
		}
		res.stops = []StopKind{StopIndex}
		next(in)

	case bytecode.OpUnpackSequence:
		seq, err := a.read(pc, in, ins.B)
		if err != nil {
			return fail(err)
		}
		if seq.Kind != KindList && seq.Kind != KindTuple {
			return fail(a.reject(pc, ReasonContainer, "unpacking of %s (only of a list or a tuple)", seq))
		}
		item := Type{Kind: seq.Elem}
		out := clone()
		for i := int32(0); i < ins.C; i++ {
			if err := a.write(pc, out, ins.A+i, item, &res); err != nil {
				return fail(err)
			}
		}
		res.stops = []StopKind{StopUnpackLength}
		if ins.C > 0 {
			res.result = item
			res.stops = append(res.stops, StopItemType)
		}
		next(out)

	case bytecode.OpBuildTuple, bytecode.OpBuildList:
		what := "a tuple"
		kind := KindTuple
		if op == bytecode.OpBuildList {
			what, kind = "a list display", KindList
		}
		if ins.C <= 0 {
			return fail(a.reject(pc, ReasonContainer, "an empty %s (%s)", strings.TrimPrefix(what, "a "), op))
		}
		var elem Kind
		for i := int32(0); i < ins.C; i++ {
			t, err := a.readData(pc, in, ins.B+i)
			if err != nil {
				return fail(err)
			}
			switch {
			case !t.Kind.IsItem():
				return fail(a.reject(pc, ReasonContainer, "%s of %s (only of int, float or bool items)", what, t))
			case i > 0 && t.Kind != elem:
				return fail(a.reject(pc, ReasonContainer, "%s of %s and %s (only of items of one type)", what, elem, t))
			}
			elem = t.Kind
		}
		t := Type{Kind: kind, Elem: elem}
		out := clone()
		if err := a.write(pc, out, ins.A, t, &res); err != nil {
			return fail(err)
		}
		res.result = t
		next(out)

	case bytecode.OpCall:
		return a.stepCall(pc, in)

	case bytecode.OpReturn:
		t, err := a.readData(pc, in, ins.A)
		if err != nil {
			return fail(err)
		}
		res.ret = t

	default:
		return fail(a.reject(pc, ReasonUnsupportedOp, "%s", op))
	}
	return res
}

// stepCall is step for a Call.
func (a *analysis) stepCall(pc int, in []aval) (res stepResult) {
	ins := a.co.Instrs[pc]
	fail := func(err *rejection) stepResult { return stepResult{err: err} }
	callee, err := a.read(pc, in, ins.B)
	if err != nil {
		return fail(err)
	}
	self, err := a.read(pc, in, ins.B+1)
	if err != nil {
		return fail(err)
	}
	if self.Kind != KindNull {
		return fail(a.reject(pc, ReasonCallShape, "a call with self (%s)", self))
	}
	nargs := int(ins.C)
	args := make([]Type, nargs)
	for i := range args {
		t, err := a.readData(pc, in, ins.B+2+int32(i))
		if err != nil {
			return fail(err)
		}
		args[i] = t
	}
	call := &Call{Name: callee.Name, Args: args}
	var stops []StopKind
	var resultType Type
	switch callee.Kind {
	case KindFunc:
		ref := a.mod.funcRefs[callee.Name]
		if ref == nil || ref.cand == nil || funcRefVerdict(ref) != "" {
			if ref != nil {
				if rej := rejectCallee(a, pc, ref); rej != nil {
					return fail(rej)
				}
			}
			return fail(a.reject(pc, ReasonCalleeRejected, "calls %s, which is not accepted", callee.Name))
		}
		c := ref.cand
		call.ref = ref
		if nargs != len(c.params) {
			return fail(a.reject(pc, ReasonCallArgs, "calls %s with %d arguments; it has %d parameters", callee.Name, nargs, len(c.params)))
		}
		for i, t := range args {
			// A list (tuple) parameter takes a list (tuple) of any item
			// type: the callee checks the items that it reads.
			if t != c.params[i] && !(t.Kind.IsSeq() && t.Kind == c.params[i].Kind) {
				return fail(a.reject(pc, ReasonCallArgs, "calls %s with %s for the parameter %s: %s", callee.Name, t, c.code.LocalsPlusNames[i], c.params[i]))
			}
		}
		call.Kind = CallFunc
		resultType = c.ret
		stops = []StopKind{StopCallee, StopCallError, StopCallResult, StopCallLocals, StopCallBreaker}
	case KindMathFunc:
		mf := mathFuncs[callee.Name]
		if nargs != mf.NArgs {
			return fail(a.reject(pc, ReasonMathAttr, "math.%s with %d arguments; accepted with %d", callee.Name, nargs, mf.NArgs))
		}
		for _, t := range args {
			if !isNum(t.Kind) {
				return fail(a.reject(pc, ReasonOperandTypes, "math.%s of %s", callee.Name, t))
			}
		}
		call.Kind = CallMath
		resultType = Type{Kind: mf.Result}
		// The cache hit and the C recursion of the call (and of
		// int.__floor__ and int.__ceil__), then the function's own stop.
		stops = []StopKind{StopCallCache, StopCRecursion}
		switch {
		case mf.Stop == StopIntConversion:
			if args[0].Kind == KindFloat {
				stops = append(stops, StopIntConversion)
			}
		case mf.Stop != 0:
			stops = append(stops, mf.Stop)
		}
	case KindBuiltin:
		call.Kind = CallBuiltin
		var rej *rejection
		resultType, stops, rej = a.builtinCall(pc, callee.Name, args)
		if rej != nil {
			return fail(rej)
		}
	default:
		return fail(a.reject(pc, ReasonCallShape, "a call of %s", callee))
	}
	call.Result = resultType
	res.call = call
	if call.Kind != CallFunc {
		// CALL's check of pending work after the C function returned,
		// whose work the compiled code does.
		stops = append(append([]StopKind(nil), stops...), StopPendingLocals, StopPendingBreaker)
	}
	res.stops = stops
	res.result = resultType
	if resultType.Kind == KindNever {
		// The callee's compiled code never returns: on the compiled path
		// nothing follows the call (a normal return is a StopCallResult).
		return res
	}
	out := append([]aval(nil), in...)
	if err := a.write(pc, out, ins.A, resultType, &res); err != nil {
		return fail(err)
	}
	if pc+1 < len(a.co.Instrs) {
		res.succs = append(res.succs, succ{pc + 1, out})
	}
	return res
}

// compareCountsRecursion reports whether the interpreter's comparison of
// operands of the kinds l and r may count the C recursion
// (StopCRecursion): a bool or None operand (PyObject_RichCompare), or an
// int and a float (float_richcompare, which compares two ints for operands
// of one exponent). Two ints or two floats compare in COMPARE_OP's own
// paths, which count nothing.
func compareCountsRecursion(l, r Kind) bool {
	switch {
	case l == KindNone || r == KindNone, l == KindBool || r == KindBool:
		return true
	case l != r:
		return true
	}
	return false
}

// builtinCall types a call of a builtin.
func (a *analysis) builtinCall(pc int, name string, args []Type) (Type, []StopKind, *rejection) {
	bad := func() (Type, []StopKind, *rejection) {
		parts := make([]string, len(args))
		for i, t := range args {
			parts[i] = t.String()
		}
		return Type{}, nil, a.reject(pc, ReasonBuiltinCall, "%s(%s) is not an accepted call of the builtin", name, strings.Join(parts, ", "))
	}
	switch name {
	case "abs":
		if len(args) != 1 {
			return bad()
		}
		// abs is METH_O: its cache hit counts the C recursion.
		switch args[0].Kind {
		case KindInt:
			return TypeInt, []StopKind{StopCallCache, StopCRecursion, StopIntOverflow}, nil
		case KindBool:
			return TypeInt, []StopKind{StopCallCache, StopCRecursion}, nil
		case KindFloat:
			return TypeFloat, []StopKind{StopCallCache, StopCRecursion}, nil
		}
	case "min", "max":
		if len(args) != 2 || args[0] != args[1] || !isNum(args[0].Kind) {
			return bad()
		}
		// min_max compares the arguments with PyObject_RichCompareBool.
		return args[0], []StopKind{StopCallCache, StopCRecursion}, nil
	case "int":
		if len(args) != 1 {
			return bad()
		}
		switch args[0].Kind {
		case KindInt, KindBool:
			return TypeInt, nil, nil
		case KindFloat:
			return TypeInt, []StopKind{StopIntConversion}, nil
		}
	case "float":
		if len(args) == 1 && isNum(args[0].Kind) {
			return TypeFloat, nil, nil
		}
	case "bool":
		if len(args) == 1 && args[0].Kind.IsScalar() {
			return TypeBool, nil, nil
		}
	case "len":
		// CALL_LEN's hit, which counts no recursion, or the first run of
		// the Call, whose generic call of builtin_len counts it once.
		if len(args) == 1 && (args[0].Kind == KindList || args[0].Kind == KindTuple) {
			return TypeInt, []StopKind{StopCallCache, StopCRecursion}, nil
		}
	case "range":
		if len(args) < 1 || len(args) > 3 {
			return bad()
		}
		for _, t := range args {
			if t.Kind != KindInt {
				return bad()
			}
		}
		var stops []StopKind
		if len(args) == 3 {
			stops = []StopKind{StopRangeZeroStep}
		}
		return Type{Kind: KindRange}, stops, nil
	}
	return bad()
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
		entry[r] = aval{bits: bitUnbound}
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
		st := a.step(pc, a.in[pc])
		if st.err != nil {
			continue
		}
		for _, s := range st.succs {
			if s.pc < 0 || s.pc >= n {
				continue
			}
			if a.in[s.pc] == nil {
				a.in[s.pc] = append([]aval(nil), s.state...)
			} else {
				changed := false
				for r := range s.state {
					j := a.in[s.pc][r].join(s.state[r])
					if j != a.in[s.pc][r] {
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
	firstReturn := map[Type]int{} // the first Return of each type
	// The types of each local and the first instruction that gave each.
	localKinds := make([]aval, a.nlocal)
	firstWrite := make([]map[Type]int, a.nlocal)
	for i, t := range a.cand.params {
		localKinds[i] = avalOf(t)
		firstWrite[i] = map[Type]int{t: -1}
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
		st := a.step(pc, in)
		if st.err != nil {
			res.err = st.err
			return res
		}
		ti := &res.instrs[pc]
		ti.Reachable = true
		ti.Result = st.result
		ti.Stops = st.stops
		if pc == 0 {
			// The function's entry: RESUME's check of the eval breaker,
			// whose pending work the compiled code does before the first
			// instruction, which is the NOP that stands for RESUME, or the
			// body's own when the body is on the line of the def.
			ti.Stops = append(slices.Clone(st.stops), StopPendingLocals, StopPendingBreaker)
		}
		ti.Call = st.call
		ti.Attr = st.attr
		if st.attr != "" {
			if st.attrOwner == "" {
				mathAttrs[st.attr] = true
			} else {
				attrs := moduleAttrs[st.attrOwner]
				if attrs == nil {
					attrs = map[string]*funcRef{}
					moduleAttrs[st.attrOwner] = attrs
				}
				attrs[st.attr] = st.attrRef
			}
		}
		ti.Live = liveRegs(pc)
		if st.global != nil {
			g := globals[st.global.Name]
			if g == nil {
				g = st.global
				globals[g.Name] = g
			}
			ti.Global = g
		}
		if st.call != nil && st.call.Kind == CallFunc {
			callees[st.call.Name] = true
		}
		if st.call != nil {
			for _, r := range liveRegs(pc + 1) {
				if r != co.Instrs[pc].A {
					ti.LiveAfter = append(ti.LiveAfter, r)
				}
			}
		}
		if co.Instrs[pc].Op == bytecode.OpReturn {
			if _, ok := firstReturn[st.ret]; !ok {
				firstReturn[st.ret] = pc
			}
			rets = rets.join(avalOf(st.ret))
		}
		for _, w := range st.writes {
			localKinds[w.reg] = localKinds[w.reg].join(avalOf(w.t))
			if firstWrite[w.reg] == nil {
				firstWrite[w.reg] = map[Type]int{}
			}
			if _, ok := firstWrite[w.reg][w.t]; !ok {
				firstWrite[w.reg][w.t] = pc
			}
		}
		// A stop writes the live temporaries back from their types here
		// (after a call: those live after it, with the result as it is).
		if len(st.stops) > 0 {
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
		if _, ok := localKinds[r].single(); ok || localKinds[r].bits&kindBits == 0 {
			continue
		}
		var parts []string
		at := -1
		for _, t := range typesByFirst(firstWrite[r]) {
			pc := firstWrite[r][t]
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
	if rets.bits != 0 {
		t, ok := rets.single()
		if !ok {
			var parts []string
			at := -1
			for _, t := range typesByFirst(firstReturn) {
				pc := firstReturn[t]
				parts = append(parts, fmt.Sprintf("%s (line %d)", t, a.line(pc)))
				at = max(at, pc)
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

// typesByFirst returns the types of first in the order of their first
// instructions (-1, a parameter's annotation, first), the same instruction
// by kind.
func typesByFirst(first map[Type]int) []Type {
	ts := make([]Type, 0, len(first))
	for t := range first {
		ts = append(ts, t)
	}
	sort.Slice(ts, func(i, j int) bool {
		a, b := ts[i], ts[j]
		if first[a] != first[b] {
			return first[a] < first[b]
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Elem < b.Elem
	})
	return ts
}

// slotOf converts an abstract value to the typed form's Slot.
func slotOf(v aval) Slot {
	if v.bits&bitUnbound != 0 {
		t, ok := v.unbound().single()
		if ok {
			return Slot{Type: t, Binding: MaybeSet}
		}
		return Slot{}
	}
	if t, ok := v.single(); ok {
		return Slot{Type: t, Binding: Set}
	}
	return Slot{}
}
