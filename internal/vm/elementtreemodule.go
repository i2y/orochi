// Translates Modules/_elementtree.c of CPython 3.15.3 with
// Modules/clinic/_elementtree.c.h: the built-in module _elementtree, the
// accelerator of xml.etree.ElementTree (the Element type with its sequence
// and mapping behaviour, its iterators, SubElement, TreeBuilder and
// XMLParser, which drives expat through the capsule pyexpat.expat_CAPI),
// over pyexpat's dispatch table.
//
// orochi: how this differs from CPython:
//   - The types (Element, TreeBuilder, XMLParser and the element iterator)
//     are static types (registerStaticType), shared by all interpreters, with
//     CPython's names, slots, flags, sizes and docstrings; see
//     zlibmodule.go's header for what static types mean here. CPython makes
//     them heap types of the module with PyType_FromModuleAndSpec. So
//     Element_Type and the others are fixed, and Element_Check,
//     Element_CheckExact and TreeBuilder_CheckExact take no module state,
//     where C reaches it through get_elementtree_state_by_type and friends
//     only to find the type.
//   - The module state (elementtreestate) is one per interpreter, made
//     when it is first needed (elementtree_get_state), with ParseError,
//     the interned strings and the modules that module_exec imports in C.
//     See zlibmodule.go's header. A TreeBuilder and an XMLParser
//     keep the state of the interpreter that made them, as C keeps it for
//     gh-111784, and they do not keep a reference to the module.
//   - A second exec of the module in an interpreter (after a removal from
//     sys.modules, as test.support.import_helper.import_fresh_module does)
//     makes no state of its own, as C does with a new module object: the
//     interpreter's state keeps what it linked when it was made (copy.deepcopy,
//     xml.etree.ElementPath and pyexpat's table), which the types of every
//     module object, being the same, use.
//   - The tagged pointers of ElementObject (the join flag in the lowest bit
//     of text and tail) are a valueRef and a bool, textJoin and tailJoin;
//     JOIN_GET, JOIN_OBJ, JOIN_SET and _set_joined_ptr work on the pairs.
//   - Without reference counts, _PyObject_IsUniquelyReferenced is always
//     false: deepcopy() takes no fast path for an object that nothing else
//     refers to (the dict or Element it would copy directly is copied by
//     copy.deepcopy, which gives the same result and fills the memo), and
//     treebuilder_handle_data does not append to a bytes object in place
//     (the branch C marks as unused in Python 3).
//   - The allocation of children (PyMem_Malloc, PyMem_Realloc) is make of
//     a []Value; ElementObjectExtra.children is that slice (its length is
//     allocated) or _children[:]; a request that makes C's allocation fail
//     raises MemoryError. The stack of an element iterator is a slice.
//   - XMLParserObject.names, the dict from the raw bytes of a name to its
//     str, is a map[string]Value: nothing sees it but makeuniversal.
//   - The handlers that XMLParser gives expat are Go functions with the
//     object as userData, as pyexpatmodule.go's are; as there, they use the
//     thread state that has the GIL (gilHolder). The unknown encoding
//     handler of pyexpat takes that thread state as its data.
//     ParserCreate_MM has no memory suite (ExpatMemoryHandler has no
//     counterpart: Go's allocation is expat's here).
//   - Left out: the deallocators and the clear and traverse functions of
//     the types and of the module (Go's collector does what they do),
//     Py_tp_alloc (PyType_GenericAlloc is what the types use), and the
//     assertions of C.

package vm

import (
	"math"
	"strings"
	"unsafe"

	"github.com/i2y/orochi/internal/expat"
)

/* -------------------------------------------------------------------- */
/* configuration */

/*
An element can hold this many children without extra memory

	allocations.
*/
const STATIC_CHILDREN = 4

/* For best performance, chose a value so that 80-90% of all nodes
   have no more than the given number of children.  Set this to zero
   to minimize the size of the element structure itself (this only
   helps if you have lots of leaf nodes with attributes). */

// sizeofElementObjectExtra is sizeof(ElementObjectExtra) and
// sizeofElementObject sizeof(ElementObject) of C on a 64-bit platform.
const (
	sizeofElementObjectExtra = 8 + 8 + 8 + 8 + STATIC_CHILDREN*8
	sizeofElementObject      = 16 + 5*8
)

/* Per-module state; PEP 3121 */
type elementtreestate struct {
	parseerror_obj  Value
	deepcopy_obj    Value
	elementpath_obj Value
	comment_factory Value
	pi_factory      Value
	/* Interned strings */
	str_text     Value
	str_tail     Value
	str_append   Value
	str_find     Value
	str_findtext Value
	str_findall  Value
	str_iterfind Value
	str_doctype  Value
	/* Types defined by this extension */
	Element_Type     *TypeObject
	ElementIter_Type *TypeObject
	TreeBuilder_Type *TypeObject
	XMLParser_Type   *TypeObject

	expat_capsule Value
	expat_capi    *pyexpatCAPI
}

// elementtreeStates holds the state of each interpreter's _elementtree
// module (orochi: see the header).
var elementtreeStates = NewInterpSlot[elementtreestate]()

// elementtree_get_state returns the state of the _elementtree module of the
// interpreter of ts, making it the first time (see the header). It stands
// for get_elementtree_state, get_elementtree_state_by_cls and
// get_elementtree_state_by_type.
func elementtree_get_state(ts *ThreadState) *elementtreestate {
	if st := elementtreeStates.Get(ts); st != nil {
		return st
	}
	st := &elementtreestate{
		Element_Type:     &ElementType,
		ElementIter_Type: &ElementIterType,
		TreeBuilder_Type: &TreeBuilderType,
		XMLParser_Type:   &XMLParserType,
	}
	st.str_append = PyUnicode_InternFromString(ts, "append").value()
	st.str_find = PyUnicode_InternFromString(ts, "find").value()
	st.str_findall = PyUnicode_InternFromString(ts, "findall").value()
	st.str_findtext = PyUnicode_InternFromString(ts, "findtext").value()
	st.str_iterfind = PyUnicode_InternFromString(ts, "iterfind").value()
	st.str_tail = PyUnicode_InternFromString(ts, "tail").value()
	st.str_text = PyUnicode_InternFromString(ts, "text").value()
	st.str_doctype = PyUnicode_InternFromString(ts, "doctype").value()
	st.parseerror_obj = PyErr_NewException(ts,
		"xml.etree.ElementTree.ParseError", typeValue(PyExc_SyntaxError), nil)
	if st.parseerror_obj.IsNULL() {
		// orochi: C makes the state when the module is imported; here a method
		// of a static type can be the first to need it. The caller fails with
		// the exception that making the class raised, and the next one tries
		// again.
		return nil
	}
	// orochi: the modules that the state refers to are those of the first
	// need in the interpreter; see the header.
	if module_exec_link(ts, st) < 0 {
		return nil
	}

	if prev := elementtreeStates.Get(ts); prev != nil {
		// Another thread made the state first.
		return prev
	}
	elementtreeStates.Set(ts, st)
	return st
}

/* helpers */

func list_join(ts *ThreadState, list Value) Value {
	/* join list elements */
	joiner := unicode_empty.value() // Py_GetConstant(Py_CONSTANT_EMPTY_STR)
	return PyUnicode_Join(ts, joiner, list)
}

/* Is the given object an empty dictionary?
 */
func is_empty_dict(obj Value) bool {
	return PyDict_CheckExact(obj) && PyDict_GET_SIZE(asDict(obj)) == 0
}

/* -------------------------------------------------------------------- */
/* the Element type */

type ElementObjectExtra struct {

	/* attributes (a dictionary object), or NULL if no attributes */
	attrib Value

	/* child elements */
	length    int /* actual number of items */
	allocated int /* allocated items */

	/* this either is _children[:] or a make'd slice (orochi: its length is
	   allocated) */
	children []Value

	_children [STATIC_CHILDREN]Value
}

type ElementObject struct {
	Object

	/* element tag (a string). */
	tag valueRef

	/* text before first child.  note that this is a tagged pointer in C;
	   here the join flag is textJoin (see the header).  the join flag is
	   used to distinguish lists created by the tree builder from lists
	   assigned to the attribute by application code; the former should be
	   joined before being returned to the user, the latter should be left
	   intact. */
	text valueRef

	/* text after this element, in parent.  note that this is a tagged
	   pointer in C; the join flag is tailJoin. */
	tail valueRef

	textJoin, tailJoin bool

	extra *ElementObjectExtra

	weakreflist *weakrefList /* For tp_weaklistoffset */
}

func _Element_CAST(op Value) *ElementObject { return cast[ElementObject](op.O) }

// value returns the Value that refers to the element.
func (e *ElementObject) value() Value { return valueOf(e) }

func Element_CheckExact(op Value) bool { return Py_IS_TYPE(op, &ElementType) }
func Element_Check(op Value) bool      { return PyObject_TypeCheck(op, &ElementType) }

/* -------------------------------------------------------------------- */
/* Element constructors and destructor */

func create_extra(ts *ThreadState, self *ElementObject, attrib Value) int {
	extra := &ElementObjectExtra{}
	self.extra = extra

	extra.attrib = attrib // Py_XNewRef(attrib)

	extra.length = 0
	extra.allocated = STATIC_CHILDREN
	extra.children = extra._children[:]

	return 0
}

// clear_extra drops the extra section of self. orochi: dealloc_extra is
// left out with the deallocators (see the header).
func clear_extra(self *ElementObject) {
	if self.extra == nil {
		return
	}

	/* Avoid DECREFs calling into this code again (cycles, etc.)
	 */
	self.extra = nil
}

/* Convenience internal function to create new Element objects with the given
 * tag and attributes.
 */
func create_new_element(ts *ThreadState, tag Value, attrib Value) Value {
	op := PyType_GenericAlloc(ts, &ElementType, 0) // PyObject_GC_New
	if op.IsNULL() {
		return NULL
	}
	self := _Element_CAST(op)
	self.extra = nil
	self.tag = valueRefOf(tag)
	self.text = valueRefOf(Py_None)
	self.textJoin = false
	self.tail = valueRefOf(Py_None)
	self.tailJoin = false
	self.weakreflist = nil

	if !attrib.IsNULL() && !is_empty_dict(attrib) {
		if create_extra(ts, self, attrib) < 0 {
			return NULL
		}
	}

	return op
}

func element_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if !op.IsNULL() {
		e := _Element_CAST(op)
		e.tag = valueRefOf(Py_None)
		e.text = valueRefOf(Py_None)
		e.textJoin = false
		e.tail = valueRefOf(Py_None)
		e.tailJoin = false
		e.extra = nil
		e.weakreflist = nil
	}
	return op
}

/* Helper function for extracting the attrib dictionary from a keywords dict.
 * This is required by some constructors/functions in this module that can
 * either accept attrib as a keyword argument or all attributes splashed
 * directly into *kwds.
 *
 * Return a dictionary with the content of kwds merged into the content of
 * attrib. If there is no attrib keyword, return a copy of kwds.
 */
func get_attrib_from_keywords(ts *ThreadState, kwds *DictObject) Value {
	var attrib Value
	if PyDict_PopString(ts, valueOf(kwds), "attrib", &attrib) < 0 {
		return NULL
	}

	if !attrib.IsNULL() {
		/* If attrib was found in kwds, copy its value and remove it from
		 * kwds
		 */
		if !PyAnyDict_Check(attrib) {
			PyErr_Format(ts, PyExc_TypeError,
				"attrib must be dict or frozendict, not %T",
				attrib)
			return NULL
		}
		attrib = _PyDict_CopyAsDict(ts, attrib)
	} else {
		attrib = PyDict_New()
	}

	if !attrib.IsNULL() && PyDict_Update(ts, attrib, valueOf(kwds)) < 0 {
		return NULL
	}
	return attrib
}

/*[clinic input]
module _elementtree
class _elementtree.Element "ElementObject *" "clinic_state()->Element_Type"
class _elementtree.TreeBuilder "TreeBuilderObject *" "clinic_state()->TreeBuilder_Type"
class _elementtree.XMLParser "XMLParserObject *" "clinic_state()->XMLParser_Type"
[clinic start generated code]*/

// elementVectorcall is Element(tag) and Element(tag, attrib) without a tuple of
// the arguments. orochi: C has no vectorcall here.
func elementVectorcall(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	if kwnames != nil || typ.O != &ElementType.Object || len(args) != 1 && (len(args) != 2 || !PyAnyDict_Check(args[1])) {
		return callTupleDict(ts, type_call, typ, args, kwnames)
	}
	attrib := NULL
	if len(args) == 2 {
		if attrib = _PyDict_CopyAsDict(ts, args[1]); attrib.IsNULL() {
			return NULL
		}
	}
	return create_new_element(ts, args[0], attrib)
}

func element_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	var tag Value
	attrib := NULL

	if !PyArg_ParseTuple(ts, args, "O|O:Element", &tag, &attrib) {
		return -1
	}
	if !attrib.IsNULL() && !PyAnyDict_Check(attrib) {
		PyErr_Format(ts, PyExc_TypeError,
			"Element() argument 2 must be dict or frozendict, not %T",
			attrib)
		return -1
	}

	if !attrib.IsNULL() {
		/* attrib passed as positional arg */
		attrib = _PyDict_CopyAsDict(ts, attrib)
		if attrib.IsNULL() {
			return -1
		}
		if kwds != nil {
			if PyDict_Update(ts, attrib, valueOf(kwds)) < 0 {
				return -1
			}
		}
	} else if kwds != nil {
		/* have keywords args */
		attrib = get_attrib_from_keywords(ts, kwds)
		if attrib.IsNULL() {
			return -1
		}
	}

	self_elem := _Element_CAST(self)

	if !attrib.IsNULL() && !is_empty_dict(attrib) {
		if create_extra(ts, self_elem, attrib) < 0 {
			return -1
		}
	}

	/* Replace the objects already pointed to by tag, text and tail. */
	self_elem.tag = valueRefOf(tag)

	self_elem.text, self_elem.textJoin = valueRefOf(Py_None), false
	self_elem.tail, self_elem.tailJoin = valueRefOf(Py_None), false

	return 0
}

func element_resize(ts *ThreadState, self *ElementObject, extra int) int {
	/* make sure self->children can hold the given number of extra
	   elements.  set an exception and return -1 if allocation failed */

	if self.extra == nil {
		if create_extra(ts, self, NULL) < 0 {
			return -1
		}
	}

	size := self.extra.length + extra /* never overflows */

	if size > self.extra.allocated {
		/* use Python 2.4's list growth strategy */
		grow := 6
		if size < 9 {
			grow = 3
		}
		size = (size >> 3) + grow + size
		/* Coverity CID #182 size_error: Allocating 1 bytes to pointer "children"
		 * which needs at least 4 bytes.
		 * Although it's a false alarm always assume at least one child to
		 * be safe.
		 */
		if size == 0 {
			size = 1
		}
		if size > math.MaxInt/8 || allocTooLarge(size*8) {
			PyErr_NoMemory(ts)
			return -1
		}
		// PyMem_Realloc, or PyMem_Malloc and a copy of the children from
		// the static area: the new slice has the old contents, also those
		// behind length, where __deepcopy__ puts the children that it has
		// made.
		children := make([]Value, size)
		copy(children, self.extra.children)
		self.extra.children = children
		self.extra.allocated = size
	}

	return 0
}

func raise_type_error(ts *ThreadState, element Value) {
	PyErr_Format(ts, PyExc_TypeError,
		"expected an Element, not \"%.200s\"",
		Py_TYPE(element).TpName)
}

func element_add_subelement(ts *ThreadState, self *ElementObject, element Value) int {
	/* add a child element to a parent */
	if !Element_Check(element) {
		raise_type_error(ts, element)
		return -1
	}

	if element_resize(ts, self, 1) < 0 {
		return -1
	}

	self.extra.children[self.extra.length] = element

	self.extra.length++

	return 0
}

func element_get_attrib(self *ElementObject) Value {
	/* return borrowed reference to attrib dictionary */
	/* note: this function assumes that the extra section exists */

	res := self.extra.attrib

	if res.IsNULL() {
		/* create missing dictionary */
		res = PyDict_New()
		self.extra.attrib = res
	}

	return res
}

func element_get_text(ts *ThreadState, self *ElementObject) Value {
	/* return new reference to text attribute */

	res := self.text.value()

	if self.textJoin {
		if PyList_CheckExact(res) {
			tmp := list_join(ts, res)
			if tmp.IsNULL() {
				return NULL
			}
			self.text, self.textJoin = valueRefOf(tmp), false
			res = tmp
		}
	}

	return res
}

func element_get_tail(ts *ThreadState, self *ElementObject) Value {
	/* return new reference to tail attribute */

	res := self.tail.value()

	if self.tailJoin {
		if PyList_CheckExact(res) {
			tmp := list_join(ts, res)
			if tmp.IsNULL() {
				return NULL
			}
			self.tail, self.tailJoin = valueRefOf(tmp), false
			res = tmp
		}
	}

	return res
}

func subelement(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	var parent Value
	var tag Value
	attrib := NULL
	if len(args.ObItem) == 2 && PyObject_TypeCheck(args.ObItem[0], &ElementType) {
		parent, tag = args.ObItem[0], args.ObItem[1]
	} else if !PyArg_ParseTuple(ts, args, "O!O|O!:SubElement",
		&ElementType, &parent, &tag,
		&PyDict_Type, &attrib) {
		return NULL
	}

	if !attrib.IsNULL() {
		/* attrib passed as positional arg */
		attrib = PyDict_Copy(ts, attrib)
		if attrib.IsNULL() {
			return NULL
		}
		if kwds != nil && PyDict_Update(ts, attrib, valueOf(kwds)) < 0 {
			return NULL
		}
	} else if kwds != nil {
		/* have keyword args */
		attrib = get_attrib_from_keywords(ts, kwds)
		if attrib.IsNULL() {
			return NULL
		}
	} else {
		/* no attrib arg, no kwds, so no attribute */
	}

	elem := create_new_element(ts, tag, attrib)
	if elem.IsNULL() {
		return NULL
	}

	if element_add_subelement(ts, _Element_CAST(parent), elem) < 0 {
		return NULL
	}

	return elem
}

/* -------------------------------------------------------------------- */

/*[clinic input]
_elementtree.Element.append

    cls: defining_class
    subelement: object(subclass_of='clinic_state()->Element_Type')
    /

[clinic start generated code]*/

const _elementtree_Element_append__doc__ = "append($self, subelement, /)\n" +
	"--\n" +
	"\n"

var _elementtree_Element_append_parser = _PyArg_Parser{keywords: []string{""}, fname: "append"}

func _elementtree_Element_append(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_elementtree_Element_append_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if !PyObject_TypeCheck(args[0], &ElementType) {
		_PyArg_BadArgument(ts, "append", "argument 1", ElementType.TpName, args[0])
		return NULL
	}
	return _elementtree_Element_append_impl(ts, _Element_CAST(self), cls, args[0])
}

func _elementtree_Element_append_impl(ts *ThreadState, self *ElementObject, cls *TypeObject, subelement Value) Value {
	if element_add_subelement(ts, self, subelement) < 0 {
		return NULL
	}

	return Py_None
}

/*[clinic input]
_elementtree.Element.clear

[clinic start generated code]*/

const _elementtree_Element_clear__doc__ = "clear($self, /)\n" +
	"--\n" +
	"\n"

func _elementtree_Element_clear(ts *ThreadState, self Value) Value {
	return _elementtree_Element_clear_impl(ts, _Element_CAST(self))
}

func _elementtree_Element_clear_impl(ts *ThreadState, self *ElementObject) Value {
	clear_extra(self)

	self.text, self.textJoin = valueRefOf(Py_None), false
	self.tail, self.tailJoin = valueRefOf(Py_None), false

	return Py_None
}

/*[clinic input]
_elementtree.Element.__copy__

    cls: defining_class
    /

[clinic start generated code]*/

const _elementtree_Element___copy____doc__ = "__copy__($self, /)\n" +
	"--\n" +
	"\n"

func _elementtree_Element___copy__(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if len(args) != 0 { // nargs || (kwnames && PyTuple_GET_SIZE(kwnames)): kwnames values are in args
		PyErr_SetString(ts, PyExc_TypeError, "__copy__() takes no arguments")
		return NULL
	}
	return _elementtree_Element___copy___impl(ts, _Element_CAST(self), cls)
}

func _elementtree_Element___copy___impl(ts *ThreadState, self *ElementObject, cls *TypeObject) Value {
	attrib := NULL
	if self.extra != nil {
		attrib = self.extra.attrib
	}
	op := create_new_element(ts, self.tag.value(), attrib)
	if op.IsNULL() {
		return NULL
	}
	element := _Element_CAST(op)

	element.text, element.textJoin = self.text, self.textJoin

	element.tail, element.tailJoin = self.tail, self.tailJoin

	if self.extra != nil {
		if element_resize(ts, element, self.extra.length) < 0 {
			return NULL
		}

		for i := 0; i < self.extra.length; i++ {
			element.extra.children[i] = self.extra.children[i]
		}

		element.extra.length = self.extra.length
	}

	return op
}

/*[clinic input]
_elementtree.Element.__deepcopy__

    memo: object(subclass_of="&PyDict_Type")
    /

[clinic start generated code]*/

const _elementtree_Element___deepcopy____doc__ = "__deepcopy__($self, memo, /)\n" +
	"--\n" +
	"\n"

func _elementtree_Element___deepcopy__(ts *ThreadState, self, arg Value) Value {
	if !PyDict_Check(arg) {
		_PyArg_BadArgument(ts, "__deepcopy__", "argument", "dict", arg)
		return NULL
	}
	return _elementtree_Element___deepcopy___impl(ts, _Element_CAST(self), arg)
}

func _elementtree_Element___deepcopy___impl(ts *ThreadState, self *ElementObject, memo Value) Value {
	var element *ElementObject
	var attrib Value

	if _Py_EnterRecursiveVisit(ts, " in Element.__deepcopy__") != 0 {
		return NULL
	}
	defer _Py_LeaveRecursiveCall(ts)

	st := elementtree_get_state(ts)
	if st == nil {
		return NULL
	}
	// The deepcopy() helper takes care of incrementing the refcount
	// of the object to copy so to avoid use-after-frees.
	tag := deepcopy(ts, st, self.tag.value(), memo)
	if tag.IsNULL() {
		return NULL
	}

	if self.extra != nil && !self.extra.attrib.IsNULL() {
		attrib = deepcopy(ts, st, self.extra.attrib, memo)
		if attrib.IsNULL() {
			return NULL
		}
	} else {
		attrib = NULL
	}

	elementValue := create_new_element(ts, tag, attrib)

	if elementValue.IsNULL() {
		return NULL
	}
	element = _Element_CAST(elementValue)

	text := deepcopy(ts, st, self.text.value(), memo)
	if text.IsNULL() {
		return NULL
	}
	element.text, element.textJoin = valueRefOf(text), self.textJoin

	tail := deepcopy(ts, st, self.tail.value(), memo)
	if tail.IsNULL() {
		return NULL
	}
	element.tail, element.tailJoin = valueRefOf(tail), self.tailJoin

	if self.extra != nil {
		expected_count := self.extra.length
		if element_resize(ts, element, expected_count) < 0 {
			return NULL
		}

		i := 0
		for ; self.extra != nil && i < self.extra.length; i++ {
			child := deepcopy(ts, st, self.extra.children[i], memo)
			if child.IsNULL() || !Element_Check(child) {
				if !child.IsNULL() {
					raise_type_error(ts, child)
				}
				element.extra.length = i
				return NULL
			}
			if self.extra != nil && expected_count != self.extra.length {
				// 'self->extra' got mutated and 'element' may not have
				// sufficient space to hold the next iteration's item.
				expected_count = self.extra.length
				if element_resize(ts, element, expected_count) < 0 {
					element.extra.length = i
					return NULL
				}
			}
			element.extra.children[i] = child
		}

		// The original 'self->extra' may be gone at this point if deepcopy()
		// has side-effects. However, 'i' is the number of copied items that
		// we were able to successfully copy.
		element.extra.length = i
	}

	/* add object to memo dictionary (so deepcopy won't visit it again) */
	id := builtin_id_of(valueOf(self)) // PyLong_FromSsize_t((uintptr_t) self)
	if id.IsNULL() {
		return NULL
	}

	if PyDict_SetItem(ts, memo, id, elementValue) < 0 {
		return NULL
	}

	return elementValue
}

func deepcopy(ts *ThreadState, st *elementtreestate, object Value, memo Value) Value {
	/* do a deep copy of the given object */

	/* Fast paths */
	if Is(object, Py_None) || PyUnicode_CheckExact(object) {
		return object
	}

	// orochi: _PyObject_IsUniquelyReferenced(object) is false here, so the
	// copies of an exact dict and of an exact Element are made by the
	// general case (see the header).

	/* General case */
	if st.deepcopy_obj.IsNULL() {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"deepcopy helper not found")
		return NULL
	}

	return PyObject_Vectorcall(ts, st.deepcopy_obj, []Value{object, memo}, nil)
}

/*[clinic input]
_elementtree.Element.__sizeof__ -> size_t

[clinic start generated code]*/

const _elementtree_Element___sizeof____doc__ = "__sizeof__($self, /)\n" +
	"--\n" +
	"\n"

func _elementtree_Element___sizeof__(ts *ThreadState, self Value) Value {
	return PyLong_FromSize_t(_elementtree_Element___sizeof___impl(ts, _Element_CAST(self)))
}

func _elementtree_Element___sizeof___impl(ts *ThreadState, self *ElementObject) uint {
	result := uint(Py_TYPE(valueOf(self)).TpBasicsize) // _PyObject_SIZE(Py_TYPE(self))
	if self.extra != nil {
		result += sizeofElementObjectExtra
		if &self.extra.children[0] != &self.extra._children[0] {
			result += uint(self.extra.allocated) * 8
		}
	}
	return result
}

/* dict keys for getstate/setstate. */
const (
	PICKLED_TAG      = "tag"
	PICKLED_CHILDREN = "_children"
	PICKLED_ATTRIB   = "attrib"
	PICKLED_TAIL     = "tail"
	PICKLED_TEXT     = "text"
)

/* __getstate__ returns a fabricated instance dict as in the pure-Python
 * Element implementation, for interoperability/interchangeability.  This
 * makes the pure-Python implementation details an API, but (a) there aren't
 * any unnecessary structures there; and (b) it buys compatibility with 3.2
 * pickles.  See issue #16076.
 */
/*[clinic input]
_elementtree.Element.__getstate__

[clinic start generated code]*/

const _elementtree_Element___getstate____doc__ = "__getstate__($self, /)\n" +
	"--\n" +
	"\n"

func _elementtree_Element___getstate__(ts *ThreadState, self Value) Value {
	return _elementtree_Element___getstate___impl(ts, _Element_CAST(self))
}

func _elementtree_Element___getstate___impl(ts *ThreadState, self *ElementObject) Value {
	var attrib Value

	/* Build a list of children. */
	n := 0
	if self.extra != nil {
		n = self.extra.length
	}
	children := PyList_New(n)
	for i := 0; i < len(children.ObItem); i++ {
		children.ObItem[i] = self.extra.children[i]
	}

	if self.extra != nil && !self.extra.attrib.IsNULL() {
		attrib = self.extra.attrib
	} else {
		attrib = PyDict_New()
	}

	// Py_BuildValue("{sOsNsNsOsO}", ...)
	d := PyDict_New()
	for _, kv := range []struct {
		key   string
		value Value
	}{
		{PICKLED_TAG, self.tag.value()},
		{PICKLED_CHILDREN, children.value()},
		{PICKLED_ATTRIB, attrib},
		{PICKLED_TEXT, self.text.value()},
		{PICKLED_TAIL, self.tail.value()},
	} {
		if PyDict_SetItemString(ts, d, kv.key, kv.value) < 0 {
			return NULL
		}
	}
	return d
}

func element_setstate_from_attributes(ts *ThreadState, st *elementtreestate,
	self *ElementObject,
	tag Value,
	attrib Value,
	text Value,
	tail Value,
	children Value) Value {
	var nchildren int
	var oldextra *ElementObjectExtra

	if tag.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "tag may not be NULL")
		return NULL
	}

	self.tag = valueRefOf(tag)

	if !text.IsNULL() {
		self.text, self.textJoin = valueRefOf(text), PyList_CheckExact(text)
	} else {
		self.text, self.textJoin = valueRefOf(Py_None), false
	}

	if !tail.IsNULL() {
		self.tail, self.tailJoin = valueRefOf(tail), PyList_CheckExact(tail)
	} else {
		self.tail, self.tailJoin = valueRefOf(Py_None), false
	}

	/* Handle ATTRIB and CHILDREN. */
	if children.IsNULL() && attrib.IsNULL() {
		return Py_None
	}

	/* Compute 'nchildren'. */
	if !children.IsNULL() {
		if !PyList_Check(children) {
			PyErr_SetString(ts, PyExc_TypeError, "'_children' is not a list")
			return NULL
		}
		nchildren = len(asList(children).ObItem)

		/* (Re-)allocate 'extra'.
		   Avoid DECREFs calling into this code again (cycles, etc.)
		*/
		oldextra = self.extra
		self.extra = nil
		if element_resize(ts, self, nchildren) != 0 {
			clear_extra(self)
			self.extra = oldextra
			return NULL
		}
		if oldextra != nil {
			self.extra.attrib = oldextra.attrib
			oldextra.attrib = NULL
		}

		/* Copy children */
		for i := 0; i < nchildren; i++ {
			child := asList(children).ObItem[i]
			if !Element_Check(child) {
				raise_type_error(ts, child)
				self.extra.length = i
				return NULL
			}
			self.extra.children[i] = child
		}

		self.extra.length = nchildren
	} else {
		if element_resize(ts, self, 0) != 0 {
			return NULL
		}
	}

	/* Stash attrib. */
	self.extra.attrib = attrib

	return Py_None
}

/* __setstate__ for Element instance from the Python implementation.
 * 'state' should be the instance dict.
 */

var element_setstate_kwlist = []string{PICKLED_TAG, PICKLED_ATTRIB, PICKLED_TEXT,
	PICKLED_TAIL, PICKLED_CHILDREN}

func element_setstate_from_Python(ts *ThreadState, st *elementtreestate, self *ElementObject,
	state Value) Value {
	var tag, attrib, text, tail, children Value
	args := PyTuple_New(0)
	if PyArg_ParseTupleAndKeywords(ts, args, asDict(state), "|$OOOOO", element_setstate_kwlist, &tag,
		&attrib, &text, &tail, &children) {
		return element_setstate_from_attributes(ts, st, self, tag, attrib, text,
			tail, children)
	}
	return NULL
}

/*[clinic input]
_elementtree.Element.__setstate__

    cls: defining_class
    state: object
    /

[clinic start generated code]*/

const _elementtree_Element___setstate____doc__ = "__setstate__($self, state, /)\n" +
	"--\n" +
	"\n"

var _elementtree_Element___setstate___parser = _PyArg_Parser{keywords: []string{""}, fname: "__setstate__"}

func _elementtree_Element___setstate__(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_elementtree_Element___setstate___parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	return _elementtree_Element___setstate___impl(ts, _Element_CAST(self), cls, args[0])
}

func _elementtree_Element___setstate___impl(ts *ThreadState, self *ElementObject, cls *TypeObject, state Value) Value {
	if !PyDict_CheckExact(state) {
		PyErr_Format(ts, PyExc_TypeError,
			"Don't know how to unpickle \"%.200R\" as an Element",
			state)
		return NULL
	}
	st := elementtree_get_state(ts)
	if st == nil {
		return NULL
	}
	return element_setstate_from_Python(ts, st, self, state)
}

func pathchar(ch rune) bool {
	return ch == '/' || ch == '*' || ch == '[' || ch == '@' || ch == '.'
}

func checkpath(tag Value) bool {
	check := true

	/* check if a tag contains an xpath character */

	if PyUnicode_Check(tag) {
		s := asStr(tag)
		length := PyUnicode_GET_LENGTH(s)
		if length >= 3 && PyUnicode_READ_CHAR(s, 0) == '{' && (PyUnicode_READ_CHAR(s, 1) == '}' || (PyUnicode_READ_CHAR(s, 1) == '*' &&
			PyUnicode_READ_CHAR(s, 2) == '}')) {
			/* wildcard: '{}tag' or '{*}tag' */
			return true
		}
		for i := 0; i < length; i++ {
			ch := PyUnicode_READ_CHAR(s, i)
			if ch == '{' {
				check = false
			} else if ch == '}' {
				check = true
			} else if check && pathchar(ch) {
				return true
			}
		}
		return false
	}
	if PyBytes_Check(tag) {
		p := PyBytes_AS_STRING(tag)
		length := PyBytes_GET_SIZE(tag)
		if length >= 3 && p[0] == '{' && (p[1] == '}' || (p[1] == '*' && p[2] == '}')) {
			/* wildcard: '{}tag' or '{*}tag' */
			return true
		}
		for i := 0; i < length; i++ {
			if p[i] == '{' {
				check = false
			} else if p[i] == '}' {
				check = true
			} else if check && pathchar(rune(p[i])) {
				return true
			}
		}
		return false
	}

	return true /* unknown type; might be path expression */
}

/*[clinic input]
_elementtree.Element.extend

    cls: defining_class
    elements: object
    /

[clinic start generated code]*/

const _elementtree_Element_extend__doc__ = "extend($self, elements, /)\n" +
	"--\n" +
	"\n"

var _elementtree_Element_extend_parser = _PyArg_Parser{keywords: []string{""}, fname: "extend"}

func _elementtree_Element_extend(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_elementtree_Element_extend_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	return _elementtree_Element_extend_impl(ts, _Element_CAST(self), cls, args[0])
}

func _elementtree_Element_extend_impl(ts *ThreadState, self *ElementObject, cls *TypeObject, elements Value) Value {
	seq := PySequence_Fast(ts, elements, "'elements' must be an iterable")
	if seq.IsNULL() {
		return NULL
	}

	for i := 0; i < len(PySequence_Fast_ITEMS(seq)); i++ {
		element := PySequence_Fast_ITEMS(seq)[i]
		if element_add_subelement(ts, self, element) < 0 {
			return NULL
		}
	}

	return Py_None
}

/*[clinic input]
_elementtree.Element.find

    cls: defining_class
    /
    path: object
    namespaces: object = None

[clinic start generated code]*/

const _elementtree_Element_find__doc__ = "find($self, /, path, namespaces=None)\n" +
	"--\n" +
	"\n"

var _elementtree_Element_find_parser = _PyArg_Parser{keywords: []string{"path", "namespaces"}, fname: "find"}

func _elementtree_Element_find(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var path, namespaces Value
	if !_PyArg_UnpackKeywordsTo(ts, &_elementtree_Element_find_parser, args, nargs, nil, kwnames,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0, &path, &namespaces) {
		return NULL
	}
	if namespaces.IsNULL() {
		namespaces = Py_None
	}
	return _elementtree_Element_find_impl(ts, _Element_CAST(self), cls, path, namespaces)
}

func _elementtree_Element_find_impl(ts *ThreadState, self *ElementObject, cls *TypeObject, path Value, namespaces Value) Value {
	st := elementtree_get_state(ts)
	if st == nil {
		return NULL
	}

	if checkpath(path) || !Is(namespaces, Py_None) {
		return PyObject_CallMethodObjArgs(ts,
			st.elementpath_obj, st.str_find, self.value(), path, namespaces)
	}

	for i := 0; self.extra != nil && i < self.extra.length; i++ {
		item := self.extra.children[i]
		tag := _Element_CAST(item).tag.value()
		rc := PyObject_RichCompareBool(ts, tag, path, Py_EQ)
		if rc > 0 {
			return item
		}
		if rc < 0 {
			return NULL
		}
	}

	return Py_None
}

/*[clinic input]
_elementtree.Element.findtext

    cls: defining_class
    /
    path: object
    default: object = None
    namespaces: object = None

[clinic start generated code]*/

const _elementtree_Element_findtext__doc__ = "findtext($self, /, path, default=None, namespaces=None)\n" +
	"--\n" +
	"\n"

var _elementtree_Element_findtext_parser = _PyArg_Parser{keywords: []string{"path", "default", "namespaces"}, fname: "findtext"}

func _elementtree_Element_findtext(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var path, default_value, namespaces Value
	if !_PyArg_UnpackKeywordsTo(ts, &_elementtree_Element_findtext_parser, args, nargs, nil, kwnames,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0, &path, &default_value, &namespaces) {
		return NULL
	}
	if default_value.IsNULL() {
		default_value = Py_None
	}
	if namespaces.IsNULL() {
		namespaces = Py_None
	}
	return _elementtree_Element_findtext_impl(ts, _Element_CAST(self), cls, path, default_value, namespaces)
}

func _elementtree_Element_findtext_impl(ts *ThreadState, self *ElementObject, cls *TypeObject, path Value, default_value Value, namespaces Value) Value {
	st := elementtree_get_state(ts)
	if st == nil {
		return NULL
	}

	if checkpath(path) || !Is(namespaces, Py_None) {
		return PyObject_CallMethodObjArgs(ts,
			st.elementpath_obj, st.str_findtext,
			self.value(), path, default_value, namespaces)
	}

	for i := 0; self.extra != nil && i < self.extra.length; i++ {
		item := self.extra.children[i]
		tag := _Element_CAST(item).tag.value()
		rc := PyObject_RichCompareBool(ts, tag, path, Py_EQ)
		if rc > 0 {
			text := element_get_text(ts, _Element_CAST(item))
			if Is(text, Py_None) {
				return unicode_empty.value() // Py_GetConstant(Py_CONSTANT_EMPTY_STR)
			}
			return text
		}
		if rc < 0 {
			return NULL
		}
	}

	return default_value
}

/*[clinic input]
_elementtree.Element.findall

    cls: defining_class
    /
    path: object
    namespaces: object = None

[clinic start generated code]*/

const _elementtree_Element_findall__doc__ = "findall($self, /, path, namespaces=None)\n" +
	"--\n" +
	"\n"

var _elementtree_Element_findall_parser = _PyArg_Parser{keywords: []string{"path", "namespaces"}, fname: "findall"}

func _elementtree_Element_findall(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var path, namespaces Value
	if !_PyArg_UnpackKeywordsTo(ts, &_elementtree_Element_findall_parser, args, nargs, nil, kwnames,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0, &path, &namespaces) {
		return NULL
	}
	if namespaces.IsNULL() {
		namespaces = Py_None
	}
	return _elementtree_Element_findall_impl(ts, _Element_CAST(self), cls, path, namespaces)
}

func _elementtree_Element_findall_impl(ts *ThreadState, self *ElementObject, cls *TypeObject, path Value, namespaces Value) Value {
	st := elementtree_get_state(ts)
	if st == nil {
		return NULL
	}

	if checkpath(path) || !Is(namespaces, Py_None) {
		return PyObject_CallMethodObjArgs(ts,
			st.elementpath_obj, st.str_findall, self.value(), path, namespaces)
	}

	out := PyList_New(0).value()

	for i := 0; self.extra != nil && i < self.extra.length; i++ {
		item := self.extra.children[i]
		tag := _Element_CAST(item).tag.value()
		rc := PyObject_RichCompareBool(ts, tag, path, Py_EQ)
		if rc != 0 && (rc < 0 || PyList_Append(ts, out, item) < 0) {
			return NULL
		}
	}

	return out
}

/*[clinic input]
_elementtree.Element.iterfind

    cls: defining_class
    /
    path: object
    namespaces: object = None

[clinic start generated code]*/

const _elementtree_Element_iterfind__doc__ = "iterfind($self, /, path, namespaces=None)\n" +
	"--\n" +
	"\n"

var _elementtree_Element_iterfind_parser = _PyArg_Parser{keywords: []string{"path", "namespaces"}, fname: "iterfind"}

func _elementtree_Element_iterfind(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var path, namespaces Value
	if !_PyArg_UnpackKeywordsTo(ts, &_elementtree_Element_iterfind_parser, args, nargs, nil, kwnames,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0, &path, &namespaces) {
		return NULL
	}
	if namespaces.IsNULL() {
		namespaces = Py_None
	}
	return _elementtree_Element_iterfind_impl(ts, _Element_CAST(self), cls, path, namespaces)
}

func _elementtree_Element_iterfind_impl(ts *ThreadState, self *ElementObject, cls *TypeObject, path Value, namespaces Value) Value {
	tag := path
	st := elementtree_get_state(ts)
	if st == nil {
		return NULL
	}

	return PyObject_CallMethodObjArgs(ts,
		st.elementpath_obj, st.str_iterfind, self.value(), tag, namespaces)
}

/*[clinic input]
_elementtree.Element.get

    key: object
    default: object = None

[clinic start generated code]*/

const _elementtree_Element_get__doc__ = "get($self, /, key, default=None)\n" +
	"--\n" +
	"\n"

var _elementtree_Element_get_parser = _PyArg_Parser{keywords: []string{"key", "default"}, fname: "get"}

func _elementtree_Element_get(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var key, default_value Value
	if !_PyArg_UnpackKeywordsTo(ts, &_elementtree_Element_get_parser, args, nargs, nil, kwnames,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0, &key, &default_value) {
		return NULL
	}
	if default_value.IsNULL() {
		default_value = Py_None
	}
	return _elementtree_Element_get_impl(ts, _Element_CAST(self), key, default_value)
}

func _elementtree_Element_get_impl(ts *ThreadState, self *ElementObject, key Value, default_value Value) Value {
	if self.extra != nil && !self.extra.attrib.IsNULL() {
		attrib := self.extra.attrib
		value := PyDict_GetItemWithError(ts, attrib, key)
		if !value.IsNULL() || PyErr_Occurred(ts) != nil {
			return value
		}
	}

	return default_value
}

/*[clinic input]
_elementtree.Element.iter

    cls: defining_class
    /
    tag: object = None

[clinic start generated code]*/

const _elementtree_Element_iter__doc__ = "iter($self, /, tag=None)\n" +
	"--\n" +
	"\n"

var _elementtree_Element_iter_parser = _PyArg_Parser{keywords: []string{"tag"}, fname: "iter"}

func _elementtree_Element_iter(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var tag Value
	if !_PyArg_UnpackKeywordsTo(ts, &_elementtree_Element_iter_parser, args, nargs, nil, kwnames,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0, &tag) {
		return NULL
	}
	if tag.IsNULL() {
		tag = Py_None
	}
	return _elementtree_Element_iter_impl(ts, _Element_CAST(self), cls, tag)
}

func _elementtree_Element_iter_impl(ts *ThreadState, self *ElementObject, cls *TypeObject, tag Value) Value {
	if PyUnicode_Check(tag) {
		if PyUnicode_GET_LENGTH(asStr(tag)) == 1 && PyUnicode_READ_CHAR(asStr(tag), 0) == '*' {
			tag = Py_None
		}
	} else if PyBytes_Check(tag) {
		if PyBytes_GET_SIZE(tag) == 1 && PyBytes_AS_STRING(tag)[0] == '*' {
			tag = Py_None
		}
	}

	st := elementtree_get_state(ts)
	if st == nil {
		return NULL
	}
	return create_elementiter(ts, st, self, tag, false)
}

/*[clinic input]
_elementtree.Element.itertext

    cls: defining_class
    /

[clinic start generated code]*/

const _elementtree_Element_itertext__doc__ = "itertext($self, /)\n" +
	"--\n" +
	"\n"

func _elementtree_Element_itertext(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if len(args) != 0 { // nargs || (kwnames && PyTuple_GET_SIZE(kwnames)): kwnames values are in args
		PyErr_SetString(ts, PyExc_TypeError, "itertext() takes no arguments")
		return NULL
	}
	return _elementtree_Element_itertext_impl(ts, _Element_CAST(self), cls)
}

func _elementtree_Element_itertext_impl(ts *ThreadState, self *ElementObject, cls *TypeObject) Value {
	st := elementtree_get_state(ts)
	if st == nil {
		return NULL
	}
	return create_elementiter(ts, st, self, Py_None, true)
}

func element_getitem(ts *ThreadState, op Value, index int) Value {
	self := _Element_CAST(op)

	if self.extra == nil || index < 0 || index >= self.extra.length {
		PyErr_SetString(ts, PyExc_IndexError,
			"child index out of range")
		return NULL
	}

	return self.extra.children[index]
}

func element_bool(ts *ThreadState, op Value) int {
	self := _Element_CAST(op)
	if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
		"Testing an element's truth value will always return True "+
			"in future versions.  Use specific 'len(elem)' or "+
			"'elem is not None' test instead.",
		1) < 0 {
		return -1
	}
	if self.extra != nil && self.extra.length != 0 {
		return 1
	}
	return 0
}

/*[clinic input]
_elementtree.Element.insert

    index: Py_ssize_t
    subelement: object(subclass_of='clinic_state()->Element_Type')
    /

[clinic start generated code]*/

const _elementtree_Element_insert__doc__ = "insert($self, index, subelement, /)\n" +
	"--\n" +
	"\n"

func _elementtree_Element_insert(ts *ThreadState, self Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "insert", len(args), 2, 2) {
		return NULL
	}
	ival := -1
	iobj := _PyNumber_Index(ts, args[0])
	if !iobj.IsNULL() {
		ival = PyLong_AsSsize_t(ts, iobj)
	}
	if ival == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	index := ival
	if !PyObject_TypeCheck(args[1], &ElementType) {
		_PyArg_BadArgument(ts, "insert", "argument 2", ElementType.TpName, args[1])
		return NULL
	}
	return _elementtree_Element_insert_impl(ts, _Element_CAST(self), index, args[1])
}

func _elementtree_Element_insert_impl(ts *ThreadState, self *ElementObject, index int, subelement Value) Value {
	if self.extra == nil {
		if create_extra(ts, self, NULL) < 0 {
			return NULL
		}
	}

	if index < 0 {
		index += self.extra.length
		if index < 0 {
			index = 0
		}
	}
	if index > self.extra.length {
		index = self.extra.length
	}

	if element_resize(ts, self, 1) < 0 {
		return NULL
	}

	for i := self.extra.length; i > index; i-- {
		self.extra.children[i] = self.extra.children[i-1]
	}

	self.extra.children[index] = subelement

	self.extra.length++

	return Py_None
}

/*[clinic input]
_elementtree.Element.items

[clinic start generated code]*/

const _elementtree_Element_items__doc__ = "items($self, /)\n" +
	"--\n" +
	"\n"

func _elementtree_Element_items(ts *ThreadState, self Value) Value {
	return _elementtree_Element_items_impl(ts, _Element_CAST(self))
}

func _elementtree_Element_items_impl(ts *ThreadState, self *ElementObject) Value {
	if self.extra == nil || self.extra.attrib.IsNULL() {
		return PyList_New(0).value()
	}

	return PyDict_Items(ts, self.extra.attrib)
}

/*[clinic input]
_elementtree.Element.keys

[clinic start generated code]*/

const _elementtree_Element_keys__doc__ = "keys($self, /)\n" +
	"--\n" +
	"\n"

func _elementtree_Element_keys(ts *ThreadState, self Value) Value {
	return _elementtree_Element_keys_impl(ts, _Element_CAST(self))
}

func _elementtree_Element_keys_impl(ts *ThreadState, self *ElementObject) Value {
	if self.extra == nil || self.extra.attrib.IsNULL() {
		return PyList_New(0).value()
	}

	return PyDict_Keys(ts, self.extra.attrib)
}

func element_length(ts *ThreadState, op Value) int {
	self := _Element_CAST(op)
	if self.extra == nil {
		return 0
	}

	return self.extra.length
}

/*[clinic input]
_elementtree.Element.makeelement

    cls: defining_class
    tag: object
    attrib: object(subclass_of='&PyDict_Type')
    /

[clinic start generated code]*/

const _elementtree_Element_makeelement__doc__ = "makeelement($self, tag, attrib, /)\n" +
	"--\n" +
	"\n"

var _elementtree_Element_makeelement_parser = _PyArg_Parser{keywords: []string{"", ""}, fname: "makeelement"}

func _elementtree_Element_makeelement(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_elementtree_Element_makeelement_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if !PyDict_Check(args[1]) {
		_PyArg_BadArgument(ts, "makeelement", "argument 2", "dict", args[1])
		return NULL
	}
	return _elementtree_Element_makeelement_impl(ts, _Element_CAST(self), cls, args[0], args[1])
}

func _elementtree_Element_makeelement_impl(ts *ThreadState, self *ElementObject, cls *TypeObject, tag Value, attrib Value) Value {
	attrib = PyDict_Copy(ts, attrib)
	if attrib.IsNULL() {
		return NULL
	}

	return create_new_element(ts, tag, attrib)
}

/*[clinic input]
_elementtree.Element.remove

    subelement: object(subclass_of='clinic_state()->Element_Type')
    /

[clinic start generated code]*/

const _elementtree_Element_remove__doc__ = "remove($self, subelement, /)\n" +
	"--\n" +
	"\n"

func _elementtree_Element_remove(ts *ThreadState, self, arg Value) Value {
	if !PyObject_TypeCheck(arg, &ElementType) {
		_PyArg_BadArgument(ts, "remove", "argument", ElementType.TpName, arg)
		return NULL
	}
	return _elementtree_Element_remove_impl(ts, _Element_CAST(self), arg)
}

func _elementtree_Element_remove_impl(ts *ThreadState, self *ElementObject, subelement Value) Value {
	var i int
	// When iterating over the list of children, we need to check that the
	// list is not cleared (self->extra != NULL) and that we are still within
	// the correct bounds (i < self->extra->length).
	//
	// We deliberately avoid protecting against children lists that grow
	// faster than the index since list objects do not protect against it.
	rc := 0
	for i = 0; self.extra != nil && i < self.extra.length; i++ {
		if Is(self.extra.children[i], subelement) {
			rc = 1
			break
		}
		child := self.extra.children[i]
		rc = PyObject_RichCompareBool(ts, child, subelement, Py_EQ)
		if rc < 0 {
			return NULL
		} else if rc > 0 {
			break
		}
	}

	if rc == 0 {
		PyErr_Format(ts, PyExc_ValueError, "%R not in %R", subelement, self.value())
		return NULL
	}

	// An extra check must be done if the mutation occurs at the very last
	// step and removes or clears the 'extra' list (the condition on the
	// length would not be satisfied any more).
	if self.extra == nil || i >= self.extra.length {
		return Py_None
	}

	self.extra.length--
	for ; i < self.extra.length; i++ {
		self.extra.children[i] = self.extra.children[i+1]
	}
	self.extra.children[self.extra.length] = NULL // orochi: C's slot keeps a stale pointer

	return Py_None
}

func element_repr(ts *ThreadState, op Value) Value {
	self := _Element_CAST(op)
	if self.tag.isNULL() {
		return PyUnicode_FromFormat(ts, "<Element at %p>", op)
	}

	status := Py_ReprEnter(ts, op)
	if status == 0 {
		res := PyUnicode_FromFormat(ts, "<Element %R at %p>", self.tag.value(), op)
		Py_ReprLeave(ts, op)
		return res
	}
	if status > 0 {
		PyErr_Format(ts, PyExc_RuntimeError,
			"reentrant call inside %s.__repr__",
			Py_TYPE(op).TpName)
	}
	return NULL
}

/*[clinic input]
_elementtree.Element.set

    key: object
    value: object
    /

[clinic start generated code]*/

const _elementtree_Element_set__doc__ = "set($self, key, value, /)\n" +
	"--\n" +
	"\n"

func _elementtree_Element_set(ts *ThreadState, self Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "set", len(args), 2, 2) {
		return NULL
	}
	return _elementtree_Element_set_impl(ts, _Element_CAST(self), args[0], args[1])
}

func _elementtree_Element_set_impl(ts *ThreadState, self *ElementObject, key Value, value Value) Value {
	if self.extra == nil {
		if create_extra(ts, self, NULL) < 0 {
			return NULL
		}
	}

	attrib := element_get_attrib(self)
	if attrib.IsNULL() {
		return NULL
	}

	if PyDict_SetItem(ts, attrib, key, value) < 0 {
		return NULL
	}

	return Py_None
}

func element_setitem(ts *ThreadState, op Value, index int, item Value) int {
	self := _Element_CAST(op)

	if self.extra == nil || index < 0 || index >= self.extra.length {
		PyErr_SetString(ts, PyExc_IndexError,
			"child assignment index out of range")
		return -1
	}

	if !item.IsNULL() {
		if !Element_Check(item) {
			raise_type_error(ts, item)
			return -1
		}
		self.extra.children[index] = item
	} else {
		self.extra.length--
		for i := index; i < self.extra.length; i++ {
			self.extra.children[i] = self.extra.children[i+1]
		}
		self.extra.children[self.extra.length] = NULL // orochi: C's slot keeps a stale pointer
	}

	return 0
}

func element_subscr(ts *ThreadState, op Value, item Value) Value {
	self := _Element_CAST(op)

	if PyIndex_Check(item) {
		i := PyNumber_AsSsize_t(ts, item, PyExc_IndexError)

		if i == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if i < 0 && self.extra != nil {
			i += self.extra.length
		}
		return element_getitem(ts, op, i)
	} else if PySlice_Check(item) {
		// Note: 'slicelen' is computed once we are sure that 'self->extra'
		// cannot be mutated by user-defined code.
		// See https://github.com/python/cpython/issues/143200.
		var start, stop, step int

		if PySlice_Unpack(ts, item, &start, &stop, &step) < 0 {
			return NULL
		}

		if self.extra == nil {
			return PyList_New(0).value()
		}
		slicelen := PySlice_AdjustIndices(self.extra.length, &start, &stop,
			step)

		if slicelen <= 0 {
			return PyList_New(0).value()
		}
		list := PyList_New(slicelen)

		cur := start
		for i := 0; i < slicelen; i++ {
			list.ObItem[i] = self.extra.children[cur]
			cur += step
		}

		return list.value()
	}
	PyErr_SetString(ts, PyExc_TypeError,
		"element indices must be integers")
	return NULL
}

func element_ass_subscr(ts *ThreadState, op Value, item Value, value Value) int {
	self := _Element_CAST(op)

	if PyIndex_Check(item) {
		i := PyNumber_AsSsize_t(ts, item, PyExc_IndexError)

		if i == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		if i < 0 && self.extra != nil {
			i += self.extra.length
		}
		return element_setitem(ts, op, i, value)
	} else if PySlice_Check(item) {
		// Note: 'slicelen' is computed once we are sure that 'self->extra'
		// cannot be mutated by user-defined code.
		// See https://github.com/python/cpython/issues/143200.
		var start, stop, step, slicelen, newlen, i int
		var cur uint // C's size_t: the step can be sys.maxsize

		var recycle *ListObject

		if PySlice_Unpack(ts, item, &start, &stop, &step) < 0 {
			return -1
		}

		if value.IsNULL() {
			/* Delete slice */
			if self.extra == nil {
				return 0
			}
			slicelen = PySlice_AdjustIndices(self.extra.length, &start, &stop,
				step)
			if slicelen <= 0 {
				return 0
			}

			/* Since we're deleting, the direction of the range doesn't matter,
			 * so for simplicity make it always ascending.
			 */
			if step < 0 {
				stop = start + 1
				start = stop + step*(slicelen-1) - 1
				step = -step
			}

			/* recycle is a list that will contain all the children
			 * scheduled for removal.
			 */
			recycle = PyList_New(slicelen)

			/* This loop walks over all the children that have to be deleted,
			 * with cur pointing at them. num_moved is the amount of children
			 * until the next deleted child that have to be "shifted down" to
			 * occupy the deleted's places.
			 * Note that in the ith iteration, shifting is done i+i places down
			 * because i children were already removed.
			 */
			for cur, i = uint(start), 0; cur < uint(stop); cur, i = cur+uint(step), i+1 {
				/* Compute how many children have to be moved, clipping at the
				 * list end.
				 */
				num_moved := uint(step) - 1
				if cur+uint(step) >= uint(self.extra.length) {
					num_moved = uint(self.extra.length) - cur - 1
				}

				recycle.ObItem[i] = self.extra.children[cur]

				copy(self.extra.children[cur-uint(i):cur-uint(i)+num_moved],
					self.extra.children[cur+1:cur+1+num_moved])
			}

			/* Leftover "tail" after the last removed child */
			cur = uint(start) + uint(slicelen)*uint(step)
			if cur < uint(self.extra.length) {
				copy(self.extra.children[cur-uint(slicelen):],
					self.extra.children[cur:self.extra.length])
			}

			oldlength := self.extra.length
			self.extra.length -= slicelen
			for j := self.extra.length; j < oldlength; j++ {
				self.extra.children[j] = NULL // orochi: C's slots keep stale pointers
			}

			return 0
		}

		/* A new slice is actually being assigned */
		seq := PySequence_Fast(ts, value, "assignment expects an iterable")
		if seq.IsNULL() {
			return -1
		}
		newlen = len(PySequence_Fast_ITEMS(seq))

		if self.extra == nil {
			if create_extra(ts, self, NULL) < 0 {
				return -1
			}
		}
		slicelen = PySlice_AdjustIndices(self.extra.length, &start, &stop,
			step)

		if step != 1 && newlen != slicelen {
			PyErr_Format(ts, PyExc_ValueError,
				"attempt to assign sequence of size %zd "+
					"to extended slice of size %zd",
				newlen, slicelen)
			return -1
		}

		/* Resize before creating the recycle bin, to prevent refleaks. */
		if newlen > slicelen {
			if element_resize(ts, self, newlen-slicelen) < 0 {
				return -1
			}
		}

		for i = 0; i < newlen; i++ {
			element := PySequence_Fast_ITEMS(seq)[i]
			if !Element_Check(element) {
				raise_type_error(ts, element)
				return -1
			}
		}

		if slicelen > 0 {
			/* to avoid recursive calls to this method (via decref), move
			   old items to the recycle bin here, and get rid of them when
			   we're done modifying the element */
			recycle = PyList_New(slicelen)
			cur = uint(start)
			for i = 0; i < slicelen; i++ {
				recycle.ObItem[i] = self.extra.children[cur]
				cur += uint(step)
			}
		}

		if newlen < slicelen {
			/* delete slice */
			for i = stop; i < self.extra.length; i++ {
				self.extra.children[i+newlen-slicelen] = self.extra.children[i]
			}
		} else if newlen > slicelen {
			/* insert slice */
			for i = self.extra.length - 1; i >= stop; i-- {
				self.extra.children[i+newlen-slicelen] = self.extra.children[i]
			}
		}

		/* replace the slice */
		cur = uint(start)
		for i = 0; i < newlen; i++ {
			element := PySequence_Fast_ITEMS(seq)[i]
			self.extra.children[cur] = element
			cur += uint(step)
		}

		oldlength := self.extra.length
		self.extra.length += newlen - slicelen
		for j := self.extra.length; j < oldlength; j++ {
			self.extra.children[j] = NULL // orochi: C's slots keep stale pointers
		}

		return 0
	}
	PyErr_SetString(ts, PyExc_TypeError,
		"element indices must be integers")
	return -1
}

func element_tag_getter(ts *ThreadState, op Value, closure any) Value {
	self := _Element_CAST(op)
	return self.tag.value()
}

func element_text_getter(ts *ThreadState, op Value, closure any) Value {
	self := _Element_CAST(op)
	return element_get_text(ts, self)
}

func element_tail_getter(ts *ThreadState, op Value, closure any) Value {
	self := _Element_CAST(op)
	return element_get_tail(ts, self)
}

func element_attrib_getter(ts *ThreadState, op Value, closure any) Value {
	self := _Element_CAST(op)
	if self.extra == nil {
		if create_extra(ts, self, NULL) < 0 {
			return NULL
		}
	}
	return element_get_attrib(self)
}

/* macro for setter validation */
func _VALIDATE_ATTR_VALUE(ts *ThreadState, V Value) bool {
	if V.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError,
			"can't delete element attribute")
		return false
	}
	return true
}

func element_tag_setter(ts *ThreadState, op, value Value, closure any) int {
	if !_VALIDATE_ATTR_VALUE(ts, value) {
		return -1
	}
	self := _Element_CAST(op)
	self.tag = valueRefOf(value)
	return 0
}

func element_text_setter(ts *ThreadState, op, value Value, closure any) int {
	if !_VALIDATE_ATTR_VALUE(ts, value) {
		return -1
	}
	self := _Element_CAST(op)
	self.text, self.textJoin = valueRefOf(value), false
	return 0
}

func element_tail_setter(ts *ThreadState, op, value Value, closure any) int {
	if !_VALIDATE_ATTR_VALUE(ts, value) {
		return -1
	}
	self := _Element_CAST(op)
	self.tail, self.tailJoin = valueRefOf(value), false
	return 0
}

func element_attrib_setter(ts *ThreadState, op, value Value, closure any) int {
	if !_VALIDATE_ATTR_VALUE(ts, value) {
		return -1
	}
	if !PyAnyDict_Check(value) {
		PyErr_Format(ts, PyExc_TypeError,
			"attrib must be dict or frozendict, not %T",
			value)
		return -1
	}
	self := _Element_CAST(op)
	if self.extra == nil {
		if create_extra(ts, self, NULL) < 0 {
			return -1
		}
	}
	self.extra.attrib = value
	return 0
}

/******************************* Element iterator ****************************/

/* ElementIterObject represents the iteration state over an XML element in
 * pre-order traversal. To keep track of which sub-element should be returned
 * next, a stack of parents is maintained. This is a standard stack-based
 * iterative pre-order traversal of a tree.
 * The stack is managed using a continuous array.
 * Each stack item contains the saved parent to which we should return after
 * the current one is exhausted, and the next child to examine in that parent.
 */
type ParentLocator struct {
	parent      *ElementObject
	child_index int
}

type ElementIterObject struct {
	Object
	parent_stack      []ParentLocator
	parent_stack_used int
	parent_stack_size int
	root_element      *ElementObject
	sought_tag        Value
	gettext           bool
	calls             int // orochi: how often elementiter_next was called
}

func _ElementIter_CAST(op Value) *ElementIterObject { return cast[ElementIterObject](op.O) }

/* Helper function for elementiter_next. Add a new parent to the parent stack.
 */
func parent_stack_push_new(it *ElementIterObject, parent *ElementObject) int {
	if it.parent_stack_used >= it.parent_stack_size {
		new_size := it.parent_stack_size * 2 /* never overflow */
		if allocTooLarge(new_size * int(unsafe.Sizeof(ParentLocator{}))) {
			return -1
		}
		parent_stack := make([]ParentLocator, new_size)
		copy(parent_stack, it.parent_stack)
		it.parent_stack = parent_stack
		it.parent_stack_size = new_size
	}
	item := &it.parent_stack[it.parent_stack_used]
	it.parent_stack_used++
	item.parent = parent
	item.child_index = 0
	return 0
}

func elementiter_next(ts *ThreadState, op Value) Value {
	it := _ElementIter_CAST(op)
	/* Sub-element iterator.
	 *
	 * A short note on gettext: this function serves both the iter() and
	 * itertext() methods to avoid code duplication. However, there are a few
	 * small differences in the way these iterations work. Namely:
	 *   - itertext() only yields text from nodes that have it, and continues
	 *     iterating when a node doesn't have text (so it doesn't return any
	 *     node like iter())
	 *   - itertext() also has to handle tail, after finishing with all the
	 *     children of a node.
	 */
	var rc int
	var elem *ElementObject
	var text Value

	// orochi: a loop of Go code can make the tree larger that it walks over,
	// and a tree whose elements hold others twice is as good as endless.
	if it.calls++; it.calls&1023 == 0 && _PyIter_CheckBounds(ts, 1024) != 0 {
		return NULL
	}
	for steps := 1; ; steps++ {
		// orochi: the walk over a tree that holds itself, or over a large
		// one without a match, runs no Python code, so that nothing would
		// stop it: signals and the bounds of the Run (_PyIter_CheckBounds)
		// do.
		if steps&4095 == 0 && (PyErr_CheckSignals(ts) < 0 || _PyIter_CheckBounds(ts, 4096) != 0) {
			return NULL
		}
		/* Handle the case reached in the beginning and end of iteration, where
		 * the parent stack is empty. If root_element is NULL and we're here, the
		 * iterator is exhausted.
		 */
		if it.parent_stack_used == 0 {
			if it.root_element == nil {
				PyErr_SetNone(ts, PyExc_StopIteration)
				return NULL
			}

			elem = it.root_element /* steals a reference */
			it.root_element = nil
		} else {
			/* See if there are children left to traverse in the current parent. If
			 * yes, visit the next child. If not, pop the stack and try again.
			 */
			item := &it.parent_stack[it.parent_stack_used-1]
			child_index := item.child_index
			elem = item.parent
			extra := elem.extra
			if extra == nil || child_index >= extra.length {
				it.parent_stack[it.parent_stack_used-1] = ParentLocator{}
				it.parent_stack_used--
				/* Note that extra condition on it->parent_stack_used here;
				 * this is because itertext() is supposed to only return *inner*
				 * text, not text following the element it began iteration with.
				 */
				if it.gettext && it.parent_stack_used != 0 {
					text = element_get_tail(ts, elem)
					goto gettext
				}
				continue
			}

			elem = _Element_CAST(extra.children[child_index])
			item.child_index++
		}

		if parent_stack_push_new(it, elem) < 0 {
			PyErr_NoMemory(ts)
			return NULL
		}
		if it.gettext {
			if !Is(elem.tag.value(), Py_None) && !PyUnicode_Check(elem.tag.value()) {
				continue
			}
			text = element_get_text(ts, elem)
			goto gettext
		}

		if Is(it.sought_tag, Py_None) {
			return elem.value()
		}

		rc = PyObject_RichCompareBool(ts, elem.tag.value(), it.sought_tag, Py_EQ)
		if rc > 0 {
			return elem.value()
		}

		if rc < 0 {
			return NULL
		}
		continue

	gettext:
		if text.IsNULL() {
			return NULL
		}
		if !Is(text, Py_None) {
			rc = PyObject_IsTrue(ts, text)
			if rc > 0 {
				return text
			}
			if rc < 0 {
				return NULL
			}
		}
	}
}

const INIT_PARENT_STACK_SIZE = 8

func create_elementiter(ts *ThreadState, st *elementtreestate, self *ElementObject, tag Value,
	gettext bool) Value {
	op := PyType_GenericAlloc(ts, &ElementIterType, 0) // PyObject_GC_New
	if op.IsNULL() {
		return NULL
	}
	it := _ElementIter_CAST(op)

	it.sought_tag = tag
	it.gettext = gettext
	it.root_element = self

	it.parent_stack = make([]ParentLocator, INIT_PARENT_STACK_SIZE)
	it.parent_stack_used = 0
	it.parent_stack_size = INIT_PARENT_STACK_SIZE

	return op
}

/* ==================================================================== */
/* the tree builder type */

type TreeBuilderObject struct {
	Object

	root Value /* root node (first created node) */

	this          Value /* current node */
	last          Value /* most recently created node */
	last_for_tail Value /* most recently created node that takes a tail */

	data Value /* data collector (string or list), or NULL */

	stack Value /* element stack */
	index int   /* current stack size (0 means empty) */

	element_factory Value
	comment_factory Value
	pi_factory      Value

	/* element tracing */
	events_append      Value /* the append method of the list of events, or NULL */
	start_event_obj    Value /* event objects (NULL to ignore) */
	end_event_obj      Value
	start_ns_event_obj Value
	end_ns_event_obj   Value
	comment_event_obj  Value
	pi_event_obj       Value

	insert_comments bool
	insert_pis      bool
	state           *elementtreestate
}

func _TreeBuilder_CAST(op Value) *TreeBuilderObject { return cast[TreeBuilderObject](op.O) }

func TreeBuilder_CheckExact(op Value) bool { return Py_IS_TYPE(op, &TreeBuilderType) }

/* -------------------------------------------------------------------- */
/* constructor and destructor */

func treebuilder_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if !op.IsNULL() {
		t := _TreeBuilder_CAST(op)
		t.root = NULL
		t.this = Py_None
		t.last = Py_None
		t.data = NULL
		t.element_factory = NULL
		t.comment_factory = NULL
		t.pi_factory = NULL
		t.stack = PyList_New(20).value()
		t.index = 0

		t.events_append = NULL
		t.start_event_obj, t.end_event_obj = NULL, NULL
		t.start_ns_event_obj, t.end_ns_event_obj = NULL, NULL
		t.comment_event_obj, t.pi_event_obj = NULL, NULL
		t.insert_comments, t.insert_pis = false, false
		t.state = elementtree_get_state(ts)
		if t.state == nil {
			return NULL
		}
	}
	return op
}

/*[clinic input]
_elementtree.TreeBuilder.__init__

    element_factory: object = None
    *
    comment_factory: object = None
    pi_factory: object = None
    insert_comments: bool = False
    insert_pis: bool = False

[clinic start generated code]*/

var _elementtree_TreeBuilder___init___parser = _PyArg_Parser{
	keywords: []string{"element_factory", "comment_factory", "pi_factory", "insert_comments", "insert_pis"},
	fname:    "TreeBuilder",
}

func _elementtree_TreeBuilder___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	nargs := PyTuple_GET_SIZE(args)
	var element_factory, comment_factory, pi_factory, insert_comments_obj, insert_pis_obj Value
	if !_PyArg_UnpackKeywordsTo(ts, &_elementtree_TreeBuilder___init___parser, args.ObItem, nargs, kwargs, nil,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0,
		&element_factory, &comment_factory, &pi_factory, &insert_comments_obj, &insert_pis_obj) {
		return -1
	}
	if element_factory.IsNULL() {
		element_factory = Py_None
	}
	if comment_factory.IsNULL() {
		comment_factory = Py_None
	}
	if pi_factory.IsNULL() {
		pi_factory = Py_None
	}
	insert_comments := 0
	insert_pis := 0
	if !insert_comments_obj.IsNULL() {
		insert_comments = PyObject_IsTrue(ts, insert_comments_obj)
		if insert_comments < 0 {
			return -1
		}
	}
	if !insert_pis_obj.IsNULL() {
		insert_pis = PyObject_IsTrue(ts, insert_pis_obj)
		if insert_pis < 0 {
			return -1
		}
	}
	return _elementtree_TreeBuilder___init___impl(ts, _TreeBuilder_CAST(self), element_factory, comment_factory, pi_factory, insert_comments != 0, insert_pis != 0)
}

func _elementtree_TreeBuilder___init___impl(ts *ThreadState, self *TreeBuilderObject, element_factory Value, comment_factory Value, pi_factory Value, insert_comments bool, insert_pis bool) int {
	if !Is(element_factory, Py_None) {
		self.element_factory = element_factory
	} else {
		self.element_factory = NULL
	}

	if Is(comment_factory, Py_None) {
		st := self.state
		comment_factory = st.comment_factory
	}
	if !comment_factory.IsNULL() {
		self.comment_factory = comment_factory
		self.insert_comments = insert_comments
	} else {
		self.comment_factory = NULL
		self.insert_comments = false
	}

	if Is(pi_factory, Py_None) {
		st := self.state
		pi_factory = st.pi_factory
	}
	if !pi_factory.IsNULL() {
		self.pi_factory = pi_factory
		self.insert_pis = insert_pis
	} else {
		self.pi_factory = NULL
		self.insert_pis = false
	}

	return 0
}

/* -------------------------------------------------------------------- */
/* helpers for handling of arbitrary element-like objects */

/*[clinic input]
_elementtree._set_factories

    comment_factory: object
    pi_factory: object
    /

Change the factories used to create comments and processing instructions.

For internal use only.
[clinic start generated code]*/

const _elementtree__set_factories__doc__ = "_set_factories($module, comment_factory, pi_factory, /)\n" +
	"--\n" +
	"\n" +
	"Change the factories used to create comments and processing instructions.\n" +
	"\n" +
	"For internal use only."

func _elementtree__set_factories(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "_set_factories", len(args), 2, 2) {
		return NULL
	}
	return _elementtree__set_factories_impl(ts, module, args[0], args[1])
}

func _elementtree__set_factories_impl(ts *ThreadState, module Value, comment_factory Value, pi_factory Value) Value {
	st := elementtree_get_state(ts)
	if st == nil {
		return NULL
	}

	if !PyCallable_Check(comment_factory) && !Is(comment_factory, Py_None) {
		PyErr_Format(ts, PyExc_TypeError, "Comment factory must be callable, not %.100s",
			Py_TYPE(comment_factory).TpName)
		return NULL
	}
	if !PyCallable_Check(pi_factory) && !Is(pi_factory, Py_None) {
		PyErr_Format(ts, PyExc_TypeError, "PI factory must be callable, not %.100s",
			Py_TYPE(pi_factory).TpName)
		return NULL
	}

	oldComment, oldPI := st.comment_factory, st.pi_factory
	if oldComment.IsNULL() {
		oldComment = Py_None
	}
	if oldPI.IsNULL() {
		oldPI = Py_None
	}
	old := PyTuple_Pack(oldComment, oldPI)

	if Is(comment_factory, Py_None) {
		st.comment_factory = NULL
	} else {
		st.comment_factory = comment_factory
	}
	if Is(pi_factory, Py_None) {
		st.pi_factory = NULL
	} else {
		st.pi_factory = pi_factory
	}

	return old
}

// treebuilder_extend_element_text_or_tail is the function of that name.
// orochi: C passes the address of the text or tail field of the element
// (dest) with the join flag in it; here dest and destJoin point to the two
// fields, and are nil unless element is an exact Element.
func treebuilder_extend_element_text_or_tail(ts *ThreadState, st *elementtreestate, element Value,
	data *Value, dest *valueRef, destJoin *bool,
	name Value) int {
	/* Fast paths for the "almost always" cases. */
	if Element_CheckExact(element) {
		dest_obj := dest.value()
		if Is(dest_obj, Py_None) {
			*dest, *destJoin = valueRefOf(*data), PyList_CheckExact(*data)
			*data = NULL
			return 0
		} else if *destJoin {
			if PyList_SetSlice(ts, dest_obj, math.MaxInt, math.MaxInt, *data) < 0 {
				return -1
			}
			*data = NULL
			return 0
		}
	}

	/*  Fallback for the non-Element / non-trivial cases. */
	previous := PyObject_GetAttr(ts, element, name)
	if previous.IsNULL() {
		return -1
	}
	joined := list_join(ts, *data)
	if joined.IsNULL() {
		return -1
	}
	if !Is(previous, Py_None) {
		tmp := PyNumber_Add(ts, previous, joined)
		if tmp.IsNULL() {
			return -1
		}
		joined = tmp
	}

	r := PyObject_SetAttr(ts, element, name, joined)
	if r < 0 {
		return -1
	}
	*data = NULL
	return 0
}

func treebuilder_flush_data(ts *ThreadState, self *TreeBuilderObject) int {
	if self.data.IsNULL() {
		return 0
	}
	st := self.state
	if self.last_for_tail.IsNULL() {
		element := self.last
		var dest *valueRef
		var destJoin *bool
		if Element_CheckExact(element) {
			e := _Element_CAST(element)
			dest, destJoin = &e.text, &e.textJoin
		}
		return treebuilder_extend_element_text_or_tail(ts,
			st, element, &self.data,
			dest, destJoin, st.str_text)
	}
	element := self.last_for_tail
	var dest *valueRef
	var destJoin *bool
	if Element_CheckExact(element) {
		e := _Element_CAST(element)
		dest, destJoin = &e.tail, &e.tailJoin
	}
	return treebuilder_extend_element_text_or_tail(ts,
		st, element, &self.data,
		dest, destJoin, st.str_tail)
}

func treebuilder_add_subelement(ts *ThreadState, st *elementtreestate, element Value,
	child Value) int {
	if Element_CheckExact(element) {
		elem := _Element_CAST(element)
		return element_add_subelement(ts, elem, child)
	}
	res := PyObject_CallMethodOneArg(ts, element, st.str_append, child)
	if res.IsNULL() {
		return -1
	}
	return 0
}

func treebuilder_append_event(ts *ThreadState, self *TreeBuilderObject, action Value,
	node Value) int {
	if !action.IsNULL() {
		event := PyTuple_Pack(action, node)
		res := PyObject_CallOneArg(ts, self.events_append, event)
		if res.IsNULL() {
			return -1
		}
	}
	return 0
}

/* -------------------------------------------------------------------- */
/* handlers */

func treebuilder_handle_start(ts *ThreadState, self *TreeBuilderObject, tag Value,
	attrib Value) Value {
	var node Value
	st := self.state

	if treebuilder_flush_data(ts, self) < 0 {
		return NULL
	}

	if self.element_factory.IsNULL() {
		node = create_new_element(ts, tag, attrib)
	} else if attrib.IsNULL() {
		attrib = PyDict_New()
		node = PyObject_CallFunctionObjArgs(ts, self.element_factory,
			tag, attrib)
	} else {
		node = PyObject_CallFunctionObjArgs(ts, self.element_factory,
			tag, attrib)
	}
	if node.IsNULL() {
		return NULL
	}

	this := self.this
	self.last_for_tail = NULL

	if !Is(this, Py_None) {
		if treebuilder_add_subelement(ts, st, this, node) < 0 {
			return NULL
		}
	} else {
		if !self.root.IsNULL() {
			PyErr_SetString(ts, asType(st.parseerror_obj),
				"multiple elements on top level")
			return NULL
		}
		self.root = node
	}

	if self.index < PyList_GET_SIZE(asList(self.stack)) {
		if PyList_SetItem(ts, self.stack, self.index, this) < 0 {
			return NULL
		}
	} else {
		if PyList_Append(ts, self.stack, this) < 0 {
			return NULL
		}
	}
	self.index++

	self.this = node
	self.last = node

	if treebuilder_append_event(ts, self, self.start_event_obj, node) < 0 {
		return NULL
	}

	return node
}

func treebuilder_handle_data(ts *ThreadState, self *TreeBuilderObject, data Value) Value {
	if self.data.IsNULL() {
		if Is(self.last, Py_None) {
			/* ignore calls to data before the first call to start */
			return Py_None
		}
		/* store the first item as is */
		self.data = data
	} else {
		/* more than one item; use a list to collect items */
		// orochi: the branch for a bytes object that nothing else refers
		// to is left out (see the header).
		if PyList_CheckExact(self.data) {
			if PyList_Append(ts, self.data, data) < 0 {
				return NULL
			}
		} else {
			list := PyList_New(2)
			list.ObItem[0] = self.data
			list.ObItem[1] = data
			self.data = list.value()
		}
	}

	return Py_None
}

func treebuilder_handle_end(ts *ThreadState, self *TreeBuilderObject, tag Value) Value {
	if treebuilder_flush_data(ts, self) < 0 {
		return NULL
	}

	if self.index == 0 {
		PyErr_SetString(ts, PyExc_IndexError,
			"pop from empty stack")
		return NULL
	}

	self.last = self.this
	self.last_for_tail = self.last
	self.index--
	self.this = asList(self.stack).ObItem[self.index]

	if treebuilder_append_event(ts, self, self.end_event_obj, self.last) < 0 {
		return NULL
	}

	return self.last
}

func treebuilder_handle_comment(ts *ThreadState, self *TreeBuilderObject, text Value) Value {
	var comment Value

	if treebuilder_flush_data(ts, self) < 0 {
		return NULL
	}

	if !self.comment_factory.IsNULL() {
		comment = PyObject_CallOneArg(ts, self.comment_factory, text)
		if comment.IsNULL() {
			return NULL
		}

		this := self.this
		if self.insert_comments && !Is(this, Py_None) {
			if treebuilder_add_subelement(ts, self.state, this, comment) < 0 {
				return NULL
			}
			self.last_for_tail = comment
		}
	} else {
		comment = text
	}

	if !self.events_append.IsNULL() && !self.comment_event_obj.IsNULL() {
		if treebuilder_append_event(ts, self, self.comment_event_obj, comment) < 0 {
			return NULL
		}
	}

	return comment
}

func treebuilder_handle_pi(ts *ThreadState, self *TreeBuilderObject, target Value, text Value) Value {
	var pi Value

	if treebuilder_flush_data(ts, self) < 0 {
		return NULL
	}

	if !self.pi_factory.IsNULL() {
		pi = PyObject_Vectorcall(ts, self.pi_factory, []Value{target, text}, nil)
		if pi.IsNULL() {
			return NULL
		}

		this := self.this
		if self.insert_pis && !Is(this, Py_None) {
			if treebuilder_add_subelement(ts, self.state, this, pi) < 0 {
				return NULL
			}
			self.last_for_tail = pi
		}
	} else {
		pi = PyTuple_Pack(target, text)
	}

	if !self.events_append.IsNULL() && !self.pi_event_obj.IsNULL() {
		if treebuilder_append_event(ts, self, self.pi_event_obj, pi) < 0 {
			return NULL
		}
	}

	return pi
}

func treebuilder_handle_start_ns(ts *ThreadState, self *TreeBuilderObject, prefix Value, uri Value) Value {
	if !self.events_append.IsNULL() && !self.start_ns_event_obj.IsNULL() {
		parcel := PyTuple_Pack(prefix, uri)

		if treebuilder_append_event(ts, self, self.start_ns_event_obj, parcel) < 0 {
			return NULL
		}
	}

	return Py_None
}

func treebuilder_handle_end_ns(ts *ThreadState, self *TreeBuilderObject, prefix Value) Value {
	if !self.events_append.IsNULL() && !self.end_ns_event_obj.IsNULL() {
		if treebuilder_append_event(ts, self, self.end_ns_event_obj, prefix) < 0 {
			return NULL
		}
	}

	return Py_None
}

/* -------------------------------------------------------------------- */
/* methods (in alphabetical order) */

/*[clinic input]
_elementtree.TreeBuilder.data

    data: object
    /

[clinic start generated code]*/

const _elementtree_TreeBuilder_data__doc__ = "data($self, data, /)\n" +
	"--\n" +
	"\n"

func _elementtree_TreeBuilder_data(ts *ThreadState, self, data Value) Value {
	return treebuilder_handle_data(ts, _TreeBuilder_CAST(self), data)
}

/*[clinic input]
_elementtree.TreeBuilder.end

    tag: object
    /

[clinic start generated code]*/

const _elementtree_TreeBuilder_end__doc__ = "end($self, tag, /)\n" +
	"--\n" +
	"\n"

func _elementtree_TreeBuilder_end(ts *ThreadState, self, tag Value) Value {
	return treebuilder_handle_end(ts, _TreeBuilder_CAST(self), tag)
}

/*[clinic input]
_elementtree.TreeBuilder.comment

    text: object
    /

[clinic start generated code]*/

const _elementtree_TreeBuilder_comment__doc__ = "comment($self, text, /)\n" +
	"--\n" +
	"\n"

func _elementtree_TreeBuilder_comment(ts *ThreadState, self, text Value) Value {
	return treebuilder_handle_comment(ts, _TreeBuilder_CAST(self), text)
}

/*[clinic input]
_elementtree.TreeBuilder.pi

    target: object
    text: object = None
    /

[clinic start generated code]*/

const _elementtree_TreeBuilder_pi__doc__ = "pi($self, target, text=None, /)\n" +
	"--\n" +
	"\n"

func _elementtree_TreeBuilder_pi(ts *ThreadState, self Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "pi", len(args), 1, 2) {
		return NULL
	}
	target := args[0]
	text := Py_None
	if len(args) >= 2 {
		text = args[1]
	}
	return treebuilder_handle_pi(ts, _TreeBuilder_CAST(self), target, text)
}

func treebuilder_done(self *TreeBuilderObject) Value {
	/* FIXME: check stack size? */

	if !self.root.IsNULL() {
		return self.root
	}
	return Py_None
}

/*[clinic input]
_elementtree.TreeBuilder.close

[clinic start generated code]*/

const _elementtree_TreeBuilder_close__doc__ = "close($self, /)\n" +
	"--\n" +
	"\n"

func _elementtree_TreeBuilder_close(ts *ThreadState, self Value) Value {
	return treebuilder_done(_TreeBuilder_CAST(self))
}

/*[clinic input]
_elementtree.TreeBuilder.start

    tag: object
    attrs: object(subclass_of='&PyDict_Type')
    /

[clinic start generated code]*/

const _elementtree_TreeBuilder_start__doc__ = "start($self, tag, attrs, /)\n" +
	"--\n" +
	"\n"

func _elementtree_TreeBuilder_start(ts *ThreadState, self Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "start", len(args), 2, 2) {
		return NULL
	}
	if !PyDict_Check(args[1]) {
		_PyArg_BadArgument(ts, "start", "argument 2", "dict", args[1])
		return NULL
	}
	return treebuilder_handle_start(ts, _TreeBuilder_CAST(self), args[0], args[1])
}

/* ==================================================================== */
/* the expat interface */

type XMLParserObject struct {
	Object

	parser *expat.Parser

	target Value
	entity Value

	// orochi: names is a Go map, see the header.
	names map[string]Value

	handle_start_ns Value
	handle_end_ns   Value
	handle_start    Value
	handle_data     Value
	handle_end      Value

	handle_comment Value
	handle_pi      Value
	handle_doctype Value

	handle_close Value

	state *elementtreestate

	// interp is the interpreter of the object (see the header).
	interp *Interpreter
}

func XMLParserObject_CAST(op Value) *XMLParserObject { return cast[XMLParserObject](op.O) }

/* helpers */

func makeuniversal(ts *ThreadState, self *XMLParserObject, str expat.XMLString) Value {
	/* convert a UTF-8 tag/attribute name from the expat parser
	   to a universal name string */

	size := len(str)

	/* look the 'raw' name up in the names dictionary */
	value, ok := self.names[string(str)]

	if !ok {
		/* new name.  convert to universal name, and decode as
		   necessary */

		var tag []byte

		/* look for namespace separator */
		i := 0
		for i = 0; i < size; i++ {
			if str[i] == '}' {
				break
			}
		}
		if i != size {
			/* convert to universal name */
			tag = make([]byte, size+1)
			tag[0] = '{'
			copy(tag[1:], str)
		} else {
			/* plain name; use key as tag */
			tag = str
		}

		/* decode universal name */
		value = PyUnicode_DecodeUTF8(ts, string(tag), cstr("strict"))
		if value.IsNULL() {
			return NULL
		}

		/* add to names dictionary */
		self.names[string(str)] = value
	}

	return value
}

/* Set the ParseError exception with the given parameters.
 * If message is not NULL, it's used as the error string. Otherwise, the
 * message string is the default for the given error_code.
 */
func expat_set_error(ts *ThreadState, st *elementtreestate, error_code expat.XMLError,
	line int, column int, message string) {
	if message == "" {
		message = st.expat_capi.ErrorString(error_code)
	}
	errmsg := PyUnicode_FromFormat(ts, "%s: line %zd, column %zd",
		message,
		line, column)
	if errmsg.IsNULL() {
		return
	}

	error := PyObject_CallOneArg(ts, st.parseerror_obj, errmsg)
	if error.IsNULL() {
		return
	}

	/* Add code and position attributes */
	code := PyLong_FromLong(int64(error_code))
	if PyObject_SetAttrString(ts, error, "code", code) == -1 {
		return
	}

	position := PyTuple_Pack(PyLong_FromLong(int64(line)), PyLong_FromLong(int64(column)))
	if PyObject_SetAttrString(ts, error, "position", position) == -1 {
		return
	}

	PyErr_SetObject(ts, asType(st.parseerror_obj), error)
}

/* -------------------------------------------------------------------- */
/* handlers */

func expat_default_handler(userData any, data_in []byte) {
	self := userData.(*XMLParserObject)
	ts := gilHolder(self.interp)
	data_len := len(data_in)

	if data_len < 2 || data_in[0] != '&' {
		return
	}

	if PyErr_Occurred(ts) != nil {
		return
	}

	key := PyUnicode_DecodeUTF8(ts, string(data_in[1:1+data_len-2]), cstr("strict"))
	if key.IsNULL() {
		return
	}

	value := PyDict_GetItemWithError(ts, self.entity, key)

	st := self.state
	if !value.IsNULL() {
		if TreeBuilder_CheckExact(self.target) {
			treebuilder_handle_data(ts,
				_TreeBuilder_CAST(self.target), value)
		} else if !self.handle_data.IsNULL() {
			PyObject_CallOneArg(ts, self.handle_data, value)
		}
	} else if PyErr_Occurred(ts) == nil {
		/* Report the first error, not the last */
		message := "undefined entity "
		if data_len < 100 {
			message += string(data_in)
		} else {
			message += string(data_in[:100])
		}
		expat_set_error(ts,
			st,
			expat.XML_ERROR_UNDEFINED_ENTITY,
			int(st.expat_capi.GetErrorLineNumber(self.parser)),
			int(st.expat_capi.GetErrorColumnNumber(self.parser)),
			message)
	}
}

func expat_start_handler(userData any, tag_in expat.XMLString,
	attrib_in []expat.XMLString) {
	self := userData.(*XMLParserObject)
	ts := gilHolder(self.interp)
	var res Value
	var attrib Value

	if PyErr_Occurred(ts) != nil {
		return
	}

	/* tag name */
	tag := makeuniversal(ts, self, tag_in)
	if tag.IsNULL() {
		return /* parser will look for errors */
	}

	/* attributes */
	if len(attrib_in) > 0 && attrib_in[0] != nil {
		attrib = PyDict_New()
		for i := 0; i+1 < len(attrib_in) && attrib_in[i] != nil && attrib_in[i+1] != nil; i += 2 {
			key := makeuniversal(ts, self, attrib_in[i])
			if key.IsNULL() {
				return
			}
			value := PyUnicode_DecodeUTF8(ts, string(attrib_in[i+1]), cstr("strict"))
			if value.IsNULL() {
				return
			}
			if PyDict_SetItem(ts, attrib, key, value) < 0 {
				return
			}
		}
	} else {
		attrib = NULL
	}

	if TreeBuilder_CheckExact(self.target) {
		/* shortcut */
		res = treebuilder_handle_start(ts, _TreeBuilder_CAST(self.target),
			tag, attrib)
	} else if !self.handle_start.IsNULL() {
		if attrib.IsNULL() {
			attrib = PyDict_New()
		}
		res = PyObject_CallFunctionObjArgs(ts, self.handle_start,
			tag, attrib)
	}
	_ = res
}

func expat_data_handler(userData any, data_in []byte) {
	self := userData.(*XMLParserObject)
	ts := gilHolder(self.interp)

	if PyErr_Occurred(ts) != nil {
		return
	}

	data := PyUnicode_DecodeUTF8(ts, string(data_in), cstr("strict"))
	if data.IsNULL() {
		return /* parser will look for errors */
	}

	if TreeBuilder_CheckExact(self.target) {
		/* shortcut */
		treebuilder_handle_data(ts, _TreeBuilder_CAST(self.target), data)
	} else if !self.handle_data.IsNULL() {
		PyObject_CallOneArg(ts, self.handle_data, data)
	}
}

func expat_end_handler(userData any, tag_in expat.XMLString) {
	self := userData.(*XMLParserObject)
	ts := gilHolder(self.interp)

	if PyErr_Occurred(ts) != nil {
		return
	}

	if TreeBuilder_CheckExact(self.target) {
		/* shortcut */
		/* the standard tree builder doesn't look at the end tag */
		treebuilder_handle_end(ts,
			_TreeBuilder_CAST(self.target), Py_None)
	} else if !self.handle_end.IsNULL() {
		tag := makeuniversal(ts, self, tag_in)
		if !tag.IsNULL() {
			PyObject_CallOneArg(ts, self.handle_end, tag)
		}
	}
}

func expat_start_ns_handler(userData any, prefix_in expat.XMLString,
	uri_in expat.XMLString) {
	self := userData.(*XMLParserObject)
	ts := gilHolder(self.interp)

	if PyErr_Occurred(ts) != nil {
		return
	}

	// if (!uri_in) uri_in = ""; if (!prefix_in) prefix_in = "": a nil
	// slice decodes to the empty string.

	if TreeBuilder_CheckExact(self.target) {
		/* shortcut - TreeBuilder does not actually implement .start_ns() */
		target := _TreeBuilder_CAST(self.target)

		if !target.events_append.IsNULL() && !target.start_ns_event_obj.IsNULL() {
			prefix := PyUnicode_DecodeUTF8(ts, string(prefix_in), cstr("strict"))
			if prefix.IsNULL() {
				return
			}
			uri := PyUnicode_DecodeUTF8(ts, string(uri_in), cstr("strict"))
			if uri.IsNULL() {
				return
			}

			treebuilder_handle_start_ns(ts, target, prefix, uri)
		}
	} else if !self.handle_start_ns.IsNULL() {
		prefix := PyUnicode_DecodeUTF8(ts, string(prefix_in), cstr("strict"))
		if prefix.IsNULL() {
			return
		}
		uri := PyUnicode_DecodeUTF8(ts, string(uri_in), cstr("strict"))
		if uri.IsNULL() {
			return
		}

		PyObject_Vectorcall(ts, self.handle_start_ns, []Value{prefix, uri}, nil)
	}
}

func expat_end_ns_handler(userData any, prefix_in expat.XMLString) {
	self := userData.(*XMLParserObject)
	ts := gilHolder(self.interp)

	if PyErr_Occurred(ts) != nil {
		return
	}

	if TreeBuilder_CheckExact(self.target) {
		/* shortcut - TreeBuilder does not actually implement .end_ns() */
		target := _TreeBuilder_CAST(self.target)

		if !target.events_append.IsNULL() && !target.end_ns_event_obj.IsNULL() {
			treebuilder_handle_end_ns(ts, target, Py_None)
		}
	} else if !self.handle_end_ns.IsNULL() {
		prefix := PyUnicode_DecodeUTF8(ts, string(prefix_in), cstr("strict"))
		if prefix.IsNULL() {
			return
		}

		PyObject_CallOneArg(ts, self.handle_end_ns, prefix)
	}
}

func expat_comment_handler(userData any, comment_in expat.XMLString) {
	self := userData.(*XMLParserObject)
	ts := gilHolder(self.interp)

	if PyErr_Occurred(ts) != nil {
		return
	}

	if TreeBuilder_CheckExact(self.target) {
		/* shortcut */
		target := _TreeBuilder_CAST(self.target)

		comment := PyUnicode_DecodeUTF8(ts, string(comment_in), cstr("strict"))
		if comment.IsNULL() {
			return /* parser will look for errors */
		}

		treebuilder_handle_comment(ts, target, comment)
	} else if !self.handle_comment.IsNULL() {
		comment := PyUnicode_DecodeUTF8(ts, string(comment_in), cstr("strict"))
		if comment.IsNULL() {
			return
		}

		PyObject_CallOneArg(ts, self.handle_comment, comment)
	}
}

func expat_start_doctype_handler(userData any,
	doctype_name expat.XMLString,
	sysid expat.XMLString,
	pubid expat.XMLString,
	has_internal_subset int) {
	self := userData.(*XMLParserObject)
	ts := gilHolder(self.interp)
	var sysid_obj, pubid_obj Value

	if PyErr_Occurred(ts) != nil {
		return
	}

	doctype_name_obj := makeuniversal(ts, self, doctype_name)
	if doctype_name_obj.IsNULL() {
		return
	}

	if sysid != nil {
		sysid_obj = makeuniversal(ts, self, sysid)
		if sysid_obj.IsNULL() {
			return
		}
	} else {
		sysid_obj = Py_None
	}

	if pubid != nil {
		pubid_obj = makeuniversal(ts, self, pubid)
		if pubid_obj.IsNULL() {
			return
		}
	} else {
		pubid_obj = Py_None
	}

	st := self.state
	/* If the target has a handler for doctype, call it. */
	if !self.handle_doctype.IsNULL() {
		PyObject_CallFunctionObjArgs(ts, self.handle_doctype,
			doctype_name_obj, pubid_obj,
			sysid_obj)
	} else if PyObject_HasAttrWithError(ts, valueOf(self), st.str_doctype) > 0 {
		_ = PyErr_WarnEx(ts, PyExc_RuntimeWarning,
			"The doctype() method of XMLParser is ignored.  "+
				"Define doctype() method on the TreeBuilder target.",
			1)
	}
}

func expat_pi_handler(userData any, target_in expat.XMLString,
	data_in expat.XMLString) {
	self := userData.(*XMLParserObject)
	ts := gilHolder(self.interp)

	if PyErr_Occurred(ts) != nil {
		return
	}

	if TreeBuilder_CheckExact(self.target) {
		/* shortcut */
		target := _TreeBuilder_CAST(self.target)

		if (!target.events_append.IsNULL() && !target.pi_event_obj.IsNULL()) || target.insert_pis {
			pi_target := PyUnicode_DecodeUTF8(ts, string(target_in), cstr("strict"))
			if pi_target.IsNULL() {
				return
			}
			data := PyUnicode_DecodeUTF8(ts, string(data_in), cstr("strict"))
			if data.IsNULL() {
				return
			}
			treebuilder_handle_pi(ts, target, pi_target, data)
		}
	} else if !self.handle_pi.IsNULL() {
		pi_target := PyUnicode_DecodeUTF8(ts, string(target_in), cstr("strict"))
		if pi_target.IsNULL() {
			return
		}
		data := PyUnicode_DecodeUTF8(ts, string(data_in), cstr("strict"))
		if data.IsNULL() {
			return
		}

		PyObject_Vectorcall(ts, self.handle_pi, []Value{pi_target, data}, nil)
	}
}

/* -------------------------------------------------------------------- */

func xmlparser_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if !op.IsNULL() {
		self := XMLParserObject_CAST(op)
		self.parser = nil
		self.target, self.entity = NULL, NULL
		self.names = nil
		self.handle_start_ns, self.handle_end_ns = NULL, NULL
		self.handle_start, self.handle_data, self.handle_end = NULL, NULL, NULL
		self.handle_comment, self.handle_pi, self.handle_close = NULL, NULL, NULL
		self.handle_doctype = NULL
		self.state = elementtree_get_state(ts)
		if self.state == nil {
			return NULL
		}
	}
	return op
}

func ignore_attribute_error(ts *ThreadState, value Value) int {
	if value.IsNULL() {
		if !PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
			return -1
		}
		PyErr_Clear(ts)
	}
	return 0
}

/*[clinic input]
_elementtree.XMLParser.__init__

    *
    target: object = None
    encoding: str(accept={str, NoneType}) = None

[clinic start generated code]*/

var _elementtree_XMLParser___init___parser = _PyArg_Parser{
	keywords: []string{"target", "encoding"},
	fname:    "XMLParser",
}

func _elementtree_XMLParser___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	nargs := PyTuple_GET_SIZE(args)
	var target, encodingObj Value
	if !_PyArg_UnpackKeywordsTo(ts, &_elementtree_XMLParser___init___parser, args.ObItem, nargs, kwargs, nil,
		/*minpos*/ 0 /*maxpos*/, 0 /*minkw*/, 0, &target, &encodingObj) {
		return -1
	}
	if target.IsNULL() {
		target = Py_None
	}
	var encoding expat.XMLString
	if !encodingObj.IsNULL() {
		if Is(encodingObj, Py_None) {
			encoding = nil
		} else if PyUnicode_Check(encodingObj) {
			s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(encodingObj))
			if !ok {
				return -1
			}
			if strings.IndexByte(s, 0) >= 0 {
				PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
				return -1
			}
			encoding = expat.XMLString(s)
		} else {
			_PyArg_BadArgument(ts, "XMLParser", "argument 'encoding'", "str or None", encodingObj)
			return -1
		}
	}
	return _elementtree_XMLParser___init___impl(ts, XMLParserObject_CAST(self), target, encoding)
}

func _elementtree_XMLParser___init___impl(ts *ThreadState, self *XMLParserObject, target Value, encoding expat.XMLString) int {
	self.interp = ts.interp
	self.entity = PyDict_New()

	self.names = make(map[string]Value)
	st := self.state
	self.parser = st.expat_capi.ParserCreate_MM(encoding, expat.XMLString("}"))
	if self.parser == nil {
		self.entity = NULL
		self.names = nil
		PyErr_NoMemory(ts)
		return -1
	}
	self.parser.SetInterruptHandler(func() bool { return expat_interrupted(self.interp) })
	// Prefer 16-byte entropy, only expat >= 2.8.0. See gh-149018
	if st.expat_capi.SetHashSalt16Bytes != nil {
		var salt [16]byte
		copy(salt[:], pyexpatHashSecret())
		st.expat_capi.SetHashSalt16Bytes(self.parser, salt)
	} else if st.expat_capi.SetHashSalt != nil {
		var salt uint64
		for i, b := range pyexpatHashSecret()[:8] {
			salt |= uint64(b) << (8 * i)
		}
		st.expat_capi.SetHashSalt(self.parser, salt)
	}

	if !Is(target, Py_None) {
		// Py_INCREF(target)
	} else {
		target = treebuilder_new(ts, &TreeBuilderType, nil, nil)
		if target.IsNULL() {
			self.entity = NULL
			self.names = nil
			return -1
		}
	}
	self.target = target

	self.handle_start_ns = PyObject_GetAttrString(ts, target, "start_ns")
	if ignore_attribute_error(ts, self.handle_start_ns) != 0 {
		return -1
	}
	self.handle_end_ns = PyObject_GetAttrString(ts, target, "end_ns")
	if ignore_attribute_error(ts, self.handle_end_ns) != 0 {
		return -1
	}
	self.handle_start = PyObject_GetAttrString(ts, target, "start")
	if ignore_attribute_error(ts, self.handle_start) != 0 {
		return -1
	}
	self.handle_data = PyObject_GetAttrString(ts, target, "data")
	if ignore_attribute_error(ts, self.handle_data) != 0 {
		return -1
	}
	self.handle_end = PyObject_GetAttrString(ts, target, "end")
	if ignore_attribute_error(ts, self.handle_end) != 0 {
		return -1
	}
	self.handle_comment = PyObject_GetAttrString(ts, target, "comment")
	if ignore_attribute_error(ts, self.handle_comment) != 0 {
		return -1
	}
	self.handle_pi = PyObject_GetAttrString(ts, target, "pi")
	if ignore_attribute_error(ts, self.handle_pi) != 0 {
		return -1
	}
	self.handle_close = PyObject_GetAttrString(ts, target, "close")
	if ignore_attribute_error(ts, self.handle_close) != 0 {
		return -1
	}
	self.handle_doctype = PyObject_GetAttrString(ts, target, "doctype")
	if ignore_attribute_error(ts, self.handle_doctype) != 0 {
		return -1
	}

	/* configure parser */
	capi := st.expat_capi
	capi.SetUserData(self.parser, self)
	if !self.handle_start_ns.IsNULL() || !self.handle_end_ns.IsNULL() {
		capi.SetNamespaceDeclHandler(
			self.parser,
			expat_start_ns_handler,
			expat_end_ns_handler)
	}
	capi.SetElementHandler(
		self.parser,
		expat_start_handler,
		expat_end_handler)
	capi.SetDefaultHandlerExpand(
		self.parser,
		expat_default_handler)
	capi.SetCharacterDataHandler(
		self.parser,
		expat_data_handler)
	if !self.handle_comment.IsNULL() {
		capi.SetCommentHandler(
			self.parser,
			expat_comment_handler)
	}
	if !self.handle_pi.IsNULL() {
		capi.SetProcessingInstructionHandler(
			self.parser,
			expat_pi_handler)
	}
	capi.SetStartDoctypeDeclHandler(
		self.parser,
		expat_start_doctype_handler)
	capi.SetUnknownEncodingHandler(
		self.parser,
		func(userData any, name expat.XMLString, info *expat.XMLEncoding) int {
			// orochi: the data of the handler is the thread state (see the
			// header).
			return capi.DefaultUnknownEncodingHandler(gilHolder(self.interp), name, info)
		}, nil)

	return 0
}

func _check_xmlparser(ts *ThreadState, self *XMLParserObject) bool {
	if self.target.IsNULL() {
		PyErr_SetString(ts, PyExc_ValueError,
			"XMLParser.__init__() wasn't called")
		return false
	}
	return true
}

/* Expat takes the length as an int, feed larger data in chunks. */
const MAX_CHUNK_SIZE = 1 << 20

// expat_parse_large feeds data to the parser in chunks of at most
// MAX_CHUNK_SIZE bytes, the last one with final.
func expat_parse_large(ts *ThreadState, st *elementtreestate, self *XMLParserObject, data []byte, final bool) Value {
	for len(data) > MAX_CHUNK_SIZE {
		res := expat_parse(ts, st, self, data[:MAX_CHUNK_SIZE], false)
		if res.IsNULL() {
			return NULL
		}
		if self.parser.Interrupted() {
			return NULL
		}
		data = data[MAX_CHUNK_SIZE:]
	}
	return expat_parse(ts, st, self, data, final)
}

func expat_parse(ts *ThreadState, st *elementtreestate, self *XMLParserObject, data []byte, final bool) Value {
	ok := st.expat_capi.Parse(self.parser, data, final) == expat.XML_STATUS_OK

	if PyErr_Occurred(ts) != nil {
		return NULL
	}

	if !ok {
		expat_set_error(ts,
			st,
			st.expat_capi.GetErrorCode(self.parser),
			int(st.expat_capi.GetErrorLineNumber(self.parser)),
			int(st.expat_capi.GetErrorColumnNumber(self.parser)),
			"")
		return NULL
	}

	return Py_None
}

/*[clinic input]
_elementtree.XMLParser.close

[clinic start generated code]*/

const _elementtree_XMLParser_close__doc__ = "close($self, /)\n" +
	"--\n" +
	"\n"

func _elementtree_XMLParser_close(ts *ThreadState, self Value) Value {
	return _elementtree_XMLParser_close_impl(ts, XMLParserObject_CAST(self))
}

func _elementtree_XMLParser_close_impl(ts *ThreadState, self *XMLParserObject) Value {
	/* end feeding data to parser */

	if !_check_xmlparser(ts, self) {
		return NULL
	}
	st := self.state
	res := expat_parse(ts, st, self, nil, true)
	if res.IsNULL() {
		return NULL
	}

	if TreeBuilder_CheckExact(self.target) {
		return treebuilder_done(_TreeBuilder_CAST(self.target))
	} else if !self.handle_close.IsNULL() {
		return PyObject_CallNoArgs(ts, self.handle_close)
	}
	return res
}

/*[clinic input]
_elementtree.XMLParser.flush

[clinic start generated code]*/

const _elementtree_XMLParser_flush__doc__ = "flush($self, /)\n" +
	"--\n" +
	"\n"

func _elementtree_XMLParser_flush(ts *ThreadState, self Value) Value {
	return _elementtree_XMLParser_flush_impl(ts, XMLParserObject_CAST(self))
}

func _elementtree_XMLParser_flush_impl(ts *ThreadState, self *XMLParserObject) Value {
	if !_check_xmlparser(ts, self) {
		return NULL
	}

	st := self.state

	if st.expat_capi.SetReparseDeferralEnabled == nil {
		return Py_None
	}

	// NOTE: The Expat parser in the C implementation of ElementTree is not
	//       exposed to the outside; as a result we known that reparse deferral
	//       is currently enabled, or we would not even have access to function
	//       XML_SetReparseDeferralEnabled in the first place (which we checked
	//       for, a few lines up).

	st.expat_capi.SetReparseDeferralEnabled(self.parser, false)

	res := expat_parse(ts, st, self, nil, false)

	st.expat_capi.SetReparseDeferralEnabled(self.parser, true)

	return res
}

/*[clinic input]
_elementtree.XMLParser.feed

    data: object
    /

[clinic start generated code]*/

const _elementtree_XMLParser_feed__doc__ = "feed($self, data, /)\n" +
	"--\n" +
	"\n"

func _elementtree_XMLParser_feed(ts *ThreadState, self, data Value) Value {
	return _elementtree_XMLParser_feed_impl(ts, XMLParserObject_CAST(self), data)
}

// stringBytes returns the bytes of s without a copy; the result is only
// read (expat copies what it is given).
func stringBytes(s string) []byte {
	return unsafe.Slice(unsafe.StringData(s), len(s))
}

func _elementtree_XMLParser_feed_impl(ts *ThreadState, self *XMLParserObject, data Value) Value {
	/* feed data to parser */

	if !_check_xmlparser(ts, self) {
		return NULL
	}
	st := self.state
	if PyUnicode_Check(data) {
		data_ptr, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(data))
		if !ok {
			return NULL
		}
		/* Explicitly set UTF-8 encoding. Return code ignored. */
		_ = st.expat_capi.SetEncoding(self.parser, expat.XMLString("utf-8"))

		return expat_parse_large(ts, st, self, stringBytes(data_ptr), false)
	}
	var view Py_buffer
	if PyObject_GetBuffer(ts, data, &view, PyBUF_SIMPLE) < 0 {
		return NULL
	}
	res := expat_parse_large(ts, st, self, view.Buf[:view.Len], false)
	PyBuffer_Release(ts, &view)
	return res
}

/*[clinic input]
_elementtree.XMLParser._parse_whole

    file: object
    /

[clinic start generated code]*/

const _elementtree_XMLParser__parse_whole__doc__ = "_parse_whole($self, file, /)\n" +
	"--\n" +
	"\n"

func _elementtree_XMLParser__parse_whole(ts *ThreadState, self, file Value) Value {
	return _elementtree_XMLParser__parse_whole_impl(ts, XMLParserObject_CAST(self), file)
}

func _elementtree_XMLParser__parse_whole_impl(ts *ThreadState, self *XMLParserObject, file Value) Value {
	/* (internal) parse the whole input, until end of stream */
	var buffer Value
	var res Value

	if !_check_xmlparser(ts, self) {
		return NULL
	}
	reader := PyObject_GetAttrString(ts, file, "read")
	if reader.IsNULL() {
		return NULL
	}

	/* read from open file object */
	st := self.state
	first := true
	for {
		// orochi: as in RawIOBase.readall.
		if _PyIter_CheckBounds(ts, 1) != 0 {
			return NULL
		}

		buffer = PyObject_CallOneArg(ts, reader, PyLong_FromLong(64*1024))

		if buffer.IsNULL() {
			/* read failed (e.g. due to KeyboardInterrupt) */
			return NULL
		}

		if PyUnicode_CheckExact(buffer) {
			/* A unicode object is encoded into bytes using UTF-8 */
			if PyUnicode_GET_LENGTH(asStr(buffer)) == 0 {
				break
			}
			if first {
				/* The text is already decoded, the encoding declared in the
				   document does not apply to it.  Return code ignored. */
				_ = st.expat_capi.SetEncoding(self.parser, expat.XMLString("utf-8"))
			}
			temp := PyUnicode_AsEncodedString(ts, buffer, cstr("utf-8"), cstr("surrogatepass"))
			if temp.IsNULL() {
				/* Propagate exception from PyUnicode_AsEncodedString */
				return NULL
			}
			buffer = temp
		} else if !PyBytes_CheckExact(buffer) || PyBytes_GET_SIZE(buffer) == 0 {
			break
		}

		res = expat_parse_large(ts,
			st, self, stringBytes(PyBytes_AS_STRING(buffer)),
			false)
		first = false

		if res.IsNULL() {
			return NULL
		}

	}

	res = expat_parse(ts, st, self, nil, true)

	if !res.IsNULL() && TreeBuilder_CheckExact(self.target) {
		return treebuilder_done(_TreeBuilder_CAST(self.target))
	}

	return res
}

/*[clinic input]
_elementtree.XMLParser._setevents

    events_queue: object
    events_to_report: object = None
    /

[clinic start generated code]*/

const _elementtree_XMLParser__setevents__doc__ = "_setevents($self, events_queue, events_to_report=None, /)\n" +
	"--\n" +
	"\n"

func _elementtree_XMLParser__setevents(ts *ThreadState, self Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "_setevents", len(args), 1, 2) {
		return NULL
	}
	events_queue := args[0]
	events_to_report := Py_None
	if len(args) >= 2 {
		events_to_report = args[1]
	}
	return _elementtree_XMLParser__setevents_impl(ts, XMLParserObject_CAST(self), events_queue, events_to_report)
}

func _elementtree_XMLParser__setevents_impl(ts *ThreadState, self *XMLParserObject, events_queue Value, events_to_report Value) Value {
	/* activate element event reporting */

	if !_check_xmlparser(ts, self) {
		return NULL
	}
	st := self.state
	if !TreeBuilder_CheckExact(self.target) {
		PyErr_SetString(ts, PyExc_TypeError,
			"event handling only supported for ElementTree.TreeBuilder "+
				"targets")
		return NULL
	}

	target := _TreeBuilder_CAST(self.target)

	events_append := PyObject_GetAttrString(ts, events_queue, "append")
	if events_append.IsNULL() {
		return NULL
	}
	target.events_append = events_append

	/* clear out existing events */
	target.start_event_obj = NULL
	target.end_event_obj = NULL
	target.start_ns_event_obj = NULL
	target.end_ns_event_obj = NULL
	target.comment_event_obj = NULL
	target.pi_event_obj = NULL

	if Is(events_to_report, Py_None) {
		/* default is "end" only */
		target.end_event_obj = PyUnicode_FromString("end")
		return Py_None
	}

	events_seq := PySequence_Fast(ts, events_to_report,
		"events must be a sequence")
	if events_seq.IsNULL() {
		return NULL
	}

	capi := st.expat_capi
	for i := 0; i < len(PySequence_Fast_ITEMS(events_seq)); i++ {
		event_name_obj := PySequence_Fast_ITEMS(events_seq)[i]
		event_name := ""
		have_name := false
		if PyUnicode_Check(event_name_obj) {
			event_name, have_name = PyUnicode_AsUTF8AndCheck(ts, asStr(event_name_obj))
		} else if PyBytes_Check(event_name_obj) {
			event_name, have_name = PyBytes_AS_STRING(event_name_obj), true
		}
		if !have_name {
			PyErr_Format(ts, PyExc_ValueError, "invalid events sequence")
			return NULL
		}
		// C's strcmp and %s stop at the first NUL.
		if k := strings.IndexByte(event_name, 0); k >= 0 {
			event_name = event_name[:k]
		}

		switch event_name {
		case "start":
			target.start_event_obj = event_name_obj
		case "end":
			target.end_event_obj = event_name_obj
		case "start-ns":
			target.start_ns_event_obj = event_name_obj
			capi.SetNamespaceDeclHandler(
				self.parser,
				expat_start_ns_handler,
				expat_end_ns_handler)
		case "end-ns":
			target.end_ns_event_obj = event_name_obj
			capi.SetNamespaceDeclHandler(
				self.parser,
				expat_start_ns_handler,
				expat_end_ns_handler)
		case "comment":
			target.comment_event_obj = event_name_obj
			capi.SetCommentHandler(
				self.parser,
				expat_comment_handler)
		case "pi":
			target.pi_event_obj = event_name_obj
			capi.SetProcessingInstructionHandler(
				self.parser,
				expat_pi_handler)
		default:
			PyErr_Format(ts, PyExc_ValueError, "unknown event '%s'", event_name)
			return NULL
		}
	}

	return Py_None
}

// xmlparser_members are the members of XMLParser: {"entity", _Py_T_OBJECT,
// offsetof(XMLParserObject, entity), Py_READONLY} and the same for target.
var xmlparser_members = []PyMemberDef{
	readonlyObjectMember("entity", func(self *XMLParserObject) *Value { return &self.entity }),
	readonlyObjectMember("target", func(self *XMLParserObject) *Value { return &self.target }),
}

// readonlyObjectMember returns a member of type _Py_T_OBJECT with
// Py_READONLY: NULL reads as None.
func readonlyObjectMember[T any](name string, field func(*T) *Value) PyMemberDef {
	m := objectMember(name, field, "")
	m.Set = nil
	m.Flags |= Py_READONLY
	m.ReadOnly = true
	return m
}

func xmlparser_version_getter(ts *ThreadState, op Value, closure any) Value {
	return PyUnicode_FromFormat(ts,
		"Expat %d.%d.%d", expat.XMLMajorVersion,
		expat.XMLMinorVersion, expat.XMLMicroVersion)
}

var xmlparser_getsetlist = []PyGetSetDef{
	{Name: "version", Get: xmlparser_version_getter},
}

var element_methods = []PyMethodDef{
	{MlName: "clear", MlMeth: methNoargs(_elementtree_Element_clear), MlFlags: METH_NOARGS, MlDoc: _elementtree_Element_clear__doc__},

	{MlName: "get", MlMeth: methFastcallKw(_elementtree_Element_get), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _elementtree_Element_get__doc__},
	{MlName: "set", MlMeth: methFastcall(_elementtree_Element_set), MlFlags: METH_FASTCALL, MlDoc: _elementtree_Element_set__doc__},

	{MlName: "find", MlMeth: methMethod(_elementtree_Element_find), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _elementtree_Element_find__doc__},
	{MlName: "findtext", MlMeth: methMethod(_elementtree_Element_findtext), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _elementtree_Element_findtext__doc__},
	{MlName: "findall", MlMeth: methMethod(_elementtree_Element_findall), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _elementtree_Element_findall__doc__},

	{MlName: "append", MlMeth: methMethod(_elementtree_Element_append), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _elementtree_Element_append__doc__},
	{MlName: "extend", MlMeth: methMethod(_elementtree_Element_extend), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _elementtree_Element_extend__doc__},
	{MlName: "insert", MlMeth: methFastcall(_elementtree_Element_insert), MlFlags: METH_FASTCALL, MlDoc: _elementtree_Element_insert__doc__},
	{MlName: "remove", MlMeth: methO(_elementtree_Element_remove), MlFlags: METH_O, MlDoc: _elementtree_Element_remove__doc__},

	{MlName: "iter", MlMeth: methMethod(_elementtree_Element_iter), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _elementtree_Element_iter__doc__},
	{MlName: "itertext", MlMeth: methMethod(_elementtree_Element_itertext), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _elementtree_Element_itertext__doc__},
	{MlName: "iterfind", MlMeth: methMethod(_elementtree_Element_iterfind), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _elementtree_Element_iterfind__doc__},

	{MlName: "items", MlMeth: methNoargs(_elementtree_Element_items), MlFlags: METH_NOARGS, MlDoc: _elementtree_Element_items__doc__},
	{MlName: "keys", MlMeth: methNoargs(_elementtree_Element_keys), MlFlags: METH_NOARGS, MlDoc: _elementtree_Element_keys__doc__},

	{MlName: "makeelement", MlMeth: methMethod(_elementtree_Element_makeelement), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _elementtree_Element_makeelement__doc__},

	{MlName: "__copy__", MlMeth: methMethod(_elementtree_Element___copy__), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _elementtree_Element___copy____doc__},
	{MlName: "__deepcopy__", MlMeth: methO(_elementtree_Element___deepcopy__), MlFlags: METH_O, MlDoc: _elementtree_Element___deepcopy____doc__},
	{MlName: "__sizeof__", MlMeth: methNoargs(_elementtree_Element___sizeof__), MlFlags: METH_NOARGS, MlDoc: _elementtree_Element___sizeof____doc__},
	{MlName: "__getstate__", MlMeth: methNoargs(_elementtree_Element___getstate__), MlFlags: METH_NOARGS, MlDoc: _elementtree_Element___getstate____doc__},
	{MlName: "__setstate__", MlMeth: methMethod(_elementtree_Element___setstate__), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _elementtree_Element___setstate____doc__},
}

var element_getsetlist = []PyGetSetDef{
	{Name: "tag",
		Get: element_tag_getter,
		Set: element_tag_setter,
		Doc: "A string identifying what kind of data this element represents"},
	{Name: "text",
		Get: element_text_getter,
		Set: element_text_setter,
		Doc: "A string of text directly after the start tag, or None"},
	{Name: "tail",
		Get: element_tail_getter,
		Set: element_tail_setter,
		Doc: "A string of text directly after the end tag, or None"},
	{Name: "attrib",
		Get: element_attrib_getter,
		Set: element_attrib_setter,
		Doc: "A dictionary containing the element's attributes"},
}

var treebuilder_methods = []PyMethodDef{
	{MlName: "data", MlMeth: methO(_elementtree_TreeBuilder_data), MlFlags: METH_O, MlDoc: _elementtree_TreeBuilder_data__doc__},
	{MlName: "start", MlMeth: methFastcall(_elementtree_TreeBuilder_start), MlFlags: METH_FASTCALL, MlDoc: _elementtree_TreeBuilder_start__doc__},
	{MlName: "end", MlMeth: methO(_elementtree_TreeBuilder_end), MlFlags: METH_O, MlDoc: _elementtree_TreeBuilder_end__doc__},
	{MlName: "comment", MlMeth: methO(_elementtree_TreeBuilder_comment), MlFlags: METH_O, MlDoc: _elementtree_TreeBuilder_comment__doc__},
	{MlName: "pi", MlMeth: methFastcall(_elementtree_TreeBuilder_pi), MlFlags: METH_FASTCALL, MlDoc: _elementtree_TreeBuilder_pi__doc__},
	{MlName: "close", MlMeth: methNoargs(_elementtree_TreeBuilder_close), MlFlags: METH_NOARGS, MlDoc: _elementtree_TreeBuilder_close__doc__},
}

var xmlparser_methods = []PyMethodDef{
	{MlName: "feed", MlMeth: methO(_elementtree_XMLParser_feed), MlFlags: METH_O, MlDoc: _elementtree_XMLParser_feed__doc__},
	{MlName: "close", MlMeth: methNoargs(_elementtree_XMLParser_close), MlFlags: METH_NOARGS, MlDoc: _elementtree_XMLParser_close__doc__},
	{MlName: "flush", MlMeth: methNoargs(_elementtree_XMLParser_flush), MlFlags: METH_NOARGS, MlDoc: _elementtree_XMLParser_flush__doc__},
	{MlName: "_parse_whole", MlMeth: methO(_elementtree_XMLParser__parse_whole), MlFlags: METH_O, MlDoc: _elementtree_XMLParser__parse_whole__doc__},
	{MlName: "_setevents", MlMeth: methFastcall(_elementtree_XMLParser__setevents), MlFlags: METH_FASTCALL, MlDoc: _elementtree_XMLParser__setevents__doc__},
}

/* ==================================================================== */
/* python module interface */

var _elementtree_functions = []PyMethodDef{
	{MlName: "SubElement", MlMeth: methVarargsKw(subelement), MlFlags: METH_VARARGS | METH_KEYWORDS},
	{MlName: "_set_factories", MlMeth: methFastcall(_elementtree__set_factories), MlFlags: METH_FASTCALL, MlDoc: _elementtree__set_factories__doc__},
}

// module_exec_link is the part of module_exec that finds what the state
// needs of other modules.
func module_exec_link(ts *ThreadState, st *elementtreestate) int {
	deepcopy_obj := PyImport_ImportModuleAttrString(ts, "copy", "deepcopy")
	if deepcopy_obj.IsNULL() {
		return -1
	}

	elementpath_obj := PyImport_ImportModule(ts, "xml.etree.ElementPath")
	if elementpath_obj.IsNULL() {
		return -1
	}

	/* link against pyexpat */
	expat_capsule := PyImport_ImportModuleAttrString(ts, "pyexpat", "expat_CAPI")
	if expat_capsule.IsNULL() {
		return -1
	}
	p := PyCapsule_GetPointer(ts, expat_capsule, cstr(PyExpat_CAPSULE_NAME))
	capi, _ := p.(*pyexpatCAPI)
	if capi == nil {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_ImportError, "pyexpat version is incompatible")
		}
		return -1
	}
	/* check that it's usable */
	if capi.magic != PyExpat_CAPI_MAGIC ||
		capi.size < sizeofPyExpatCAPI ||
		capi.MAJOR_VERSION != expat.XMLMajorVersion ||
		capi.MINOR_VERSION != expat.XMLMinorVersion ||
		capi.MICRO_VERSION != expat.XMLMicroVersion {
		PyErr_SetString(ts, PyExc_ImportError,
			"pyexpat version is incompatible")
		return -1
	}
	st.deepcopy_obj = deepcopy_obj
	st.elementpath_obj = elementpath_obj
	st.expat_capsule = expat_capsule
	st.expat_capi = capi
	return 0
}

func module_exec(ts *ThreadState, m Value) int {
	st := elementtree_get_state(ts)
	if st == nil {
		return -1
	}
	PyModule_SetState(m, st)

	/* Initialize object types: static types, readied at start-up */

	if PyModule_AddObjectRef(ts, m, "ParseError", st.parseerror_obj) < 0 {
		return -1
	}

	for _, t := range []*TypeObject{
		st.Element_Type,
		st.TreeBuilder_Type,
		st.XMLParser_Type,
	} {
		if PyModule_AddType(ts, m, t) < 0 {
			return -1
		}
	}

	return 0
}

var elementtreemodule = PyModuleDef{
	MName:    "_elementtree",
	MMethods: _elementtree_functions,
	MExec:    module_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__elementtree makes the _elementtree module.
func PyInit__elementtree(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &elementtreemodule)
}

// ElementType is xml.etree.ElementTree.Element, ElementIterType
// _elementtree._element_iterator, TreeBuilderType
// xml.etree.ElementTree.TreeBuilder and XMLParserType
// xml.etree.ElementTree.XMLParser.
var ElementType, ElementIterType, TreeBuilderType, XMLParserType TypeObject

var element_slots = TypeSlots{
	PySequenceMethods: PySequenceMethods{
		SqLength:  element_length,
		SqItem:    element_getitem,
		SqAssItem: element_setitem,
	},
	PyNumberMethods: PyNumberMethods{
		NbBool: element_bool,
	},
	PyMappingMethods: PyMappingMethods{
		MpLength:       element_length,
		MpSubscript:    element_subscr,
		MpAssSubscript: element_ass_subscr,
	},
}

func init() {
	// elementiter_spec and elementiter_slots.
	ElementIterType = TypeObject{
		/* Using the module's name since the pure-Python implementation does not
		   have such a type. */
		TpName:      "_elementtree._element_iterator",
		specSlots:   true,
		TpBasicsize: 64, // sizeof(ElementIterObject)
		TpIter:      PyObject_SelfIter,
		TpIternext:  elementiter_next,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_DISALLOW_INSTANTIATION,
		layout: layoutOf[ElementIterObject](0),
	}

	// element_spec and element_slots.
	ElementType = TypeObject{
		TpName:           "xml.etree.ElementTree.Element",
		specSlots:        true,
		TpBasicsize:      sizeofElementObject,
		TpRepr:           element_repr,
		TpGetattro:       PyObject_GenericGetAttr,
		TpMethods:        element_methods,
		TpGetset:         element_getsetlist,
		TpInit:           element_init,
		TpNew:            element_new,
		TpVectorcall:     elementVectorcall,
		TpWeaklistoffset: 48, // offsetof(ElementObject, weakreflist): element_members
		TypeSlots:        &element_slots,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOfWeak(0, func(e *ElementObject) **weakrefList { return &e.weakreflist }),
	}

	// treebuilder_spec and treebuilder_slots.
	TreeBuilderType = TypeObject{
		TpName:      "xml.etree.ElementTree.TreeBuilder",
		specSlots:   true,
		TpBasicsize: 168, // sizeof(TreeBuilderObject)
		TpMethods:   treebuilder_methods,
		TpInit:      _elementtree_TreeBuilder___init__,
		TpNew:       treebuilder_new,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
		layout:      layoutOf[TreeBuilderObject](0),
	}

	// xmlparser_spec and xmlparser_slots.
	XMLParserType = TypeObject{
		TpName:      "xml.etree.ElementTree.XMLParser",
		specSlots:   true,
		TpBasicsize: 136, // sizeof(XMLParserObject)
		TpMethods:   xmlparser_methods,
		TpMembers:   xmlparser_members,
		TpGetset:    xmlparser_getsetlist,
		TpInit:      _elementtree_XMLParser___init__,
		TpNew:       xmlparser_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[XMLParserObject](0),
	}

	registerStaticType(&ElementIterType)
	registerStaticType(&ElementType)
	registerStaticType(&TreeBuilderType)
	registerStaticType(&XMLParserType)

	PyImport_AppendInittab("_elementtree", PyInit__elementtree)
}
