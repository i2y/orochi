package vm

import "unsafe"

// The attributes that an __init__ gives an object, in compiled code. A run of
// stores that each add an attribute writes the values to their places at once,
// and the object gets the shape that has them all after the last one: nothing
// can look at the object in between (AOTFields). And an object whose attributes
// are known to come gets the room for them in the same piece of memory.
//
// orochi: none of this is CPython's.

// AOTShape is the shape of the attributes of an object.
type AOTShape = instanceShape

// AOTFields returns where the values of the attributes go that the members of
// the site s, all of them AOTMemberStore, add to obj in their order, and the
// shape of obj after them, for AOTFieldsDone. The shape is nil when the stores
// have to be made one after the other (AOTStoreField), as the first time: then
// AOTFieldsLearn follows them.
func AOTFields(ts *ThreadState, s *AOTSite, obj Value) (unsafe.Pointer, *AOTShape) {
	views := ts.AOTViews()
	v := AOTViewHit(views, s, obj)
	if v == nil {
		v = AOTFindView(ts, s, obj)
	}
	var all *instanceShape
	switch c := v.cold; {
	case c == nil:
	case v == &views[s.slot]:
		all = c.more[0].all
	default:
		all = v.more().all
	}
	if all == nil {
		return nil, nil
	}
	ext := instExtOf(obj, Py_TYPE(obj).layout)
	from := len(ext.shapeValues)
	if from+len(s.Members) != all.count {
		return nil, nil
	}
	if cap(ext.shapeValues) < all.count {
		values := make([]Value, from, all.count)
		copy(values, ext.shapeValues)
		ext.shapeValues = values
	}
	return unsafe.Pointer(&ext.shapeValues[from:all.count][0]), all
}

// AOTFieldsDone gives obj the shape all of AOTFields, after its values were
// written, but for the last left ones: those of the stores that come after a
// stop. The views of obj are not good any more.
func AOTFieldsDone(obj Value, all *AOTShape, left int) {
	for range left {
		all = all.parent
	}
	ext := instExtOf(obj, Py_TYPE(obj).layout)
	ext.shapeValues = ext.shapeValues[:all.count]
	ext.shape = all
}

// AOTStoreField does the store of the member k of s, as the generated code does
// it with a view, and reports whether it did (AOTStoreMember).
//
//go:noinline
func AOTStoreField(ts *ThreadState, s *AOTSite, k uint8, obj, x Value) bool {
	v := AOTViewHit(ts.AOTViews(), s, obj)
	if v == nil {
		v = AOTFindView(ts, s, obj)
	}
	return v.Store(v.Values(obj), k, x) || AOTStoreMember(ts, s, v, k, obj, x)
}

// aotLearns is how often the runs of stores of a site are looked at for whether
// they add all their attributes.
const aotLearns = 64

// AOTFieldsLearn notes the shape of obj, which has the attributes of the
// members of s now, for the next object that has the shape that obj had before,
// when each store has added one.
//
//go:noinline
func AOTFieldsLearn(ts *ThreadState, s *AOTSite, obj Value) {
	v := &ts.AOTViews()[s.slot]
	c := v.cold
	if c == nil || c.learns == aotLearns {
		return
	}
	c.learns++
	ext, ok := instanceShapeStorage(obj)
	if !ok || ext.shape.count != len(ext.shapeValues) {
		return
	}
	before := ext.shape
	for k := len(s.Members) - 1; k >= 0; k-- {
		if before.parent == nil || c.names[k] == nil || !shapeKeyEq(before.key, c.names[k]) {
			return
		}
		before = before.parent
	}
	version := uint64(Py_TYPE(obj).TpVersionTag)
	for i := range c.more {
		if i > 0 {
			v = &c.others[i-1]
		}
		if v.version == version && v.shape == unsafe.Pointer(before) {
			c.more[i].all = ext.shape
		}
	}
}

// aotObject is an instance of a class whose solid base is object, with the
// room for its attributes: A is an array of Values.
type aotObject[A any] struct {
	extended[Object]
	values A
}

// aotNewObject returns a new instance of t, whose attributes have the root
// shape, as PyType_GenericAlloc makes it, with the room for values of A.
func aotNewObject[A any](t *TypeObject, root *instanceShape) Value {
	o := new(aotObject[A])
	o.base.ObType = t
	o.ext.shape = root
	o.ext.shapeValues = unsafe.Slice((*Value)(unsafe.Pointer(&o.values)), unsafe.Sizeof(o.values)/unsafe.Sizeof(Value{}))[:0]
	return Value{O: &o.base}
}

// aotNewObjects are the functions that make an object with room for as many
// attributes as the index, nil for none.
var aotNewObjects = [...]func(t *TypeObject, root *instanceShape) Value{
	nil, aotNewObject[[1]Value], aotNewObject[[2]Value], aotNewObject[[3]Value], aotNewObject[[4]Value], aotNewObject[[5]Value],
	aotNewObject[[6]Value], aotNewObject[[7]Value], aotNewObject[[8]Value], aotNewObject[[9]Value], aotNewObject[[10]Value],
	aotNewObject[[11]Value], aotNewObject[[12]Value],
}

// aotNewObjectOf returns the function that makes the instances of t with room
// for n attributes in one piece, or nil when they are of another form.
func aotNewObjectOf(t *TypeObject, n int) func(t *TypeObject, root *instanceShape) Value {
	if n >= len(aotNewObjects) || t.TpFinalize != nil || t.layout.newObject == nil || t.layout.nslots != 0 ||
		t.layout.goType != PyBaseObject_Type.layout.extended.goType || !layoutHasManagedExtDict(t.layout) {
		return nil
	}
	return aotNewObjects[n]
}
