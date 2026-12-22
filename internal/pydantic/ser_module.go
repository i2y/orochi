// Translates pydantic-core's src/serializers/mod.rs: the class
// SchemaSerializer and the functions to_json and to_jsonable_python.

package pydantic

import (
	"github.com/i2y/orochi/internal/vm"
)

// schemaSerializerObject is SchemaSerializer.
type schemaSerializerObject struct {
	vm.Object
	serializer  typeSerializer
	definitions *definitionTable[typeSerializer]
	config      serConfig

	// The arguments of the constructor, for __reduce__. pyConfig is NULL when
	// the config is empty.
	pySchema, pyConfig Value
}

// GCTree is impl_py_gc_traverse!(SchemaSerializer), as that of the
// SchemaValidator.
func (s *schemaSerializerObject) GCTree() []any { return []any{s.serializer, s.definitions} }

/* ----- one serialization */

// serRun is what one call needs: the state and the writer, which a next call
// uses again.
type serRun struct {
	st serState
	w  jsonWriter
	// small counts the calls since one needed a good part of the buffer.
	small int
}

// serRunSlot holds a serRun that is free.
var serRunSlot = vm.NewInterpSlot[serRun]()

// newSerRun returns a serRun with the state that all calls have in common, or
// nil with an exception set.
func newSerRun(ts *TS) *serRun {
	lookup := getObTypeLookup(ts)
	if lookup == nil {
		return nil
	}
	r := serRunSlot.Get(ts)
	if r == nil {
		r = &serRun{}
	} else {
		serRunSlot.Set(ts, nil)
	}
	r.st.extra.lookup = lookup
	return r
}

const (
	// maxKeptBuffer is the largest buffer that waits for the next call. A
	// larger one becomes the result, if it fits (jsonWriter.bytes).
	maxKeptBuffer = 1 << 20
	// After maxSmallRuns calls that needed less than an eighth of a buffer of
	// more than minLargeBuffer bytes, it goes.
	minLargeBuffer = 1 << 16
	maxSmallRuns   = 256
)

// release gives r back when nothing refers to it any more.
func (r *serRun) release(ts *TS) {
	buf, keys, expect, small := r.w.buf, r.st.guard.keys, r.w.expect, r.small
	if cap(buf) <= minLargeBuffer || len(buf) > cap(buf)/8 {
		small = 0
	} else {
		small++
	}
	if cap(buf) > maxKeptBuffer || small == maxSmallRuns {
		buf, small = nil, 0
	}
	*r = serRun{small: small}
	r.w.buf, r.w.seen, r.w.expect = buf[:0], cap(buf), expect
	r.st.guard.keys = keys[:0]
	serRunSlot.Set(ts, r)
}

// maxIndent is the largest indent. orochi: Rust makes a text of so many spaces
// at once and aborts the process when there is no memory for it.
const maxIndent = 1 << 24

// toJSON is to_json_bytes: it returns the bytes, or NULL with an exception set.
func (r *serRun) toJSON(ts *TS, value Value, s typeSerializer, indent int, ascii bool) Value {
	if indent > maxIndent {
		return vm.PyErr_NoMemory(ts)
	}
	r.w.indent, r.w.ascii = indent, ascii
	if !serToJSON(ts, s, value, &r.w, &r.st) {
		return raiseJSONError(ts, &r.w)
	}
	if !r.st.warnings.finalCheck(ts) {
		return vm.NULL
	}
	r.w.expect = len(r.w.buf)
	text, ok := r.w.bytes(ts)
	if !ok {
		return vm.NULL
	}
	return vm.PyBytes_FromStringAndSize(text)
}

/* ----- the arguments */

// The arguments that several functions have, by their names. serArgs reads them
// in the order of the parameters, as the first wrong one gives the error.
type serArgs struct {
	ts     *TS
	sig    *signature
	values []Value
	next   int
	failed bool
}

// arg returns the next argument and its name.
func (a *serArgs) arg() (Value, string) {
	i := a.next
	a.next++
	if n := len(a.sig.positional); i >= n {
		return a.values[i], a.sig.keywordOnly[i-n]
	}
	return a.values[i], a.sig.positional[i]
}

func (a *serArgs) bool(def bool) bool {
	v, name := a.arg()
	if a.failed || v.IsNULL() {
		return def
	}
	b, ok := argBool(a.ts, v, name, def)
	a.failed = !ok
	return b
}

func (a *serArgs) optBool() optBool {
	v, name := a.arg()
	if a.failed || v.IsNULL() {
		return unset
	}
	b, ok := argOptBool(a.ts, v, name)
	a.failed = !ok
	return b
}

func (a *serArgs) object() Value {
	v, _ := a.arg()
	return argOpt(v)
}

func (a *serArgs) indent() int {
	v, name := a.arg()
	if a.failed || v.IsNULL() {
		return -1
	}
	n, ok := argOptUsize(a.ts, v, name)
	a.failed = !ok
	return n
}

func (a *serArgs) str(def string) string {
	v, name := a.arg()
	if a.failed || v.IsNULL() {
		return def
	}
	s, ok := argStr(a.ts, v, name)
	a.failed = !ok
	return s
}

// optStr returns "" for None.
func (a *serArgs) optStr() string {
	v, name := a.arg()
	if v = argOpt(v); a.failed || v.IsNULL() {
		return ""
	}
	s, ok := argStr(a.ts, v, name)
	a.failed = !ok
	return s
}

const badWarnings = "Invalid warnings parameter, should be `'none'`, `'warn'`, `'error'` or a `bool`"

// warnings reads a WarningsArg.
func (a *serArgs) warnings() warningsMode {
	v, name := a.arg()
	switch {
	case a.failed || v.IsNULL() || vm.Is(v, vm.Py_True):
		return warningsWarn
	case vm.Is(v, vm.Py_False):
		return warningsNone
	}
	if b, ok := extractBool(a.ts, v); ok {
		if b {
			return warningsWarn
		}
		return warningsNone
	}
	boolError := takeErrorText(a.ts)
	kind := "TypeError: "
	if vm.PyUnicode_Check(v) {
		if s, ok := strUTF8(a.ts, v); ok {
			switch s {
			case "none":
				return warningsNone
			case "warn":
				return warningsWarn
			case "error":
				return warningsError
			}
			kind = "ValueError: "
		} else {
			vm.X_PyErr_Clear(a.ts)
		}
	}
	setError(a.ts, vm.PyExc_TypeError, "failed to extract enum WarningsArg ('Bool | Literal')\n"+
		"- variant Bool (Bool): TypeError: failed to extract field WarningsArg::Bool.0, caused by "+boolError+"\n"+
		"- variant Literal (Literal): TypeError: failed to extract field WarningsArg::Literal.0, caused by "+kind+badWarnings)
	argumentError(a.ts, name)
	a.failed = true
	return warningsNone
}

// textSignature returns the docstring that gives __text_signature__.
func textSignature(name, sig string) string { return name + "(" + sig + ")\n--\n\n" }

/* ----- SchemaSerializer */

var schemaSerializerNew = signature{
	function: "SchemaSerializer.__new__", positional: []string{"schema", "config", "_use_prebuilt"}, required: 1,
}

func newSchemaSerializer(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
	var v [3]Value
	if !schemaSerializerNew.parseTuple(ts, args, kwds, v[:]) {
		return vm.NULL
	}
	schema := v[0]
	if _, ok := asDict(ts, schema); !ok {
		argumentError(ts, "schema")
		return vm.NULL
	}
	config, ok := argOptDict(ts, v[1], "config")
	if !ok {
		return vm.NULL
	}
	usePrebuilt, ok := argBool(ts, v[2], "_use_prebuilt", true)
	if !ok {
		return vm.NULL
	}

	defs := newDefinitionsBuilder[typeSerializer](usePrebuilt)
	s := buildSerializer(ts, schema, config, defs)
	if s == nil {
		return vm.NULL
	}
	definitions, ok := defs.finish(ts)
	if !ok {
		return vm.NULL
	}
	serConfig, ok := serConfigFromConfig(ts, config)
	if !ok {
		return vm.NULL
	}
	self := vm.PyType_GenericAlloc(ts, t, 0)
	if self.IsNULL() {
		return vm.NULL
	}
	o := vm.ObjectOf[schemaSerializerObject](self)
	o.serializer, o.definitions, o.config, o.pySchema = s, definitions, serConfig, schema
	if !config.IsNULL() && vm.PyDict_Size(ts, config) != 0 {
		o.pyConfig = config
	}
	return self
}

var schemaSerializerToPythonArgs = signature{
	function: "SchemaSerializer.to_python", positional: []string{"value"}, required: 1,
	keywordOnly: []string{"mode", "include", "exclude", "by_alias", "exclude_unset", "exclude_defaults", "exclude_none",
		"exclude_computed_fields", "round_trip", "warnings", "fallback", "serialize_as_any",
		"polymorphic_serialization", "context"},
}

var schemaSerializerToJSONArgs = signature{
	function: "SchemaSerializer.to_json", positional: []string{"value"}, required: 1,
	keywordOnly: []string{"indent", "ensure_ascii", "include", "exclude", "by_alias", "exclude_unset", "exclude_defaults",
		"exclude_none", "exclude_computed_fields", "round_trip", "warnings", "fallback", "serialize_as_any",
		"polymorphic_serialization", "context"},
}

// readMethodArgs reads the arguments from include on, which to_python and
// to_json of SchemaSerializer both have.
func (st *serState) readMethodArgs(a *serArgs) {
	st.include = a.object()
	st.exclude = a.object()
	st.extra.byAlias = a.optBool()
	st.extra.excludeUnset = a.bool(false)
	st.extra.excludeDefaults = a.bool(false)
	st.extra.excludeNone = a.bool(false)
	st.extra.excludeComputedFields = a.bool(false)
	st.extra.roundTrip = a.bool(false)
	st.warnings.mode = a.warnings()
	st.extra.fallback = a.object()
	st.extra.serializeAsAny = a.bool(false)
	st.extra.polymorphicSerialization = a.optBool()
	st.extra.context = a.object()
}

func schemaSerializer_to_python(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
	var v [15]Value
	if !schemaSerializerToPythonArgs.parse(ts, args, kwnames, v[:]) {
		return vm.NULL
	}
	r := newSerRun(ts)
	if r == nil {
		return vm.NULL
	}
	defer r.release(ts)
	a := serArgs{ts: ts, sig: &schemaSerializerToPythonArgs, values: v[:], next: 1}
	mode := a.optStr()
	if v[1].IsNULL() || vm.Is(v[1], vm.Py_None) {
		mode = "python"
	}
	r.st.extra.mode, r.st.extra.modeName = serModeOf(mode), mode
	if r.st.readMethodArgs(&a); a.failed {
		return vm.NULL
	}
	o := vm.ObjectOf[schemaSerializerObject](self)
	r.st.config = o.config
	result := serToPython(ts, o.serializer, v[0], &r.st)
	if result.IsNULL() || !r.st.warnings.finalCheck(ts) {
		return vm.NULL
	}
	return result
}

func schemaSerializer_to_json(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
	var v [16]Value
	if !schemaSerializerToJSONArgs.parse(ts, args, kwnames, v[:]) {
		return vm.NULL
	}
	r := newSerRun(ts)
	if r == nil {
		return vm.NULL
	}
	defer r.release(ts)
	a := serArgs{ts: ts, sig: &schemaSerializerToJSONArgs, values: v[:], next: 1}
	indent, ascii := a.indent(), a.optBool().or(false)
	r.st.extra.mode = serModeJSON
	if r.st.readMethodArgs(&a); a.failed {
		return vm.NULL
	}
	o := vm.ObjectOf[schemaSerializerObject](self)
	r.st.config = o.config
	return r.toJSON(ts, v[0], o.serializer, indent, ascii)
}

// schemaSerializer_reduce is __reduce__. The last argument keeps a copy from
// taking over the serializers of classes.
func schemaSerializer_reduce(_ *TS, self Value) Value {
	o := vm.ObjectOf[schemaSerializerObject](self)
	args := vm.PyTuple_Pack(o.pySchema, orNone(o.pyConfig), vm.Py_False)
	return vm.PyTuple_Pack(vm.TypeValue(vm.Py_TYPE(self)), args)
}

const (
	schemaSerializerCommonSignature = "include=None, exclude=None, by_alias=None, exclude_unset=False, " +
		"exclude_defaults=False, exclude_none=False, exclude_computed_fields=False, round_trip=False, warnings=..., " +
		"fallback=None, serialize_as_any=False, polymorphic_serialization=None, context=None"
	functionCommonSignature = "include=None, exclude=None, by_alias=True, exclude_none=False, round_trip=False, " +
		"timedelta_mode=\"iso8601\", temporal_mode=\"iso8601\", bytes_mode=\"utf8\", inf_nan_mode=\"constants\", " +
		"serialize_unknown=False, fallback=None, serialize_as_any=False, polymorphic_serialization=None, context=None"
)

func init() {
	registerClass(classSchemaSerializer, &classSpec{
		name:          "SchemaSerializer",
		basicsize:     120,
		layout:        vm.LayoutOf[schemaSerializerObject](0),
		textSignature: "(schema, config=None, _use_prebuilt=True)",
		slots: func(t *vm.TypeObject) {
			t.TpNew = newSchemaSerializer
			t.TpRepr = func(ts *TS, self Value) Value {
				return vm.PyUnicode_FromString(vm.ObjectOf[schemaSerializerObject](self).repr())
			}
			t.TpMethods = []vm.PyMethodDef{
				{MlName: "to_python", MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
					MlMeth: vm.MethFastcallKw(schemaSerializer_to_python),
					MlDoc:  textSignature("to_python", "$self, value, *, mode=None, "+schemaSerializerCommonSignature)},
				{MlName: "to_json", MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
					MlMeth: vm.MethFastcallKw(schemaSerializer_to_json),
					MlDoc:  textSignature("to_json", "$self, value, *, indent=None, ensure_ascii=False, "+schemaSerializerCommonSignature)},
				noargs("__reduce__", schemaSerializer_reduce),
			}
		},
	})

	registerFunction(&vm.PyMethodDef{
		MlName: "to_json", MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS, MlMeth: vm.MethFastcallKw(toJSON),
		MlDoc: textSignature("to_json", "value, *, indent=None, ensure_ascii=False, "+functionCommonSignature),
	})
	registerFunction(&vm.PyMethodDef{
		MlName: "to_jsonable_python", MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS, MlMeth: vm.MethFastcallKw(toJSONablePython),
		MlDoc: textSignature("to_jsonable_python", "value, *, "+functionCommonSignature),
	})
}

func (o *schemaSerializerObject) repr() string {
	return "SchemaSerializer(serializer=" + debugText(o.serializer, true) + ", definitions=" + o.definitions.debugText() + ")"
}

/* ----- to_json and to_jsonable_python */

var toJSONArgs = signature{
	function: "to_json", positional: []string{"value"}, required: 1,
	keywordOnly: append([]string{"indent", "ensure_ascii"}, toJSONablePythonArgs.keywordOnly...),
}

var toJSONablePythonArgs = signature{
	function: "to_jsonable_python", positional: []string{"value"}, required: 1,
	keywordOnly: []string{"include", "exclude", "by_alias", "exclude_none", "round_trip", "timedelta_mode", "temporal_mode",
		"bytes_mode", "inf_nan_mode", "serialize_unknown", "fallback", "serialize_as_any", "polymorphic_serialization",
		"context"},
}

// readFunctionArgs reads the arguments from include on, which to_json and
// to_jsonable_python both have.
func (st *serState) readFunctionArgs(ts *TS, a *serArgs) bool {
	st.include = a.object()
	st.exclude = a.object()
	st.extra.byAlias = someBool(a.bool(true))
	st.extra.excludeNone = a.bool(false)
	st.extra.roundTrip = a.bool(false)
	timedelta := a.str("iso8601")
	temporal := a.str("iso8601")
	bytes := a.str("utf8")
	infNan := a.str("constants")
	st.extra.serializeUnknown = a.bool(false)
	st.extra.fallback = a.object()
	st.extra.serializeAsAny = a.bool(false)
	st.extra.polymorphicSerialization = a.optBool()
	st.extra.context = a.object()
	if a.failed {
		return false
	}
	st.extra.mode = serModeJSON
	var ok bool
	st.config, ok = serConfigFromArgs(ts, timedelta, temporal, bytes, infNan)
	return ok
}

func toJSON(ts *TS, _ Value, args []Value, kwnames *vm.TupleObject) Value {
	var v [17]Value
	if !toJSONArgs.parse(ts, args, kwnames, v[:]) {
		return vm.NULL
	}
	r := newSerRun(ts)
	if r == nil {
		return vm.NULL
	}
	defer r.release(ts)
	a := serArgs{ts: ts, sig: &toJSONArgs, values: v[:], next: 1}
	indent, ascii := a.indent(), a.optBool().or(false)
	if !r.st.readFunctionArgs(ts, &a) {
		return vm.NULL
	}
	return r.toJSON(ts, v[0], anySerializer{}, indent, ascii)
}

func toJSONablePython(ts *TS, _ Value, args []Value, kwnames *vm.TupleObject) Value {
	var v [15]Value
	if !toJSONablePythonArgs.parse(ts, args, kwnames, v[:]) {
		return vm.NULL
	}
	r := newSerRun(ts)
	if r == nil {
		return vm.NULL
	}
	defer r.release(ts)
	a := serArgs{ts: ts, sig: &toJSONablePythonArgs, values: v[:], next: 1}
	if !r.st.readFunctionArgs(ts, &a) {
		return vm.NULL
	}
	return inferToPython(ts, v[0], &r.st)
}
