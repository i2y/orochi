package vm

import (
	"slices"
	"unsafe"
)

// The attributes and the methods of objects in compiled code.
//
// Compiled code has no inline caches of its own: the caches of a code object
// belong to its instructions, and frameless code runs none. What it has is
// sites. A site is a place in the code that looks at one object, with the
// list of what the code wants to know of it there: where some attributes
// are, which compiled function a method is, whether the object is an
// instance of a class. A view is the answer for the objects of one type
// version and one shape, kept in the interpreter by the number of the site.
// The generated code tests once that the view is the one of the object
// (AOTViewHit), and then reads the values with one bounds check each:
//
//	v := AOTViewHit(views, site, obj)
//	if v == nil {
//		v = AOTFindView(ts, site, obj)
//	}
//	values := v.Values(obj)
//	x := v.Load(values, 0)
//
// The version of the type proves what the class has, and the shape what the
// object has, as for the inline caches (inlinecache.go); the plan of a view
// follows planInstanceAttrCache. Everything that the interpreter does by
// running Python code, or that the two do not prove, has no answer here, and
// the generated code leaves it to the interpreter. So nothing here runs
// Python code.
//
// A view is of use as long as the object keeps its type and shape: until
// Python code runs, or an attribute is added to an object. What it says never
// changes: a site that gets a new view gets another AOTView.
//
// orochi: none of this is CPython's.

// AOTMemberKind says what a member of a site asks.
type AOTMemberKind uint8

// The kinds of AOTMember.
const (
	// AOTMemberLoad asks for the value of the attribute Name.
	AOTMemberLoad AOTMemberKind = iota + 1
	// AOTMemberStore asks where a store of the attribute Name puts the value.
	AOTMemberStore
	// AOTMemberMethod asks which of Funcs obj.Name(...) calls with obj as the
	// first argument.
	AOTMemberMethod
	// AOTMemberStatic is AOTMemberMethod for a static method, which gets no
	// first argument, and AOTMemberClass for a class method, whose first
	// argument is the type of obj.
	AOTMemberStatic
	AOTMemberClass
	// AOTMemberOperator asks which of Funcs an operator calls as the special
	// method Name of its operand obj, which the interpreter looks for in the
	// type only. AOTMemberReflected is the same for the right operand after an
	// object of a builtin type: there is no answer when obj has a builtin base,
	// as an int, which the type of the left operand can know.
	AOTMemberOperator
	AOTMemberReflected
	// AOTMemberGetter asks which of Funcs is the getter of the property Name.
	AOTMemberGetter
	// AOTMemberSuper asks which of Funcs super().Name is in the compiled
	// method In, where obj is its first argument (AOTView.Super). All of a
	// site are for one method.
	AOTMemberSuper
	// AOTMemberSuperOf asks which of Funcs super(class, obj).Name is for the
	// class that the global Class is.
	AOTMemberSuperOf
	// AOTMemberIsInstance asks whether isinstance(obj, class) holds for the
	// class that the global Class is: 1 or 0.
	AOTMemberIsInstance
)

// AOTMember is one question of a site.
type AOTMember struct {
	Kind  AOTMemberKind
	Name  string
	Funcs []*AOTFunc
	In    *AOTFunc
	Class *AOTGlobal
}

// aotMembers is the most members of a site.
const aotMembers = 16

// AOTSite is a place in compiled code that looks at an object.
type AOTSite struct {
	Members []AOTMember

	slot int // its index in aotEnv.views; 0 before AOTRegisterSite
}

// aotSites is the number of the sites that were registered. Only
// AOTRegisterSite writes it, before any compiled code runs.
var aotSites int

// AOTRegisterSite registers s. It is for the init functions of compiled
// code.
func AOTRegisterSite(s *AOTSite) {
	if s == nil || len(s.Members) == 0 || len(s.Members) > aotMembers {
		panic("orochi: AOTRegisterSite of a site without members, or with too many")
	}
	var in *AOTFunc
	for _, m := range s.Members {
		if m.In != nil {
			if in != nil && in != m.In {
				panic("orochi: AOTRegisterSite of a site with super() of two methods")
			}
			in = m.In
		}
		funcs := m.Kind >= AOTMemberMethod && m.Kind <= AOTMemberSuperOf
		class := m.Kind == AOTMemberIsInstance || m.Kind == AOTMemberSuperOf
		if (m.Kind == AOTMemberSuper) != (m.In != nil) || m.Kind < AOTMemberLoad || m.Kind > AOTMemberIsInstance || class != (m.Class != nil) ||
			(m.Kind == AOTMemberIsInstance) == (m.Name != "") || funcs != (len(m.Funcs) > 0) || len(m.Funcs) >= aotNoIndex {
			panic("orochi: AOTRegisterSite of an incomplete AOTMember " + m.Name)
		}
	}
	if s.slot == 0 {
		aotSites++
		s.slot = aotSites
	}
}

// AOTView is what a site knows of the objects of one type and shape.
type AOTView struct {
	// version is the type's version tag, or aotNoVersion.
	version uint64
	// shape is what the word at shapeAt of the object has to be: the shape
	// of its attributes, or its type where the type gives its instances no
	// instExt.
	shape   unsafe.Pointer
	shapeAt uint32
	// valuesAt is the offset of the slice that holds the attributes with an
	// index: instExt.shapeValues or instExt.slots; 0 for none.
	valuesAt uint32
	// index is the answer for each member: the index of the attribute among
	// the values, the function among Funcs, 1 or 0; or aotNoIndex.
	index [aotMembers]uint16
	// more is what the view has besides, and site what the views of the site
	// share, for the calls that are not inlined.
	more *aotViewMore
	site *aotSiteViews
}

const (
	aotNoVersion = 1 << 32 // the version of no type
	aotNoIndex   = 1<<16 - 1
)

// aotNoView is the view of an object of which nothing is known.
var aotNoView = AOTView{version: aotNoVersion, index: [aotMembers]uint16{
	aotNoIndex, aotNoIndex, aotNoIndex, aotNoIndex, aotNoIndex, aotNoIndex, aotNoIndex, aotNoIndex,
	aotNoIndex, aotNoIndex, aotNoIndex, aotNoIndex, aotNoIndex, aotNoIndex, aotNoIndex, aotNoIndex,
}}

// aotSiteViews is what an interpreter has for a site besides its first view: a
// site sees objects of a few types.
type aotSiteViews struct {
	names  [aotMembers]*StrObject
	others [3]*AOTView
	none   AOTView // aotNoView for the site
	next   uint8   // the view that the next new one replaces, when all are used
	fails  uint8   // how often in a row a plan failed or replaced a view
	skip   uint32  // so many misses make no plan
	learns uint8   // how often AOTFieldsLearn has looked
	// cell is the cell __class__ of the method whose super() the site asks
	// about, and class what it held when the views were made: any code that
	// has the cell can change it, and nothing tells.
	cell  *PyCellObject
	class Value
}

// aotViewMore is what a view has besides its indexes.
type aotViewMore struct {
	// class are the values of the attributes that the class has and the
	// object does not. The view proves that they are alive (inlineCache).
	class [aotMembers]cacheValue
	// add are the shapes that a store of an attribute that the object does
	// not have leads to.
	add [aotMembers]*instanceShape
	// all is the shape after the stores of all the members, when each adds
	// an attribute (AOTFields).
	all *instanceShape
}

// AOTViews returns the views of the sites in the interpreter of ts, for
// AOTViewHit. It is a method so that Go inlines it into compiled code: a
// function of aotrt that calls it would be too large.
func (ts *ThreadState) AOTViews() []*AOTView {
	if env := ts.aotEnv; env != nil && len(env.views) > aotSites {
		return env.views
	}
	return aotGrowViews(ts)
}

//go:noinline
func aotGrowViews(ts *ThreadState) []*AOTView {
	env := aotEnvOf(ts)
	for len(env.views) <= aotSites {
		env.views = append(env.views, &aotNoView)
	}
	return env.views
}

// AOTViewHit returns the view of the site s when it is the one of obj, or
// nil. views are those of the interpreter (AOTViews).
func AOTViewHit(views []*AOTView, s *AOTSite, obj Value) *AOTView {
	v := views[s.slot]
	if uint64(obj.O.ObType.TpVersionTag) != v.version || *(*unsafe.Pointer)(unsafe.Add(unsafe.Pointer(obj.O), v.shapeAt)) != v.shape {
		return nil
	}
	return v
}

// holds reports whether v is a view of obj.
func (v *AOTView) holds(obj Value) bool {
	return uint64(obj.O.ObType.TpVersionTag) == v.version && *(*unsafe.Pointer)(unsafe.Add(unsafe.Pointer(obj.O), v.shapeAt)) == v.shape
}

// Values returns the values of the attributes of obj, whose view v is.
func (v *AOTView) Values(obj Value) []Value {
	if v.valuesAt == 0 {
		return nil
	}
	return *(*[]Value)(unsafe.Add(unsafe.Pointer(obj.O), v.valuesAt))
}

// Load returns the attribute that the member k asks for, or NULL
// (AOTLoadMember).
func (v *AOTView) Load(values []Value, k uint8) Value {
	if i := int(v.index[k%aotMembers]); i < len(values) {
		return values[i]
	}
	return NULL
}

// Store sets the attribute that the member k asks for to x and reports
// whether it did (AOTStoreMember).
func (v *AOTView) Store(values []Value, k uint8, x Value) bool {
	if i := int(v.index[k%aotMembers]); i < len(values) {
		values[i] = x
		return true
	}
	return false
}

// Which returns the answer of the member k, which asks for a method, a getter
// or a class, or a number that is none.
func (v *AOTView) Which(k uint8) uint16 { return v.index[k%aotMembers] }

// Method returns the function that a call of the method calls which the member
// k asks for (AOTMemberMethod to AOTMemberReflected), compiled or
// not, or NULL when the call is none of that kind.
func (v *AOTView) Method(k uint8) Value {
	if v.more != nil {
		return v.more.class[k%aotMembers].get()
	}
	return NULL
}

// Super is Which for a member that asks for a method of super().
func (v *AOTView) Super(k uint8) uint16 {
	if c := v.site; c != nil && c.cell != nil && Is(c.cell.obRef, c.class) {
		return v.index[k%aotMembers]
	}
	return aotNoIndex
}

// AOTFindView returns the view of the site s for obj after AOTViewHit has
// found none: another one of the site, or a new one. It never returns nil:
// a view that knows nothing has no answer to any member.
//
//go:noinline
func AOTFindView(ts *ThreadState, s *AOTSite, obj Value) *AOTView {
	views := ts.AOTViews()
	v := views[s.slot]
	c := v.site
	if c == nil {
		c = &aotSiteViews{none: aotNoView}
		c.none.site = c
		for i, m := range s.Members {
			if m.Name != "" {
				c.names[i] = PyUnicode_InternFromString(ts, m.Name)
			}
		}
		c.forget(&views[s.slot])
		v = &c.none
	}
	if v.holds(obj) {
		return v // the code found another view in between
	}
	for _, v := range c.others {
		if v.holds(obj) {
			return v
		}
	}
	if c.skip > 0 {
		c.skip--
		return &c.none
	}
	view := &AOTView{version: aotNoVersion, index: aotNoView.index, site: c, more: &aotViewMore{}}
	if !aotPlanView(ts, s, obj, view) {
		c.failed()
		return &c.none
	}
	v = views[s.slot]
	// An unused view, else each in turn.
	at := -1
	if v.version == aotNoVersion {
		at = 0
	}
	for i := range c.others {
		if at < 0 && c.others[i].version == aotNoVersion {
			at = i + 1
		}
	}
	if at < 0 {
		at = int(c.next) % (1 + len(c.others))
		c.next++
		c.failed()
	} else {
		c.fails = 0
	}
	if at > 0 {
		c.others[at-1] = view
	} else {
		views[s.slot] = view
	}
	return view
}

// failed makes the next misses plan nothing, more of them each time.
func (c *aotSiteViews) failed() {
	if c.fails < 12 {
		c.fails++
	}
	if c.fails > 4 {
		c.skip = 1 << c.fails
	}
}

// dropViews forgets the views that depend on what the checks of closures
// found, or with all every view.
func (env *aotEnv) dropViews(all bool) {
	for i, v := range env.views {
		switch {
		case v.site == nil:
		case all:
			env.views[i] = &aotNoView
		default:
			v.site.forget(&env.views[i])
		}
	}
}

// forget forgets the views of the site, whose first one is at first.
func (c *aotSiteViews) forget(first **AOTView) {
	*first = &c.none
	for i := range c.others {
		c.others[i] = &c.none
	}
	c.fails, c.skip = 0, 0
}

// aotPlainNames reports whether looking a str up in the classes of tp's MRO
// runs no Python code: all their names are str.
func aotPlainNames(ts *ThreadState, tp *TypeObject) bool {
	if tp.TpMro == nil {
		return false
	}
	for _, b := range tp.TpMro.ObItem {
		if d := lookup_tp_dict(ts, asType(b)); d == nil || !DK_IS_UNICODE(d.maKeys) {
			return false
		}
	}
	return true
}

// aotPlanView makes the view of the site s for the objects of the type and
// the shape of obj.
func aotPlanView(ts *ThreadState, s *AOTSite, obj Value, v *AOTView) bool {
	tp, more := Py_TYPE(obj), v.more
	if !_PyType_IsReady(tp) || !aotPlainNames(ts, tp) || !assign_version_tag(ts, tp) {
		return false
	}
	l := tp.layout
	var ext *instExt
	v.shapeAt, v.shape = uint32(unsafe.Offsetof(obj.O.ObType)), unsafe.Pointer(tp)
	if l != nil && l.extOffset != 0 {
		ext = instExtOf(obj, l)
		v.shapeAt, v.shape = uint32(l.extOffset+unsafe.Offsetof(ext.shape)), unsafe.Pointer(ext.shape)
	} else if tp.TpFlags&Py_TPFLAGS_IMMUTABLETYPE == 0 {
		return false // the view would keep the type alive
	}
	// Whether the version and the shape prove which attributes obj has: not
	// for an object with a real dict.
	known := l == nil || l.dictOffset == 0 || layoutHasManagedExtDict(l) && ext.shape != nil
	getattr, setattr := isFunc(tp.TpGetattro, PyObject_GenericGetAttr), isFunc(tp.TpSetattro, PyObject_GenericSetAttr)

	var slots, shaped [aotMembers]int // the index of each member, or -1
	nslots, nshaped := 0, 0
	for i, m := range s.Members {
		slots[i], shaped[i] = -1, -1
		name := v.site.names[i]
		var descr Value
		if name != nil {
			descr = _PyType_Lookup(ts, tp, name)
			if !descr.IsNULL() && !cacheableClassAttr(descr) {
				continue // it can become a descriptor, or stop being one
			}
		}
		data := !descr.IsNULL() && PyDescr_IsData(descr)
		own := -1 // the index of the object's own attribute
		if name != nil && known && ext != nil && ext.shape != nil {
			if _, index, found := shapeLookupSlot(ext, name); found {
				own = index
			}
		}
		switch m.Kind {
		case AOTMemberLoad, AOTMemberStore:
			store := m.Kind == AOTMemberStore
			switch {
			case store && !setattr || !store && !getattr:
			case data:
				if index, ok := pythonObjectSlot(descr, obj, store); ok && ext != nil {
					slots[i] = index
					nslots++
				}
			case own >= 0:
				shaped[i] = own
				nshaped++
			case !store && known && !descr.IsNULL() && Py_TYPE(descr).TpDescrGet == nil:
				more.class[i] = cacheValueOf(descr)
			}
		case AOTMemberMethod, AOTMemberStatic, AOTMemberClass:
			f := descr
			switch {
			case f.IsNULL():
			case m.Kind == AOTMemberStatic && Py_IS_TYPE(f, &PyStaticMethod_Type):
				f = cast[staticmethod](f.O).smCallable
			case m.Kind == AOTMemberClass && Py_IS_TYPE(f, &PyClassMethod_Type):
				f = cast[classmethod](f.O).cmCallable
			case m.Kind != AOTMemberMethod:
				f = NULL
			}
			if getattr && known && own < 0 && !f.IsNULL() && Py_IS_TYPE(f, &PyFunction_Type) {
				more.class[i] = cacheValueOf(f)
				v.index[i] = aotEnvOf(ts).which(m.Funcs, f)
			}
		case AOTMemberOperator, AOTMemberReflected:
			if !descr.IsNULL() && Py_IS_TYPE(descr, &PyFunction_Type) && (m.Kind == AOTMemberOperator || aotPlainBase(tp)) {
				more.class[i] = cacheValueOf(descr)
				v.index[i] = aotEnvOf(ts).which(m.Funcs, descr)
			}
		case AOTMemberGetter:
			if getattr && data && Py_IS_TYPE(descr, &PyProperty_Type) {
				if get := cast[propertyobject](descr.O).propGet; !get.IsNULL() && Py_IS_TYPE(get, &PyFunction_Type) {
					more.class[i] = cacheValueOf(get)
					v.index[i] = aotEnvOf(ts).which(m.Funcs, get)
				}
			}
		case AOTMemberSuper:
			if cell := aotEnvOf(ts).superCell(m.In); cell != nil {
				if c := v.site; c.cell != cell || !Is(c.class, cell.obRef) {
					c.forget(&ts.AOTViews()[s.slot])
					c.cell, c.class = cell, cell.obRef
				}
				if cls := cell.obRef; !cls.IsNULL() && PyType_Check(cls) && PyType_IsSubtype(tp, asType(cls)) && !PyType_IsSubtype(tp, &PyType_Type) {
					v.index[i] = aotEnvOf(ts).which(m.Funcs, _super_lookup_descr(ts, asType(cls), tp, name.value()))
				}
			}
		case AOTMemberSuperOf:
			if cls := aotEnvOf(ts).classOf(m.Class); cls != nil && PyType_IsSubtype(tp, cls) && !PyType_IsSubtype(tp, &PyType_Type) {
				v.index[i] = aotEnvOf(ts).which(m.Funcs, _super_lookup_descr(ts, cls, tp, name.value()))
			}
		case AOTMemberIsInstance:
			v.index[i] = aotEnvOf(ts).isInstance(ts, tp, m.Class)
		}
	}
	index := &shaped
	switch {
	case nslots > nshaped:
		index = &slots
		v.valuesAt = uint32(l.extOffset + unsafe.Offsetof(ext.slots))
	case nshaped > 0:
		v.valuesAt = uint32(l.extOffset + unsafe.Offsetof(ext.shapeValues))
	}
	for i, m := range s.Members {
		if x := index[i]; x >= 0 && x < aotNoIndex && (m.Kind == AOTMemberLoad || m.Kind == AOTMemberStore) {
			v.index[i] = uint16(x)
		}
	}
	v.version = uint64(tp.TpVersionTag)
	return true
}

// aotPlainBase reports whether object is the only builtin class that decides
// what the instances of tp are.
func aotPlainBase(tp *TypeObject) bool {
	for tp != nil && tp.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 {
		tp = tp.TpBase
	}
	return tp == &PyBaseObject_Type
}

// which returns the index of the compiled function among funcs that f is, once
// it is ready (aot_method.go), or aotNoIndex.
func (env *aotEnv) which(funcs []*AOTFunc, f Value) uint16 {
	if f.IsNULL() || !Py_IS_TYPE(f, &PyFunction_Type) {
		return aotNoIndex
	}
	fn := asFunction(f)
	i := slices.Index(funcs, fn.funcCode.coAOT)
	switch {
	case i < 0:
		return aotNoIndex
	case !env.methodReady(funcs[i], fn):
		env.want(funcs[i], fn)
		return aotNoIndex
	}
	return uint16(i)
}

// classOf returns the class that the last check of a closure found for the
// global g, or nil.
func (env *aotEnv) classOf(g *AOTGlobal) *TypeObject {
	if uint(g.slot) >= uint(len(env.globals)) || env.globals[g.slot].epoch != env.epoch {
		return nil
	}
	if cls := env.globals[g.slot].value; !cls.IsNULL() && PyType_Check(cls) {
		return asType(cls)
	}
	return nil
}

// superCell returns the cell __class__, whose class super() starts from, of
// the function object that the last check of a closure found for in, or nil.
func (env *aotEnv) superCell(in *AOTFunc) *PyCellObject {
	if uint(in.slot) >= uint(len(env.funcs)) || env.funcs[in.slot].epoch != env.epoch {
		return nil
	}
	fn := env.funcs[in.slot].fn
	code := fn.funcCode
	if fn.funcClosure == nil {
		return nil
	}
	for i, c := range fn.funcClosure.ObItem {
		if _PyUnicode_Equal(asStr(code.varNameAt(code.coNlocalsplus-int(code.coNfreevars)+i)), _Py_ID.__class__) {
			return asCell(c)
		}
	}
	return nil
}

// isInstance returns 1 when the objects of the type tp are instances of the
// class that the last check of a closure found for g, 0 when they are not,
// and aotNoIndex when it takes Python code to say.
func (env *aotEnv) isInstance(ts *ThreadState, tp *TypeObject, g *AOTGlobal) uint16 {
	if uint(g.slot) >= uint(len(env.globals)) || env.globals[g.slot].epoch != env.epoch {
		return aotNoIndex
	}
	cls := env.globals[g.slot].value
	if cls.IsNULL() || !Py_IS_TYPE(cls, &PyType_Type) {
		return aotNoIndex
	}
	if PyType_IsSubtype(tp, asType(cls)) {
		return 1
	}
	if aotClassIsType(ts, tp) {
		return 0
	}
	return aotNoIndex
}

// AOTNewSite is a call of a class in compiled code: the class that the global
// Class is, whose __init__ is the compiled function Init, or which has none
// when Init is nil (the call has no arguments then).
type AOTNewSite struct {
	Class *AOTGlobal
	Init  *AOTFunc
	// Values is how many attributes the object is expected to get.
	Values int
	// Fields are the fields of a data class, whose __init__ stores its
	// parameters in them, for AOTNewData; Init is nil then.
	Fields []string

	slot int // its index in aotEnv.news; 0 before AOTRegisterNew
}

// aotNewSites is the number of the AOTNewSites that were registered, as
// aotSites.
var aotNewSites int

// AOTRegisterNew registers s, as AOTRegisterSite does.
func AOTRegisterNew(s *AOTNewSite) {
	if s == nil || s.Class == nil || s.Class.Kind != AOTGlobalClass || s.Values < 0 || s.Init != nil && s.Fields != nil {
		panic("orochi: AOTRegisterNew of an incomplete AOTNewSite")
	}
	if s.slot == 0 {
		aotNewSites++
		s.slot = aotNewSites
	}
}

// aotNewState is what a site knows of its class in an epoch: the class when
// its call is CALL_ALLOC_AND_ENTER_INIT, else nil.
type aotNewState struct {
	epoch   uint64
	version uint32 // the version of t for which that is so
	t       *TypeObject
	data    *aotDataInit // for a site with fields
	// alloc makes the object with the room for its attributes in one piece
	// (aotNewObjectOf), whose first shape is root; or nil.
	alloc func(t *TypeObject, root *instanceShape) Value
	root  *instanceShape
	// full is the shape that the __init__ of the class gives a new object, for
	// AOTNewFields, and asked is how often that was looked for.
	full  *instanceShape
	asked int
	plan  *AOTPlan // for AOTNewPlan
}

// AOTNew returns a new object of the class of s as the call of the class
// makes it before __init__ runs, or NULL when the interpreter has to make
// the call. The closure of the code names the class and its __init__, and
// was checked.
func AOTNew(ts *ThreadState, s *AOTNewSite) Value {
	t := aotNewType(ts, s)
	if t == nil {
		return NULL
	}
	if state := &ts.aotEnv.news[s.slot]; state.alloc != nil {
		return state.alloc(t, state.root)
	}
	obj := PyType_GenericAlloc(ts, t, 0)
	if s.Values > 0 {
		if ext := instExtOf(obj, t.layout); ext.shape != nil {
			ext.shapeValues = make([]Value, 0, s.Values)
		}
	}
	return obj
}

// aotNewType is the class of s, or nil when the interpreter has to call it.
func aotNewType(ts *ThreadState, s *AOTNewSite) *TypeObject {
	env := ts.aotEnv
	if env == nil || s.slot >= len(env.news) || env.news[s.slot].epoch != env.epoch || env.news[s.slot].t == nil || env.news[s.slot].t.TpVersionTag != env.news[s.slot].version {
		env = aotEnvOf(ts)
		env.findNew(ts, s)
	}
	return env.news[s.slot].t
}

// AOTNewFields returns a new object of the class of s with the attributes that
// the members of run, the site of the stores of its __init__, give it, and where
// their values go. It has none when the code has to make the object (AOTNew) and
// call __init__: until that has been done and AOTFieldsLearn has seen it.
func AOTNewFields[A any](ts *ThreadState, s *AOTNewSite, run *AOTSite) (Value, *A) {
	env := ts.aotEnv
	if env == nil || s.slot >= len(env.news) {
		return NULL, nil
	}
	state := &env.news[s.slot]
	if t := state.t; state.full == nil || state.epoch != env.epoch || t.TpVersionTag != state.version {
		if !aotFindFull(ts, s, run) {
			return NULL, nil
		}
		state = &ts.aotEnv.news[s.slot]
	}
	o := new(aotObject[A])
	o.base.ObType = state.t
	o.ext.shape = state.full
	o.ext.shapeValues = unsafe.Slice((*Value)(unsafe.Pointer(&o.values)), unsafe.Sizeof(o.values)/unsafe.Sizeof(Value{}))
	return Value{O: &o.base}, &o.values
}

// aotFindFull finds the shape that AOTNewFields gives an object, and reports
// whether there is one.
//
//go:noinline
func aotFindFull(ts *ThreadState, s *AOTNewSite, run *AOTSite) bool {
	t := aotNewType(ts, s)
	if t == nil {
		return false
	}
	state := &ts.aotEnv.news[s.slot]
	if state.full != nil {
		return true
	}
	views := ts.AOTViews()
	if state.alloc == nil || state.asked == aotLearns || run.slot >= len(views) {
		return false
	}
	state.asked++
	v := views[run.slot]
	if v == nil || v.site == nil {
		return false
	}
	for _, v := range append(v.site.others[:], v) {
		if v != nil && v.version == uint64(state.version) && v.shape == unsafe.Pointer(state.root) && v.more != nil && v.more.all != nil && v.more.all.count == len(run.Members) {
			state.full = v.more.all
			return true
		}
	}
	return false
}

// AOTPlan is an object that compiled code has not made: its class and its shape.
type AOTPlan struct {
	t     *TypeObject
	shape *instanceShape
}

// AOTNewPlan is AOTNewFields for an object that the code need not make. It is nil
// where that has none, and for a class whose objects have a finalizer.
func AOTNewPlan(ts *ThreadState, s *AOTNewSite, run *AOTSite) *AOTPlan {
	if env := ts.aotEnv; env != nil && s.slot < len(env.news) {
		if state := &env.news[s.slot]; state.plan != nil && state.epoch == env.epoch && state.t.TpVersionTag == state.version {
			return state.plan
		}
	}
	return aotFindPlan(ts, s, run)
}

//go:noinline
func aotFindPlan(ts *ThreadState, s *AOTNewSite, run *AOTSite) *AOTPlan {
	if env := ts.aotEnv; env == nil || s.slot >= len(env.news) || !aotFindFull(ts, s, run) {
		return nil
	}
	state := &ts.aotEnv.news[s.slot]
	if state.t.TpFinalize != nil {
		return nil
	}
	state.plan = &AOTPlan{state.t, state.full}
	return state.plan
}

// AOTMake makes the object of the plan p with the values of its attributes.
func AOTMake[A any](p *AOTPlan, values *A) Value {
	o := new(aotObject[A])
	o.base.ObType = p.t
	o.ext.shape = p.shape
	o.values = *values
	o.ext.shapeValues = unsafe.Slice((*Value)(unsafe.Pointer(&o.values)), unsafe.Sizeof(o.values)/unsafe.Sizeof(Value{}))
	return Value{O: &o.base}
}

// AOTPlanView is AOTViewHit for the object of the plan p. It is nil for no plan.
func AOTPlanView(views []*AOTView, s *AOTSite, p *AOTPlan) *AOTView {
	v := views[s.slot]
	if p == nil || uint64(p.t.TpVersionTag) != v.version || unsafe.Pointer(p.shape) != v.shape {
		return nil
	}
	return v
}

// AOTFindPlanView is AOTFindView for the object of the plan p, with the values of
// its attributes, or for obj when p is nil.
func AOTFindPlanView(ts *ThreadState, s *AOTSite, p *AOTPlan, obj Value, values []Value) *AOTView {
	if p != nil {
		o := new(aotObject[struct{}])
		o.base.ObType = p.t
		o.ext.shape = p.shape
		o.ext.shapeValues = slices.Clone(values)
		obj = Value{O: &o.base}
	}
	return AOTFindView(ts, s, obj)
}

// AOTNewInit is the function object of the __init__ of the class of s, or nil
// when the interpreter has to call the class; see aotrt.NewInit.
func AOTNewInit(ts *ThreadState, s *AOTNewSite) *PyFunctionObject {
	if aotNewType(ts, s) == nil {
		return nil
	}
	return ts.aotEnv.funcs[s.Init.slot].fn
}

// AOTInitResult is the result of a call of a class whose __init__ returned r;
// see aotrt.InitResult.
func AOTInitResult(ts *ThreadState, obj, r Value) Value { return aotInitResult(ts, obj, r) }

// findNew finds what AOTNew needs for s.
//
//go:noinline
func (env *aotEnv) findNew(ts *ThreadState, s *AOTNewSite) {
	env.news = growTo(env.news, aotNewSites+1)
	state := &env.news[s.slot]
	*state = aotNewState{epoch: env.epoch}
	if uint(s.Class.slot) >= uint(len(env.globals)) || env.globals[s.Class.slot].epoch != env.epoch {
		return
	}
	cls := env.globals[s.Class.slot].value
	if cls.IsNULL() || !PyType_Check(cls) || !env.plainMeta(ts, cls.O.ObType) {
		return
	}
	t := asType(cls)
	if !assign_version_tag(ts, t) || !isFunc(t.TpNew, object_new) || t.TpFlags&Py_TPFLAGS_IS_ABSTRACT != 0 || t.layout == nil || t.layout.extOffset == 0 || !aotPlainNames(ts, t) {
		return
	}
	if s.Fields != nil {
		if state.data = aotFindData(ts, t, s.Fields); state.data == nil {
			return
		}
	} else if s.Init == nil {
		if !isFunc(t.TpInit, object_init) {
			return
		}
	} else if !isFunc(t.TpInit, slot_tp_init) || env.which([]*AOTFunc{s.Init}, _PyType_Lookup(ts, t, _Py_ID.__init__)) != 0 {
		return
	}
	state.t, state.version = t, t.TpVersionTag
	if state.alloc = aotNewObjectOf(t, s.Values); state.alloc != nil {
		state.root = rootShapeOfType(t)
	}
}

// AOTLoadMember returns the attribute that the member k of the site s asks
// for, after the view v of obj had no index for it (AOTView.Load): one of
// the class, or of an object whose attributes no view can tell. ok is false
// when the interpreter has to load it.
//
//go:noinline
func AOTLoadMember(ts *ThreadState, s *AOTSite, v *AOTView, k uint8, obj Value) (x Value, ok bool) {
	if v.more != nil {
		if c := &v.more.class[k%aotMembers]; !c.isNULL() {
			return c.get(), true
		}
	}
	tp := Py_TYPE(obj)
	name := aotMemberName(ts, s, k)
	if entry := ts.interp.typeCache.entry(tp.TpVersionTag, name); entry.version != tp.TpVersionTag || entry.name != name {
		if !_PyType_IsReady(tp) || !aotPlainNames(ts, tp) {
			return NULL, false
		}
	}
	if tp.TpFlags&Py_TPFLAGS_TUPLE_SUBCLASS != 0 && isFunc(tp.TpGetattro, PyObject_GenericGetAttr) {
		if field := _PyType_Lookup(ts, tp, name); !field.IsNULL() && Py_IS_TYPE(field, &tuplegetter_type) {
			// The field of a named tuple is an item of the tuple.
			if items, i := asTuple(obj).ObItem, tuplegetterobject_CAST(field).index; valid_index(i, len(items)) {
				return items[i], true
			}
			return NULL, false
		}
	}
	if isFunc(tp.TpGetattro, _Py_slot_tp_getattr_hook) || !cacheableClassAttr(_PyType_Lookup(ts, tp, name)) {
		// The interpreter's caches take these too, on grounds that a view does
		// not have: a __getattr__, and a value that stays plain (assumePlainValue).
		return NULL, false
	}
	switch plan := planInstanceAttrCache(ts, obj, name, false); plan.kind {
	case cacheAttrInstance:
		x = instExtOf(obj, tp.layout).shapeValues[plan.index]
	case cacheAttrClass, cacheAttrClassWithDict:
		x = plan.value
	case cacheAttrSlot:
		if slots := instExtOf(obj, tp.layout).slots; plan.index < len(slots) {
			x = slots[plan.index]
		}
	case cacheAttrDictHint:
		if ep := instanceDictHintEntry(obj, tp.layout, int32(plan.index), name.value()); ep != nil {
			x = ep.meValue
		}
	}
	return x, !x.IsNULL()
}

// aotMemberName returns the name of the member k of the site s.
func aotMemberName(ts *ThreadState, s *AOTSite, k uint8) *StrObject {
	if c := ts.AOTViews()[s.slot].site; c != nil && c.names[k%aotMembers] != nil {
		return c.names[k%aotMembers]
	}
	return PyUnicode_InternFromString(ts, s.Members[k].Name)
}

// AOTStoreMember sets the attribute that the member k of the site s asks for
// to x, after the view v of obj had no index for it (AOTView.Store), and
// reports whether it did: when it returns false, nothing happened, and the
// interpreter has to store it. It can add an attribute to obj, so that the
// views of obj are not good any more.
//
//go:noinline
func AOTStoreMember(ts *ThreadState, s *AOTSite, v *AOTView, k uint8, obj, x Value) bool {
	tp, more := Py_TYPE(obj), v.more
	var ext *instExt
	if l := tp.layout; l != nil && l.extOffset != 0 {
		ext = instExtOf(obj, l)
	}
	if more != nil && ext != nil {
		if next := more.add[k%aotMembers]; next != nil && next.parent == ext.shape && uint64(tp.TpVersionTag) == v.version {
			addShapeValue(ext, next, x)
			return true
		}
	}
	if !_PyType_IsReady(tp) || !isFunc(tp.TpSetattro, PyObject_GenericSetAttr) || !aotPlainNames(ts, tp) || !assign_version_tag(ts, tp) {
		return false
	}
	name := aotMemberName(ts, s, k)
	descr := _PyType_Lookup(ts, tp, name)
	if !descr.IsNULL() {
		if !cacheableClassAttr(descr) {
			return false
		}
		if Py_TYPE(descr).TpDescrSet != nil {
			index, ok := pythonObjectSlot(descr, obj, true)
			if !ok || ext == nil || index >= len(ext.slots) {
				return false
			}
			ext.slots[index] = x
			return true
		}
	}
	if _, shaped := instanceShapeStorage(obj); shaped {
		before := ext.shape
		if !shapeStore(ts, obj, name, x) {
			return false
		}
		if more != nil && ext.shape != before && uint64(tp.TpVersionTag) == v.version && unsafe.Pointer(before) == v.shape {
			more.add[k%aotMembers] = ext.shape
		}
		return true
	}
	if index := instanceDictHint(ts, obj, name); index >= 0 && !PyLazyImport_CheckExact(x) {
		if ep := instanceDictHintStoreEntry(obj, tp.layout, int32(index), name.value()); ep != nil {
			ep.meValue = x
			return true
		}
	}
	return false
}

// addShapeValue adds the attribute x to the object whose extension is ext and
// whose shape is the parent of next.
func addShapeValue(ext *instExt, next *instanceShape, x Value) {
	if cap(ext.shapeValues) == 0 {
		ext.shapeValues = make([]Value, 0, 4)
	}
	for len(ext.shapeValues) < next.index {
		ext.shapeValues = append(ext.shapeValues, NULL)
	}
	ext.shapeValues = append(ext.shapeValues[:next.index], x)
	ext.shape = next
}
