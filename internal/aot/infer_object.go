package aot

import (
	"cmp"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the rules of the calls of classes and of the methods of their
// instances, whose functions are compiled. gen_object.go has the emitters.
//
// As with attributes (infer_attr.go), the class of an object is a guess. The
// code asks the object which function its method is (vm.AOTMemberMethod), and a
// class whether a call of it makes a plain object and calls the compiled
// __init__ (vm.AOTNew). Where the answer is another one, the interpreter goes
// on.

var objectRules = []rule{
	{ops(bytecode.OpLoadGlobal, bytecode.OpLoadName), inferClassLoad, emitLoadGlobal},
	{ops(bytecode.OpLoadMethod), inferMethodLoad, emitMethodLoad},
	{ops(bytecode.OpCall), inferObjectCall, emitObjectCall},
	{ops(bytecode.OpCall), inferIsInstance, emitIsInstance},
	{ops(bytecode.OpLoadDeref), inferClassCell, emitClassCell},
	{ops(bytecode.OpLoadSuperAttr), inferSuperLoad, emitSuperLoad},
}

// maxOverrides is the most functions that a method call chooses between.
const maxOverrides = 8

// boundMethod is a method that LoadMethod loads from an instance: opInfo.Data.
type boundMethod struct {
	class *class
	name  string
	// refs are the functions that it can be, that of class first, as far as
	// they are candidates. static says that they are static methods, and super
	// that super().name finds them in a method of class.
	// any says that they are those of all classes that have a method of the
	// name.
	refs               []*funcRef
	static, super, any bool
	// exception says that it is no function of the program but the __init__ that
	// builtin exceptions have, found by super().__init__.
	exception bool
}

// returnsFunction are the decorators, besides staticmethod, that return the
// function itself.
var returnsFunction = map[string]bool{
	"abc.abstractmethod": true, "typing.final": true, "typing.override": true, "typing.no_type_check": true,
}

// plain reports whether calls of the attribute that d is in its class are calls
// of its function: with the object as the first argument, or, for a static
// method, without it.
func (c *class) plain(d *defInfo) (static, ok bool) {
	for _, e := range d.decorators() {
		x, known := c.scope.symbol(e)
		switch {
		case !known:
			return false, false
		case x.name == "builtins.staticmethod":
			static = true
		case !returnsFunction[x.name]:
			return false, false
		}
	}
	switch d.name {
	case "__new__", "__init_subclass__", "__class_getitem__":
		return false, false
	}
	return static, true
}

// ref returns the reference of the method d of the class c.
func (c *class) ref(d *defInfo) *funcRef {
	return &funcRef{key: functionKey(c.scope.file, d.qualname), unit: d.cand.unit, def: d, cand: d.cand}
}

// superMethods returns the different defs that super().name finds in a method
// of c: for c itself, and for the classes that derive from it.
func (c *class) superMethods(name string) []*defInfo {
	var ds []*defInfo
	add := func(k *class) {
		rest := *k
		rest.mro = k.mro[slices.Index(k.mro, c)+1:]
		if d := rest.method(name); d != nil && !slices.Contains(ds, d) {
			ds = append(ds, d)
		}
	}
	add(c)
	for _, k := range c.family {
		if slices.Contains(k.mro, c) {
			add(k)
		}
	}
	return ds
}

// boundMethod returns what the attribute name of the instances of c is in a
// call, or with super what super().name is in a method of c. The string says
// why compiled code does not call it.
func (t *classTable) boundMethod(c *class, name string, super bool) (*boundMethod, string) {
	key := boundName(c, name, super)
	if m := t.bound[key]; m != nil {
		return m, ""
	}
	defs := c.methods(name)
	if super {
		defs = c.superMethods(name)
	}
	switch {
	case len(defs) == 0:
		return nil, "which is no method of the class"
	case len(defs) > maxOverrides:
		return nil, "which has too many overrides"
	}
	m := &boundMethod{class: c, name: name, super: super}
	for i, d := range defs {
		static, ok := c.owner(d).plain(d)
		if !ok || i > 0 && static != m.static {
			return nil, "which has a decorator"
		}
		m.static = static
		if d.cand != nil && d.cand.code.Flags&(coGenerator|coIterableCoroutine|coCoroutine|coAsyncGenerator) == 0 {
			m.refs = append(m.refs, c.ref(d))
		}
	}
	if len(m.refs) == 0 {
		return nil, "which returns a generator or a coroutine, or has no code"
	}
	t.bound[key] = m
	return m, ""
}

// key is the name of the type of m.
func (m *boundMethod) key() string {
	if m.any {
		return "*." + m.name
	}
	return boundName(m.class, m.name, m.super)
}

// boundName is the name of the type of what boundMethod returns.
func boundName(c *class, name string, super bool) string {
	if super {
		return c.key + ".super." + name
	}
	return c.key + "." + name
}

// owner returns the class of the family of c in whose body the def d is.
func (c *class) owner(d *defInfo) *class {
	for _, k := range c.family {
		if k.defs[d.name] == d || k.defs[k.mangle(d.name)] == d {
			return k
		}
	}
	return c
}

// classOfName returns the class of the program that the global name of the
// module is, or nil.
func (mi *moduleInfo) classOfName(name string) *class {
	if len(mi.writes[name]) != 1 || mi.otherWrites[name] || len(mi.topDefs[name]) > 0 || len(mi.imports[name]) > 1 {
		return nil
	}
	return mi.scope.lookup(name, 0).class
}

func inferClassLoad(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if in.Op == bytecode.OpLoadName && st.a.co != st.a.mod.code {
		return opInfo{}, false
	}
	name := st.name(in.B)
	c := st.a.mod.classOfName(name)
	if c == nil || slices.ContainsFunc(c.mro, func(k *class) bool { return k.enum }) {
		// The next rule says what it is. The metaclass of an enumeration has a
		// __call__ and attributes of its own: it is any object.
		return opInfo{}, false
	}
	return opInfo{
		Writes: []regType{{in.A, Type{Kind: KindClass, Name: c.key}}},
		Stops:  []StopKind{StopGlobal},
		Global: &Global{Name: name, Kind: GlobalClass, class: c.key},
	}, true
}

func inferMethodLoad(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	switch t := st.typ(in.B); t.Kind {
	case KindInstance, KindOptional, KindNone:
	case KindClass:
		return st.classMethod(in, st.a.mod.classes.classes[t.Name])
	case KindObject:
		m, c := st.a.mod.classes.unknownMethod(st.name(in.C))
		if m == nil || st.isLocal(in.A) || st.isLocal(in.A+1) {
			return opInfo{}, false
		}
		info, self := opInfo{Stops: []StopKind{StopMethod}, Data: m}, TypeObject
		if c != nil {
			self = c.instance()
			if in.B != in.A && in.B != in.A+1 {
				info.NextIs = []regType{{in.B, self}}
			}
		}
		if m.static {
			self = Type{Kind: KindNull}
		}
		info.Writes = []regType{{in.A, Type{Kind: KindBound, Name: m.key()}}, {in.A + 1, self}}
		return info, true
	default:
		return opInfo{}, false // the next rule
	}
	c, info, done := st.object(in.B)
	switch {
	case done:
		info.Stops = []StopKind{StopMethod}
		return info, true
	case c == nil:
		return opInfo{}, false
	case st.isLocal(in.A) || st.isLocal(in.A+1):
		return st.refuse(ReasonUnsupportedOp, "LoadMethod into a local")
	}
	name := st.name(in.C)
	m, why := c.table.boundMethod(c, name, false)
	if m == nil {
		return st.refuse(ReasonAttribute, "a call of the attribute %s of %s, %s", name, c.key, why)
	}
	self := st.typ(in.B)
	if self.Kind == KindOptional {
		self = *self.Elem
	}
	if m.static {
		self = Type{Kind: KindNull}
	}
	if in.B == in.A || in.B == in.A+1 {
		info.NextIs = nil
	}
	info.Writes = []regType{{in.A, Type{Kind: KindBound, Name: boundName(c, name, false)}}, {in.A + 1, self}}
	info.Stops, info.Data = []StopKind{StopMethod}, m
	return info, true
}

// classFunc is the function that a LoadMethod of a class loads, as in
// A.__init__(self): opInfo.Data.
type classFunc struct {
	class *class
	name  string
	ref   *funcRef
}

// classMethod is the LoadMethod in of the class c. What it loads is the function
// itself.
func (st *state) classMethod(in bytecode.Instr, c *class) (opInfo, bool) {
	name := st.name(in.C)
	d := c.method(name)
	if d == nil || d.cand == nil {
		return st.refuse(ReasonAttribute, "a call of the attribute %s of the class %s, which is no method of it", name, c.key)
	}
	if _, ok := c.owner(d).plain(d); !ok {
		return st.refuse(ReasonAttribute, "a call of the attribute %s of the class %s, which has a decorator", name, c.key)
	}
	if slices.ContainsFunc(c.mro, func(k *class) bool { return k.outside }) {
		return st.refuse(ReasonAttribute, "a call of the attribute %s of the class %s, which may have a metaclass", name, c.key)
	}
	ref := c.ref(d)
	st.a.mod.funcRefs[ref.key] = ref
	return opInfo{
		Writes: []regType{{in.A, Type{Kind: KindFunc, Name: ref.key}}, {in.A + 1, Type{Kind: KindNull}}},
		Stops:  []StopKind{StopMethod},
		Data:   &classFunc{c, name, ref},
	}, true
}

// superCall returns the method that the call super().name(...) calls whose
// LoadSuperAttr is at pc, in a method of a class of the program. The three
// instructions before it load super, the class and the object, and have no
// effect: where the interpreter has to make the call, it goes on at the first of
// them, which has the stop of the LoadSuperAttr (StopMethod). The state is that
// before one of them or before the LoadSuperAttr.
func (st *state) superCall(pc int) (m *boundMethod, ok bool) {
	a := st.a
	d, code := a.cand.def, a.co.Instrs
	if pc < 3 || pc >= len(code) || code[pc].Op != bytecode.OpLoadSuperAttr {
		return nil, false
	}
	in, first, cell, self := code[pc], code[pc-3], code[pc-2], code[pc-1]
	if in.Flags != 1 || d.class == "" || a.mod.classes == nil ||
		first.Op != bytecode.OpLoadGlobal || a.co.Names[first.B] != "super" || first.A != in.B ||
		cell.Op != bytecode.OpLoadDeref || a.co.LocalsPlusNames[cell.B] != "__class__" || cell.A != in.B+1 ||
		self.Op != bytecode.OpMove || self.A != in.B+2 || self.B != 0 || a.target(pc) || a.target(pc-1) || a.target(pc-2) {
		return nil, st.refused(ReasonAttribute, "super() that is not called without arguments in a method")
	}
	c := a.mod.classes.classes[functionKey(a.mod.file, d.class)]
	name := a.co.Names[in.C]
	if callee := st.typ(in.B); callee.Kind != KindBuiltin || callee.Name != "super" {
		return nil, st.refused(ReasonShadowed, "super is bound in the module")
	}
	if t := st.typ(0); c == nil || !t.Kind.IsAny() || st.isLocal(in.A) || st.isLocal(in.A+1) {
		return nil, st.refused(ReasonAttribute, "super() of %s", t)
	}
	m, why := c.table.boundMethod(c, name, true)
	if m == nil && name == "__init__" && len(c.superMethods(name)) == 0 && slices.ContainsFunc(c.mro, func(k *class) bool { return k.exception }) {
		m = &boundMethod{class: c, name: name, super: true, exception: true}
		c.table.bound[boundName(c, name, true)] = m
	}
	if m == nil || m.static {
		return nil, st.refused(ReasonAttribute, "a call of super().%s in %s, %s", name, c.key, cmp.Or(why, "which is a static method"))
	}
	return m, true
}

// refused is refuse for a function that is no rule: it returns false.
func (st *state) refused(reason Reason, format string, args ...any) bool {
	st.refuse(reason, format, args...)
	return false
}

func inferClassCell(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if _, ok := st.superCall(pc + 2); !ok {
		return opInfo{}, false
	}
	return opInfo{Writes: []regType{{in.A, Type{Kind: KindSelf}}}}, true
}

// superOf returns the method that the call super(C, self).name(...) calls whose
// LoadSuperAttr is in, for a class C of the program.
func (st *state) superOf(in bytecode.Instr) (m *boundMethod, ok bool) {
	callee, class, self := st.typ(in.B), st.typ(in.B+1), st.typ(in.B+2)
	if callee.Kind != KindBuiltin || callee.Name != "super" || class.Kind != KindClass || !self.Kind.IsAny() || st.isLocal(in.A) || st.isLocal(in.A+1) {
		return nil, st.refused(ReasonAttribute, "super(%s, %s)", class, self)
	}
	c, name := st.a.mod.classes.classes[class.Name], st.name(in.C)
	m, why := c.table.boundMethod(c, name, true)
	if m == nil || m.static {
		return nil, st.refused(ReasonAttribute, "a call of super(%s, self).%s, %s", c.key, name, cmp.Or(why, "which is a static method"))
	}
	return m, true
}

func inferSuperLoad(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if in.Flags == 3 {
		m, ok := st.superOf(in)
		if !ok {
			return opInfo{}, false
		}
		return opInfo{
			Writes: []regType{{in.A, Type{Kind: KindBound, Name: boundName(m.class, m.name, true)}}, {in.A + 1, st.typ(in.B + 2)}},
			Stops:  []StopKind{StopMethod},
			Data:   m,
		}, true
	}
	m, ok := st.superCall(pc)
	if !ok {
		return opInfo{}, false
	}
	return opInfo{
		Writes: []regType{{in.A, Type{Kind: KindBound, Name: boundName(m.class, m.name, true)}}, {in.A + 1, st.typ(in.B + 2)}},
		Data:   m,
	}, true
}

// inferIsInstance is the rule of the call isinstance(x, C) of a class of the
// program.
func inferIsInstance(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if callee := st.typ(in.B); callee.Kind != KindBuiltin || callee.Name != "isinstance" {
		return opInfo{}, false
	}
	if in.C != 2 || st.typ(in.B+3).Kind != KindClass {
		return st.refuse(ReasonBuiltinCall, "isinstance() with another argument than a class of the program")
	}
	t, ok := st.data(in.B + 2)
	if !ok {
		return opInfo{}, false
	}
	return opInfo{
		Writes: []regType{{in.A, TypeBool}},
		Stops:  []StopKind{StopGlobal, StopCRecursion, StopMethod},
		Call:   &Call{Kind: CallBuiltin, Name: "isinstance", Args: []Type{t, st.typ(in.B + 3)}, Result: TypeBool},
	}, true
}

func inferObjectCall(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	callee := st.typ(in.B)
	if callee.Kind != KindClass && callee.Kind != KindBound {
		return opInfo{}, false
	}
	return st.callObject(in, callee, nil)
}

// callObject is the call in, whose last arguments have the names kwnames, of
// callee: a class or a method.
func (st *state) callObject(in bytecode.Instr, callee Type, kwnames []string) (opInfo, bool) {
	var args []Type
	for i := range in.C {
		t, ok := st.data(in.B + 2 + i)
		if !ok {
			return opInfo{}, false
		}
		args = append(args, t)
	}
	if callee.Kind == KindClass {
		return st.callClass(in, st.a.mod.classes.classes[callee.Name], args, kwnames)
	}
	return st.callMethod(in, st.a.mod.classes.bound[callee.Name], args, kwnames)
}

// callMethod is the call in of the method m.
func (st *state) callMethod(in bytecode.Instr, m *boundMethod, args []Type, kwnames []string) (opInfo, bool) {
	if m.exception {
		if len(kwnames) > 0 {
			return st.refuse(ReasonCallArgs, "calls the __init__ of an exception with keywords")
		}
		return opInfo{
			Writes: []regType{{in.A, TypeNone}},
			Stops:  []StopKind{StopCRecursion},
			Call:   &Call{Kind: CallBuiltin, Name: "BaseException.__init__", Args: append([]Type{st.typ(in.B + 1)}, args...), Self: true, Result: TypeNone},
		}, true
	}
	call := &Call{Kind: CallMethod, Keywords: len(kwnames), Self: !m.static}
	if call.Self {
		args = append([]Type{st.typ(in.B + 1)}, args...)
	}
	return st.callFuncs(in, call, m, args, kwnames, StopCallee)
}

// callFuncs is the call in of the functions that m can be, with the arguments
// args, the last of which have the names kwnames, and with the stops before it.
func (st *state) callFuncs(in bytecode.Instr, call *Call, m *boundMethod, args []Type, kwnames []string, before ...StopKind) (opInfo, bool) {
	call.Args = args
	var all argBinding
	others := false
	for _, ref := range m.refs {
		args := args
		if call.Self && args[0].Kind == KindObject {
			// The method was found in the class of the object.
			args = slices.Clone(args)
			args[0] = ref.cand.params[0]
		}
		b := st.bind(ref.key, ref, args, kwnames)
		all.later = all.later || b.later
		if !b.ok {
			others = true // the interpreter calls that one
			continue
		}
		all.defaults, all.tested = all.defaults || b.defaults, all.tested || b.tested
		all.learns = append(all.learns, b.learns...)
		call.Result = Join(call.Result, ref.cand.ret)
		if call.ref == nil {
			call.Name, call.Params, call.ref = ref.key, b.params, ref
		} else {
			call.Others = append(call.Others, Override{Name: ref.key, Params: b.params, ref: ref})
		}
	}
	switch {
	case call.ref != nil:
		if others && !slices.Contains(before, StopMethod) {
			before = append(before, StopMethod)
		}
		return all.info(st, in, call, before...), true
	case all.later:
		return laterCall(in), true
	}
	return opInfo{}, false
}

// callClass is the call in of the class c.
func (st *state) callClass(in bytecode.Instr, c *class, args []Type, kwnames []string) (opInfo, bool) {
	var init *defInfo
	var data *class
	for _, k := range c.mro {
		switch x := k.attrs["__init__"]; {
		case k.outside, k.enum, k.defs["__new__"] != nil, k.attrs["__new__"] != nil:
			return st.refuse(ReasonNew, "a call of the class %s, which has a base, a decorator, a metaclass or a __new__ that may do more", c.key)
		case init != nil, data != nil:
		case k.defs["__init__"] != nil:
			init = k.defs["__init__"]
			if static, ok := k.plain(init); static || !ok || init.cand == nil {
				return st.refuse(ReasonNew, "a call of the class %s, whose __init__ has a decorator or no code", c.key)
			}
		case k.dataclass:
			data = k
		case x != nil && x.value.Kind != KindNever:
			return st.refuse(ReasonNew, "a call of the class %s, whose __init__ is no def", c.key)
		}
	}
	if data != nil {
		return st.callData(in, c, data, args, kwnames)
	}
	call := &Call{Kind: CallNew, Name: c.key, Args: args, Keywords: len(kwnames), Result: c.instance()}
	if init == nil {
		if len(args) > 0 {
			return st.refuse(ReasonCallArgs, "calls %s, which has no __init__, with arguments", c.key)
		}
		info := callInfo(in, call, []StopKind{StopCallee, StopNew})
		info.Flushes, info.Data = false, newObjectOf(c)
		return info, true
	}
	call.ref = c.ref(init)
	b := st.bind(call.ref.key, call.ref, append([]Type{c.instance()}, args...), kwnames)
	switch {
	case b.later:
		return laterCall(in), true
	case !b.ok:
		return opInfo{}, false
	}
	switch ret := call.ref.cand.ret; ret.Kind {
	case KindNone:
	case KindNever:
		call.Result = Type{} // __init__ never returns
	default:
		return st.refuse(ReasonNew, "a call of the class %s, whose __init__ returns %s", c.key, ret)
	}
	call.Params = newParams(b.params, len(args)+1)
	info := b.info(st, in, call, StopCallee, StopNew)
	info.Data = newObjectOf(c)
	return info, true
}

// newObject is a call of a class: opInfo.Data.
type newObject struct {
	class  *class
	values int // how many attributes the __init__ of the class and its bases store
	// fields are the fields of a data class, in the order of the parameters of
	// its __init__.
	fields []string
}

func newObjectOf(c *class) *newObject {
	names := map[string]bool{}
	for _, k := range c.mro {
		if d := k.defs["__init__"]; d != nil && d.cand != nil {
			for _, in := range d.cand.code.Instrs {
				if in.Op == bytecode.OpStoreAttr && in.A == 0 {
					names[d.cand.code.Names[in.B]] = true
				}
			}
		}
	}
	return &newObject{class: c, values: len(names)}
}

// newParams returns the sources of the parameters of an __init__ from params,
// those for a call whose first of n arguments is the new object: the arguments
// are the others.
func newParams(params []ArgSource, n int) []ArgSource {
	if params == nil {
		params = make([]ArgSource, n)
		for i := range params {
			params[i].Arg = i
		}
	}
	out := make([]ArgSource, len(params))
	for i, s := range params {
		switch s.Kind {
		case SourceArg:
			if s.Arg--; s.Arg < 0 {
				s = ArgSource{Kind: SourceNew}
			}
		case SourceRest, SourceKwRest:
			rest := make([]int, len(s.Rest))
			for j, arg := range s.Rest {
				rest[j] = arg - 1 // -1, the object, in an __init__(*args)
			}
			s.Rest = rest
		}
		out[i] = s
	}
	return out
}

// expectedResult is the type that the result of the call in has when it is one
// of a function, a method or a class of the program, where the interpreter
// makes it.
func (a *analysis) expectedResult(st *state, in bytecode.Instr) Type {
	switch callee := st.typ(in.B); callee.Kind {
	case KindClass:
		if t, ok := a.mod.classes.classes[callee.Name].typ(); ok {
			return t
		}
	case KindFunc:
		if ref := a.mod.funcRefs[callee.Name]; ref != nil && ref.cand != nil {
			return a.returned(ref)
		}
	case KindBound:
		var t Type
		if a.mod.classes.bound[callee.Name].exception {
			t = TypeNone
		}
		for _, ref := range a.mod.classes.bound[callee.Name].refs {
			t = Join(t, a.returned(ref))
		}
		return t
	}
	return TypeObject
}

// returned is the type of what a call of the function ref gives.
func (a *analysis) returned(ref *funcRef) Type {
	if ref.cand.code.Flags&(coGenerator|coIterableCoroutine|coCoroutine|coAsyncGenerator) != 0 {
		return TypeObject
	}
	a.uses(ref.cand)
	return ref.cand.ret
}
