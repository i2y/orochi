// Translates Objects/structseq.c, Objects/clinic/structseq.c.h,
// Include/structseq.h and Include/internal/pycore_structseq.h of CPython
// 3.15.3: struct sequences, the named tuples that C code makes
// (sys.flags, sys.version_info, time.struct_time, ...).
//
// orochi: a struct sequence is a PyStructSequence, whose obItem holds all
// its fields and whose tuple part (ObItem) is the first n_sequence_fields
// of them; CPython keeps the hidden fields in ob_item past ob_size. Left
// out: structseq_traverse and structseq_dealloc (Go's collector) and
// _PyStructSequence_FiniBuiltin (static types live as long as the
// process). The static struct sequence types of the runtime are readied
// with the other static types, once per process (see
// _PyStructSequence_InitBuiltinWithFlags). PyType_FromSpecWithBases is
// only in the build with the _test modules (typeslots_testcapi.go), so
// _PyStructSequence_NewType makes its heap type itself
// (structseq_type_from_spec).

package vm

import (
	"strings"
)

// PyStructSequence_Field describes a field of a struct sequence.
type PyStructSequence_Field struct {
	Name string
	Doc  string
}

// PyStructSequence_Desc describes a struct sequence type: its name, its
// doc, its fields, and how many of them are items of the tuple.
// orochi: Fields is a slice, where C's array ends with a field whose name
// is NULL.
type PyStructSequence_Desc struct {
	Name        string
	Doc         string
	Fields      []PyStructSequence_Field
	NInSequence int
}

// PyStructSequence is a struct sequence (CPython's typedef of
// PyTupleObject). orochi: obItem holds all the fields, and the tuple's
// ObItem is obItem[:n_sequence_fields], so that the code of tuple sees the
// visible fields only, as ob_size makes CPython's.
type PyStructSequence struct {
	TupleObject
	obItem []Value
}

// structseqLayout is the layout of the instances of struct sequence
// types.
var structseqLayout = layoutOf[PyStructSequence](0)

// The sizes of CPython's 64-bit builds that struct sequence types keep in
// tp_basicsize and tp_itemsize: sizeof(PyObject *), sizeof(PyStructSequence)
// (sizeof(PyTupleObject): the header, ob_size, ob_hash and ob_item[1]) and
// offsetof(PyStructSequence, ob_item). orochi: they give __basicsize__,
// __itemsize__ and __sizeof__ CPython's values, and get_real_size counts
// the hidden fields from them as CPython does.
const (
	sizeofPyObjectPtr                = 8
	sizeofPyStructSequence           = 40
	offsetofPyStructSequenceObItem   = 32
	structseqHiddenFieldsPerPtrBytes = sizeofPyObjectPtr
)

const (
	visible_length_key = "n_sequence_fields"
	real_length_key    = "n_fields"
	unnamed_fields_key = "n_unnamed_fields"
	match_args_key     = "__match_args__"
)

// Fields with this name have only a field index, not a field name.
// They are only allowed for indices < n_visible_fields.
//
// orochi: C compares the pointer, Go the string: a field that names
// itself "unnamed field" with a string of its own is unnamed here too (no
// field name of CPython's has a space).
const PyStructSequence_UnnamedField = "unnamed field"

// structseqSizes are the numbers of the fields of a struct sequence type
// that its n_sequence_fields, n_fields and n_unnamed_fields say.
// orochi: see get_type_attr_as_size.
type structseqSizes struct {
	visible, real, unnamed int
}

// of returns the number that the attribute name says.
func (s *structseqSizes) of(name string) int {
	switch name {
	case visible_length_key:
		return s.visible
	case real_length_key:
		return s.real
	}
	return s.unnamed
}

func newStructseqSizes(desc *PyStructSequence_Desc, n_members, n_unnamed_members int) *structseqSizes {
	return &structseqSizes{visible: desc.NInSequence, real: n_members, unnamed: n_unnamed_members}
}

// get_type_attr_as_size returns the size that the attribute name of tp
// says, or -1 with an exception. orochi: Python code can change the
// attribute of a heap type, or put another type in the place of a struct
// sequence type; CPython then writes past the fields that it allocated.
// Here a number that is not the type's raises an exception.
func get_type_attr_as_size(ts *ThreadState, tp *TypeObject, name string) int {
	v := PyDict_GetItemWithError(ts, _PyType_GetDict(ts, tp).value(), internedValue(ts, name))
	if v.IsNULL() && PyErr_Occurred(ts) == nil {
		PyErr_Format(ts, PyExc_TypeError, "Missed attribute '%U' of type %s", internedValue(ts, name), tp.TpName)
		return -1
	}
	size := PyLong_AsSsize_t(ts, v)
	if size == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	if tp.structseq == nil {
		PyErr_Format(ts, PyExc_TypeError, "%s is not a struct sequence type", tp.TpName)
		return -1
	}
	if size != tp.structseq.of(name) {
		PyErr_Format(ts, PyExc_RuntimeError, "attribute '%U' of type %s was changed", internedValue(ts, name), tp.TpName)
		return -1
	}
	return size
}

// VISIBLE_SIZE is Py_SIZE(op): the number of the fields that are items.
func VISIBLE_SIZE(op Value) int { return len(asTuple(op).ObItem) }

// VISIBLE_SIZE_TP is the type's n_sequence_fields.
func VISIBLE_SIZE_TP(ts *ThreadState, tp *TypeObject) int {
	return get_type_attr_as_size(ts, tp, visible_length_key)
}

// REAL_SIZE_TP is the type's n_fields.
func REAL_SIZE_TP(ts *ThreadState, tp *TypeObject) int {
	return get_type_attr_as_size(ts, tp, real_length_key)
}

// REAL_SIZE is the number of the fields of op.
func REAL_SIZE(op Value) int { return get_real_size(op) }

// UNNAMED_FIELDS_TP is the type's n_unnamed_fields.
func UNNAMED_FIELDS_TP(ts *ThreadState, tp *TypeObject) int {
	return get_type_attr_as_size(ts, tp, unnamed_fields_key)
}

// UNNAMED_FIELDS is the n_unnamed_fields of the type of op.
func UNNAMED_FIELDS(ts *ThreadState, op Value) int { return UNNAMED_FIELDS_TP(ts, Py_TYPE(op)) }

func get_real_size(op Value) int {
	// Compute the real size from the visible size (i.e., Py_SIZE()) and the
	// number of non-sequence fields accounted for in tp_basicsize.
	hidden := Py_TYPE(op).TpBasicsize - offsetofPyStructSequenceObItem
	return VISIBLE_SIZE(op) + hidden/structseqHiddenFieldsPerPtrBytes
}

// PyStructSequence_New returns a new struct sequence of type, whose fields
// are NULL until the caller sets them.
func PyStructSequence_New(ts *ThreadState, typ *TypeObject) Value {
	size := REAL_SIZE_TP(ts, typ)
	if size < 0 {
		return NULL
	}
	vsize := VISIBLE_SIZE_TP(ts, typ)
	if vsize < 0 {
		return NULL
	}

	obj := &PyStructSequence{}
	obj.ObType = typ
	obj.obItem = make([]Value, size)
	obj.obHash = -1 // _PyTuple_RESET_HASH_CACHE
	// Hack the size of the variable object, so invisible fields don't
	// appear to Python code.
	obj.ObItem = obj.obItem[:vsize:vsize]
	return valueOf(obj)
}

// PyStructSequence_SetItem sets field index of op to value.
func PyStructSequence_SetItem(op Value, index int, value Value) {
	cast[PyStructSequence](op.O).obItem[index] = value
}

// PyStructSequence_GetItem returns field index of op.
func PyStructSequence_GetItem(op Value, index int) Value {
	return cast[PyStructSequence](op.O).obItem[index]
}

// PyStructSequence_SET_ITEM and PyStructSequence_GET_ITEM are the macros
// of Include/structseq.h.
func PyStructSequence_SET_ITEM(op Value, index int, value Value) {
	PyStructSequence_SetItem(op, index, value)
}

func PyStructSequence_GET_ITEM(op Value, index int) Value {
	return PyStructSequence_GetItem(op, index)
}

var structseq_new_parser = _PyArg_Parser{
	keywords: []string{"sequence", "dict"},
	fname:    "structseq",
}

// structseq_new is the tp_new of struct sequence types (Argument Clinic's
// parsing of structseq.__new__(sequence, dict={})).
func structseq_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var argsbuf [2]Value
	nargs := len(args.ObItem)
	noptargs := nargs - 1
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var dict Value

	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &structseq_new_parser,
		1 /*minpos*/, 2 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if fastargs == nil {
		return NULL
	}
	arg := fastargs[0]
	if noptargs != 0 {
		dict = fastargs[1]
	}
	return structseq_new_impl(ts, typ, arg, dict)
}

func structseq_new_impl(ts *ThreadState, typ *TypeObject, arg, dict Value) Value {
	min_len := VISIBLE_SIZE_TP(ts, typ)
	if min_len < 0 {
		return NULL
	}
	max_len := REAL_SIZE_TP(ts, typ)
	if max_len < 0 {
		return NULL
	}
	n_unnamed_fields := UNNAMED_FIELDS_TP(ts, typ)
	if n_unnamed_fields < 0 {
		return NULL
	}

	arg = PySequence_Fast(ts, arg, "constructor requires a sequence")

	if arg.IsNULL() {
		return NULL
	}

	if !dict.IsNULL() && !PyDict_Check(dict) {
		return PyErr_Format(ts, PyExc_TypeError, "%.500s() takes a dict as second arg, if any", typ.TpName)
	}

	items := PySequence_Fast_ITEMS(arg)
	length := len(items)
	if min_len != max_len {
		if length < min_len {
			return PyErr_Format(ts, PyExc_TypeError,
				"%.500s() takes an at least %zd-sequence (%zd-sequence given)",
				typ.TpName, min_len, length)
		}

		if length > max_len {
			return PyErr_Format(ts, PyExc_TypeError,
				"%.500s() takes an at most %zd-sequence (%zd-sequence given)",
				typ.TpName, max_len, length)
		}
	} else {
		if length != min_len {
			return PyErr_Format(ts, PyExc_TypeError,
				"%.500s() takes a %zd-sequence (%zd-sequence given)",
				typ.TpName, min_len, length)
		}
	}

	res := PyStructSequence_New(ts, typ)
	if res.IsNULL() {
		return NULL
	}
	resItems := cast[PyStructSequence](res.O).obItem
	for i := 0; i < length; i++ {
		v := items[i]
		resItems[i] = v
	}
	if !dict.IsNULL() && PyDict_GET_SIZE(asDict(dict)) > 0 {
		n_found_keys := 0
		for i := length; i < max_len; i++ {
			var ob Value
			name := typ.TpMembers[i-n_unnamed_fields].Name
			if PyDict_GetItemStringRef(ts, dict, name, &ob) < 0 {
				return NULL
			}
			if ob.IsNULL() {
				ob = Py_None
			} else {
				n_found_keys++
			}
			resItems[i] = ob
		}
		if PyDict_GET_SIZE(asDict(dict)) > n_found_keys {
			return PyErr_Format(ts, PyExc_TypeError,
				"%.500s() got duplicate or unexpected field name(s)",
				typ.TpName)
		}
	} else {
		for i := length; i < max_len; i++ {
			resItems[i] = Py_None
		}
	}

	return res
}

// structseq_repr is repr() of a struct sequence: its type's name and its
// visible fields with their names.
func structseq_repr(ts *ThreadState, op Value) Value {
	if _Py_CheckVisits(ts, VISIBLE_SIZE(op)) {
		return NULL
	}
	typ := Py_TYPE(op)

	// count 5 characters per item: "x=1, "
	type_name_len := len(typ.TpName)
	prealloc := type_name_len + 1 + VISIBLE_SIZE(op)*5 + 1
	writer := PyUnicodeWriter_Create(ts, prealloc)
	if writer == nil {
		return NULL
	}
	error_ := func() Value {
		PyUnicodeWriter_Discard(writer)
		return NULL
	}

	// Write "typename("
	if PyUnicodeWriter_WriteUTF8(ts, writer, typ.TpName) < 0 {
		return error_()
	}
	if PyUnicodeWriter_WriteChar(ts, writer, '(') < 0 {
		return error_()
	}

	for i := 0; i < VISIBLE_SIZE(op); i++ {
		if i > 0 {
			// Write ", "
			if PyUnicodeWriter_WriteChar(ts, writer, ',') < 0 {
				return error_()
			}
			if PyUnicodeWriter_WriteChar(ts, writer, ' ') < 0 {
				return error_()
			}
		}

		// Write name
		// orochi: TpMembers has no sentinel; past the last member, C reads
		// the sentinel's NULL name.
		if i >= len(typ.TpMembers) {
			PyErr_Format(ts, PyExc_SystemError,
				"In structseq_repr(), member %zd name is NULL for type %.500s", i, typ.TpName)
			return error_()
		}
		name_utf8 := typ.TpMembers[i].Name
		if PyUnicodeWriter_WriteUTF8(ts, writer, name_utf8) < 0 {
			return error_()
		}

		// Write "=" + repr(value)
		if PyUnicodeWriter_WriteChar(ts, writer, '=') < 0 {
			return error_()
		}
		value := PyStructSequence_GetItem(op, i)
		if PyUnicodeWriter_WriteRepr(ts, writer, value) < 0 {
			return error_()
		}
	}

	if PyUnicodeWriter_WriteChar(ts, writer, ')') < 0 {
		return error_()
	}

	return PyUnicodeWriter_Finish(ts, writer)
}

// structseq_reduce is __reduce__ of a struct sequence: its type and the
// arguments of structseq_new, the visible fields and a dict of the others.
func structseq_reduce(ts *ThreadState, op Value) Value {
	self := cast[PyStructSequence](op.O)

	n_fields := REAL_SIZE(op)
	if n_fields < 0 {
		return NULL
	}
	n_visible_fields := VISIBLE_SIZE(op)
	n_unnamed_fields := UNNAMED_FIELDS(ts, op)
	if n_unnamed_fields < 0 {
		return NULL
	}
	tup := _PyTuple_FromArray(self.obItem[:n_visible_fields])

	dict := PyDict_New()

	for i := n_visible_fields; i < n_fields; i++ {
		n := Py_TYPE(op).TpMembers[i-n_unnamed_fields].Name
		if PyDict_SetItemString(ts, dict, n, self.obItem[i]) < 0 {
			return NULL
		}
	}

	// orochi: Py_BuildValue("(O(OO))", Py_TYPE(self), tup, dict).
	return PyTuple_Pack(typeValue(Py_TYPE(op)), PyTuple_Pack(tup.value(), dict))
}

// structseq_replace is __replace__ of a struct sequence: a copy whose
// fields named by the keyword arguments have their values.
func structseq_replace(ts *ThreadState, op Value, args *TupleObject, kwargs *DictObject) Value {
	self := cast[PyStructSequence](op.O)

	if !_PyArg_NoPositional(ts, "__replace__", args) {
		return NULL
	}

	n_fields := REAL_SIZE(op)
	if n_fields < 0 {
		return NULL
	}
	n_unnamed_fields := UNNAMED_FIELDS(ts, op)
	if n_unnamed_fields < 0 {
		return NULL
	}
	if n_unnamed_fields > 0 {
		return PyErr_Format(ts, PyExc_TypeError,
			"__replace__() is not supported for %.500s because it has unnamed field(s)",
			Py_TYPE(op).TpName)
	}

	resultValue := PyStructSequence_New(ts, Py_TYPE(op))
	if resultValue.IsNULL() {
		return NULL
	}
	result := cast[PyStructSequence](resultValue.O)

	if kwargs != nil {
		// We do not support types with unnamed fields, so we can iterate
		// over i >= n_visible_fields case without slicing with
		// (i - n_unnamed_fields).
		for i := 0; i < n_fields; i++ {
			var ob Value
			// orochi: PyDict_PopString(kwargs, name, &ob).
			if PyDict_Pop(ts, kwargs.value(), PyUnicode_FromString(Py_TYPE(op).TpMembers[i].Name), &ob) < 0 {
				return NULL
			}
			if ob.IsNULL() {
				ob = self.obItem[i]
			}
			result.obItem[i] = ob
		}
		// Check if there are any unexpected fields.
		if PyDict_GET_SIZE(kwargs) > 0 {
			names := PyDict_Keys(ts, kwargs.value())
			if !names.IsNULL() {
				PyErr_Format(ts, PyExc_TypeError, "Got unexpected field name(s): %R", names)
			}
			return NULL
		}
	} else {
		// Just create a copy of the original.
		for i := 0; i < n_fields; i++ {
			result.obItem[i] = self.obItem[i]
		}
	}

	return resultValue
}

var structseq_methods = []PyMethodDef{
	{MlName: "__reduce__", MlMeth: methNoargs(structseq_reduce), MlFlags: METH_NOARGS},
	{MlName: "__replace__", MlMeth: methVarargsKw(structseq_replace), MlFlags: METH_VARARGS | METH_KEYWORDS,
		MlDoc: "__replace__($self, /, **changes)\n--\n\n" +
			"Return a copy of the structure with new values for the specified fields."},
}

func count_members(desc *PyStructSequence_Desc, n_unnamed_members *int) int {
	*n_unnamed_members = 0
	i := 0
	for ; i < len(desc.Fields); i++ {
		if desc.Fields[i].Name == PyStructSequence_UnnamedField {
			(*n_unnamed_members)++
		}
	}
	return i
}

func initialize_structseq_dict(ts *ThreadState, desc *PyStructSequence_Desc, dict *DictObject,
	n_members, n_unnamed_members int) int {
	SET_DICT_FROM_SIZE := func(key string, value int) int {
		v := PyLong_FromSsize_t(value)
		return PyDict_SetItemString(ts, dict.value(), key, v)
	}

	if SET_DICT_FROM_SIZE(visible_length_key, desc.NInSequence) < 0 {
		return -1
	}
	if SET_DICT_FROM_SIZE(real_length_key, n_members) < 0 {
		return -1
	}
	if SET_DICT_FROM_SIZE(unnamed_fields_key, n_unnamed_members) < 0 {
		return -1
	}

	// Prepare and set __match_args__
	keys := make([]Value, desc.NInSequence)
	k := 0
	for i := 0; i < desc.NInSequence; i++ {
		if desc.Fields[i].Name == PyStructSequence_UnnamedField {
			continue
		}
		new_member := PyUnicode_FromString(desc.Fields[i].Name)
		keys[k] = new_member
		k++
	}

	// _PyTuple_Resize(&keys, k)
	keys = keys[:k]

	if PyDict_SetItemString(ts, dict.value(), match_args_key, tupleFromSlice(keys).value()) < 0 {
		return -1
	}

	return 0
}

func initialize_members(desc *PyStructSequence_Desc, n_members, n_unnamed_members int) []PyMemberDef {
	members := make([]PyMemberDef, n_members-n_unnamed_members)

	k := 0
	for i := 0; i < n_members; i++ {
		if desc.Fields[i].Name == PyStructSequence_UnnamedField {
			continue
		}

		// The names and docstrings in these MemberDefs are statically
		// allocated so it is expected that they'll outlive the MemberDef
		members[k] = structseqMember(desc.Fields[i].Name, i, desc.Fields[i].Doc)
		k++
	}

	return members
}

// structseqMember returns the member of type _Py_T_OBJECT, flags
// Py_READONLY, whose offset is offsetof(PyStructSequence, ob_item) +
// i * sizeof(PyObject*): field i of the struct sequence, read as None when
// it is NULL.
func structseqMember(name string, i int, doc string) PyMemberDef {
	return PyMemberDef{
		Name: name,
		Get: func(ts *ThreadState, obj Value) Value {
			v := cast[PyStructSequence](obj.O).obItem[i]
			if v.IsNULL() {
				return Py_None
			}
			return v
		},
		Flags:    Py_READONLY,
		Doc:      doc,
		ReadOnly: true,
	}
}

func initialize_static_fields(typ *TypeObject, desc *PyStructSequence_Desc, tp_members []PyMemberDef,
	n_members int, tp_flags uint64) {
	typ.TpName = desc.Name
	// Account for hidden members in tp_basicsize because they are not
	// included in the variable size.
	n_hidden := n_members - desc.NInSequence
	typ.TpBasicsize = sizeofPyStructSequence + (n_hidden-1)*sizeofPyObjectPtr
	typ.TpItemsize = sizeofPyObjectPtr
	typ.TpRepr = structseq_repr
	typ.TpDoc = desc.Doc
	typ.TpBase = &PyTuple_Type
	typ.TpMethods = structseq_methods
	typ.TpNew = structseq_new
	typ.TpFlags = Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | tp_flags
	typ.TpMembers = tp_members
	typ.layout = structseqLayout
}

func initialize_static_type(ts *ThreadState, typ *TypeObject, desc *PyStructSequence_Desc,
	n_members, n_unnamed_members int) int {
	// initialize_static_fields() should have been called already.
	if PyType_Ready(ts, typ) < 0 {
		return -1
	}
	typ.structseq = newStructseqSizes(desc, n_members, n_unnamed_members)

	if initialize_structseq_dict(ts, desc, _PyType_GetDict(ts, typ), n_members, n_unnamed_members) < 0 {
		return -1
	}

	return 0
}

// structseqBuiltins are the static struct sequence types that
// _PyStructSequence_RegisterBuiltin has registered; package init functions
// fill it in, and it is read only afterwards.
var structseqBuiltins = make(map[*TypeObject]bool)

// _PyStructSequence_RegisterBuiltin fills in the static type for the
// struct sequences that desc describes and adds it to the static types
// that initStaticTypes readies.
//
// orochi: this is the first half of _PyStructSequence_InitBuiltinWithFlags
// (the branch for a type that is not ready), which CPython runs when the
// main interpreter starts. Here the init functions of the files that
// define such types run it, so that the type is readied, gets its version
// tag and becomes a subclass of tuple with the other static types, once
// per process; _PyStructSequence_InitBuiltinWithFlags then finds it ready.
// The entries of the type's dict that initialize_structseq_dict sets are
// set then too, once, in the dict that the interpreters copy.
func _PyStructSequence_RegisterBuiltin(typ *TypeObject, desc *PyStructSequence_Desc, tp_flags uint64) {
	if typ.ObType == nil {
		typ.ObType = &PyType_Type
	}
	var n_unnamed_members int
	n_members := count_members(desc, &n_unnamed_members)
	members := initialize_members(desc, n_members, n_unnamed_members)
	initialize_static_fields(typ, desc, members, n_members, tp_flags)
	registerStaticType(typ)
	structseqBuiltins[typ] = true
	typ.structseq = newStructseqSizes(desc, n_members, n_unnamed_members)
	registerStaticTypeInit(func(ts *ThreadState) int {
		return initialize_structseq_dict(ts, desc, _PyType_GetDict(ts, typ), n_members, n_unnamed_members)
	})
}

// _PyStructSequence_InitBuiltinWithFlags makes the static type ready for
// the struct sequences that desc describes, with the type flags tp_flags,
// in the interpreter of ts.
//
// orochi: static types are shared by the interpreters and ready once per
// process, so the dict entries that CPython sets in each interpreter's
// dict of the type (initialize_structseq_dict) are set once, when the
// static types are ready (_PyStructSequence_RegisterBuiltin), and the type
// must have been registered so.
func _PyStructSequence_InitBuiltinWithFlags(ts *ThreadState, typ *TypeObject, desc *PyStructSequence_Desc,
	tp_flags uint64) int {
	if typ.ObType == nil {
		typ.ObType = &PyType_Type
	}
	var n_unnamed_members int
	n_members := count_members(desc, &n_unnamed_members)

	if typ.TpFlags&Py_TPFLAGS_READY == 0 {
		members := initialize_members(desc, n_members, n_unnamed_members)
		initialize_static_fields(typ, desc, members, n_members, tp_flags)
	}

	// orochi: _PyStaticType_InitBuiltin readies a static builtin type in
	// each interpreter; here a static type is ready once (PyType_Ready
	// returns at once for a ready type).
	if PyType_Ready(ts, typ) < 0 {
		PyErr_Format(ts, PyExc_RuntimeError, "Can't initialize builtin type %s", desc.Name)
		return -1
	}

	if !structseqBuiltins[typ] {
		panic("orochi: the static struct sequence type " + desc.Name + " is not registered with _PyStructSequence_RegisterBuiltin")
	}

	return 0
}

// _PyStructSequence_InitBuiltin is _PyStructSequence_InitBuiltinWithFlags
// with no flags.
func _PyStructSequence_InitBuiltin(ts *ThreadState, typ *TypeObject, desc *PyStructSequence_Desc) int {
	return _PyStructSequence_InitBuiltinWithFlags(ts, typ, desc, 0)
}

// PyStructSequence_InitType2 makes the static type typ the type of the
// struct sequences that desc describes.
func PyStructSequence_InitType2(ts *ThreadState, typ *TypeObject, desc *PyStructSequence_Desc) int {
	// PyTypeObject has already been initialized
	// orochi: C checks Py_REFCNT(type) != 0, which the Py_INCREF of
	// initialize_static_type makes true; here the type is ready.
	if typ.TpFlags&Py_TPFLAGS_READY != 0 {
		PyErr_BadInternalCall(ts)
		return -1
	}

	var n_unnamed_members int
	n_members := count_members(desc, &n_unnamed_members)
	members := initialize_members(desc, n_members, n_unnamed_members)
	initialize_static_fields(typ, desc, members, n_members, 0)
	if typ.ObType == nil {
		typ.ObType = &PyType_Type // orochi: C's static type has PyType_Type in its header
	}
	if initialize_static_type(ts, typ, desc, n_members, n_unnamed_members) < 0 {
		return -1
	}
	return 0
}

// PyStructSequence_InitType is PyStructSequence_InitType2 ignoring errors.
func PyStructSequence_InitType(ts *ThreadState, typ *TypeObject, desc *PyStructSequence_Desc) {
	_ = PyStructSequence_InitType2(ts, typ, desc)
}

// _PyStructSequence_NewType returns a new heap type for the struct
// sequences that desc describes, with the type flags tp_flags.
func _PyStructSequence_NewType(ts *ThreadState, desc *PyStructSequence_Desc, tp_flags uint64) *TypeObject {
	// Initialize MemberDefs
	var n_unnamed_members int
	n_members := count_members(desc, &n_unnamed_members)
	members := initialize_members(desc, n_members, n_unnamed_members)

	// Initialize Slots
	// Initialize Spec
	// The name in this PyType_Spec is statically allocated so it is
	// expected that it'll outlive the PyType_Spec
	hidden := n_members - desc.NInSequence
	basicsize := sizeofPyStructSequence + (hidden-1)*sizeofPyObjectPtr
	itemsize := sizeofPyObjectPtr
	flags := Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | tp_flags

	typ := structseq_type_from_spec(ts, desc.Name, desc.Doc, basicsize, itemsize, flags, members)
	if typ == nil {
		return nil
	}

	if initialize_structseq_dict(ts, desc, _PyType_GetDict(ts, typ), n_members, n_unnamed_members) < 0 {
		return nil
	}
	typ.structseq = newStructseqSizes(desc, n_members, n_unnamed_members)

	return typ
}

// PyStructSequence_NewType returns a new heap type for the struct
// sequences that desc describes.
func PyStructSequence_NewType(ts *ThreadState, desc *PyStructSequence_Desc) *TypeObject {
	return _PyStructSequence_NewType(ts, desc, 0)
}

// structseq_type_from_spec makes the heap type that
// PyType_FromSpecWithBases(&spec, (PyObject *)&PyTuple_Type) makes from the
// spec of _PyStructSequence_NewType: its name, basicsize, itemsize and
// flags, and the slots Py_tp_repr (structseq_repr), Py_tp_doc (doc),
// Py_tp_methods (structseq_methods), Py_tp_new (structseq_new) and
// Py_tp_members (members).
//
// orochi: PyType_FromSpecWithBases (PyType_FromMetaclass of
// Objects/typeobject.c) is translated for the build with the tag testcapi
// only (typeslots_testcapi.go); this follows PyType_FromMetaclass's steps
// for this spec, in its order. Left out are the steps that this spec never takes: the
// __weaklistoffset__, __dictoffset__ and __vectorcalloffset__ members
// (no field of a struct sequence has those names), Py_RELATIVE_OFFSET,
// the Py_tp_base(s) and Py_tp_token slots, metaclasses (the bases are
// tuple, whose metaclass is type) and check_basicsize_includes_size_and_offsets
// (the sizes are right by construction). The Py_tp_dealloc and
// Py_tp_traverse slots disappear with reference counting.
func structseq_type_from_spec(ts *ThreadState, specName, specDoc string, specBasicsize, specItemsize int,
	specFlags uint64, members []PyMemberDef) *TypeObject {
	// Prepare the type name and qualname
	s := specName
	if i := strings.LastIndexByte(specName, '.'); i >= 0 {
		s = specName[i+1:]
	}
	ht_name := asStr(PyUnicode_FromString(s))

	// Get a tuple of bases.
	bases := asTuple(PyTuple_Pack(typeValue(&PyTuple_Type)))

	// If this is an immutable type, check if all bases are also immutable,
	// and (for now) fire a deprecation warning if not.
	// orochi: tuple, the only base, is immutable.

	// Calculate the metaclass
	metaclass := _PyType_CalculateMetaclass(ts, &PyType_Type, bases)
	if metaclass == nil {
		return nil
	}

	// Calculate best base, and check that all bases are type objects
	base := find_best_base(ts, bases)
	if base == nil {
		return nil
	}

	// Calculate sizes
	basicsize := specBasicsize
	if basicsize == 0 {
		// Inherit
		basicsize = base.TpBasicsize
	}
	itemsize := specItemsize

	// Allocate the new type
	resValue := PyType_GenericAlloc(ts, metaclass, len(members))
	if resValue.IsNULL() {
		return nil
	}
	typ := asType(resValue)

	// The flags must be initialized early, before the GC traverses us
	typ.TpFlags = specFlags | Py_TPFLAGS_HEAPTYPE
	typ.HtModule = valueRef{}

	// Set slots we have prepared
	typ.TpBase = base
	typ.TpBases = bases
	typ.TpDoc = specDoc
	typ.HtQualname = ht_name
	typ.HtName = ht_name
	typ.TpName = specName

	// Copy the sizes
	typ.TpBasicsize = basicsize
	typ.TpItemsize = itemsize

	// Copy all the ordinary slots
	typ.TpRepr = structseq_repr
	typ.TpMethods = structseq_methods
	typ.TpNew = structseq_new
	// Move the slots to the heap type itself
	typ.TpMembers = append([]PyMemberDef(nil), members...)
	typ.layout = structseqLayout

	// Ready the type (which includes inheritance).
	//
	// After this call we should generally only touch up what's
	// accessible to Python code, like __dict__.
	if PyType_Ready(ts, typ) < 0 {
		return nil
	}

	dict := lookup_tp_dict(ts, typ)
	if typ.TpDoc != "" {
		__doc__ := PyUnicode_FromString(_PyType_DocWithoutSignature(typ.TpName, typ.TpDoc))
		if PyDict_SetItem(ts, dict.value(), _Py_ID.__doc__.value(), __doc__) < 0 {
			return nil
		}
	}

	// Set type.__module__
	r := PyDict_Contains(ts, dict.value(), _Py_ID.__module__.value())
	if r < 0 {
		return nil
	}
	if r == 0 {
		if i := strings.LastIndexByte(specName, '.'); i >= 0 {
			modname := PyUnicode_FromString(specName[:i])
			if PyDict_SetItem(ts, dict.value(), _Py_ID.__module__.value(), modname) != 0 {
				return nil
			}
		} else {
			if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
				"builtin type %.200s has no __module__ attribute", specName) != 0 {
				return nil
			}
		}
	}

	return typ
}
