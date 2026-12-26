// Instance attribute shapes (DESIGN.md, Values and objects): hidden-class
// storage for the __dict__ entries of instances of Python classes. A shape
// is immutable once published: it is the chain of attribute names added to
// reach it, and its transitions are the shapes that add one more name. An
// instance holds the values in slot order. Asking for __dict__ as a mapping
// materializes an ordinary dict and ends shape storage for that instance;
// so does deletion, but for the attribute added last (shapeDeleteLast), which
// keeps the semantics of dict order without a deletion-transition machinery.
//
// orochi: this is the functional counterpart of CPython's inline
// values and key-sharing dictionaries, not a translation of their memory
// layout (CPython's managed dict can materialize in place; orochi's values
// live next to the instance extension).

package vm

import "unsafe"

// instanceShape is the layout of the shape-stored attributes of an
// instance: the attributes of its parent chain, then key at index.
// instances of one type that add the same attributes in the same order
// share the same shape.
type instanceShape struct {
	parent *instanceShape
	key    *StrObject
	index  int
	count  int

	// transitions are the shapes that add one attribute. The common keys
	// are interned attribute names, so comparing their pointers suffices
	// for sharing; an equal uninterned key simply makes another transition,
	// which is correct though less shared.
	transitions []shapeTransition

	// made is the number of the shapes under a root shape.
	made int

	// room is, in a root shape, how many attributes the instances of the type
	// get room for with their first one: the most that an instance had to grow
	// for (appendShapeValue), 0 before that.
	room int
}

// SHARED_KEYS_MAX_SIZE is the most attributes shape storage holds for an
// instance: CPython's limit on the keys of a key-sharing dictionary
// (dictobject.c). The next new attribute gives the instance a real dict, as
// CPython's store_instance_attr_lock_held does when the shared keys are
// full, so an instance with many attributes finds them by hash, not through
// a long shape chain.
const SHARED_KEYS_MAX_SIZE = 30

// maxShapeTransitions and maxTypeShapes are the most shapes that add one
// attribute to a shape, and the most shapes of a type. The shapes live as long
// as their type, so a program that sets attributes with names from its data
// (`setattr(obj, name, value)`), or in ever different orders, would make them
// without end and look for each among all others. Past these limits an instance
// gets a real dict, as with too many attributes.
const (
	maxShapeTransitions = 64
	maxTypeShapes       = 4096
)

// shapeKeyEq reports whether the shape key k is the attribute name key. It
// compares the hashes first when both are known, as a dict's probe does: a
// str's cached hash is always the hash of its data.
func shapeKeyEq(k, key *StrObject) bool {
	if k == key {
		return true
	}
	if k.hash != -1 && key.hash != -1 && k.hash != key.hash {
		return false
	}
	return unicode_eq(k, key)
}

// attrNameActs reports whether name is of a subclass of str with a __hash__ or
// __eq__ of its own. A dict decides by them which attribute has that name, so
// an instance has no shape storage where such a name is looked up or set.
func attrNameActs(name *StrObject) bool {
	t := name.ObType
	return t != &PyUnicode_Type &&
		(!isFunc(t.TpHash, PyUnicode_Type.TpHash) || !isFunc(t.TpRichcompare, PyUnicode_Type.TpRichcompare))
}

// shapeTransition is one addition edge of a shape.
type shapeTransition struct {
	key  *StrObject
	next *instanceShape
}

// rootShapeOfType returns the empty attribute shape of instances of t.
func rootShapeOfType(t *TypeObject) *instanceShape {
	if t.shapeRoot == nil {
		t.shapeRoot = &instanceShape{index: -1}
	}
	return t.shapeRoot
}

// layoutHasManagedExtDict reports whether l's __dict__ pointer is the one
// in the instance extension. Shape storage is limited to those layouts:
// translated built-in types with a dict field of their own (BytesIO, for
// example) read and write that field directly, so their subclasses keep a
// real dict there.
func layoutHasManagedExtDict(l *layout) bool {
	return l != nil && l.extOffset != 0 &&
		l.dictOffset == l.extOffset+unsafe.Offsetof(instExt{}.dict)
}

// instanceShapeStorage returns the instance extension of obj when its
// attributes are in shape storage.
func instanceShapeStorage(obj Value) (*instExt, bool) {
	l := Py_TYPE(obj).layout
	if !layoutHasManagedExtDict(l) {
		return nil, false
	}
	ext := instExtOf(obj, l)
	if ext.shape == nil {
		return nil, false
	}
	return ext, true
}

// shapeLookupSlot returns the shape-stored attribute key of the instance
// whose extension is ext, with its slot index.
func shapeLookupSlot(ext *instExt, key *StrObject) (Value, int, bool) {
	for s := ext.shape; s != nil && s.parent != nil; s = s.parent {
		if shapeKeyEq(s.key, key) {
			if s.index < len(ext.shapeValues) {
				return ext.shapeValues[s.index], s.index, true
			}
			return NULL, -1, false
		}
	}
	return NULL, -1, false
}

// shapeLookup returns the shape-stored attribute key of the instance whose
// extension is ext.
func shapeLookup(ext *instExt, key *StrObject) (Value, bool) {
	value, _, found := shapeLookupSlot(ext, key)
	return value, found
}

// shapeStore stores the attribute key of obj in shape storage. It returns
// false when obj is not in shape storage, or when key would be the
// instance's attribute past SHARED_KEYS_MAX_SIZE or need a shape past the
// limits of its type; deletion (value NULL) is
// left to shapeDeleteLast and the dict path after materialization.
func shapeStore(ts *ThreadState, obj Value, key *StrObject, value Value) bool {
	if value.IsNULL() {
		return false
	}
	ext, ok := instanceShapeStorage(obj)
	if !ok {
		return false
	}
	for s := ext.shape; s != nil && s.parent != nil; s = s.parent {
		if shapeKeyEq(s.key, key) {
			if s.index < len(ext.shapeValues) {
				ext.shapeValues[s.index] = value
			}
			return true
		}
	}

	// Attribute names are interned in the common case. Interning here keeps
	// one transition per name rather than one per equal string object; the
	// lookup above still accepts equal uninterned keys.
	if key.interned == SSTATE_NOT_INTERNED && key.ObType == &PyUnicode_Type {
		key = PyUnicode_InternMortal(ts, key)
	}
	from := ext.shape
	if from.count >= SHARED_KEYS_MAX_SIZE {
		return false
	}
	var next *instanceShape
	for i := range from.transitions {
		if from.transitions[i].key == key {
			next = from.transitions[i].next
			break
		}
	}
	if next == nil {
		root := from
		for root.parent != nil {
			root = root.parent
		}
		if len(from.transitions) >= maxShapeTransitions || root.made >= maxTypeShapes {
			return false
		}
		root.made++
		next = &instanceShape{
			parent: from,
			key:    key,
			index:  from.count,
			count:  from.count + 1,
		}
		from.transitions = append(from.transitions, shapeTransition{key: key, next: next})
	}
	appendShapeValue(ext, next, value)
	return true
}

// shapeDeleteLast deletes the attribute key of obj from shape storage when it
// is the one added last: obj then has the shape from before. It returns false,
// with nothing changed, when it is another one or obj has none of that name.
func shapeDeleteLast(obj Value, key *StrObject) bool {
	ext, ok := instanceShapeStorage(obj)
	if !ok {
		return false
	}
	s := ext.shape
	if s.parent == nil || s.index != len(ext.shapeValues)-1 || !shapeKeyEq(s.key, key) {
		return false
	}
	ext.shapeValues[s.index] = NULL
	ext.shapeValues = ext.shapeValues[:s.index]
	ext.shape = s.parent
	return true
}

// minShapeRoom is the least room for attributes that the first one of an
// instance makes.
const minShapeRoom = 4

// appendShapeValue stores value as the attribute that the shape next adds to
// ext.shape, and gives the instance the shape next.
func appendShapeValue(ext *instExt, next *instanceShape, value Value) {
	n := len(ext.shapeValues)
	if n != next.index || n == cap(ext.shapeValues) {
		if n == 0 && next.index == 0 && ext.shape.room <= minShapeRoom {
			// The first attribute of most instances: ext.shape is the root.
			values := new([minShapeRoom]Value)
			values[0] = value
			ext.shapeValues = values[:1]
			ext.shape = next
			return
		}
		growShapeValues(ext, next.index)
	}
	ext.shapeValues = append(ext.shapeValues[:next.index], value)
	ext.shape = next
}

// growShapeValues makes room in ext for the attribute at index, and gives
// those before it a place, NULL when they have none.
//
// Most instances have a few attributes, and the first ones get their room at
// once. An instance that needs more leaves the number with the root shape of
// its type, and the next instances begin with as much room: a constructor that
// sets a dozen attributes allocates once and not three times, as CPython sizes
// the inline values of an object by the shared keys of its class.
func growShapeValues(ext *instExt, index int) {
	if index >= cap(ext.shapeValues) {
		root := ext.shape
		for root.parent != nil {
			root = root.parent
		}
		var room int
		if cap(ext.shapeValues) == 0 {
			room = max(minShapeRoom, root.room, index+1)
		} else {
			root.room = max(root.room, index+1)
			room = max(2*cap(ext.shapeValues), index+1)
		}
		ext.shapeValues = append(make([]Value, 0, min(room, SHARED_KEYS_MAX_SIZE)), ext.shapeValues...)
	}
	for len(ext.shapeValues) < index {
		ext.shapeValues = append(ext.shapeValues, NULL)
	}
}

// dropShapeStorage ends shape storage for obj, releasing its values.
func dropShapeStorage(obj Value) {
	l := Py_TYPE(obj).layout
	if l == nil || l.extOffset == 0 {
		return
	}
	ext := instExtOf(obj, l)
	ext.shape = nil
	ext.shapeValues = nil
}

// materializeInstanceDict returns the real dict at dictptr, making it from
// the shape storage of obj first when there is one. Shape storage ends when
// the dict exists: every mutation of the mapping is then visible through
// the ordinary dict, as CPython's materialized managed dict is.
func materializeInstanceDict(ts *ThreadState, obj Value, dictptr **DictObject) *DictObject {
	if dictptr == nil {
		return nil
	}
	if d := *dictptr; d != nil {
		return d
	}
	var d *DictObject
	if ext, ok := instanceShapeStorage(obj); ok {
		var names [SHARED_KEYS_MAX_SIZE]Value
		keys := names[:ext.shape.count]
		for s := ext.shape; s != nil && s.parent != nil; s = s.parent {
			keys[s.index] = s.key.value()
		}
		keys = keys[:min(len(keys), len(ext.shapeValues))]
		if d = dictFromStrs(keys, ext.shapeValues, 1, len(keys)); d == nil {
			d = newDict()
			for i, key := range keys {
				if PyDict_SetItem(ts, d.value(), key, ext.shapeValues[i]) < 0 {
					return nil
				}
			}
		}
		dropShapeStorage(obj)
	} else {
		d = newDict()
	}
	*dictptr = d
	return d
}
