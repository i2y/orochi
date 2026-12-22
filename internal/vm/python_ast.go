// Translates the fixed part of Python/Python-ast.c of CPython 3.14.6, the C
// text that Parser/asdl_c.py prints as it is: get_ast_state, the AST type
// (ast_type_init, ast_type_reduce, ast_type_replace, ast_repr), make_type,
// add_attributes, the conversions of ASDL's built-in types (ast2obj_* and
// obj2ast_* of object, constant, identifier, string and int),
// add_ast_fields, the _ast module and PyAST_mod2obj, PyAst_CheckMode,
// PyAST_obj2mod and PyAST_Check. The part generated from Parser/Python.asdl
// is zpython_ast.go (tools/asdlgen/asdl_vm.py). With _PyCompile_AstPreprocess
// of Python/compile.c, which compile() runs on trees.
//
// orochi: how this differs from CPython:
//   - ast.AST is a static type (AST_Type), shared by the interpreters and
//     immutable once ready: CPython makes it per interpreter with
//     PyType_FromSpec, which orochi does not have. So its __flags__ lack
//     Py_TPFLAGS_HEAPTYPE and have Py_TPFLAGS_IMMUTABLETYPE (setting an
//     attribute of ast.AST raises TypeError), its __module__ is not in its
//     __dict__, and its _fields, __match_args__ and _attributes go into its
//     dict once per process, when the static types are ready
//     (ast_init_type_dict), before any interpreter copies the dict. The
//     node classes are heap types that each interpreter makes by calling
//     type, as in CPython.
//   - ast_dealloc, ast_traverse and ast_clear are Go's collector's.
//   - The tree is internal/ast's, not arena-allocated C structs (see
//     tools/asdlgen/asdl_vm.py). Its identifiers and strings are Go strings
//     in generalized UTF-8 and its constants are Go values (internal/ast's
//     ConstantValue), where CPython's tree holds the objects themselves.
//     So:
//   - an optional identifier that is absent is the empty string, and an
//     empty str given for one (ImportFrom.module, alias.asname, ...) reads
//     back as None and compiles as absent;
//   - a bytes object given for a string (type_comment, Constant.kind,
//     TypeIgnore.tag), which obj2ast_string accepts, reads back as a str;
//   - obj2ast_constant turns the objects that validate_constant accepts
//     into Go values and keeps any other object as it is (a Value), which
//     _PyAST_Validate rejects as the value of a Constant. The str of an
//     Interpolation, which C does not validate, may be such an object: the
//     tree of PyCF_ONLY_AST keeps it, but internal/compiler cannot load it
//     as a constant, where CPython's compiler loads any hashable object, so
//     compile() raises SystemError for it (astCompilableConstants).
//     ast2obj_constant makes new objects, so the constants of
//     compile(tree, ..., PyCF_ONLY_AST) are equal to the tree's where
//     CPython's are the same objects, and ast2obj_identifier interns, as
//     CPython's parser does;
//   - None in a list of identifiers (Global.names, MatchClass.kwd_attrs)
//     becomes the empty string, where CPython keeps NULL and crashes.
//   - get_ast_state, ast2obj_* and obj2ast_* take the thread state, and
//     the C names that are Go keywords (the parameters type and func) take
//     an underscore at the end; the parameter ast of PyAst_CheckMode and
//     PyAST_obj2mod is ast_, as ast is the package internal/ast.

package vm

import (
	"math/big"
	"reflect"
	"unsafe"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/compiler"
)

//go:generate python3 -I ../../tools/asdlgen/asdl_vm.py ../../third_party/cpython-src/Parser zpython_ast.go

// get_ast_state returns the state of the _ast module of the interpreter of
// ts, which init_types fills in the first time, or nil with an exception
// set.
func get_ast_state(ts *ThreadState) *ast_state {
	interp := ts.interp // _PyInterpreterState_GET()
	state := &interp.ast
	if _PyOnceFlag_CallOnce(ts, &state.once, init_types, state) < 0 {
		return nil
	}
	return state
}

// AST_object is an instance of ast.AST and of the node classes.
type AST_object struct {
	Object
	dict *DictObject
}

// ast_dealloc, ast_traverse and ast_clear: Go's collector frees the
// instances and their dicts.

// ast_type_init is AST.__init__: it sets the fields given by position and
// by keyword, and gives the missing fields their defaults.
// orochi: the variables that C declares further down are declared at the
// top, as Go's goto cannot jump over declarations.
func ast_type_init(ts *ThreadState, self Value, args *TupleObject, kw *DictObject) int {
	state := get_ast_state(ts)
	if state == nil {
		return -1
	}

	var i, numfields int
	res := -1
	var key, value, fields, attributes, remaining_fields Value
	var size int
	var field_types, remaining_list Value

	fields = PyObject_GetAttr(ts, typeValue(Py_TYPE(self)), state._fields)
	if fields.IsNULL() {
		goto cleanup
	}

	numfields = PySequence_Size(ts, fields)
	if numfields == -1 {
		goto cleanup
	}
	remaining_fields = PySet_New(ts, fields)
	if remaining_fields.IsNULL() {
		goto cleanup
	}

	res = 0 /* if no error occurs, this stays 0 to the end */
	if numfields < PyTuple_GET_SIZE(args) {
		plural := "s"
		if numfields == 1 {
			plural = ""
		}
		PyErr_Format(ts, PyExc_TypeError, "%.400s constructor takes at most "+
			"%zd positional argument%s",
			_PyType_Name(Py_TYPE(self)),
			numfields, plural)
		res = -1
		goto cleanup
	}
	for i = 0; i < PyTuple_GET_SIZE(args); i++ {
		/* cannot be reached when fields is NULL */
		name := PySequence_GetItem(ts, fields, i)
		if name.IsNULL() {
			res = -1
			goto cleanup
		}
		res = PyObject_SetAttr(ts, self, name, PyTuple_GET_ITEM(args, i))
		if PySet_Discard(ts, remaining_fields, name) < 0 {
			res = -1
			goto cleanup
		}
		if res < 0 {
			goto cleanup
		}
	}
	if kw != nil {
		i = 0 /* needed by PyDict_Next */
		for PyDict_Next(kw.value(), &i, &key, &value) {
			contains := PySequence_Contains(ts, fields, key)
			if contains == -1 {
				res = -1
				goto cleanup
			} else if contains == 1 {
				p := PySet_Discard(ts, remaining_fields, key)
				if p == -1 {
					res = -1
					goto cleanup
				}
				if p == 0 {
					PyErr_Format(ts, PyExc_TypeError,
						"%.400s got multiple values for argument %R",
						Py_TYPE(self).TpName, key)
					res = -1
					goto cleanup
				}
			} else {
				// Lazily initialize "attributes"
				if attributes.IsNULL() {
					attributes = PyObject_GetAttr(ts, typeValue(Py_TYPE(self)), state._attributes)
					if attributes.IsNULL() {
						res = -1
						goto cleanup
					}
				}
				contains := PySequence_Contains(ts, attributes, key)
				if contains == -1 {
					res = -1
					goto cleanup
				} else if contains == 0 {
					if PyErr_WarnFormat(ts,
						PyExc_DeprecationWarning, 1,
						"%.400s.__init__ got an unexpected keyword argument %R. "+
							"Support for arbitrary keyword arguments is deprecated "+
							"and will be removed in Python 3.15.",
						Py_TYPE(self).TpName, key,
					) < 0 {
						res = -1
						goto cleanup
					}
				}
			}
			res = PyObject_SetAttr(ts, self, key, value)
			if res < 0 {
				goto cleanup
			}
		}
	}
	size = PySet_Size(ts, remaining_fields)
	if size > 0 {
		if PyObject_GetOptionalAttr(ts, typeValue(Py_TYPE(self)), _Py_ID._field_types.value(),
			&field_types) < 0 {
			res = -1
			goto cleanup
		}
		if field_types.IsNULL() {
			// Probably a user-defined subclass of AST that lacks _field_types.
			// This will continue to work as it did before 3.13; i.e., attributes
			// that are not passed in simply do not exist on the instance.
			goto cleanup
		}
		remaining_list = PySequence_List(ts, remaining_fields)
		if remaining_list.IsNULL() {
			goto set_remaining_cleanup
		}
		for i := 0; i < size; i++ {
			name := PyList_GET_ITEM(asList(remaining_list), i)
			type_ := PyDict_GetItemWithError(ts, field_types, name)
			if type_.IsNULL() {
				if PyErr_Occurred(ts) != nil {
					goto set_remaining_cleanup
				} else {
					if PyErr_WarnFormat(ts,
						PyExc_DeprecationWarning, 1,
						"Field %R is missing from %.400s._field_types. "+
							"This will become an error in Python 3.15.",
						name, Py_TYPE(self).TpName,
					) < 0 {
						goto set_remaining_cleanup
					}
				}
			} else if _PyUnion_Check(type_) {
				// optional field
				// do nothing, we'll have set a None default on the class
			} else if Py_IS_TYPE(type_, &Py_GenericAliasType) {
				// list field
				empty := PyList_New(0).value()
				res = PyObject_SetAttr(ts, self, name, empty)
				if res < 0 {
					goto set_remaining_cleanup
				}
			} else if Is(type_, state.expr_context_type) {
				// special case for expr_context: default to Load()
				res = PyObject_SetAttr(ts, self, name, state.Load_singleton)
				if res < 0 {
					goto set_remaining_cleanup
				}
			} else {
				// simple field (e.g., identifier)
				if PyErr_WarnFormat(ts,
					PyExc_DeprecationWarning, 1,
					"%.400s.__init__ missing 1 required positional argument: %R. "+
						"This will become an error in Python 3.15.",
					Py_TYPE(self).TpName, name,
				) < 0 {
					goto set_remaining_cleanup
				}
			}
		}
	}
cleanup:
	return res
set_remaining_cleanup:
	res = -1
	goto cleanup
}

/* Pickling support */

// ast_type_reduce is AST.__reduce__.
func ast_type_reduce(ts *ThreadState, self Value) Value {
	state := get_ast_state(ts)
	if state == nil {
		return NULL
	}

	var dict, fields, positional_args Value
	if PyObject_GetOptionalAttr(ts, self, state.__dict__, &dict) < 0 {
		return NULL
	}
	var result Value
	if !dict.IsNULL() {
		// Unpickling (or copying) works as follows:
		// - Construct the object with only positional arguments
		// - Set the fields from the dict
		// We have two constraints:
		// - We must set all the required fields in the initial constructor call,
		//   or the unpickling or deepcopying of the object will trigger DeprecationWarnings.
		// - We must not include child nodes in the positional args, because
		//   that may trigger runaway recursion during copying (gh-120108).
		// To satisfy both constraints, we set all the fields to None in the
		// initial list of positional args, and then set the fields from the dict.
		if PyObject_GetOptionalAttr(ts, typeValue(Py_TYPE(self)), state._fields, &fields) < 0 {
			goto cleanup
		}
		if !fields.IsNULL() {
			numfields := PySequence_Size(ts, fields)
			if numfields == -1 {
				goto cleanup
			}
			positional_args = PyList_New(0).value()
			for i := 0; i < numfields; i++ {
				name := PySequence_GetItem(ts, fields, i)
				if name.IsNULL() {
					goto cleanup
				}
				var value Value
				rc := PyDict_GetItemRef(ts, dict, name, &value)
				if rc < 0 {
					goto cleanup
				}
				if value.IsNULL() {
					break
				}
				rc = PyList_Append(ts, positional_args, Py_None)
				if rc < 0 {
					goto cleanup
				}
			}
			args_tuple := PyList_AsTuple(ts, positional_args)
			if args_tuple.IsNULL() {
				goto cleanup
			}
			// Py_BuildValue("ONN", Py_TYPE(self), args_tuple, dict)
			result = tupleFromSlice([]Value{typeValue(Py_TYPE(self)), args_tuple, dict}).value()
		} else {
			// Py_BuildValue("O()N", Py_TYPE(self), dict)
			result = tupleFromSlice([]Value{typeValue(Py_TYPE(self)), PyTuple_New(0).value(), dict}).value()
		}
	} else {
		// Py_BuildValue("O()", Py_TYPE(self))
		result = tupleFromSlice([]Value{typeValue(Py_TYPE(self)), PyTuple_New(0).value()}).value()
	}
cleanup:
	return result
}

/*
 * Perform the following validations:
 *
 *   - All keyword arguments are known 'fields' or 'attributes'.
 *   - No field or attribute would be left unfilled after copy.replace().
 *
 * On success, this returns 1. Otherwise, set a TypeError
 * exception and returns -1 (no exception is set if some
 * other internal errors occur).
 *
 * Parameters
 *
 *      self          The AST node instance.
 *      dict          The AST node instance dictionary (self.__dict__).
 *      fields        The list of fields (self._fields).
 *      attributes    The list of attributes (self._attributes).
 *      kwargs        Keyword arguments passed to ast_type_replace().
 *
 * The 'dict', 'fields', 'attributes' and 'kwargs' arguments can be NULL.
 *
 * Note: this function can be removed in 3.15 since the verification
 *       will be done inside the constructor.
 */
func ast_type_replace_check(ts *ThreadState, self Value,
	dict Value,
	fields Value,
	attributes Value,
	kwargs *DictObject) int {
	// While it is possible to make some fast paths that would avoid
	// allocating objects on the stack, this would cost us readability.
	// For instance, if 'fields' and 'attributes' are both empty, and
	// 'kwargs' is not empty, we could raise a TypeError immediately.
	expecting := PySet_New(ts, fields)
	if expecting.IsNULL() {
		return -1
	}
	if !attributes.IsNULL() {
		if _PySet_Update(ts, expecting, attributes) < 0 {
			return -1
		}
	}
	// Any keyword argument that is neither a field nor attribute is rejected.
	// We first need to check whether a keyword argument is accepted or not.
	// If all keyword arguments are accepted, we compute the required fields
	// and attributes. A field or attribute is not needed if:
	//
	//  1) it is given in 'kwargs', or
	//  2) it already exists on 'self'.
	if kwargs != nil {
		pos := 0
		var key, value Value
		for PyDict_Next(kwargs.value(), &pos, &key, &value) {
			rc := PySet_Discard(ts, expecting, key)
			if rc < 0 {
				return -1
			}
			if rc == 0 {
				PyErr_Format(ts, PyExc_TypeError,
					"%.400s.__replace__ got an unexpected keyword "+
						"argument %R.", Py_TYPE(self).TpName, key)
				return -1
			}
		}
	}
	// check that the remaining fields or attributes would be filled
	if !dict.IsNULL() {
		pos := 0
		var key, value Value
		for PyDict_Next(dict, &pos, &key, &value) {
			// Mark fields or attributes that are found on the instance
			// as non-mandatory. If they are not given in 'kwargs', they
			// will be shallow-coied; otherwise, they would be replaced
			// (not in this function).
			if PySet_Discard(ts, expecting, key) < 0 {
				return -1
			}
		}
		if !attributes.IsNULL() {
			// Some attributes may or may not be present at runtime.
			// In particular, now that we checked whether 'kwargs'
			// is correct or not, we allow any attribute to be missing.
			//
			// Note that fields must still be entirely determined when
			// calling the constructor later.
			unused := PyObject_CallMethodOneArg(ts, expecting,
				_Py_ID.difference_update.value(),
				attributes)
			if unused.IsNULL() {
				return -1
			}
		}
	}

	// Discard fields from 'expecting' that default to None
	var field_types Value
	if PyObject_GetOptionalAttr(ts, typeValue(Py_TYPE(self)),
		_Py_ID._field_types.value(),
		&field_types) < 0 {
		return -1
	}
	if !field_types.IsNULL() {
		pos := 0
		var field_name, field_type Value
		for PyDict_Next(field_types, &pos, &field_name, &field_type) {
			if _PyUnion_Check(field_type) {
				// optional field
				if PySet_Discard(ts, expecting, field_name) < 0 {
					return -1
				}
			}
		}
	}

	// Now 'expecting' contains the fields or attributes
	// that would not be filled inside ast_type_replace().
	m := PySet_GET_SIZE(expecting)
	if m > 0 {
		names := PyList_New(m)
		i, pos := 0, 0
		var item Value
		var hash Py_hash_t
		for _PySet_NextEntry(expecting, &pos, &item, &hash) {
			name := PyObject_Repr(ts, item)
			if name.IsNULL() {
				return -1
			}
			// steal the reference 'name'
			PyList_SET_ITEM(names, i, name)
			i++
		}
		if PyList_Sort(ts, names.value()) < 0 {
			return -1
		}
		sep := PyUnicode_FromString(", ")
		str_names := PyUnicode_Join(ts, sep, names.value())
		if str_names.IsNULL() {
			return -1
		}
		plural := "s"
		if m == 1 {
			plural = ""
		}
		PyErr_Format(ts, PyExc_TypeError,
			"%.400s.__replace__ missing %ld keyword argument%s: %U.",
			Py_TYPE(self).TpName, m, plural, str_names)
		return -1
	} else {
		return 1
	}
}

/*
 * Python equivalent:
 *
 *   for key in keys:
 *       if hasattr(self, key):
 *           payload[key] = getattr(self, key)
 *
 * The 'keys' argument is a sequence corresponding to
 * the '_fields' or the '_attributes' of an AST node.
 *
 * This returns -1 if an error occurs and 0 otherwise.
 *
 * Parameters
 *
 *      payload   A dictionary to fill.
 *      keys      A sequence of keys or NULL for an empty sequence.
 *      dict      The AST node instance dictionary (must not be NULL).
 */
func ast_type_replace_update_payload(ts *ThreadState, payload Value,
	keys Value,
	dict Value) int {
	if keys.IsNULL() {
		return 0
	}
	n := PySequence_Size(ts, keys)
	if n == -1 {
		return -1
	}
	for i := 0; i < n; i++ {
		key := PySequence_GetItem(ts, keys, i)
		if key.IsNULL() {
			return -1
		}
		var value Value
		if PyDict_GetItemRef(ts, dict, key, &value) < 0 {
			return -1
		}
		if value.IsNULL() {
			// If a field or attribute is not present at runtime, it should
			// be explicitly given in 'kwargs'. If not, the constructor will
			// issue a warning (which becomes an error in 3.15).
			continue
		}
		rc := PyDict_SetItem(ts, payload, key, value)
		if rc < 0 {
			return -1
		}
	}
	return 0
}

/* copy.replace() support (shallow copy) */

// ast_type_replace is AST.__replace__.
func ast_type_replace(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	if !_PyArg_NoPositional(ts, "__replace__", args) {
		return NULL
	}

	state := get_ast_state(ts)
	if state == nil {
		return NULL
	}

	var result Value
	// known AST class fields and attributes
	var fields, attributes Value
	// current instance dictionary
	var dict Value
	// constructor positional and keyword arguments
	var empty_tuple *TupleObject
	var payload Value

	type_ := typeValue(Py_TYPE(self))
	if PyObject_GetOptionalAttr(ts, type_, state._fields, &fields) < 0 {
		goto cleanup
	}
	if PyObject_GetOptionalAttr(ts, type_, state._attributes, &attributes) < 0 {
		goto cleanup
	}
	if PyObject_GetOptionalAttr(ts, self, state.__dict__, &dict) < 0 {
		goto cleanup
	}
	if ast_type_replace_check(ts, self, dict, fields, attributes, kwargs) < 0 {
		goto cleanup
	}
	empty_tuple = PyTuple_New(0)
	payload = PyDict_New()
	if !dict.IsNULL() { // in case __dict__ is missing (for some obscure reason)
		// copy the instance's fields (possibly NULL)
		if ast_type_replace_update_payload(ts, payload, fields, dict) < 0 {
			goto cleanup
		}
		// copy the instance's attributes (possibly NULL)
		if ast_type_replace_update_payload(ts, payload, attributes, dict) < 0 {
			goto cleanup
		}
	}
	if kwargs != nil && PyDict_Update(ts, payload, kwargs.value()) < 0 {
		goto cleanup
	}
	result = PyObject_Call(ts, type_, empty_tuple, asDict(payload))
cleanup:
	return result
}

// ast_type_members: its one member, __dictoffset__, is how a type made by
// PyType_FromSpec gives its tp_dictoffset (PyType_FromMetaclass deletes the
// member from the type's dict); AST_Type has TpDictoffset.

var ast_type_methods = []PyMethodDef{
	{MlName: "__reduce__", MlMeth: methNoargs(ast_type_reduce), MlFlags: METH_NOARGS},
	{MlName: "__replace__", MlMeth: methVarargsKw(ast_type_replace), MlFlags: METH_VARARGS | METH_KEYWORDS,
		MlDoc: "__replace__($self, /, **fields)\n--\n\n" +
			"Return a copy of the AST node with new values " +
			"for the specified fields."},
}

var ast_type_getsets = []PyGetSetDef{
	{Name: "__dict__", Get: PyObject_GenericGetDict, Set: PyObject_GenericSetDict},
}

// Format list and tuple properties of AST nodes.
// Note that, only the first and last elements are shown.
// Anything in between is represented with an ellipsis ('...').
// For example, the list [1, 2, 3] is formatted as
// 'List(elts=[Constant(1), ..., Constant(3)])'.
func ast_repr_list(ts *ThreadState, list Value, depth int) Value {
	state := get_ast_state(ts)
	if state == nil {
		return NULL
	}

	length := PySequence_Size(ts, list)
	if length < 0 {
		return NULL
	} else if length == 0 {
		return PyObject_Repr(ts, list)
	}

	var items [2]Value
	var is_list bool
	var open, close rune
	writer := PyUnicodeWriter_Create(ts, 0)
	if writer == nil {
		goto error
	}

	items[0] = PySequence_GetItem(ts, list, 0)
	if items[0].IsNULL() {
		goto error
	}
	if length > 1 {
		items[1] = PySequence_GetItem(ts, list, length-1)
		if items[1].IsNULL() {
			goto error
		}
	}

	is_list = PyList_Check(list)
	open, close = '(', ')'
	if is_list {
		open, close = '[', ']'
	}
	if PyUnicodeWriter_WriteChar(ts, writer, open) < 0 {
		goto error
	}

	for i := 0; i < min(length, 2); i++ {
		if i > 0 {
			if PyUnicodeWriter_WriteASCII(ts, writer, ", ") < 0 {
				goto error
			}
		}

		item := items[i]
		if PyType_IsSubtype(Py_TYPE(item), asType(state.AST_type)) {
			var item_repr Value
			item_repr = ast_repr_max_depth(ts, item, depth-1)
			if item_repr.IsNULL() {
				goto error
			}
			if PyUnicodeWriter_WriteStr(ts, writer, item_repr) < 0 {
				goto error
			}
		} else {
			if PyUnicodeWriter_WriteRepr(ts, writer, item) < 0 {
				goto error
			}
		}

		if i == 0 && length > 2 {
			if PyUnicodeWriter_WriteASCII(ts, writer, ", ...") < 0 {
				goto error
			}
		}
	}

	if PyUnicodeWriter_WriteChar(ts, writer, close) < 0 {
		goto error
	}

	return PyUnicodeWriter_Finish(ts, writer)

error:
	PyUnicodeWriter_Discard(writer)
	return NULL
}

// ast_repr_max_depth returns the repr of the node self, showing nodes down
// to depth levels.
func ast_repr_max_depth(ts *ThreadState, self Value, depth int) Value {
	state := get_ast_state(ts)
	if state == nil {
		return NULL
	}

	if depth <= 0 {
		return PyUnicode_FromFormat(ts, "%s(...)", Py_TYPE(self).TpName)
	}

	status := Py_ReprEnter(ts, self)
	if status != 0 {
		if status < 0 {
			return NULL
		}
		return PyUnicode_FromFormat(ts, "%s(...)", Py_TYPE(self).TpName)
	}

	var fields Value
	if PyObject_GetOptionalAttr(ts, typeValue(Py_TYPE(self)), state._fields, &fields) < 0 {
		Py_ReprLeave(ts, self)
		return NULL
	}

	numfields := PySequence_Size(ts, fields)
	if numfields < 0 {
		Py_ReprLeave(ts, self)
		return NULL
	}

	if numfields == 0 {
		Py_ReprLeave(ts, self)
		return PyUnicode_FromFormat(ts, "%s()", Py_TYPE(self).TpName)
	}

	tp_name := Py_TYPE(self).TpName
	writer := PyUnicodeWriter_Create(ts, 0)
	if writer == nil {
		goto error
	}

	if PyUnicodeWriter_WriteUTF8(ts, writer, tp_name) < 0 {
		goto error
	}
	if PyUnicodeWriter_WriteChar(ts, writer, '(') < 0 {
		goto error
	}

	for i := 0; i < numfields; i++ {
		name := PySequence_GetItem(ts, fields, i)
		if name.IsNULL() {
			goto error
		}

		value := PyObject_GetAttr(ts, self, name)
		if value.IsNULL() {
			goto error
		}

		var value_repr Value
		if PyList_Check(value) || PyTuple_Check(value) {
			value_repr = ast_repr_list(ts, value, depth)
		} else if PyType_IsSubtype(Py_TYPE(value), asType(state.AST_type)) {
			value_repr = ast_repr_max_depth(ts, value, depth-1)
		} else {
			value_repr = PyObject_Repr(ts, value)
		}

		if value_repr.IsNULL() {
			goto error
		}

		if i > 0 {
			if PyUnicodeWriter_WriteASCII(ts, writer, ", ") < 0 {
				goto error
			}
		}
		if PyUnicodeWriter_WriteStr(ts, writer, name) < 0 {
			goto error
		}

		if PyUnicodeWriter_WriteChar(ts, writer, '=') < 0 {
			goto error
		}
		if PyUnicodeWriter_WriteStr(ts, writer, value_repr) < 0 {
			goto error
		}
	}

	if PyUnicodeWriter_WriteChar(ts, writer, ')') < 0 {
		goto error
	}
	Py_ReprLeave(ts, self)
	return PyUnicodeWriter_Finish(ts, writer)

error:
	Py_ReprLeave(ts, self)
	PyUnicodeWriter_Discard(writer)
	return NULL
}

// ast_repr is AST.__repr__.
func ast_repr(ts *ThreadState, self Value) Value {
	return ast_repr_max_depth(ts, self, 3)
}

// AST_Type is ast.AST: the type that CPython makes from AST_type_spec, with
// the slots of AST_type_slots (Py_tp_dealloc, Py_tp_traverse, Py_tp_clear,
// Py_tp_alloc and Py_tp_free are the defaults here).
// orochi: a static type (see the top of the file).
var AST_Type TypeObject

func init() {
	AST_Type = TypeObject{
		TpName:      "ast.AST",
		TpBasicsize: 24, // sizeof(AST_object)
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC,
		TpRepr:      ast_repr,
		TpGetattro:  PyObject_GenericGetAttr,
		TpSetattro:  PyObject_GenericSetAttr,
		TpMethods:   ast_type_methods,
		TpGetset:    ast_type_getsets,
		// ast_type_members: {"__dictoffset__", Py_T_PYSSIZET,
		// offsetof(AST_object, dict), Py_READONLY}
		TpDictoffset: 16,
		TpInit:       ast_type_init,
		TpNew:        PyType_GenericNew,
		layout:       layoutOf[AST_object](unsafe.Offsetof(AST_object{}.dict)),
	}
	registerStaticType(&AST_Type)
	registerStaticTypeInit(ast_init_type_dict)
}

// make_type returns a new node class named type, a subclass of base with
// the fields and the docstring doc.
func make_type(ts *ThreadState, state *ast_state, type_ string, base Value,
	fields []string, num_fields int, doc string) Value {
	var fnames *TupleObject
	var result Value
	fnames = PyTuple_New(num_fields)
	for i := 0; i < num_fields; i++ {
		field := PyUnicode_InternFromString(ts, fields[i])
		PyTuple_SET_ITEM(fnames, i, field.value())
	}
	// PyObject_CallFunction((PyObject*)&PyType_Type, "s(O){OOOOOOOs}",
	//                 type, base,
	//                 state->_fields, fnames,
	//                 state->__match_args__, fnames,
	//                 state->__module__,
	//                 state->ast,
	//                 state->__doc__, doc);
	// orochi: the arguments that the format builds, built here.
	dict := PyDict_New()
	if PyDict_SetItem(ts, dict, state._fields, fnames.value()) < 0 ||
		PyDict_SetItem(ts, dict, state.__match_args__, fnames.value()) < 0 ||
		PyDict_SetItem(ts, dict, state.__module__, state.ast) < 0 ||
		PyDict_SetItem(ts, dict, state.__doc__, PyUnicode_FromString(doc)) < 0 {
		return NULL
	}
	result = PyObject_Call(ts, typeValue(&PyType_Type),
		tupleFromSlice([]Value{PyUnicode_FromString(type_), tupleFromSlice([]Value{base}).value(), dict}), nil)
	return result
}

// add_attributes sets the _attributes of the node class type.
func add_attributes(ts *ThreadState, state *ast_state, type_ Value, attrs []string, num_fields int) int {
	var result int
	l := PyTuple_New(num_fields)
	for i := 0; i < num_fields; i++ {
		s := PyUnicode_InternFromString(ts, attrs[i])
		PyTuple_SET_ITEM(l, i, s.value())
	}
	result = PyObject_SetAttr(ts, type_, state._attributes, l.value())
	return result
}

/* Conversion AST -> Python */

// ast2obj_list returns the list of the objects of the nodes of seq, which
// func_ converts.
// orochi: a generic function over the slices of internal/ast, where C
// casts its asdl_seq and its functions.
func ast2obj_list[T any](ts *ThreadState, state *ast_state, seq []T,
	func_ func(ts *ThreadState, state *ast_state, o T) Value) Value {
	n := len(seq)
	result := PyList_New(n)
	var value Value
	for i := 0; i < n; i++ {
		value = func_(ts, state, seq[i])
		if value.IsNULL() {
			return NULL
		}
		PyList_SET_ITEM(result, i, value)
	}
	return result.value()
}

// ast2obj_object returns the object o, None for NULL.
func ast2obj_object(ts *ThreadState, state *ast_state, o Value) Value {
	op := o
	if op.IsNULL() {
		op = Py_None
	}
	return op
}

// ast2obj_constant returns the object of the constant o.
// orochi: C's ast2obj_constant is ast2obj_object, as C's tree holds the
// objects. internal/ast holds Go values (see ConstantValue there), which
// become new objects as the constants of code objects do (codeConst); a
// Value is an object that obj2ast_constant kept as it is.
func ast2obj_constant(ts *ThreadState, state *ast_state, o ast.ConstantValue) Value {
	switch c := o.(type) {
	case nil:
		return Py_None
	case Value:
		return ast2obj_object(ts, state, c)
	case ast.NoneType:
		return Py_None
	case ast.EllipsisType:
		return Py_Ellipsis
	case bool:
		return PyBool_FromLong(c)
	case *big.Int:
		return PyLong_FromBig(new(big.Int).Set(c))
	case float64:
		return MakeFloat(c)
	case complex128:
		return PyComplex_FromDoubles(real(c), imag(c))
	case ast.Str:
		return unicodeFromString(string(c)).value()
	case ast.Bytes:
		return PyBytes_FromString(string(c))
	case ast.ConstTuple:
		items := make([]Value, len(c))
		for i := range c {
			if items[i] = ast2obj_constant(ts, state, c[i]); items[i].IsNULL() {
				return NULL
			}
		}
		return tupleFromSlice(items).value()
	case ast.ConstFrozenSet:
		items := make([]Value, len(c))
		for i := range c {
			if items[i] = ast2obj_constant(ts, state, c[i]); items[i].IsNULL() {
				return NULL
			}
		}
		return PyFrozenSet_New(ts, tupleFromSlice(items).value())
	}
	PyErr_SetString(ts, PyExc_SystemError, "orochi: unknown kind of constant")
	return NULL
}

// ast2obj_identifier returns the str of the identifier o.
// orochi: C's ast2obj_identifier is ast2obj_object. The str is interned,
// as CPython's parser interns identifiers.
func ast2obj_identifier(ts *ThreadState, state *ast_state, o ast.Identifier) Value {
	return PyUnicode_InternFromString(ts, o).value()
}

// ast2obj_optional_identifier returns the str of the optional identifier
// o, or None when it is absent.
// orochi: internal/ast's absent identifier is the empty string, C's NULL.
func ast2obj_optional_identifier(ts *ThreadState, state *ast_state, o ast.Identifier) Value {
	if o == "" {
		return Py_None
	}
	return ast2obj_identifier(ts, state, o)
}

// ast2obj_string returns the str of the string o.
// orochi: C's ast2obj_string is ast2obj_object.
func ast2obj_string(ts *ThreadState, state *ast_state, o string) Value {
	return unicodeFromString(o).value()
}

// ast2obj_optional_string returns the str of the optional string o, or
// None when it is absent (nil, C's NULL).
func ast2obj_optional_string(ts *ThreadState, state *ast_state, o *string) Value {
	if o == nil {
		return Py_None
	}
	return ast2obj_string(ts, state, *o)
}

// ast2obj_int returns the int b.
func ast2obj_int(ts *ThreadState, state *ast_state, b int) Value {
	return PyLong_FromLong(int64(b))
}

/* Conversion Python -> AST */

// obj2ast_object stores obj in *out, NULL for None.
func obj2ast_object(ts *ThreadState, state *ast_state, obj Value, out *Value) int {
	if Is(obj, Py_None) {
		obj = NULL
	}
	if !obj.IsNULL() {
		*out = obj
	} else {
		*out = NULL
	}
	return 0
}

// obj2ast_constant stores the constant obj in *out.
// orochi: C stores the object, whatever it is, and _PyAST_Validate checks
// it (validate_constant). internal/ast's constants are Go values, so an
// object that validate_constant accepts becomes its Go value here
// (astConstant), and any other object is stored as it is, a Value, which
// validate_constant rejects with C's message.
func obj2ast_constant(ts *ThreadState, state *ast_state, obj Value, out *ast.ConstantValue) int {
	constant, ok := astConstant(ts, obj)
	if !ok {
		return -1
	}
	*out = constant
	return 0
}

// obj2ast_identifier stores the identifier obj, a str or None (NULL), in
// *out.
func obj2ast_identifier(ts *ThreadState, state *ast_state, obj Value, out *Value) int {
	if !PyUnicode_CheckExact(obj) && !Is(obj, Py_None) {
		PyErr_SetString(ts, PyExc_TypeError, "AST identifier must be of type str")
		return -1
	}
	return obj2ast_object(ts, state, obj, out)
}

// obj2ast_string stores the string obj, a str or bytes, in *out.
func obj2ast_string(ts *ThreadState, state *ast_state, obj Value, out *Value) int {
	if !PyUnicode_CheckExact(obj) && !PyBytes_CheckExact(obj) {
		PyErr_SetString(ts, PyExc_TypeError, "AST string must be of type str")
		return -1
	}
	return obj2ast_object(ts, state, obj, out)
}

// obj2ast_int stores the int obj, which must fit in a C int, in *out.
func obj2ast_int(ts *ThreadState, state *ast_state, obj Value, out *int) int {
	var i int
	if !PyLong_Check(obj) {
		PyErr_Format(ts, PyExc_ValueError, "invalid integer value: %R", obj)
		return -1
	}

	i = PyLong_AsInt(ts, obj)
	if i == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	*out = i
	return 0
}

// astConstant returns the internal/ast constant of the object obj when
// validate_constant accepts obj (all the way down its tuples and
// frozensets), else obj itself (see obj2ast_constant). It returns false,
// with the RecursionError of validate_constant set, when these are nested
// too deeply.
func astConstant(ts *ThreadState, obj Value) (ast.ConstantValue, bool) {
	c, ok := astConstantValue(ts, obj)
	if ok {
		return c, true
	}
	if PyErr_Occurred(ts) != nil {
		return nil, false
	}
	return obj, true
}

// astConstantValue returns the internal/ast constant of obj and true, or
// false when validate_constant rejects obj or raises RecursionError.
func astConstantValue(ts *ThreadState, obj Value) (ast.ConstantValue, bool) {
	switch {
	case Is(obj, Py_None):
		return ast.None, true
	case Is(obj, Py_Ellipsis):
		return ast.Ellipsis, true
	case PyLong_CheckExact(obj):
		small, b := longValue(obj)
		if b != nil {
			return new(big.Int).Set(b), true
		}
		return big.NewInt(small), true
	case PyFloat_CheckExact(obj):
		return PyFloat_AS_DOUBLE(obj), true
	case PyComplex_CheckExact(obj):
		c := asComplex(obj).cval
		return complex(c.real, c.imag), true
	case PyBool_Check(obj):
		return Is(obj, Py_True), true
	case PyUnicode_CheckExact(obj):
		return ast.Str(PyUnicode_AsUTF8(asStr(obj))), true
	case PyBytes_CheckExact(obj):
		return ast.Bytes(PyBytes_AS_STRING(obj)), true
	case PyTuple_CheckExact(obj):
		if ENTER_RECURSIVE(ts) {
			return nil, false
		}
		defer LEAVE_RECURSIVE(ts)
		items := asTuple(obj).ObItem
		t := make(ast.ConstTuple, len(items))
		for i, item := range items {
			c, ok := astConstantValue(ts, item)
			if !ok {
				return nil, false
			}
			t[i] = c
		}
		return t, true
	case PyFrozenSet_CheckExact(obj):
		if ENTER_RECURSIVE(ts) {
			return nil, false
		}
		defer LEAVE_RECURSIVE(ts)
		t := ast.ConstFrozenSet{}
		pos := 0
		var key Value
		var hash Py_hash_t
		for _PySet_NextEntry(obj, &pos, &key, &hash) {
			c, ok := astConstantValue(ts, key)
			if !ok {
				return nil, false
			}
			t = append(t, c)
		}
		return t, true
	}
	return nil, false
}

// astIdentifier returns the identifier v, a str, as internal/ast's Go
// string; NULL (an absent optional identifier) is the empty string.
func astIdentifier(v Value) ast.Identifier {
	if v.IsNULL() {
		return ""
	}
	return PyUnicode_AsUTF8(asStr(v))
}

// astIdentifiers returns the identifiers of seq as internal/ast's Go
// strings (NULL, which C keeps, is the empty string).
func astIdentifiers(seq []Value) []ast.Identifier {
	ids := make([]ast.Identifier, len(seq))
	for i, v := range seq {
		ids[i] = astIdentifier(v)
	}
	return ids
}

// astString returns the string v, a str or bytes, as a Go string.
func astString(v Value) string {
	if PyBytes_CheckExact(v) {
		return PyBytes_AS_STRING(v)
	}
	return PyUnicode_AsUTF8(asStr(v))
}

// astOptionalString returns the optional string v as internal/ast's
// *string, nil for NULL.
func astOptionalString(v Value) *string {
	if v.IsNULL() {
		return nil
	}
	s := astString(v)
	return &s
}

// ast_init_type_dict gives ast.AST its _fields, __match_args__ and
// _attributes, all (), which add_ast_fields sets in C (see the top of the
// file).
func ast_init_type_dict(ts *ThreadState) int {
	empty_tuple := PyTuple_New(0).value()
	dict := _PyType_GetDict(ts, &AST_Type).value()
	for _, name := range []string{"_fields", "__match_args__", "_attributes"} {
		if PyDict_SetItem(ts, dict, PyUnicode_InternFromString(ts, name).value(), empty_tuple) < 0 {
			return -1
		}
	}
	return 0
}

// add_ast_fields gives ast.AST its _fields, __match_args__ and
// _attributes. orochi: ast_init_type_dict has done it once for all
// interpreters.
func add_ast_fields(ts *ThreadState, state *ast_state) int {
	return 0
}

// _astmodule is the definition of the _ast module.
// orochi: astmodule_slots' Py_mod_exec is MExec.
var _astmodule = PyModuleDef{
	MName: "_ast",
	// The _ast module uses a per-interpreter state (PyInterpreterState.ast)
	MExec:  astmodule_exec,
	MSlots: perInterpreterGILModuleSlots,
}

// PyInit__ast makes the _ast module.
// orochi: PyModuleDef_Init(&_astmodule) gives the definition to the import
// machinery, which makes the module; PyModule_FromDef makes it here.
func PyInit__ast(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_astmodule)
}

func init() {
	PyImport_AppendInittab("_ast", PyInit__ast)
}

// PyAST_mod2obj returns the AST object of the tree t.
func PyAST_mod2obj(ts *ThreadState, t ast.ModTy) Value {
	state := get_ast_state(ts)
	if state == nil {
		return NULL
	}
	result := ast2obj_mod(ts, state, t)

	return result
}

/* mode is 0 for "exec", 1 for "eval" and 2 for "single" input */

// PyAst_CheckMode checks that ast_ is a node of the class of mode. It
// returns 0, or -1 with an exception set.
// orochi: builtin_compile_impl passes mode 3 for 'func_type', which is
// past the end of req_type; CPython 3.14.6 reads past the array (and
// crashes, as compile(tree, name, 'func_type', PyCF_ONLY_AST) does), Go's
// index check panics.
func PyAst_CheckMode(ts *ThreadState, ast_ Value, mode int) int {
	req_name := [...]string{"Module", "Expression", "Interactive"}

	state := get_ast_state(ts)
	if state == nil {
		return -1
	}

	var req_type [3]Value
	req_type[0] = state.Module_type
	req_type[1] = state.Expression_type
	req_type[2] = state.Interactive_type

	isinstance := PyObject_IsInstance(ts, ast_, req_type[mode])
	if isinstance == -1 {
		return -1
	}
	if isinstance == 0 {
		PyErr_Format(ts, PyExc_TypeError, "expected %s node, got %.400s",
			req_name[mode], _PyType_Name(Py_TYPE(ast_)))
		return -1
	}
	return 0
}

// PyAST_obj2mod returns the tree of the AST object ast_, a node of the
// class of mode (see PyAst_CheckMode), or nil with an exception set.
// orochi: there is no arena.
func PyAST_obj2mod(ts *ThreadState, ast_ Value, mode int) ast.ModTy {
	if PySys_Audit(ts, "compile", ast_, Py_None) < 0 {
		return nil
	}

	state := get_ast_state(ts)
	if state == nil {
		return nil
	}

	if PyAst_CheckMode(ts, ast_, mode) < 0 {
		return nil
	}

	var res ast.ModTy
	if obj2ast_mod(ts, state, ast_, &res) != 0 {
		return nil
	} else {
		return res
	}
}

// PyAST_Check returns 1 when obj is an AST object, 0 when it is not, or
// -1 with an exception set.
func PyAST_Check(ts *ThreadState, obj Value) int {
	state := get_ast_state(ts)
	if state == nil {
		return -1
	}
	return PyObject_IsInstance(ts, obj, state.AST_type)
}

// astCompilableConstants checks that internal/compiler can compile mod, a
// tree that _PyAST_Validate accepted. It returns 1, or 0 with SystemError
// set when the str of an Interpolation is an object that is not a
// constant.
//
// orochi: this is not CPython's. C's validator does not look at the str
// of an Interpolation, and its compiler loads any object that it can hash
// there, as a constant of the code. internal/compiler's constants are Go
// values (bytecode.Const), and obj2ast_constant keeps an object that is not
// a constant as it is (a Value): compile() runs this check before it
// compiles a tree (builtin_compile_impl), and PyCF_ONLY_AST returns such a
// tree as CPython does.
func astCompilableConstants(ts *ThreadState, mod ast.ModTy) int {
	var bad Value
	var walk func(v reflect.Value) bool
	walk = func(v reflect.Value) bool {
		switch v.Kind() {
		case reflect.Interface:
			if v.IsNil() {
				return true
			}
			if _, ok := v.Interface().(ast.Node); !ok {
				return true // a constant, which may be an object
			}
			return walk(v.Elem())
		case reflect.Pointer:
			if v.IsNil() {
				return true
			}
			n, ok := v.Interface().(ast.Node)
			if !ok {
				return true
			}
			if ip, ok := n.(*ast.Interpolation); ok {
				if s, ok := ip.Str.(Value); ok {
					bad = s
					return false
				}
			}
			e := v.Elem()
			for i := 0; i < e.NumField(); i++ {
				if e.Type().Field(i).IsExported() && !walk(e.Field(i)) {
					return false
				}
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				if !walk(v.Index(i)) {
					return false
				}
			}
		}
		return true
	}
	if walk(reflect.ValueOf(mod)) {
		return 1
	}
	PyErr_Format(ts, PyExc_SystemError,
		"orochi: compile() cannot compile an Interpolation whose str is a %s object: "+
			"the compiler's constants are constants only",
		_PyType_Name(Py_TYPE(bad)))
	return 0
}

// _PyCompile_AstPreprocess runs the future checks and the preprocessing of
// mod, the tree of the file filename (Python/compile.c). no_const_folding
// leaves the constants unfolded (an unoptimized tree). It returns 0, or -1
// with an exception set.
// orochi: internal/compiler's PyCompileAstPreprocess does the work, as
// compiler.Compile does _PyAST_Compile's (pythonrun.go); this resolves the
// optimization level -1 from the configuration, which the compiler does
// not have, and raises the exception of the compiler as _PyAST_Compile
// does.
func _PyCompile_AstPreprocess(ts *ThreadState, mod ast.ModTy, filename Value, cf *PyCompilerFlags,
	optimize int, no_const_folding bool) int {
	if optimize == -1 {
		optimize = ts.interp.config.OptimizationLevel // _Py_GetConfig()->optimization_level
	}
	exc := compiler.PyCompileAstPreprocess(mod, asStr(filename).goString(), cf.CfFlags, optimize, no_const_folding)
	if exc != nil {
		// The SyntaxErrors of the future checks take their text from the
		// file, as PyErr_SyntaxLocationObject does.
		if exc.Located && exc.Text == nil && exc.Lineno > 0 {
			if text := PyErr_ProgramTextObject(ts, filename, exc.Lineno); !text.IsNULL() {
				s := asStr(text).goString()
				exc.Text = &s
			}
		}
		newFrontEnd(ts).raise(exc, filename)
		return -1
	}
	return 0
}
