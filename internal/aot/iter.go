package aot

import (
	"fmt"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the iteration over dicts, sets, deques, the views of dicts and the
// iterators of enumerate, zip and reversed, and the calls of the builtin types
// that take an iterable: enumerate, zip, reversed, list, tuple, set and dict,
// and of collections.deque.
//
// Such an iterator is the interpreter's object (KindIter), whose steps are
// functions of aotrt/cont.go, which run no Python code and raise nothing: a
// step that the interpreter has to make is a stop before the ForIter
// (StopContainer). Two items that ForIter takes only for the UnpackSequence
// after it are never a tuple (KindPair).

var iterRules = []rule{
	{ops(bytecode.OpGetIter), inferIterOf, emitIterOf},
	{ops(bytecode.OpForIter), inferIterNext, emitIterNext},
	{ops(bytecode.OpUnpackSequence), inferUnpackPair, emitUnpackPair},
	{ops(bytecode.OpCall, bytecode.OpCallKw), inferIterCall, emitIterCall},
}

// iterOf is the type of an iterator, or of a view of a dict, by its name, over
// items of the type item.
func iterOf(kind Kind, name string, item Type) Type {
	return Type{Kind: kind, Name: name, Elem: &item}
}

// iterated returns the type of the items that a value of the type t gives,
// and false when compiled code does not iterate over it.
func iterated(t Type) (Type, bool) {
	switch t.Kind {
	case KindList, KindTuple, KindSet, KindDeque, KindView, KindIter, KindEnum, KindZip:
		return *t.Elem, true
	case KindDict:
		return *t.Key, true
	case KindStr:
		return TypeStr, true
	case KindRange, KindRangeIter:
		return TypeInt, true
	}
	return Type{}, false
}

// overUnknown reports whether in, whose operand is of the type t, starts an
// iteration over an object of which nothing is known, or makes a step of it. One
// over a generator, or over an object with an __iter__ of its own, runs Python
// code: where the code has a generic form of its instructions, it goes on with
// that then, instead of a stop in every turn.
func overUnknown(in bytecode.Instr, t Type) bool {
	return in.Op == bytecode.OpGetIter && t.Kind == KindObject || in.Op == bytecode.OpForIter && t.Kind == KindIter && t.Name == "object"
}

func inferIterOf(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t := st.typ(in.B)
	switch t.Kind {
	case KindDict:
		return opInfo{Writes: []regType{{in.A, iterOf(KindIter, "dict", *t.Key)}}, Stops: []StopKind{StopContainer}}, true
	case KindSet:
		return opInfo{Writes: []regType{{in.A, iterOf(KindIter, "set", *t.Elem)}}, Stops: []StopKind{StopContainer}}, true
	case KindDeque:
		return opInfo{Writes: []regType{{in.A, iterOf(KindIter, "deque", *t.Elem)}}, Stops: []StopKind{StopContainer}}, true
	case KindView:
		return opInfo{Writes: []regType{{in.A, iterOf(KindIter, t.Name, *t.Elem)}}, Stops: []StopKind{StopContainer}}, true
	case KindObject:
		return opInfo{Writes: []regType{{in.A, iterOf(KindIter, "object", TypeObject)}}, Stops: []StopKind{StopContainer}}, true
	case KindIter, KindRangeIter, KindEnum, KindZip:
		return opInfo{Writes: []regType{{in.A, t}}}, true
	}
	return opInfo{}, false
}

func emitIterOf(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B := int(in.A), int(in.B)
	switch k := fg.kind(pc, B); k {
	case KindIter, KindRangeIter, KindEnum, KindZip:
		if A != B {
			fg.move(pc, A, B)
		}
	case KindObject:
		of := "IterOfAny"
		if fg.inPlace(pc) {
			of = "NewIterOfAny" // an iterator would give the interpreter only what is left
		}
		fg.assign(A, KindIter, fg.get(StopContainer, pc, "aotrt."+of+"(ts, %s)", fg.regVar(B, k)))
	default:
		fg.assign(A, KindIter, fg.get(StopContainer, pc, "aotrt.IterOf(ts, %s)", fg.regVar(B, k)))
	}
	return nil
}

// givesTuples reports whether the iterator t makes a tuple of each of its
// items.
func givesTuples(t Type) bool {
	return t.Kind != KindIter || t.Name == "items" || t.Name == "enumerate" || t.Name == "zip"
}

func inferIterNext(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t := st.typ(in.B)
	if t.Kind != KindIter && t.Kind != KindEnum && t.Kind != KindZip {
		return opInfo{}, false
	}
	item, stops := *t.Elem, []StopKind{StopContainer}
	if t.Kind != KindIter {
		stops = nil // seqsNext always makes the step
	}
	if givesTuples(t) {
		if next := st.a.co.Instrs[pc+1]; len(item.Items) == 2 && next.Op == bytecode.OpUnpackSequence && next.B == in.A && next.C == 2 && !st.a.target(pc+1) {
			item.Kind = KindPair
		}
		return opInfo{Next: []regType{{in.A, item}}, Stops: stops}, true
	}
	item, ok := st.item(t, item)
	if !ok {
		return opInfo{NoNext: true}, true // the loop can run for no item
	}
	return opInfo{Next: []regType{{in.A, item}}, Stops: itemStops(item, stops...)}, true
}

func emitIterNext(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B, C := int(in.A), int(in.B), int(in.C)
	if fg.kind(pc, B) != KindIter {
		fg.seqsNext(pc, A, B, C, info.Next[0].Type)
		return nil
	}
	item, it := info.Next[0].Type, fg.regVar(B, KindIter)
	fg.forcedStop(StopContainer, pc)
	var v string
	if item.Kind == KindPair {
		fg.line("%s, %s, %s = aotrt.PairNext(ts, %s)", fg.declare(tempName(A, KindPair, "pa"), "aotrt.Value"), fg.declare(tempName(A, KindPair, "pb"), "aotrt.Value"), fg.scratch("state"), it)
	} else {
		v = fg.temp("aotrt.Value")
		fg.line("%s, %s = aotrt.%s%s)", v, fg.scratch("state"), nextOf(fg.slot(pc, B).Type), it)
	}
	fg.line("if state == aotrt.IterEnd {\n%s\n}", fg.goTo(pc, C))
	fg.stopWhere(StopContainer, "state == aotrt.IterStop", pc)
	switch {
	case item.Kind == KindPair:
	case item.Kind.IsAny() || givesTuples(fg.slot(pc, B).Type):
		fg.assign(A, item.Kind, v)
	case item.Kind == KindNone:
		fg.line("if %s = aotrt.IsNone(%s); !ok {\naotrt.IterBack(%s)\n}", fg.scratch("ok"), v, it)
		fg.stopWhere(StopItemType, "!ok", pc)
	default:
		// The interpreter takes the item again.
		x := fg.temp(goType(item.Kind))
		fg.line("if %s, %s = aotrt.%s(%s); !ok {\naotrt.IterBack(%s)\n}", x, fg.scratch("ok"), layouts[item.Kind].as, v, it)
		fg.stopWhere(StopItemType, "!ok", pc)
		fg.assign(A, item.Kind, x)
	}
	return nil
}

// seqsNext writes the step of a KindEnum or a KindZip.
func (fg *funcGen) seqsNext(pc, A, B, C int, item Type) {
	k := fg.kind(pc, B)
	next := func(seq, index string) string {
		v := fg.temp("aotrt.Value")
		fg.line("%s, %s = aotrt.SeqNext(%s, %s)", v, fg.scratch("ok"), fg.partVar(B, k, seq), fg.partVar(B, k, index))
		fg.line("if !ok {\n%s = -1\n%s\n}", fg.partVar(B, k, index), fg.goTo(pc, C))
		return v
	}
	x := next("sq", "ix")
	var a, b string
	if k == KindEnum {
		a, b = "aotrt.Int("+fg.partVar(B, k, "n")+")", x
	} else {
		a, b = x, next("sr", "iy")
	}
	if item.Kind == KindPair {
		fg.line("%s, %s = %s, %s", fg.declare(tempName(A, KindPair, "pa"), "aotrt.Value"), fg.declare(tempName(A, KindPair, "pb"), "aotrt.Value"), a, b)
	} else {
		fg.assign(A, KindTuple, "aotrt.BuildTuple("+a+", "+b+")")
	}
	fg.line("%s++", fg.partVar(B, k, "ix"))
	if k == KindEnum {
		fg.line("%s++", fg.partVar(B, k, "n"))
	} else {
		fg.line("%s++", fg.partVar(B, k, "iy"))
	}
}

// nextOf is the start of the call of the function of aotrt that makes the step
// of an iterator of the type t.
func nextOf(t Type) string {
	switch t.Name {
	case "dict", "keys":
		return "KeyNext("
	case "values":
		return "ValueNext("
	case "set":
		return "SetNext("
	}
	return "Next(ts, "
}

func inferUnpackPair(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	c := st.typ(in.B)
	if c.Kind != KindPair {
		return opInfo{}, false
	}
	var info opInfo
	for i, elem := range c.Items {
		t, ok := st.item(c, elem)
		if !ok {
			return notYet, true
		}
		info.Writes = append(info.Writes, regType{in.A + int32(i), t})
		if !t.Kind.IsAny() {
			info.Stops = []StopKind{StopItemType}
		}
	}
	return info, true
}

func emitUnpackPair(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B := int(in.A), int(in.B)
	a := fg.unbox(StopItemType, pc, info.Writes[0].Type, fg.partVar(B, KindPair, "pa"))
	b := fg.unbox(StopItemType, pc, info.Writes[1].Type, fg.partVar(B, KindPair, "pb"))
	fg.assign(A, info.Writes[0].Type.Kind, a)
	fg.assign(A+1, info.Writes[1].Type.Kind, b)
	return nil
}

// iterCalls are the builtins of this file, with the most arguments that
// compiled code passes.
var iterCalls = map[string]int{"deque": 2, "dict": 1, "enumerate": 2, "list": 1, "reversed": 1, "set": 1, "tuple": 1, "zip": 8}

// iterCall is a call of one of iterCalls: opInfo.Data.
type iterCall struct {
	name string
	args []Type
	// maxlen is the index of the argument maxlen of a deque, or -1.
	maxlen int
}

func inferIterCall(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	callee := st.typ(in.B)
	most, ok := iterCalls[callee.Name]
	if !ok || callee.Kind != KindBuiltin || st.typ(in.B+1).Kind != KindNull {
		return opInfo{}, false
	}
	c := &iterCall{callee.Name, make([]Type, in.C), -1}
	if c.name == "deque" {
		c.maxlen = 1
	}
	if in.Op == bytecode.OpCallKw {
		names, ok := st.kwNames(pc, in)
		if !ok || c.name != "deque" || len(names) != 1 || names[0] != "maxlen" {
			return opInfo{}, false
		}
		c.maxlen = len(c.args) - 1
	}
	items := make([]Type, 0, in.C)
	known := len(c.args) <= most
	for i := range c.args {
		c.args[i] = st.typ(in.B + 2 + int32(i))
		if i == c.maxlen || i == 1 && c.name == "enumerate" {
			known = known && (c.args[i].Kind == KindInt || c.args[i].Kind == KindBool)
			continue
		}
		item, ok := iterated(c.args[i])
		items = append(items, item)
		known = known && ok
	}
	refuse := func() (opInfo, bool) {
		return st.refuse(ReasonBuiltinCall, "%s is not an accepted call of the builtin", callText(c.name, c.args))
	}
	if !known {
		return refuse()
	}
	none := len(items) == 0
	var item Type
	if !none {
		item = items[0]
	}
	t, stops := Type{}, []StopKind{StopContainer}
	var learns []learned
	switch c.name {
	case "enumerate":
		if none {
			return refuse()
		}
		t = iterOf(KindIter, c.name, TupleOfItems(TypeInt, item))
		if isSeq(c.args[0]) {
			t = Type{Kind: KindEnum, Elem: t.Elem}
		}
	case "zip":
		// The interpreter counts the call in the recursion: a type without
		// a vectorcall.
		t, stops = iterOf(KindIter, c.name, TupleOfItems(items...)), []StopKind{StopCRecursion, StopContainer}
		if len(items) == 2 && isSeq(c.args[0]) && isSeq(c.args[1]) {
			t = Type{Kind: KindZip, Elem: t.Elem}
		}
	case "reversed":
		switch {
		case none:
			return refuse()
		case c.args[0].Kind == KindList:
			t, stops = iterOf(KindIter, c.name, item), nil
		case c.args[0].Kind == KindRange:
			t, stops = Type{Kind: KindRangeIter}, []StopKind{StopLongRange}
		default:
			return refuse()
		}
	case "list":
		t, learns = st.made(KindList, Type{}, item)
	case "deque":
		t, learns = st.made(KindDeque, Type{}, item)
		stops = []StopKind{StopCRecursion, StopContainer}
	case "set":
		if !none && !canBeKey(item.Kind) && item.Kind != KindNever {
			return refuse()
		}
		t, learns = st.made(KindSet, Type{}, item)
		stops = []StopKind{StopKey}
	case "tuple":
		switch {
		case none:
			t = TupleOfItems()
		case c.args[0].Kind == KindTuple:
			t = c.args[0]
		default:
			t = typeOf(KindTuple, &item, nil)
		}
	case "dict":
		var key, elem Type
		switch {
		case none:
		case c.args[0].Kind == KindDict:
			key, elem = *c.args[0].Key, *c.args[0].Elem
		case len(item.Items) == 2 && (canBeKey(item.Items[0].Kind) || item.Items[0].Kind == KindNever):
			key, elem = item.Items[0], item.Items[1]
		default:
			return refuse()
		}
		t, learns = st.made(KindDict, key, elem)
		stops = []StopKind{StopKey}
	}
	info := callInfo(in, &Call{Kind: CallBuiltin, Name: c.name, Args: c.args, Result: t}, stops)
	info.Learns, info.Data = learns, c
	return info, true
}

// isSeq reports whether t is a list or a tuple.
func isSeq(t Type) bool { return t.Kind == KindList || t.Kind == KindTuple }

// iterable returns the Go expression of the Value of register r, whose type
// iterated accepts, for an argument of the runtime.
func (fg *funcGen) iterable(pc, r int) string {
	switch k := fg.kind(pc, r); k {
	case KindRange:
		return fmt.Sprintf("aotrt.RangeOf(ts, %s, %s, %s)", fg.partVar(r, k, "lo"), fg.partVar(r, k, "hi"), fg.partVar(r, k, "st"))
	case KindRangeIter:
		return fmt.Sprintf("aotrt.RangeIterOf(%s, %s, %s)", fg.partVar(r, k, "nx"), fg.partVar(r, k, "sp"), fg.partVar(r, k, "ln"))
	case KindEnum:
		return fmt.Sprintf("aotrt.EnumOf(%s, %s, %s)", fg.partVar(r, k, "n"), fg.partVar(r, k, "sq"), fg.partVar(r, k, "ix"))
	case KindZip:
		return fmt.Sprintf("aotrt.ZipOf(%s, %s, %s, %s)", fg.partVar(r, k, "sq"), fg.partVar(r, k, "ix"), fg.partVar(r, k, "sr"), fg.partVar(r, k, "iy"))
	default:
		return fg.regVar(r, k)
	}
}

// take is get for a function that takes the items of an iterator, which has
// all of them again when the function has not done its work. When it has, no
// stop may follow, for the interpreter would find the iterator empty.
func (fg *funcGen) take(stop StopKind, pc int, format string, args ...any) string {
	fg.forcedStop(stop, pc)
	v := fg.temp("aotrt.Value")
	fg.line("%s, %s = "+format, append([]any{v, fg.scratch("ok")}, args...)...)
	fg.stopWhere(stop, "!ok", pc)
	return v
}

func emitIterCall(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	c, ok := info.Data.(*iterCall)
	if !ok {
		return fmt.Errorf("a call of a builtin type that is not known")
	}
	A := int(in.A)
	res := info.Writes[0].Type.Kind
	var args []string
	for i := range c.args {
		if i == c.maxlen || i == 1 && c.name == "enumerate" {
			args = append(args, fg.intOf(pc, int(in.B)+2+i))
		} else {
			args = append(args, fg.iterable(pc, int(in.B)+2+i))
		}
	}
	fg.builtinCall(pc, in, strings.ToUpper(c.name[:1])+c.name[1:], func() {
		none := len(args) == 0
		switch c.name {
		case "enumerate":
			if len(args) == 1 {
				args = append(args, "0")
			}
			if res == KindEnum {
				if args[1] != "0" {
					// The numbers stay in int64.
					fg.stopIf(StopContainer, args[1]+" > 1<<62", pc)
				}
				n, seq := fg.temp("int64"), fg.temp("aotrt.Value")
				fg.line("%s, %s = %s, %s", n, seq, args[1], args[0])
				fg.line("%s, %s, %s = %s, %s, 0", fg.declare(tempName(A, res, "n"), "int64"), fg.declare(tempName(A, res, "sq"), "aotrt.Value"),
					fg.declare(tempName(A, res, "ix"), "int64"), n, seq)
				return
			}
			fg.assign(A, res, fg.get(StopContainer, pc, "aotrt.Enumerate(ts, %s, %s)", args[0], args[1]))
		case "zip":
			fg.stopIf(StopCRecursion, "!aotrt.CallRoom(ts)", pc)
			if res == KindZip {
				fg.line("%s, %s, %s, %s = %s, 0, %s, 0", fg.declare(tempName(A, res, "sq"), "aotrt.Value"), fg.declare(tempName(A, res, "ix"), "int64"),
					fg.declare(tempName(A, res, "sr"), "aotrt.Value"), fg.declare(tempName(A, res, "iy"), "int64"), args[0], args[1])
				return
			}
			fg.assign(A, res, fg.get(StopContainer, pc, "aotrt.Zip(%s)", strings.Join(slices.Insert(args, 0, "ts"), ", ")))
		case "reversed":
			if res == KindIter {
				fg.assign(A, res, "aotrt.ListReversed(ts, "+args[0]+")")
				return
			}
			r := int(in.B) + 2
			nx, sp, ln := fg.temp("int64"), fg.temp("int64"), fg.temp("int64")
			fg.line("%s, %s, %s, %s = aotrt.RangeReversed(ts, %s, %s, %s)", nx, sp, ln, fg.scratch("ok"),
				fg.partVar(r, KindRange, "lo"), fg.partVar(r, KindRange, "hi"), fg.partVar(r, KindRange, "st"))
			fg.stopIf(StopLongRange, "!ok", pc)
			for i, part := range []string{"nx", "sp", "ln"} {
				fg.line("%s = %s", fg.declare(tempName(A, KindRangeIter, part), "int64"), []string{nx, sp, ln}[i])
			}
		case "list":
			if none {
				fg.assign(A, res, "aotrt.BuildList()")
				return
			}
			fg.assign(A, res, fg.take(StopContainer, pc, "aotrt.ListOf(ts, %s)", args[0]))
		case "deque":
			// The interpreter counts the call in the recursion, as that of zip.
			fg.stopIf(StopCRecursion, "!aotrt.CallRoom(ts)", pc)
			most := "-1"
			if c.maxlen < len(args) {
				most = args[c.maxlen]
				fg.stopIf(StopContainer, most+" < 0", pc) // it raises
			}
			if none || c.maxlen == 0 {
				fg.assign(A, res, "aotrt.NewDeque("+most+")")
				return
			}
			fg.assign(A, res, fg.take(StopContainer, pc, "aotrt.DequeOf(ts, %s, %s)", args[0], most))
		case "tuple":
			if none {
				fg.assign(A, res, "aotrt.BuildTuple()")
				return
			}
			fg.assign(A, res, fg.take(StopContainer, pc, "aotrt.TupleFrom(ts, %s)", args[0]))
		case "set":
			if none {
				fg.assign(A, res, fg.get(StopKey, pc, "aotrt.SetOf(ts)"))
				return
			}
			fg.assign(A, res, fg.take(StopKey, pc, "aotrt.SetFrom(ts, %s)", args[0]))
		case "dict":
			switch {
			case none:
				fg.assign(A, res, fg.get(StopKey, pc, "aotrt.DictOf(ts)"))
			case c.args[0].Kind == KindDict:
				fg.assign(A, res, fg.get(StopKey, pc, "aotrt.DictFrom(ts, %s)", args[0]))
			default:
				fg.assign(A, res, fg.take(StopKey, pc, "aotrt.DictOfPairs(ts, %s)", args[0]))
			}
		}
	})
	return nil
}
