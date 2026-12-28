package aot

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the calls of the methods of lists, tuples, dicts, sets and
// deques;
// those of strs (methods_str.go), bytes and bytearrays (rules_bytes.go) are
// called in the same way.
//
// LoadMethod gives the method and the object. The type is one that nobody can
// change, so the method is known when the type is proven, and there is nothing
// to load or to test: the register of the method holds no Go value, and its
// Value is made where the interpreter goes on (setReg).
//
// None of the methods here runs Python code or raises: where the interpreter's
// would, the code stops before the call. The interpreter looks at the eval
// breaker after the call of a C function. Compiled code does not after these,
// whose work is bounded by the size of a container: it does at the next back
// edge or call.

var methodRules = []rule{
	{ops(bytecode.OpLoadMethod), inferLoadTypeMethod, emitLoadTypeMethod},
	{ops(bytecode.OpCall, bytecode.OpCallKw), inferCallMethod, emitCallMethod},
}

// methodCall is a call of a method of a builtin type.
type methodCall struct {
	name string // the type and the method, as in list.append
	// self and args are the types of the object and of the arguments.
	self Type
	args []Type
	// first is the register of the first argument: the object is in the one
	// before it.
	first int32
	// result is the type of what the call returns.
	result Type
	// extra is what infer finds for emit besides.
	extra string
}

// A method is how a method of a builtin type is compiled.
type method struct {
	// infer says what the call does with the types of its arguments: the
	// result (with c.returns), the stops and what the object learns. It
	// returns false when the call is not compiled.
	infer func(st *state, c *methodCall) (opInfo, bool)
	// emit writes the Go and returns the expression of the result, of the Go
	// type of c.result.
	emit func(fg *funcGen, pc int, c *methodCall, self string) string
}

// methodOwners are the names of the types whose methods are in methods.
var methodOwners = map[Kind]string{KindList: "list", KindTuple: "tuple", KindDict: "dict", KindSet: "set", KindDeque: "deque"}

func inferLoadTypeMethod(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	t := st.typ(in.B)
	typ := methodOwners[t.Kind]
	if typ == "" || st.isLocal(in.A) || st.isLocal(in.A+1) {
		return opInfo{}, false
	}
	name := typ + "." + st.name(in.C)
	if methods[name] == nil {
		return opInfo{}, false
	}
	return opInfo{Writes: []regType{{in.A, Type{Kind: KindMethod, Name: name}}, {in.A + 1, t}}}, true
}

func emitLoadTypeMethod(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.assign(int(in.A)+1, info.Writes[1].Type.Kind, fg.data(pc, int(in.B)))
	return nil
}

func inferCallMethod(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	m := st.typ(in.B)
	if m.Kind != KindMethod {
		return opInfo{}, false
	}
	c := &methodCall{name: m.Name, self: st.typ(in.B + 1), args: make([]Type, in.C), first: in.B + 2}
	for i := range c.args {
		t, ok := st.data(c.first + int32(i))
		if !ok {
			return opInfo{}, false
		}
		c.args[i] = t
	}
	if in.Op == bytecode.OpCallKw && !st.inPlace(pc, in, c) {
		return st.refuse(ReasonCallShape, "a call of %s with keyword arguments", m.Name)
	}
	info, ok := methods[m.Name].infer(st, c)
	switch {
	case !ok:
		return st.refuse(ReasonBuiltinCall, "%s of %s is not an accepted call", callText(m.Name, c.args), c.self)
	case info.NoNext:
		return info, true
	}
	// The interpreter counts some of the calls in the recursion of C code.
	info.Stops = append([]StopKind{StopCRecursion}, info.Stops...)
	info.Writes = append([]regType{{in.A, c.result}}, info.Writes...)
	info.Call = &Call{Kind: CallTypeMethod, Name: m.Name, Args: c.args, Result: c.result}
	info.Data = c
	return info, true
}

// methodKeywords are the names of the arguments of the methods that take them
// by keyword too, in their order; "" is one that is taken by position alone.
var methodKeywords = map[string][]string{}

// inPlace reports whether the keyword arguments of the CallKw in are in the
// registers in which they would be without their names.
func (st *state) inPlace(pc int, in bytecode.Instr, c *methodCall) bool {
	names, ok := st.kwNames(pc, in)
	first := len(c.args) - len(names)
	all := methodKeywords[c.name]
	return ok && first >= 0 && len(c.args) <= len(all) && slices.Equal(names, all[first:len(c.args)])
}

func emitCallMethod(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	c, ok := info.Data.(*methodCall)
	if !ok {
		return fmt.Errorf("a call of a method that is not known")
	}
	fg.stopIf(StopCRecursion, "!aotrt.CallRoom(ts)", pc)
	fg.assign(int(in.A), c.result.Kind, methods[c.name].emit(fg, pc, c, fg.data(pc, int(c.first)-1)))
	return nil
}

// returns is the opInfo of a call that returns a value of the type t.
func (c *methodCall) returns(t Type, stops ...StopKind) (opInfo, bool) {
	c.result = t
	return opInfo{Stops: stops}, true
}

// gives is returns for a new container like the object (state.remade).
func (c *methodCall) gives(st *state, stops ...StopKind) (opInfo, bool) {
	t, learns := st.remade(c.self)
	info, ok := c.returns(t, stops...)
	info.Learns = learns
	return info, ok
}

// takes is returns for a call that returns None and stores an item of the
// type elem, with the key of a dict, into the object.
func (c *methodCall) takes(key, elem Type, stop StopKind) (opInfo, bool) {
	info, ok := c.returns(TypeNone, stop)
	info.Learns = []learned{{Into: c.self, Key: key, Elem: elem}}
	return info, ok
}

// kinds reports whether the arguments are of the kinds ks, and as many.
func (c *methodCall) kinds(ks ...Kind) bool {
	if len(c.args) != len(ks) {
		return false
	}
	for i, k := range ks {
		if c.args[i].Kind != k {
			return false
		}
	}
	return true
}

// keyed reports whether there are n arguments and the first can be a key.
func (c *methodCall) keyed(n int) bool { return len(c.args) == n && canBeKey(c.args[0].Kind) }

// box and data are those of funcGen for argument i.
func (c *methodCall) box(fg *funcGen, pc, i int) string  { return fg.box(pc, int(c.first)+i) }
func (c *methodCall) data(fg *funcGen, pc, i int) string { return fg.data(pc, int(c.first)+i) }

// plain is the method of a function of aotrt that takes the object and the
// arguments as Values, whose result is whether it did its work. The method
// returns None.
func plain(stop StopKind, infer func(st *state, c *methodCall) (opInfo, bool), function string) *method {
	return &method{infer, func(fg *funcGen, pc int, c *methodCall, self string) string {
		fg.do(stop, pc, "aotrt.%s(ts, %s%s)", function, self, fg.boxes(pc, c.first, int32(len(c.args))))
		return ""
	}}
}

// views is a method of a dict that returns the view of the given name.
func views(name string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if len(c.args) != 0 {
				return opInfo{}, false
			}
			item := *c.self.Elem
			switch name {
			case "keys":
				item = *c.self.Key
			case "items":
				item = TupleOfItems(*c.self.Key, *c.self.Elem)
			}
			return c.returns(iterOf(KindView, name, item))
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			return fmt.Sprintf("aotrt.Dict%s(ts, %s)", strings.ToUpper(name[:1])+name[1:], self)
		},
	}
}

// simple is plain for a function without a result.
func simple(function string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if len(c.args) != 0 {
				return opInfo{}, false
			}
			return c.returns(TypeNone)
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			fg.line("aotrt.%s(%s)", function, self)
			return ""
		},
	}
}

// adds is what infer says of a method with one argument, an item of the
// object from then on.
func adds(stop StopKind) func(st *state, c *methodCall) (opInfo, bool) {
	return func(st *state, c *methodCall) (opInfo, bool) {
		if len(c.args) != 1 || stop == StopKey && !canBeKey(c.args[0].Kind) {
			return opInfo{}, false
		}
		return c.takes(Type{}, c.args[0], stop)
	}
}

// finds is a method of a list or a tuple that compares its argument with the
// items and returns an int.
func finds(function string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if len(c.args) != 1 {
				return opInfo{}, false
			}
			return c.returns(TypeInt, StopContainer)
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			n := fg.temp("int64")
			fg.line("%s, %s = aotrt.%s(ts, %s, %s)", n, fg.scratch("ok"), function, self, c.box(fg, pc, 0))
			fg.stopIf(StopContainer, "!ok", pc)
			return n
		},
	}
}

var methods map[string]*method

// MethodNames returns the names of the methods of builtin types that compiled
// code calls, as in list.append.
func MethodNames() []string { return slices.Sorted(maps.Keys(methods)) }

func init() {
	methods = map[string]*method{
		"list.append": plain(StopContainer, adds(StopContainer), "ListPush"),
		"list.extend": plain(StopContainer, func(st *state, c *methodCall) (opInfo, bool) {
			if !c.kinds(KindList) && !c.kinds(KindTuple) {
				return opInfo{}, false
			}
			return c.takes(Type{}, *c.args[0].Elem, StopContainer)
		}, "ListExtend"),
		"list.insert": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if len(c.args) != 2 || c.args[0].Kind != KindInt {
					return opInfo{}, false
				}
				return c.takes(Type{}, c.args[1], StopContainer)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				fg.do(StopContainer, pc, "aotrt.ListInsert(ts, %s, %s, %s)", self, c.data(fg, pc, 0), c.box(fg, pc, 1))
				return ""
			},
		},
		"list.pop": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if len(c.args) != 0 && !c.kinds(KindInt) {
					return opInfo{}, false
				}
				t, ok := st.item(c.self, *c.self.Elem)
				if !ok {
					return notYet, true
				}
				return c.returns(t, append(itemStops(t, StopIndex), StopContainer)...)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				index := "-1"
				if len(c.args) == 1 {
					index = c.data(fg, pc, 0)
				}
				x := fg.unbox(StopItemType, pc, c.result, fg.get(StopIndex, pc, "aotrt.ListItem(%s, %s)", self, index))
				fg.do(StopContainer, pc, "aotrt.ListPop(ts, %s, %s)", self, index)
				return x
			},
		},
		"list.remove": plain(StopContainer, func(st *state, c *methodCall) (opInfo, bool) {
			if len(c.args) != 1 {
				return opInfo{}, false
			}
			return c.returns(TypeNone, StopContainer)
		}, "ListRemove"),
		"list.clear":   simple("ListClear"),
		"list.reverse": simple("ListReverse"),
		"list.copy": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if len(c.args) != 0 {
					return opInfo{}, false
				}
				return c.gives(st, StopContainer)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				fg.g.useMath = true
				return fg.get(StopContainer, pc, "aotrt.ListSlice(ts, %s, 0, math.MaxInt64, 1)", self)
			},
		},
		"list.sort": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if len(c.args) != 0 {
					return opInfo{}, false
				}
				return c.returns(TypeNone, StopContainer)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				fg.do(StopContainer, pc, "aotrt.ListSort(ts, %s, false)", self)
				return ""
			},
		},
		"list.index":  finds("SeqIndex"),
		"list.count":  finds("SeqCount"),
		"tuple.index": finds("SeqIndex"),
		"tuple.count": finds("SeqCount"),

		"dict.get": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if !c.keyed(1) && !c.keyed(2) {
					return opInfo{}, false
				}
				other := TypeNone
				if len(c.args) == 2 {
					other = c.args[1]
				}
				t := itemOr(*c.self.Elem, other)
				return c.returns(t, itemStops(t, StopKey)...)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				v, found := fg.temp("aotrt.Value"), fg.temp("bool")
				fg.line("%s, %s, %s = aotrt.DictFind(ts, %s, %s)", v, found, fg.scratch("ok"), self, c.box(fg, pc, 0))
				fg.stopIf(StopKey, "!ok", pc)
				if len(c.args) == 1 {
					return fg.either(pc, c, found, v, "aotrt.None()")
				}
				return fg.either(pc, c, found, v, c.box(fg, pc, 1))
			},
		},
		"dict.setdefault": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if !c.keyed(2) {
					return opInfo{}, false
				}
				t := Join(*c.self.Elem, c.args[1])
				info, ok := c.returns(t, append(itemStops(t, StopKey), StopKey)...)
				info.Learns = []learned{{Into: c.self, Key: c.args[0], Elem: c.args[1]}}
				return info, ok
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				v, found := fg.temp("aotrt.Value"), fg.temp("bool")
				key, value := c.box(fg, pc, 0), c.box(fg, pc, 1)
				fg.line("%s, %s, %s = aotrt.DictFind(ts, %s, %s)", v, found, fg.scratch("ok"), self, key)
				fg.stopIf(StopKey, "!ok", pc)
				fg.line("if !%s {", found)
				fg.do(StopKey, pc, "aotrt.DictStore(ts, %s, %s, %s)", self, key, value)
				fg.line("}")
				return fg.either(pc, c, found, v, value)
			},
		},
		"dict.pop": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if !c.keyed(1) && !c.keyed(2) {
					return opInfo{}, false
				}
				if len(c.args) == 2 {
					t := itemOr(*c.self.Elem, c.args[1])
					return c.returns(t, append(itemStops(t, StopKey), StopKey)...)
				}
				t, ok := st.item(c.self, *c.self.Elem)
				if !ok {
					return notYet, true
				}
				return c.returns(t, append(itemStops(t, StopKey), StopKey)...)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				key := c.box(fg, pc, 0)
				if len(c.args) == 1 {
					x := fg.unbox(StopItemType, pc, c.result, fg.dictItem(pc, self, key))
					fg.do(StopKey, pc, "aotrt.DictDelete(ts, %s, %s)", self, key)
					return x
				}
				v, found := fg.temp("aotrt.Value"), fg.temp("bool")
				fg.line("%s, %s, %s = aotrt.DictFind(ts, %s, %s)", v, found, fg.scratch("ok"), self, key)
				fg.stopIf(StopKey, "!ok", pc)
				x := fg.either(pc, c, found, v, c.box(fg, pc, 1))
				fg.line("if %s {", found)
				fg.do(StopKey, pc, "aotrt.DictDelete(ts, %s, %s)", self, key)
				fg.line("}")
				return x
			},
		},
		"dict.update": plain(StopKey, func(st *state, c *methodCall) (opInfo, bool) {
			if !c.kinds(KindDict) {
				return opInfo{}, false
			}
			return c.takes(*c.args[0].Key, *c.args[0].Elem, StopKey)
		}, "DictUpdate"),
		"dict.clear": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if len(c.args) != 0 {
					return opInfo{}, false
				}
				return c.returns(TypeNone, StopContainer)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				fg.do(StopContainer, pc, "aotrt.DictClear(%s)", self)
				return ""
			},
		},
		"dict.copy":   copies("DictCopy"),
		"dict.keys":   views("keys"),
		"dict.values": views("values"),
		"dict.items":  views("items"),

		"set.add":     plain(StopKey, adds(StopKey), "SetPut"),
		"set.remove":  discards("SetRemove"),
		"set.discard": discards("SetDiscard"),
		"set.update": plain(StopKey, func(st *state, c *methodCall) (opInfo, bool) {
			if !c.kinds(KindList) && !c.kinds(KindTuple) && !c.kinds(KindSet) {
				return opInfo{}, false
			}
			return c.takes(Type{}, *c.args[0].Elem, StopKey)
		}, "SetUpdate"),
		"set.clear": simple("SetClear"),
		"set.copy":  copies("SetFrom"),

		"deque.append":     always("DequeAppend"),
		"deque.appendleft": always("DequeAppendLeft"),
		"deque.pop":        popped("DequePop", "DequeBack"),
		"deque.popleft":    popped("DequePopLeft", "DequeBackLeft"),
		"deque.extend":     plain(StopContainer, extends, "DequeExtend"),
		"deque.extendleft": plain(StopContainer, extends, "DequeExtendLeft"),
		"deque.clear":      changes("DequeClear"),
		"deque.reverse":    changes("DequeReverse"),
		"deque.rotate": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if len(c.args) != 0 && !c.kinds(KindInt) {
					return opInfo{}, false
				}
				return c.returns(TypeNone)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				n := "1"
				if len(c.args) == 1 {
					n = c.data(fg, pc, 0)
				}
				fg.line("aotrt.DequeRotate(ts, %s, %s)", self, n)
				return ""
			},
		},
		"deque.copy": {
			func(st *state, c *methodCall) (opInfo, bool) {
				if len(c.args) != 0 {
					return opInfo{}, false
				}
				return c.gives(st)
			},
			func(fg *funcGen, pc int, c *methodCall, self string) string {
				return "aotrt.DequeCopy(ts, " + self + ")"
			},
		},
	}
}

// always is a method that adds its argument to the object, which the function
// of aotrt always does.
func always(function string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if len(c.args) != 1 {
				return opInfo{}, false
			}
			info, ok := c.returns(TypeNone)
			info.Learns = []learned{{Into: c.self, Elem: c.args[0]}}
			return info, ok
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			fg.line("aotrt.%s(ts, %s, %s)", function, self, c.box(fg, pc, 0))
			return ""
		},
	}
}

// popped is a method without arguments that takes an item off the object, a
// stop where there is none. The function back gives it back, before the
// interpreter takes one that is of another type.
func popped(function, back string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if len(c.args) != 0 {
				return opInfo{}, false
			}
			t, ok := st.item(c.self, *c.self.Elem)
			if !ok {
				return notYet, true
			}
			return c.returns(t, itemStops(t, StopIndex)...)
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			v, x := fg.take(StopIndex, pc, "aotrt.%s(ts, %s)", function, self), ""
			switch k := c.result.Kind; {
			case k.IsAny():
				return v
			case k == KindNone:
				fg.line("%s = aotrt.IsNone(%s)", fg.scratch("ok"), v)
			default:
				x = fg.temp(goType(k))
				fg.line("%s, %s = aotrt.%s(%s)", x, fg.scratch("ok"), layouts[k].as, v)
			}
			fg.line("if !ok {\naotrt.%s(ts, %s, %s)\n}", back, self, v)
			fg.stopWhere(StopItemType, "!ok", pc)
			return x
		},
	}
}

// extends is what infer says of a method that adds the items of an iterable.
func extends(st *state, c *methodCall) (opInfo, bool) {
	if len(c.args) != 1 || !c.args[0].Kind.IsData() {
		return opInfo{}, false
	}
	item, ok := iterated(c.args[0])
	if !ok || c.args[0].Kind == KindStr {
		return opInfo{}, false
	}
	return c.takes(Type{}, item, StopContainer)
}

// changes is simple for a function that takes the thread too.
func changes(function string) *method {
	m := simple(function)
	m.emit = func(fg *funcGen, pc int, c *methodCall, self string) string {
		fg.line("aotrt.%s(ts, %s)", function, self)
		return ""
	}
	return m
}

// copies is a method that returns a copy of the object, which the function of
// aotrt makes.
func copies(function string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if len(c.args) != 0 {
				return opInfo{}, false
			}
			return c.gives(st, StopContainer)
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			return fg.get(StopContainer, pc, "aotrt.%s(ts, %s)", function, self)
		},
	}
}

// discards is set.remove or set.discard.
func discards(function string) *method {
	return &method{
		func(st *state, c *methodCall) (opInfo, bool) {
			if !c.keyed(1) {
				return opInfo{}, false
			}
			return c.returns(TypeNone, StopKey)
		},
		func(fg *funcGen, pc int, c *methodCall, self string) string {
			fg.do(StopKey, pc, "aotrt.%s(ts, %s, %s)", function, self, c.box(fg, pc, 0))
			return ""
		},
	}
}

// either writes the choice of the result of c: the Value v, where the Go
// condition found holds, or the default, the second argument of c, whose Value
// is other. It returns the expression of the chosen one, of the type of the
// result; v is tested.
func (fg *funcGen) either(pc int, c *methodCall, found, v, other string) string {
	t := c.result
	switch {
	case t.Kind.IsAny():
		fg.line("if !%s {\n%s = %s\n}", found, v, other)
		return v
	case t.Kind == KindNone:
		fg.stopIf(StopItemType, found+" && !aotrt.IsNone("+v+")", pc)
		return ""
	}
	x := fg.temp(goType(t.Kind))
	fg.line("%s = %s\nif %s {", x, c.data(fg, pc, 1), found)
	fg.unboxInto(StopItemType, pc, t.Kind, v, x)
	fg.line("}")
	return x
}
