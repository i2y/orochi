// Translates Objects/lazyimportobject.c and Include/internal/
// pycore_lazyimportobject.h of CPython 3.15.3: the lazy import object,
// its resolution, and the reification of its bindings.
//
// orochi: reference counting, garbage-collector traversal and the atomics of
// the free-threaded build have no counterpart. lz_active and
// imports.has_lazy_submodules are atomics because Python threads can resolve
// placeholders of the same declaration at once.

package vm

import "sync/atomic"

// PyLazyImportObject is a lazy import placeholder. A root stores the
// absolute module name in lzFrom and its original fromlist in lzAttr; a
// projection stores its source placeholder in lzFrom and the attribute it
// projects in lzAttr.
type PyLazyImportObject struct {
	Object
	lzBuiltins    Value // roots own the mapping; projections retain the root
	lzFrom        Value
	lzAttr        Value
	lzDeclaration *lazyImportDeclaration // lz_code and lz_instr_offset
	lzActive      atomic.Int32
}

// lazyImportDeclaration is the location of a lazy import's declaration, for
// the errors of its resolution. orochi: C keeps the code object and the
// offset of the instruction. A code object that has run also holds its
// decoded instructions and an inline cache for each, about 100 bytes per
// instruction, and a placeholder that nothing resolves would keep those of
// its module as long as the module lives. So this keeps only what the
// message needs of the code object, and the module's code can be freed once
// it has run.
type lazyImportDeclaration struct {
	filename *StrObject
	name     *StrObject
	// line is the line of the instruction, when linetable is empty.
	line int
	// linetable is the encoded positions of the ninstr instructions of a
	// code object that marshal read and nothing has decoded yet, as most
	// placeholders never need the line.
	linetable           string
	ninstr, firstlineno int
	instr               int
}

// newLazyImportDeclaration returns the location of the instruction that
// frame is at.
func newLazyImportDeclaration(frame *_PyInterpreterFrame) *lazyImportDeclaration {
	co := _PyFrame_GetCode(frame)
	d := &lazyImportDeclaration{
		filename: co.coFilename,
		name:     co.coName,
		instr:    _PyInterpreterFrame_LASTI(frame),
	}
	if co.coPositions.Load() == nil && co.coLinetable != "" {
		d.linetable, d.ninstr, d.firstlineno = co.coLinetable, len(co.code), co.coFirstlineno
	} else {
		d.line = PyCode_Addr2Line(co, d.instr*2)
	}
	return d
}

// lineno returns the line of the declaration, as PyCode_Addr2Line does for
// the code object.
func (d *lazyImportDeclaration) lineno() int {
	if d.linetable == "" {
		return d.line
	}
	positions := marshal_decode_linetable(d.linetable, d.ninstr, d.firstlineno)
	if d.instr >= len(positions) {
		return -1
	}
	return int(positions[d.instr].Line)
}

// PyLazyImport_Type is the lazy_import type, initialized in init below.
var PyLazyImport_Type TypeObject

// PyLazyImport_CheckExact reports whether op is a lazy import placeholder.
func PyLazyImport_CheckExact(op Value) bool { return Py_IS_TYPE(op, &PyLazyImport_Type) }

// lazyImportType is &PyLazyImport_Type for evalFast. orochi: the compiler keeps
// the address of a variable that evalFast names in a register, and sets that
// register again after each branch; a load of this variable stays where it is.
var lazyImportType = &PyLazyImport_Type

// asLazyImport returns the lazy import placeholder op refers to.
func asLazyImport(op Value) *PyLazyImportObject { return cast[PyLazyImportObject](op.O) }

// _PyLazyImport_New makes a lazy import placeholder. For a root, name is
// its absolute module name, builtins the builtins of its module and
// fromlist the import's fromlist; for a projection, name is the source
// placeholder and fromlist the attribute name.
func _PyLazyImport_New(ts *ThreadState, frame *_PyInterpreterFrame, builtins, name, fromlist Value) Value {
	if name.IsNULL() || !(PyUnicode_Check(name) || PyLazyImport_CheckExact(name)) {
		PyErr_SetString(ts, PyExc_TypeError, "expected str or lazy_import for name")
		return NULL
	}
	if Is(fromlist, Py_None) {
		fromlist = NULL
	} else if !fromlist.IsNULL() && !PyUnicode_Check(fromlist) && !PyTuple_Check(fromlist) {
		PyErr_SetString(ts, PyExc_TypeError,
			"lazy_import: fromlist must be None, a string, or a tuple")
		return NULL
	}

	m := &PyLazyImportObject{
		Object:     Object{ObType: &PyLazyImport_Type},
		lzBuiltins: builtins,
		lzFrom:     name,
		lzAttr:     fromlist,
	}
	if frame != nil {
		m.lzDeclaration = newLazyImportDeclaration(frame)
	}
	return valueOf(m)
}

// lazy_import_get_loaded_attr reuses a concrete attribute of an already
// imported, initialized module without waiting for imports or resolving
// lazy attributes. Failed cache lookups are retried at resolution. It may
// return NULL with or without an exception set; exceptions are cleared.
func lazy_import_get_loaded_attr(ts *ThreadState, name, attrName Value) Value {
	var mod, spec, current, attr Value
	modules := _PyImport_GetModules(ts.interp)
	if modules.IsNULL() {
		return NULL
	}
	rc := PyMapping_GetOptionalItem(ts, modules, name, &mod)
	if rc <= 0 || !PyModule_Check(mod) {
		goto done
	}
	if PyObject_GetOptionalAttr(ts, mod, _Py_ID.__spec__.value(), &spec) < 0 ||
		_PyModuleSpec_IsInitializing(ts, spec) != 0 {
		goto done
	}
	// An initialization check can replace the module in sys.modules.
	if !Is(modules, _PyImport_GetModules(ts.interp)) ||
		PyMapping_GetOptionalItem(ts, modules, name, &current) <= 0 ||
		!Is(current, mod) {
		goto done
	}
	if PyDict_GetItemRef(ts, _PyModule_GetDict(mod).value(), attrName, &attr) < 0 {
		goto done
	}
	if !attr.IsNULL() && PyLazyImport_CheckExact(attr) {
		attr = NULL
	}

done:
	if PyErr_ExceptionMatches(ts, PyExc_Exception) {
		PyErr_Clear(ts)
	}
	return attr
}

// _PyEval_LazyImportFrom is IMPORT_FROM on a lazy import placeholder: it
// reuses a concrete attribute of an initialized module when it can, and
// otherwise makes the projection of name on v.
func _PyEval_LazyImportFrom(ts *ThreadState, frame *_PyInterpreterFrame, v, name Value) Value {
	lz := asLazyImport(v)
	// Only `from a import b` can take b off an already imported a;
	// `import a.b as c` has to import a.b first.
	if !lz.lzAttr.IsNULL() && PyTuple_Check(lz.lzAttr) &&
		PyTuple_GET_SIZE(asTuple(lz.lzAttr)) > 0 {
		attr := lazy_import_get_loaded_attr(ts, lz.lzFrom, name)
		if !attr.IsNULL() || PyErr_Occurred(ts) != nil {
			return attr
		}
	}
	return _PyLazyImport_New(ts, frame, NULL, v, name)
}

// lazy_import_getattro specializes the error message for failed attribute
// lookups.
func lazy_import_getattro(ts *ThreadState, op Value, name *StrObject) Value {
	value := _PyObject_GenericGetAttrWithDict(ts, op, name, nil, true)
	if !value.IsNULL() || PyErr_Occurred(ts) != nil {
		return value
	}
	lzName := lazy_import_name(ts, asLazyImport(op))
	if lzName.IsNULL() {
		return NULL
	}
	PyErr_Format(ts, PyExc_AttributeError,
		"cannot access attribute %R on unresolved lazy import %R",
		name.value(), lzName)
	return NULL
}

// lazy_import_path returns the dotted name of the object that resolving
// the placeholder returns.
func lazy_import_path(ts *ThreadState, m *PyLazyImportObject) Value {
	if PyLazyImport_CheckExact(m.lzFrom) {
		if _Py_EnterRecursiveCallTstate(ts, " while getting the name of a lazy import") != 0 {
			return NULL
		}
		base := lazy_import_path(ts, asLazyImport(m.lzFrom))
		_Py_LeaveRecursiveCallTstate(ts)
		if base.IsNULL() {
			return NULL
		}
		return PyUnicode_FromFormat(ts, "%U.%U", base, m.lzAttr)
	}
	if !m.lzAttr.IsNULL() &&
		(!PyTuple_Check(m.lzAttr) || PyTuple_GET_SIZE(asTuple(m.lzAttr)) > 0) {
		return m.lzFrom
	}
	// __import__("a.b") returns the top-level package `a`.
	name := asStr(m.lzFrom)
	dot := PyUnicode_FindChar(name, '.', 0, PyUnicode_GET_LENGTH(name), 1)
	if dot < 0 {
		return m.lzFrom
	}
	return PyUnicode_Substring(name, 0, dot).value()
}

// lazy_import_name returns the name repr() and errors show for m.
func lazy_import_name(ts *ThreadState, m *PyLazyImportObject) Value {
	if PyLazyImport_CheckExact(m.lzFrom) {
		return lazy_import_path(ts, m)
	}
	if !m.lzAttr.IsNULL() &&
		(!PyTuple_Check(m.lzAttr) || PyTuple_GET_SIZE(asTuple(m.lzAttr)) > 0) {
		return PyUnicode_FromFormat(ts, "%U...", m.lzFrom)
	}
	return m.lzFrom
}

// lazy_import_repr is repr(lazy_import).
func lazy_import_repr(ts *ThreadState, op Value) Value {
	name := lazy_import_name(ts, asLazyImport(op))
	if name.IsNULL() {
		return NULL
	}
	return PyUnicode_FromFormat(ts, "<%T '%U'>", op, name)
}

// lazy_import_resolve_result consumes a result, resolving a placeholder
// returned by an import hook or an attribute lookup under the same cycle
// and recursion checks.
func lazy_import_resolve_result(ts *ThreadState, obj Value) Value {
	if obj.IsNULL() || !PyLazyImport_CheckExact(obj) {
		return obj
	}
	return _PyImport_LoadLazyImportTstate(ts, obj)
}

// lazy_import_replay_from looks up, in order, the attributes recorded from
// the root placeholder to lz on the module the root's import returned.
func lazy_import_replay_from(ts *ThreadState, mod Value, lz *PyLazyImportObject) Value {
	if !PyLazyImport_CheckExact(lz.lzFrom) {
		return mod
	}
	if _Py_EnterRecursiveCallTstate(ts, " while resolving a lazy import") != 0 {
		return NULL
	}
	from := lazy_import_replay_from(ts, mod, asLazyImport(lz.lzFrom))
	_Py_LeaveRecursiveCallTstate(ts)
	if from.IsNULL() {
		return NULL
	}
	obj := _PyEval_ImportFrom(ts, from, lz.lzAttr)
	return lazy_import_resolve_result(ts, obj)
}

// lazy_import_add_exception_cause preserves the resolution error and
// attaches the import's declaration location.
func lazy_import_add_exception_cause(ts *ThreadState, lz *PyLazyImportObject) {
	if PyErr_Occurred(ts) == nil || lz.lzDeclaration == nil || lz.lzDeclaration.instr < 0 {
		return
	}
	exc := PyErr_GetRaisedException(ts)
	var name Value
	defer func() {
		PyErr_SetRaisedException(ts, exc)
	}()

	name = lazy_import_name(ts, lz)
	if name.IsNULL() {
		return
	}
	lineno := lz.lzDeclaration.lineno()
	filename, ok := PyUnicode_AsUTF8AndCheck(ts, lz.lzDeclaration.filename)
	if !ok {
		return
	}
	funcname, ok := PyUnicode_AsUTF8AndCheck(ts, lz.lzDeclaration.name)
	if !ok {
		return
	}
	baseExc := asBaseException(exc)
	if !baseExc.cause.IsNULL() || !baseExc.context.IsNULL() || baseExc.suppressContext {
		// Preserve the original chain, including `raise ... from None`.
		note := PyUnicode_FromFormat(ts,
			"lazy import of '%U' declared in %s at %s:%d",
			name, funcname, filename, lineno)
		if !note.IsNULL() {
			var notes Value
			if PyObject_GetOptionalAttr(ts, exc, _Py_ID.__notes__.value(), &notes) >= 0 {
				if notes.IsNULL() || PySequence_Contains(ts, notes, note) == 0 {
					_PyException_AddNote(ts, exc, note)
				}
			}
		}
		return
	}
	msg := PyUnicode_FromFormat(ts,
		"lazy import of '%U' raised an exception during resolution", name)
	if msg.IsNULL() {
		return
	}
	cause := PyObject_CallOneArg(ts, typeValue(PyExc_ImportError), msg)
	if cause.IsNULL() {
		return
	}
	PyErr_SetRaisedException(ts, cause)
	_PyTraceback_Add(ts, funcname, filename, lineno)
	PyException_SetCause(exc, PyErr_GetRaisedException(ts))
}

// _PyLazyImport_IsResolving reports whether this thread is resolving op.
func _PyLazyImport_IsResolving(ts *ThreadState, op Value) int {
	if ts.lazyImports.IsNULL() {
		return 0
	}
	return PySet_Contains(ts, ts.lazyImports, op)
}

// lazy_import_resolve_impl resolves lazy_import. When importedModule is
// not nil and the default importer returned a module, it receives that
// module for the child-binding repair of _PyLazyImport_Reify.
func lazy_import_resolve_impl(ts *ThreadState, lazyImport Value, importedModule *Value) Value {
	var obj, fromlist, importFunc, resolving Value
	lz := asLazyImport(lazyImport)

	// Walk back to the placeholder IMPORT_NAME left, and the first lookup on it.
	root := lz
	var first *PyLazyImportObject
	for PyLazyImport_CheckExact(root.lzFrom) {
		first = root
		root = asLazyImport(root.lzFrom)
	}

	if _PyLazyImport_IsResolving(ts, lazyImport) != 0 {
		name := lazy_import_name(ts, lz)
		if name.IsNULL() {
			return NULL
		}
		errmsg := PyUnicode_FromFormat(ts,
			"cannot import name %R (most likely due to a circular import)", name)
		if !errmsg.IsNULL() {
			PyErr_SetImportErrorSubclass(ts, typeValue(PyExc_ImportCycleError), errmsg,
				root.lzFrom, NULL)
		}
		return NULL
	}
	if _Py_EnterRecursiveCallTstate(ts, " while resolving a lazy import") != 0 {
		return NULL
	}
	defer _Py_LeaveRecursiveCallTstate(ts)

	if ts.lazyImports.IsNULL() {
		ts.lazyImports = PySet_New(ts, NULL)
	}
	resolving = ts.lazyImports
	if PySet_Add(ts, resolving, lazyImport) < 0 {
		return NULL
	}

	// `from a import b, c`: import only the name being resolved. Keep an
	// empty tuple intact for custom __import__ hooks.
	if first != nil && !root.lzAttr.IsNULL() && PyTuple_Check(root.lzAttr) &&
		PyTuple_GET_SIZE(asTuple(root.lzAttr)) > 0 {
		fromlist = PyTuple_Pack(first.lzAttr)
	} else if root.lzAttr.IsNULL() {
		fromlist = Py_None
	} else {
		fromlist = root.lzAttr
	}

	globalsValue := Py_None
	if globals := PyEval_GetGlobals(ts); globals != nil {
		globalsValue = globals.value()
	}

	if PyMapping_GetOptionalItem(ts, root.lzBuiltins, _Py_ID.__import__.value(), &importFunc) < 0 {
		goto done
	}
	if importFunc.IsNULL() {
		PyErr_SetString(ts, PyExc_ImportError, "__import__ not found")
		goto done
	}
	{
		name := root.lzFrom
		if first == nil &&
			(Is(fromlist, Py_None) ||
				(PyTuple_Check(fromlist) && PyTuple_GET_SIZE(asTuple(fromlist)) == 0)) &&
			_PyImport_IsDefaultImportFunc(ts.interp, importFunc) &&
			Is(root.lzBuiltins, ts.interp.builtins.value()) {
			// A plain import binds the root package. Its pending children are
			// imported separately when their attributes are accessed.
			nameStr := asStr(name)
			dot := PyUnicode_FindChar(nameStr, '.', 0, PyUnicode_GET_LENGTH(nameStr), 1)
			if dot >= 0 {
				// Preserve eager traversal through aliased or non-package parents.
				regular := true
				complete := true
				end := PyUnicode_GET_LENGTH(nameStr)
				for i := dot; i >= 0 && regular; i = PyUnicode_FindChar(nameStr, '.', i+1, end, 1) {
					prefix := PyUnicode_Substring(nameStr, 0, i)
					if prefix == nil {
						complete = false
						break
					}
					cached := lazy_import_get_loaded_attr(ts, prefix.value(), _Py_ID.__name__.value())
					if cached.IsNULL() {
						complete = false
						break
					}
					path := lazy_import_get_loaded_attr(ts, prefix.value(), _Py_ID.__path__.value())
					regular = !path.IsNULL() && PyUnicode_Check(cached) &&
						PyUnicode_Compare(ts, cached, prefix.value()) == 0
				}
				loaded := lazy_import_get_loaded_attr(ts, name, _Py_ID.__name__.value())
				if regular && (!complete || loaded.IsNULL()) && PyErr_Occurred(ts) == nil {
					name = PyUnicode_Substring(nameStr, 0, dot).value()
				}
				if PyErr_Occurred(ts) != nil {
					name = NULL
				}
			}
			if name.IsNULL() {
				goto done
			}
		}
		obj = _PyEval_ImportNameWithImport(ts, importFunc, globalsValue, globalsValue,
			name, fromlist, _PyLong_GetZero())
		if !obj.IsNULL() && !Is(name, root.lzFrom) {
			root.lzActive.Store(1)
			importsOf(ts.interp).hasLazySubmodules.Store(1)
			packageFlag := 0
			if PyModule_CheckExact(obj) {
				packageFlag = PyDict_Contains(ts, _PyModule_GetDict(obj).value(), _Py_ID.__path__.value())
			}
			if packageFlag < 0 {
				obj = NULL
			} else if packageFlag == 0 {
				obj = _PyEval_ImportNameWithImport(ts, importFunc, globalsValue, globalsValue,
					root.lzFrom, fromlist, _PyLong_GetZero())
			}
		}
		if !obj.IsNULL() && Is(name, root.lzFrom) &&
			_PyImport_IsDefaultImportFunc(ts.interp, importFunc) &&
			_PyImport_ClearLazySubmodule(ts, name, 0) < 0 {
			obj = NULL
		}
	}
	obj = lazy_import_resolve_result(ts, obj)
	// The normal importer may publish this module on its parent. Custom
	// hooks retain control of their own assignments to the parent.
	if importedModule != nil && !obj.IsNULL() && PyModule_Check(obj) &&
		_PyImport_IsDefaultImportFunc(ts.interp, importFunc) {
		*importedModule = obj
	}
	if !obj.IsNULL() && first != nil {
		obj = lazy_import_replay_from(ts, obj, lz)
	}

done:
	if obj.IsNULL() {
		lazy_import_add_exception_cause(ts, lz)
	}
	if !obj.IsNULL() {
		name := lazy_import_path(ts, lz)
		if name.IsNULL() || _PyImport_DiscardLazyModule(ts, ts.interp, name) < 0 {
			obj = NULL
		}
	}
	if !resolving.IsNULL() {
		// A failed set resize can leave the placeholder inserted. Removing by
		// identity also permits greenlets to finish in a different order.
		if PySet_Discard(ts, resolving, lazyImport) < 0 {
			obj = NULL
		}
		if PySet_GET_SIZE(resolving) == 0 {
			// Keep the set, but release the capacity used by deep resolutions.
			PySet_Clear(ts, resolving)
		}
	}
	return obj
}

// _PyImport_LoadLazyImportTstate resolves lazy_import.
func _PyImport_LoadLazyImportTstate(ts *ThreadState, lazyImport Value) Value {
	return lazy_import_resolve_impl(ts, lazyImport, nil)
}

// _PyLazyImport_LoadChild resolves a pending child as an aliased import,
// preserving its declaration.
func _PyLazyImport_LoadChild(ts *ThreadState, declaration, name Value) Value {
	source := asLazyImport(declaration)
	lz := _PyLazyImport_New(ts, nil, source.lzBuiltins, name, NULL)
	nameStr := asStr(name)
	end := PyUnicode_GET_LENGTH(nameStr)
	dot := PyUnicode_FindChar(nameStr, '.', 0, end, 1)
	for !lz.IsNULL() && dot >= 0 {
		start := dot + 1
		dot = PyUnicode_FindChar(nameStr, '.', start, end, 1)
		attrEnd := end
		if dot >= 0 {
			attrEnd = dot
		}
		attr := PyUnicode_Substring(nameStr, start, attrEnd)
		if attr == nil {
			lz = NULL
			break
		}
		lz = _PyLazyImport_New(ts, nil, NULL, lz, attr.value())
	}
	if lz.IsNULL() {
		return NULL
	}
	child := asLazyImport(lz)
	child.lzDeclaration = source.lzDeclaration
	result := _PyImport_LoadLazyImportTstate(ts, lz)
	if !result.IsNULL() && PyModule_Check(result) &&
		PyUnicode_Compare(ts, source.lzFrom, name) != 0 &&
		PyDict_Contains(ts, _PyModule_GetDict(result).value(), _Py_ID.__path__.value()) == 0 {
		// Reaching a non-package must still reject an invalid dotted import.
		return _PyLazyImport_LoadChild(ts, declaration, source.lzFrom)
	}
	return result
}

// _PyLazyImport_IsActive reports whether the root was accessed, so its
// declared path requires import semantics.
func _PyLazyImport_IsActive(declaration Value) int {
	return int(asLazyImport(declaration).lzActive.Load())
}

// lazy_import_replace_child handles the normal importer publishing a child
// module in the parent package namespace before a from-import retrieves the
// value that belongs in that binding. It is an optimization that can be
// safely skipped.
func lazy_import_replace_child(ts *ThreadState, placeholder, name, namespace,
	child, value Value) int {
	root := asLazyImport(placeholder)
	if !PyLazyImport_CheckExact(root.lzFrom) {
		return 0
	}
	for PyLazyImport_CheckExact(root.lzFrom) {
		root = asLazyImport(root.lzFrom)
	}
	rootName := asStr(root.lzFrom)
	end := PyUnicode_GET_LENGTH(rootName)
	dot := PyUnicode_FindChar(rootName, '.', 0, end, -1)
	if dot < 0 {
		return 0
	}
	if end-dot-1 != PyUnicode_GET_LENGTH(asStr(name)) {
		return 0
	}
	matches := PyUnicode_Tailmatch(ts, root.lzFrom, name, dot+1, end, 1)
	if matches <= 0 {
		if matches < 0 {
			return -1
		}
		return 0
	}
	parentName := PyUnicode_Substring(rootName, 0, dot)
	if parentName == nil {
		return -1
	}
	modules := _PyImport_GetModules(ts.interp)
	var parent Value
	rc := 0
	if !modules.IsNULL() {
		rc = PyMapping_GetOptionalItem(ts, modules, parentName.value(), &parent)
		if rc > 0 && PyModule_Check(parent) &&
			Is(_PyModule_GetDict(parent).value(), namespace) {
			rc = _PyDict_ReplaceItemIf(ts, namespace, name, child, value)
		}
	}
	return rc
}

// _PyLazyImport_Reify resolves placeholder and replaces its binding in
// namespace when the binding is unchanged or holds the child module
// published by the normal importer during resolution. namespace is the
// source captured during lookup, before resolution runs.
func _PyLazyImport_Reify(ts *ThreadState, placeholder, name, namespace Value) Value {
	var importedModule Value
	value := lazy_import_resolve_impl(ts, placeholder, &importedModule)
	if value.IsNULL() {
		return NULL
	}
	var rc int
	if PyDict_CheckExact(namespace) {
		rc = _PyDict_ReplaceItemIf(ts, namespace, name, placeholder, value)
		if rc == 0 && !importedModule.IsNULL() {
			rc = lazy_import_replace_child(ts, placeholder, name, namespace, importedModule, value)
		}
	} else if Py_TYPE(namespace).MpAssSubscript == nil {
		// Read-only namespaces can resolve a value without caching it.
		return value
	} else {
		// Custom namespaces retain their mapping protocol. Atomic replacement
		// is only available for exact dictionaries.
		var current Value
		rc = PyMapping_GetOptionalItem(ts, namespace, name, &current)
		if rc > 0 {
			if Is(current, placeholder) {
				rc = PyObject_SetItem(ts, namespace, name, value)
			}
		}
	}
	if rc < 0 {
		return NULL
	}
	return value
}

// lazy_import_resolve is lazy_import.resolve().
func lazy_import_resolve(ts *ThreadState, self Value) Value {
	return _PyImport_LoadLazyImportTstate(ts, self)
}

const lazy_import_doc = "lazy_import(builtins, name, fromlist=None, /)\n" +
	"--\n" +
	"\n" +
	"Represents a lazy import that will be resolved on first use.\n" +
	"\n" +
	"Instances of this object accessed from the global scope will be\n" +
	"automatically imported based upon their name and then replaced with\n" +
	"the imported value."

func init() {
	PyLazyImport_Type = TypeObject{
		TpName:      "lazy_import",
		TpBasicsize: 56,
		TpRepr:      lazy_import_repr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpDoc:       lazy_import_doc,
		TpGetattro:  lazy_import_getattro,
		TpMethods: []PyMethodDef{
			{MlName: "resolve", MlMeth: methNoargs(lazy_import_resolve), MlFlags: METH_NOARGS,
				MlDoc: "Resolve the lazy import and return the imported object."},
		},
		layout: layoutOf[PyLazyImportObject](0),
	}
	registerStaticType(&PyLazyImport_Type)
}
