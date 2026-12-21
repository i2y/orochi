// Translates Objects/capsule.c of CPython 3.15.3 (with the declarations of
// Include/pycapsule.h and Include/internal/pycore_capsule.h): capsules,
// which wrap a pointer of a module so that other modules can find it
// through the import system.
//
// orochi: C's void * pointer and context are any (a Go value of the
// module's choice; NULL is nil), and the const char * name is a cstring
// (NULL differs from the empty string). Objects are never deallocated
// (Go's collector frees them; refcount-timed finalization is a non-goal),
// so capsule_dealloc is left out and nothing calls the destructor, which
// a capsule keeps for PyCapsule_GetDestructor. TypeObject has no
// tp_traverse and tp_clear (no type has them; see gcmodule.go), so
// capsule_traverse and capsule_clear are not slots of PyCapsule_Type.
// gc.get_referents calls capsule_traverse (gcreferents.go), but nothing
// calls capsule_clear, and there are no lists of tracked objects to add
// the capsule to (_PyObject_GC_TRACK).

package vm

import "strings"

// PyCapsule_Destructor is the function that a capsule calls when it is
// deallocated (orochi: never; see the file comment).
type PyCapsule_Destructor func(ts *ThreadState, op Value)

// visitproc and traverseproc are the types of tp_traverse and of the
// function it calls for each object (Include/object.h; orochi: here, as
// _PyCapsule_SetTraverse is their only user so far).
type (
	visitproc    func(ts *ThreadState, obj Value, arg any) int
	traverseproc func(ts *ThreadState, self Value, visit visitproc, arg any) int
)

/* Wrap void * pointers to be passed between C modules */

/* Internal structure of PyCapsule */
type PyCapsule struct {
	Object
	pointer       any
	name          cstring
	context       any
	destructor    PyCapsule_Destructor
	traverse_func traverseproc
	clear_func    inquiry
}

// PyCapsule_Type is the type of capsules.
var PyCapsule_Type TypeObject

// PyCapsule_CheckExact reports whether op is a capsule.
func PyCapsule_CheckExact(op Value) bool { return Py_IS_TYPE(op, &PyCapsule_Type) }

func _PyCapsule_CAST(op Value) *PyCapsule { return cast[PyCapsule](op.O) }

func _is_legal_capsule(ts *ThreadState, op Value, invalid_capsule string) int {
	var capsule *PyCapsule
	if op.IsNULL() || !PyCapsule_CheckExact(op) {
		goto error
	}
	capsule = _PyCapsule_CAST(op)

	if capsule.pointer == nil {
		goto error
	}
	return 1

error:
	PyErr_SetString(ts, PyExc_ValueError, invalid_capsule)
	return 0
}

// is_legal_capsule is C's macro, which pastes the message together at
// compile time; here the message is built only when the check fails, so
// that a valid capsule allocates nothing.
func is_legal_capsule(ts *ThreadState, capsule Value, name string) int {
	if !capsule.IsNULL() && PyCapsule_CheckExact(capsule) &&
		_PyCapsule_CAST(capsule).pointer != nil {
		return 1
	}
	return _is_legal_capsule(ts, capsule,
		name+" called with invalid PyCapsule object")
}

func name_matches(name1 cstring, name2 cstring) int {
	/* if either is NULL, */
	if name1.isNULL() || name2.isNULL() {
		/* they're only the same if they're both NULL. */
		return b2i(name1.isNULL() == name2.isNULL())
	}
	return b2i(name1.s == name2.s) // !strcmp(name1, name2)
}

// PyCapsule_New returns a new capsule of pointer, which must not be nil,
// named name.
func PyCapsule_New(ts *ThreadState, pointer any, name cstring, destructor PyCapsule_Destructor) Value {
	var capsule *PyCapsule

	if pointer == nil {
		PyErr_SetString(ts, PyExc_ValueError, "PyCapsule_New called with null pointer")
		return NULL
	}

	capsule = &PyCapsule{Object: Object{ObType: &PyCapsule_Type}} // PyObject_GC_New(PyCapsule, &PyCapsule_Type)

	capsule.pointer = pointer
	capsule.name = name
	capsule.context = nil
	capsule.destructor = destructor
	capsule.traverse_func = nil
	capsule.clear_func = nil
	// Only track the object by the GC when _PyCapsule_SetTraverse() is called

	return valueOf(capsule)
}

// PyCapsule_IsValid reports (1) whether op is a capsule named name with a
// pointer.
func PyCapsule_IsValid(op Value, name cstring) int {
	if op.IsNULL() || !PyCapsule_CheckExact(op) {
		return 0
	}
	capsule := _PyCapsule_CAST(op)

	return b2i(capsule.pointer != nil &&
		name_matches(capsule.name, name) != 0)
}

// PyCapsule_GetPointer returns the pointer of the capsule op named name,
// or nil with an exception set.
func PyCapsule_GetPointer(ts *ThreadState, op Value, name cstring) any {
	if is_legal_capsule(ts, op, "PyCapsule_GetPointer") == 0 {
		return nil
	}
	capsule := _PyCapsule_CAST(op)

	if name_matches(name, capsule.name) == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "PyCapsule_GetPointer called with incorrect name")
		return nil
	}

	return capsule.pointer
}

// PyCapsule_GetName returns the name of the capsule op, which may be NULL;
// it is NULL with an exception set when op is not a valid capsule.
func PyCapsule_GetName(ts *ThreadState, op Value) cstring {
	if is_legal_capsule(ts, op, "PyCapsule_GetName") == 0 {
		return cstring{}
	}
	capsule := _PyCapsule_CAST(op)
	return capsule.name
}

// PyCapsule_GetDestructor returns the destructor of the capsule op, or nil
// (with an exception set when op is not a valid capsule).
func PyCapsule_GetDestructor(ts *ThreadState, op Value) PyCapsule_Destructor {
	if is_legal_capsule(ts, op, "PyCapsule_GetDestructor") == 0 {
		return nil
	}
	capsule := _PyCapsule_CAST(op)
	return capsule.destructor
}

// PyCapsule_GetContext returns the context of the capsule op, or nil (with
// an exception set when op is not a valid capsule).
func PyCapsule_GetContext(ts *ThreadState, op Value) any {
	if is_legal_capsule(ts, op, "PyCapsule_GetContext") == 0 {
		return nil
	}
	capsule := _PyCapsule_CAST(op)
	return capsule.context
}

// PyCapsule_SetPointer sets the pointer of the capsule op to pointer,
// which must not be nil. It returns 0, or -1 with an exception set.
func PyCapsule_SetPointer(ts *ThreadState, op Value, pointer any) int {
	if is_legal_capsule(ts, op, "PyCapsule_SetPointer") == 0 {
		return -1
	}
	capsule := _PyCapsule_CAST(op)

	if pointer == nil {
		PyErr_SetString(ts, PyExc_ValueError, "PyCapsule_SetPointer called with null pointer")
		return -1
	}

	capsule.pointer = pointer
	return 0
}

// PyCapsule_SetName sets the name of the capsule op. It returns 0, or -1
// with an exception set.
func PyCapsule_SetName(ts *ThreadState, op Value, name cstring) int {
	if is_legal_capsule(ts, op, "PyCapsule_SetName") == 0 {
		return -1
	}
	capsule := _PyCapsule_CAST(op)

	capsule.name = name
	return 0
}

// PyCapsule_SetDestructor sets the destructor of the capsule op. It
// returns 0, or -1 with an exception set.
func PyCapsule_SetDestructor(ts *ThreadState, op Value, destructor PyCapsule_Destructor) int {
	if is_legal_capsule(ts, op, "PyCapsule_SetDestructor") == 0 {
		return -1
	}
	capsule := _PyCapsule_CAST(op)

	capsule.destructor = destructor
	return 0
}

// PyCapsule_SetContext sets the context of the capsule op. It returns 0,
// or -1 with an exception set.
func PyCapsule_SetContext(ts *ThreadState, op Value, context any) int {
	if is_legal_capsule(ts, op, "PyCapsule_SetContext") == 0 {
		return -1
	}
	capsule := _PyCapsule_CAST(op)

	capsule.context = context
	return 0
}

// _PyCapsule_SetTraverse gives the capsule op the functions that traverse
// and clear what its pointer refers to. It returns 0, or -1 with an
// exception set.
func _PyCapsule_SetTraverse(ts *ThreadState, op Value, traverse_func traverseproc, clear_func inquiry) int {
	if is_legal_capsule(ts, op, "_PyCapsule_SetTraverse") == 0 {
		return -1
	}
	capsule := _PyCapsule_CAST(op)

	if traverse_func == nil || clear_func == nil {
		PyErr_SetString(ts, PyExc_ValueError,
			"_PyCapsule_SetTraverse() called with NULL callback")
		return -1
	}

	// orochi: C tracks op here (_PyObject_GC_TRACK) unless it is
	// tracked; there are no lists of tracked objects (see the file
	// comment).

	capsule.traverse_func = traverse_func
	capsule.clear_func = clear_func
	return 0
}

// PyCapsule_Import imports the module of the dotted name, gets the
// attributes that the rest of the name names in turn, and returns the
// pointer of the capsule it finds, which must be named name; or nil with
// an exception set.
func PyCapsule_Import(ts *ThreadState, name string, no_block int) any {
	var object Value
	var return_value any
	// orochi: C copies name and cuts the copy at each dot; trace is the
	// rest of the copy, NULL (hasTrace false) after the last part.
	trace, hasTrace := name, true

	for hasTrace {
		var dot string
		hasDot := false
		if i := strings.IndexByte(trace, '.'); i >= 0 {
			trace, dot, hasDot = trace[:i], trace[i+1:], true
		}

		if object.IsNULL() {
			object = PyImport_ImportModule(ts, trace)
			if object.IsNULL() {
				PyErr_Format(ts, PyExc_ImportError, "PyCapsule_Import could not import module \"%s\"", trace)
			}
		} else {
			object2 := PyObject_GetAttrString(ts, object, trace)
			object = object2
		}
		if object.IsNULL() {
			goto EXIT
		}

		trace, hasTrace = dot, hasDot
	}

	/* compare attribute name to module.name by hand */
	if PyCapsule_IsValid(object, cstr(name)) != 0 {
		capsule := _PyCapsule_CAST(object)
		return_value = capsule.pointer
	} else {
		PyErr_Format(ts, PyExc_AttributeError,
			"PyCapsule_Import \"%s\" is not valid",
			name)
	}

EXIT:
	return return_value
}

func capsule_repr(ts *ThreadState, o Value) Value {
	capsule := _PyCapsule_CAST(o)
	var name string
	var quote string

	if !capsule.name.isNULL() {
		quote = "\""
		name = capsule.name.s
	} else {
		quote = ""
		name = "NULL"
	}

	return PyUnicode_FromFormat(ts, "<capsule object %s%s%s at %p>",
		quote, name, quote, o)
}

// capsule_traverse is C's tp_traverse of capsules (orochi: not a slot;
// see the file comment).
func capsule_traverse(ts *ThreadState, self Value, visit visitproc, arg any) int {
	// Capsule object is only tracked by the GC
	// if _PyCapsule_SetTraverse() is called, but
	// this can still be manually triggered by gc.get_referents()
	capsule := _PyCapsule_CAST(self)
	if capsule.traverse_func != nil {
		return capsule.traverse_func(ts, self, visit, arg)
	}
	return 0
}

// capsule_clear is C's tp_clear of capsules (orochi: not a slot; see the
// file comment).
func capsule_clear(ts *ThreadState, self Value) int {
	// Capsule object is only tracked by the GC
	// if _PyCapsule_SetTraverse() is called
	capsule := _PyCapsule_CAST(self)
	return capsule.clear_func(ts, self)
}

const PyCapsule_Type__doc__ = "Capsule objects let you wrap a C \"void *\" pointer in a Python\n" +
	"object.  They're a way of passing data through the Python interpreter\n" +
	"without creating your own custom type.\n" +
	"\n" +
	"Capsules are used for communication between extension modules.\n" +
	"They provide a way for an extension module to export a C interface\n" +
	"to other extension modules, so that extension modules can use the\n" +
	"Python import mechanism to link to one another.\n"

func init() {
	PyCapsule_Type = TypeObject{
		TpName:      "PyCapsule",
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpBasicsize: 64, // sizeof(PyCapsule)
		TpRepr:      capsule_repr,
		TpDoc:       PyCapsule_Type__doc__,
		layout:      layoutOf[PyCapsule](0),
	}
	registerStaticType(&PyCapsule_Type)
}
