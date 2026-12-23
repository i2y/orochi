package aot

import (
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the rules of the attributes of objects, and what the analysis
// learns of the attributes of the program's classes: the types of what its
// code stores in them. gen_attr.go has the emitters.
//
// What the interpreter does (LOAD_ATTR and STORE_ATTR of an object whose class
// has no attribute functions of its own): the attribute is a data descriptor
// of the class, such as a slot or a property; else a value of the object;
// else a value or a method of the class. Compiled code does the ones that run
// no Python code (vm.AOTSite): the values and the slots of an object, and the
// values of a class. It stops before the instruction at any other one, at one
// that is not there, and at a value that is not of the type that the analysis
// found.

var attrRules = []rule{
	{ops(bytecode.OpLoadAttr), inferObjectLoad, emitObjectLoad},
	{ops(bytecode.OpStoreAttr), inferObjectStore, emitObjectStore},
}

// fieldFact names the type of an attribute of the instances of a class, for
// analysis.uses.
type fieldFact struct {
	class *class
	name  string
}

// holds, learn and assume make it a place.
func (f fieldFact) holds() Type {
	t, _ := f.class.field(f.name)
	return t
}

func (f fieldFact) learn(p *picker, t Type) {
	x := f.class.attr(f.name)
	if t := Join(x.stored, t).cut(maxTypeDepth); !t.Equal(x.stored) {
		x.stored = t
		p.fieldChanged(f.class.family, f.name)
	}
}

func (f fieldFact) assume(p *picker, t Type) { f.learn(p, t) }

// classOf returns the class of the program of which a value of the type t is
// expected to be an instance, or nil.
func (mi *moduleInfo) classOf(t Type) *class {
	if t.Kind == KindOptional {
		t = *t.Elem // None has none of the attributes
	}
	if t.Kind != KindInstance || mi.classes == nil {
		return nil
	}
	return mi.classes.classes[t.Name]
}

// field returns what class.field says of the attribute name of the class c,
// and has the code analyzed again when that changes.
func (a *analysis) field(c *class, name string) (Type, bool) {
	a.uses(fieldFact{c, name})
	return c.field(name)
}

// object judges the object in register r, whose attribute name the
// instruction loads or stores: its class, or done with info when the
// instruction needs no more than that.
func (st *state) object(r int32) (c *class, info opInfo, done bool) {
	t := st.typ(r)
	if t.Kind == KindNone {
		// None has no such attribute, as far as programs go: the
		// interpreter raises AttributeError.
		return nil, opInfo{Stops: []StopKind{StopAttr}, NoNext: true}, true
	}
	c = st.a.mod.classOf(t)
	if c != nil && t.Kind == KindOptional {
		info.NextIs = []regType{{r, *t.Elem}}
	}
	return c, info, false
}

func inferObjectLoad(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	c, info, done := st.object(in.B)
	if done {
		return info, true
	}
	name := st.name(in.C)
	var t Type
	var ok bool
	switch {
	case c != nil:
		t, ok = st.a.field(c, name)
	case st.typ(in.B).Kind == KindObject:
		if c, t, ok = st.unknownField(name); !ok {
			return opInfo{}, false
		}
		if c != nil {
			info.NextIs = []regType{{in.B, c.instance()}}
		}
	default:
		return opInfo{}, false // the next rule says why
	}
	switch {
	case !ok:
		return st.refuse(ReasonAttribute, "the attribute %s of %s, which is no value that the program stores there", name, c.key)
	case t.Kind == KindNever:
		// Before the analysis has seen what is stored, nothing goes on after
		// the load.
		return opInfo{NoNext: true}, true
	}
	if in.A == in.B {
		info.NextIs = nil
	}
	if c != nil {
		t, info.Learns = st.a.items.shared(pc, fieldFact{c, name}, t)
	}
	info.Writes, info.Stops = []regType{{in.A, t}}, []StopKind{StopAttr}
	if !t.Kind.IsAny() {
		info.Stops = append(info.Stops, StopAttrType)
	}
	return info, true
}

func inferObjectStore(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	c, info, done := st.object(in.A)
	if done {
		return info, true
	}
	name := st.name(in.B)
	if _, ok := st.data(in.C); !ok {
		return opInfo{}, false
	}
	if c == nil && st.typ(in.A).Kind == KindObject {
		known := false
		if c, _, known = st.unknownField(name); known && c == nil {
			for _, k := range st.a.mod.classes.order {
				if k.defs[name] != nil || k.defs["__setattr__"] != nil {
					known = false
				}
			}
			if known {
				return opInfo{Stops: []StopKind{StopAttr}}, true
			}
		}
		if c != nil {
			info.NextIs = []regType{{in.A, c.instance()}}
		}
	}
	if c == nil {
		return st.refuseTypes(ReasonAttribute, []int32{in.A}, "an assignment to the attribute %s of %s", name, st.typ(in.A))
	}
	for _, k := range c.family {
		if k.defs[name] != nil || k.defs["__setattr__"] != nil {
			return st.refuse(ReasonAttribute, "an assignment to the attribute %s of %s, which is no value of the object", name, c.key)
		}
	}
	info.Stops = []StopKind{StopAttr}
	return info, true
}

// reset forgets what the analysis found.
func (t *classTable) reset() {
	t.loose = map[string]*attribute{}
	for _, c := range t.order {
		for _, x := range c.attrs {
			x.stored, x.any = Type{}, false
		}
	}
}

// changed says that what field returns for the attribute name may be another
// type for the classes cs.
func (p *picker) fieldChanged(cs []*class, name string) {
	p.changed(fieldFact{nil, name}) // see unknownField
	for _, c := range cs {
		p.changed(fieldFact{c, name})
	}
}

// givenAttr is the attribute name of an instance of the class, or of an object
// of any class where that is nil, in which code stores a value. made is set where
// the call of the class stores it.
type givenAttr struct {
	class *class
	name  string
	made  bool
}

// attrGifts is gifts for the instruction ins that can store in attributes.
func (a *analysis) attrGifts(ins bytecode.Instr, in []aval, f *form, give func(g gift)) {
	if n, ok := f.Data.(*newObject); ok && n.fields != nil {
		for i, r := range n.stores(ins, f.Call) {
			if r >= 0 {
				give(gift{kind: giftAttr, attr: givenAttr{n.class, n.fields[i], true}, typ: dataType(in[r].typ).seen().bare()})
			}
		}
		return
	}
	if ins.Op != bytecode.OpStoreAttr {
		return
	}
	c, t := a.mod.classOf(in[ins.A].typ), dataType(in[ins.C].typ).seen().bare()
	// Of an object of any class, what is known of the value counts for all the
	// classes that have the attribute.
	if c == nil && (t.Kind == KindObject || in[ins.A].typ.Kind == KindNone) {
		return
	}
	give(gift{kind: giftAttr, attr: givenAttr{c, a.co.Names[ins.B], false}, typ: t})
}

// takeAttr is take for an attribute.
func (p *picker) takeAttr(table *classTable, g *gift) {
	x := &g.attr
	if x.made {
		fieldFact{x.class, x.name}.learn(p, g.typ)
		return
	}
	var of *attribute
	family := table.order
	if x.class != nil {
		of, family = x.class.attr(x.name), x.class.family
	} else if of = table.loose[x.name]; of == nil {
		of = &attribute{}
		table.loose[x.name] = of
	}
	if t := Join(of.stored, g.typ); !t.Equal(of.stored) {
		of.stored = t
		p.fieldChanged(family, x.name)
	}
}

// tellsAttr is tells for an attribute.
func (g *gift) tellsAttr(c *candidate, table *classTable) bool {
	x := &g.attr
	var of *attribute
	if x.class != nil {
		if of = x.class.attrs[x.name]; of == nil {
			return true // the class has it from now on
		}
	} else if of = table.loose[x.name]; of == nil {
		of = &attribute{}
	}
	t := Join(of.stored, g.typ)
	if x.made {
		t = t.cut(maxTypeDepth)
	}
	if t.Equal(of.stored) {
		return false
	}
	for fact := range c.facts {
		if f, ok := fact.(fieldFact); ok && f.name == x.name {
			return true
		}
	}
	return false
}

// unknownFields decides, after the fixed point, on the attributes that code
// reads and of which nothing says what they hold: they are not there, or the
// analysis does not see who stores them. One that is only seen to hold None
// gets its values from such code too. It reports whether there are any.
func (p *picker) unknownFields(table *classTable) bool {
	read := map[*class][]string{}
	for fact := range p.users {
		if f, ok := fact.(fieldFact); ok {
			read[f.class] = append(read[f.class], f.name)
		}
	}
	found := false
	for _, c := range table.order {
		slices.Sort(read[c])
		for _, name := range read[c] {
			t, ok := c.field(name)
			switch {
			case !ok || t.Kind != KindNever && t.Kind != KindNone:
				continue
			case t.Kind == KindNever:
				c.attr(name).any = true
			case c.attr(name).stored.Kind == KindObject:
				continue // declared to be None: see refine
			default:
				c.attr(name).stored = TypeObject
			}
			p.fieldChanged(c.family, name)
			found = true
		}
	}
	return found
}
