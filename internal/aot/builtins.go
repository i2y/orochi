package aot

import (
	"fmt"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the calls of the builtins over the items of an iterable (sum,
// min, max, any, all, sorted), and of divmod, round, pow, and isinstance with a
// builtin type.
//
// The work of each is a function of aotrt, which does nothing where the
// builtin would run Python code or raise. The code stops before the call then,
// and the interpreter makes it: none of these changes its arguments.

var builtinRules = []rule{{ops(bytecode.OpCall, bytecode.OpCallKw), inferBuiltin, emitBuiltin}}

// builtinCall is a call of a builtin: a methodCall without an object.
type builtinCall struct {
	methodCall
	// kwnames are the names of the last arguments.
	kwnames []string
}

// keyword returns the index of the argument name, and -1 when there is none.
func (c *builtinCall) keyword(name string) int {
	if i := slices.Index(c.kwnames, name); i >= 0 {
		return len(c.args) - len(c.kwnames) + i
	}
	return -1
}

// optional is keyword for a parameter that can also be argument i.
func (c *builtinCall) optional(i int, name string) int {
	if i < len(c.args)-len(c.kwnames) {
		return i
	}
	return c.keyword(name)
}

// only reports whether the call has from min to max positional arguments and
// no keywords but those of names.
func (c *builtinCall) only(min, max int, names ...string) bool {
	n := len(c.args) - len(c.kwnames)
	for _, name := range c.kwnames {
		if !slices.Contains(names, name) {
			return false
		}
	}
	return n >= min && n <= max && len(c.args) <= max+len(names)
}

// A builtin is how a builtin is compiled, as a method is.
type builtin struct {
	// number is the name of the builtin's number in aotrt.
	number string
	infer  func(st *state, c *builtinCall) (opInfo, bool)
	emit   func(fg *funcGen, pc int, c *builtinCall) string
}

func inferBuiltin(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	callee := st.typ(in.B)
	b := builtins[callee.Name]
	if callee.Kind != KindBuiltin || b == nil || st.typ(in.B+1).Kind != KindNull {
		return opInfo{}, false
	}
	c := &builtinCall{methodCall: methodCall{name: callee.Name, args: make([]Type, in.C), first: in.B + 2}}
	if in.Op == bytecode.OpCallKw {
		var ok bool
		if c.kwnames, ok = st.kwNames(pc, in); !ok {
			return opInfo{}, false
		}
	}
	switch {
	case (c.name == "min" || c.name == "max") && len(c.args)-len(c.kwnames) != 1:
		// Of several arguments: another rule has these.
		return opInfo{}, false
	case c.name == "isinstance" && in.C == 2 && st.typ(c.first+1).Kind != KindBuiltin:
		return opInfo{}, false
	}
	for i := range c.args {
		r := c.first + int32(i)
		c.args[i] = st.typ(r)
		k := c.args[i].Kind
		if c.name == "isinstance" && i == 1 || i == 0 && (k == KindView && reduces[c.name] || k == KindRange && c.name == "sum") {
			continue
		}
		if _, ok := st.data(r); !ok {
			return opInfo{}, false
		}
	}
	info, ok := b.infer(st, c)
	switch {
	case !ok && c.kwnames != nil:
		// The rule for keywords says what is wrong.
		return opInfo{}, false
	case !ok:
		return st.refuse(ReasonBuiltinCall, "%s is not an accepted call", callText(c.name, c.args))
	case info.NoNext:
		return info, true
	}
	call := callInfo(in, &Call{Kind: CallBuiltin, Name: c.name, Args: c.args, Result: c.result}, append([]StopKind{StopCRecursion}, info.Stops...))
	call.Learns, call.Data = info.Learns, c
	return call, true
}

func emitBuiltin(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	c, ok := info.Data.(*builtinCall)
	if !ok {
		return fmt.Errorf("a call of a builtin that is not known")
	}
	b := builtins[c.name]
	fg.builtinCall(pc, in, b.number, func() {
		fg.stopIf(StopCRecursion, "!aotrt.CallRoom(ts)", pc)
		fg.assign(int(in.A), c.result.Kind, b.emit(fg, pc, c))
	})
	return nil
}

// itemOf returns the type of the items of argument i, an iterable. known is
// false when the analysis has not seen them yet.
func (c *builtinCall) itemOf(st *state, i int) (item Type, known, ok bool) {
	t := c.args[i]
	switch t.Kind {
	case KindList, KindTuple, KindSet, KindDeque, KindView:
		item = *t.Elem
	case KindDict:
		item = *t.Key
	case KindStr:
		return TypeStr, true, true
	case KindRange:
		return TypeInt, true, true
	default:
		return Type{}, false, false
	}
	item, known = st.item(t, item)
	return item, known, true
}

// items returns the Go expression of the Value of the first argument, an
// iterable.
func (c *builtinCall) items(fg *funcGen, pc int) string {
	if fg.kind(pc, int(c.first)) == KindView {
		return fg.iterable(pc, int(c.first))
	}
	return c.box(fg, pc, 0)
}

// reduces are the builtins that take the items of an iterable. An iterator is
// left to the interpreter: where the code stops, its items must still be there.
var reduces = map[string]bool{"all": true, "any": true, "max": true, "min": true, "sorted": true, "sum": true}

// value writes the call of a function of aotrt that returns the Value of the
// result, and the test of its type.
func (c *builtinCall) value(fg *funcGen, pc int, format string, args ...any) string {
	return fg.unbox(StopItemType, pc, c.result, fg.get(StopBuiltinError, pc, format, args...))
}

// inferSum is sum(v, start=0): the items are numbers.
func inferSum(st *state, c *builtinCall) (opInfo, bool) {
	if !c.only(1, 2, "start") {
		return opInfo{}, false
	}
	item, known, ok := c.itemOf(st, 0)
	start := TypeInt
	if i := c.optional(1, "start"); i >= 0 {
		start = c.args[i]
	}
	switch {
	case !ok || start.Kind != KindInt && start.Kind != KindFloat:
		return opInfo{}, false
	case !known:
		return notYet, true
	case c.args[0].Kind == KindRange:
		// The runtime computes it: a list of the items can be too large.
		if start.Kind != KindInt {
			return opInfo{}, false
		}
		return c.returns(TypeInt, StopBuiltinError)
	case start.Kind == KindFloat && (isNum(item.Kind) || item.Kind.IsAny()):
		return c.returns(TypeFloat, itemStops(TypeFloat, StopBuiltinError)...)
	case item.Kind == KindInt || item.Kind == KindBool:
		return c.returns(TypeInt, itemStops(TypeInt, StopBuiltinError)...)
	case item.Kind == KindFloat:
		// The sum of no floats is the int 0.
		return c.returns(TypeFloat, itemStops(TypeFloat, StopBuiltinError)...)
	case item.Kind.IsAny():
		return c.returns(TypeObject, StopBuiltinError)
	}
	return opInfo{}, false
}

func emitSum(fg *funcGen, pc int, c *builtinCall) string {
	if r := int(c.first); c.args[0].Kind == KindRange {
		start := "0"
		if i := c.optional(1, "start"); i >= 0 {
			start = c.data(fg, pc, i)
		}
		return c.pair(fg, pc, "int64", "aotrt.SumRange(%s, %s, %s, %s)", fg.partVar(r, KindRange, "lo"), fg.partVar(r, KindRange, "hi"), fg.partVar(r, KindRange, "st"), start)
	}
	start := "aotrt.Int(0)"
	if i := c.optional(1, "start"); i >= 0 {
		start = c.box(fg, pc, i)
	}
	return c.value(fg, pc, "aotrt.Sum(ts, %s, %s)", c.items(fg, pc), start)
}

// extreme is min(v) or max(v), also with default=x.
func extreme(number, function string) *builtin {
	return &builtin{number,
		func(st *state, c *builtinCall) (opInfo, bool) {
			if !c.only(1, 1, "default") {
				return opInfo{}, false
			}
			item, known, ok := c.itemOf(st, 0)
			switch {
			case !ok:
				return opInfo{}, false
			case !known:
				return notYet, true
			}
			if i := c.keyword("default"); i >= 0 {
				item = Join(item, c.args[i])
			}
			return c.returns(item, itemStops(item, StopBuiltinError)...)
		},
		func(fg *funcGen, pc int, c *builtinCall) string {
			other := "aotrt.Value{}"
			if i := c.keyword("default"); i >= 0 {
				other = c.box(fg, pc, i)
			}
			return c.value(fg, pc, "aotrt.%s(ts, %s, %s)", function, c.items(fg, pc), other)
		},
	}
}

// truths is any(v) or all(v).
func truths(number, function string) *builtin {
	return &builtin{number,
		func(st *state, c *builtinCall) (opInfo, bool) {
			if _, _, ok := c.itemOf(st, 0); !ok || !c.only(1, 1) {
				return opInfo{}, false
			}
			return c.returns(TypeBool, StopBuiltinError)
		},
		func(fg *funcGen, pc int, c *builtinCall) string {
			return c.pair(fg, pc, "bool", "aotrt.%s(ts, %s)", function, c.items(fg, pc))
		},
	}
}

// pair writes the call of a function of aotrt that returns the result as it is
// held, of the Go type typ, and whether it did its work.
func (c *builtinCall) pair(fg *funcGen, pc int, typ, format string, args ...any) string {
	x := fg.temp(typ)
	fg.line("%s, %s = "+format, append([]any{x, fg.scratch("ok")}, args...)...)
	fg.stopIf(StopBuiltinError, "!ok", pc)
	return x
}

// inferSorted is sorted(v), also with reverse=.
func inferSorted(st *state, c *builtinCall) (opInfo, bool) {
	if !c.only(1, 1, "reverse") {
		return opInfo{}, false
	}
	if i := c.keyword("reverse"); i >= 0 && c.args[i].Kind != KindBool {
		return opInfo{}, false
	}
	item, known, ok := c.itemOf(st, 0)
	switch {
	case !ok:
		return opInfo{}, false
	case !known:
		return notYet, true
	}
	t, learns := st.made(KindList, Type{}, item)
	info, ok := c.returns(t, StopBuiltinError)
	info.Learns = learns
	return info, ok
}

func emitSorted(fg *funcGen, pc int, c *builtinCall) string {
	reverse := "false"
	if i := c.keyword("reverse"); i >= 0 {
		reverse = c.data(fg, pc, i)
	}
	return fg.get(StopBuiltinError, pc, "aotrt.Sorted(ts, %s, %s)", c.items(fg, pc), reverse)
}

// inferDivmod is divmod(a, b) of two numbers.
func inferDivmod(st *state, c *builtinCall) (opInfo, bool) {
	if !c.only(2, 2) || !isNum(c.args[0].Kind) || !isNum(c.args[1].Kind) {
		return opInfo{}, false
	}
	t := TypeInt
	if c.args[0].Kind == KindFloat || c.args[1].Kind == KindFloat {
		t = TypeFloat
	}
	return c.returns(TupleOfItems(t, t), StopBuiltinError)
}

func emitDivmod(fg *funcGen, pc int, c *builtinCall) string {
	return fg.get(StopBuiltinError, pc, "aotrt.Divmod(ts, %s, %s)", c.box(fg, pc, 0), c.box(fg, pc, 1))
}

// inferRound is round(x) of a number, and round(x, n) of a float.
func inferRound(st *state, c *builtinCall) (opInfo, bool) {
	switch {
	case !c.only(1, 2) || !isNum(c.args[0].Kind) || len(c.args) == 2 && c.args[1].Kind != KindInt:
		return opInfo{}, false
	case len(c.args) == 2 && c.args[0].Kind != KindFloat:
		return opInfo{}, false
	case len(c.args) == 2:
		return c.returns(TypeFloat, StopBuiltinError)
	case c.args[0].Kind == KindFloat:
		return c.returns(TypeInt, StopBuiltinError)
	}
	return c.returns(TypeInt)
}

func emitRound(fg *funcGen, pc int, c *builtinCall) string {
	switch {
	case len(c.args) == 2:
		return c.pair(fg, pc, "float64", "aotrt.RoundDigits(ts, %s, %s)", c.data(fg, pc, 0), c.data(fg, pc, 1))
	case c.args[0].Kind == KindFloat:
		return c.pair(fg, pc, "int64", "aotrt.Round(%s)", c.data(fg, pc, 0))
	}
	return fg.intOf(pc, int(c.first))
}

// inferPow is pow(a, b) of two ints or with a float, and pow(a, b, m) of ints.
func inferPow(st *state, c *builtinCall) (opInfo, bool) {
	if !c.only(2, 3) {
		return opInfo{}, false
	}
	t := TypeInt
	for _, a := range c.args {
		switch {
		case a.Kind == KindFloat && len(c.args) == 2:
			t = TypeFloat
		case a.Kind != KindInt && a.Kind != KindBool:
			return opInfo{}, false
		}
	}
	return c.returns(t, StopBuiltinError)
}

func emitPow(fg *funcGen, pc int, c *builtinCall) string {
	a, b := int(c.first), int(c.first)+1
	switch {
	case len(c.args) == 3:
		return c.pair(fg, pc, "int64", "aotrt.PowMod(%s, %s, %s)", fg.intOf(pc, a), fg.intOf(pc, b), fg.intOf(pc, b+1))
	case c.result.Kind == KindFloat:
		return c.pair(fg, pc, "float64", "aotrt.FloatPow(%s, %s)", fg.floatOf(pc, a), fg.floatOf(pc, b))
	}
	// PowInt takes no negative exponent, whose result is a float.
	fg.stopIf(StopBuiltinError, fg.intOf(pc, b)+" < 0", pc)
	return c.pair(fg, pc, "int64", "aotrt.PowInt(%s, %s)", fg.intOf(pc, a), fg.intOf(pc, b))
}

// instanceTypes are the builtin types that isinstance is compiled for, with
// the kinds of their instances.
var instanceTypes = map[string][]Kind{
	"bool":  {KindBool},
	"float": {KindFloat},
	"int":   {KindInt, KindBool},
	"str":   {KindStr},
}

func inferIsBuiltinInstance(st *state, c *builtinCall) (opInfo, bool) {
	if !c.only(2, 2) || instanceTypes[c.args[1].Name] == nil {
		return opInfo{}, false
	}
	return c.returns(TypeBool, StopBuiltinError)
}

func emitIsBuiltinInstance(fg *funcGen, pc int, c *builtinCall) string {
	k, class := c.args[0].Kind, c.args[1].Name
	number := map[string]string{"bool": "Bool", "float": "Float", "int": "Int", "str": "Str"}[class]
	fg.isBuiltin(pc, int(c.first)+1, number)
	if k.IsScalar() {
		return fmt.Sprint(slices.Contains(instanceTypes[class], k))
	}
	return c.pair(fg, pc, "bool", "aotrt.IsInstance(ts, %s, aotrt.Builtin%s)", c.box(fg, pc, 0), number)
}

var builtins map[string]*builtin

func init() {
	builtins = map[string]*builtin{
		"all":        truths("All", "AllOf"),
		"any":        truths("Any", "AnyOf"),
		"divmod":     {"Divmod", inferDivmod, emitDivmod},
		"isinstance": {"Isinstance", inferIsBuiltinInstance, emitIsBuiltinInstance},
		"max":        extreme("Max", "MaxOf"),
		"min":        extreme("Min", "MinOf"),
		"pow":        {"Pow", inferPow, emitPow},
		"round":      {"Round", inferRound, emitRound},
		"sorted":     {"Sorted", inferSorted, emitSorted},
		"sum":        {"Sum", inferSum, emitSum},
	}
}
