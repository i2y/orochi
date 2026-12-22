// Translates src/tools.rs and src/build_tools.rs: reading the core schema and
// the config. SchemaError is with the errors, and so are the helpers for texts.

package pydantic

import (
	"fmt"

	"github.com/i2y/orochi/internal/vm"
)

// optBool is an Option<bool>.
type optBool uint8

const (
	unset optBool = iota
	optFalse
	optTrue
)

// someBool is Some(b).
func someBool(b bool) optBool {
	if b {
		return optTrue
	}
	return optFalse
}

// or is unwrap_or.
func (o optBool) or(def bool) bool {
	if o == unset {
		return def
	}
	return o == optTrue
}

// orOpt is Option::or.
func (o optBool) orOpt(other optBool) optBool {
	if o == unset {
		return other
	}
	return o
}

/* ----- SchemaDict */

// The functions schema... read the key of a dict d, a schema or a config,
// which can be NULL (no config). Their last result is false when an exception
// is set.

// schemaGet is get_as for any object: NULL when d does not have the key.
func schemaGet(ts *TS, d Value, key internedString) (Value, bool) {
	if d.IsNULL() {
		return vm.NULL, true
	}
	var v Value
	if vm.PyDict_GetItemRef(ts, d, key.value(ts), &v) < 0 {
		return vm.NULL, false
	}
	return v, true
}

// schemaReq is get_as_req for any object: a missing key raises KeyError.
func schemaReq(ts *TS, d Value, key internedString) (Value, bool) {
	v, ok := schemaGet(ts, d, key)
	if ok && v.IsNULL() {
		vm.PyErr_SetObject(ts, vm.PyExc_KeyError, key.value(ts))
		return vm.NULL, false
	}
	return v, ok
}

// schemaBool is get_as::<bool>.
func schemaBool(ts *TS, d Value, key internedString) (optBool, bool) {
	v, ok := schemaGet(ts, d, key)
	if !ok || v.IsNULL() {
		return unset, ok
	}
	b, ok := extractBool(ts, v)
	return someBool(b), ok
}

// schemaStr is get_as::<&str>; found tells whether the key is there.
func schemaStr(ts *TS, d Value, key internedString) (s string, found, ok bool) {
	v, ok := schemaGet(ts, d, key)
	if !ok || v.IsNULL() {
		return "", false, ok
	}
	s, ok = extractStr(ts, v)
	return s, true, ok
}

// schemaReqStr is get_as_req::<&str>.
func schemaReqStr(ts *TS, d Value, key internedString) (string, bool) {
	v, ok := schemaReq(ts, d, key)
	if !ok {
		return "", false
	}
	return extractStr(ts, v)
}

// schemaUsize is get_as::<usize>: -1 when d does not have the key.
func schemaUsize(ts *TS, d Value, key internedString) (int, bool) {
	v, ok := schemaGet(ts, d, key)
	if !ok || v.IsNULL() {
		return -1, ok
	}
	return extractUsize(ts, v)
}

// schemaList is get_as::<Bound<PyList>>, and schemaDict get_as::<Bound<PyDict>>:
// NULL when d does not have the key.
func schemaList(ts *TS, d Value, key internedString) (Value, bool) {
	v, ok := schemaGet(ts, d, key)
	if !ok || v.IsNULL() {
		return vm.NULL, ok
	}
	return asList(ts, v)
}

func schemaDict(ts *TS, d Value, key internedString) (Value, bool) {
	v, ok := schemaGet(ts, d, key)
	if !ok || v.IsNULL() {
		return vm.NULL, ok
	}
	return asDict(ts, v)
}

// schemaReqList and schemaReqDict are the same with get_as_req.
func schemaReqList(ts *TS, d Value, key internedString) (Value, bool) {
	v, ok := schemaReq(ts, d, key)
	if !ok {
		return vm.NULL, false
	}
	return asList(ts, v)
}

func schemaReqDict(ts *TS, d Value, key internedString) (Value, bool) {
	v, ok := schemaReq(ts, d, key)
	if !ok {
		return vm.NULL, false
	}
	return asDict(ts, v)
}

// asList is cast::<PyList>, and asDict cast::<PyDict>: v itself, or false with
// TypeError set.
func asList(ts *TS, v Value) (Value, bool) {
	if !vm.PyList_Check(v) {
		notInstance(ts, v, "list")
		return vm.NULL, false
	}
	return v, true
}

func asDict(ts *TS, v Value) (Value, bool) {
	if !vm.PyDict_Check(v) {
		notInstance(ts, v, "dict")
		return vm.NULL, false
	}
	return v, true
}

// asClass is cast::<PyType>.
func asClass(ts *TS, v Value) (*vm.TypeObject, bool) {
	if !vm.PyType_Check(v) {
		notInstance(ts, v, "type")
		return nil, false
	}
	return vm.AsType(v), true
}

/* ----- build_tools.rs */

// schemaOrConfigBool is schema_or_config::<bool>.
func schemaOrConfigBool(ts *TS, schema, config Value, schemaKey, configKey internedString) (optBool, bool) {
	b, ok := schemaBool(ts, schema, schemaKey)
	if !ok || b != unset {
		return b, ok
	}
	return schemaBool(ts, config, configKey)
}

// schemaOrConfigUsize is schema_or_config::<usize>: -1 when there is none.
func schemaOrConfigUsize(ts *TS, schema, config Value, schemaKey, configKey internedString) (int, bool) {
	n, ok := schemaUsize(ts, schema, schemaKey)
	if !ok || n >= 0 {
		return n, ok
	}
	return schemaUsize(ts, config, configKey)
}

// isStrict is is_strict.
func isStrict(ts *TS, schema, config Value) (strict, ok bool) {
	b, ok := schemaOrConfigBool(ts, schema, config, strStrict, strStrict)
	return b.or(false), ok
}

// schemaOrConfig is schema_or_config for any object: the value of schemaKey in
// the schema or else that of configKey in the config, or NULL.
func schemaOrConfig(ts *TS, schema, config Value, schemaKey, configKey internedString) (Value, bool) {
	v, ok := schemaGet(ts, schema, schemaKey)
	if !ok || !v.IsNULL() {
		return v, ok
	}
	return schemaGet(ts, config, configKey)
}

// raiseSchemaError is py_schema_err!: it raises SchemaError and returns false.
func raiseSchemaError(ts *TS, format string, args ...any) bool {
	vm.PyErr_SetObject(ts, class(ts, classSchemaError), vm.PyUnicode_FromString(fmt.Sprintf(format, args...)))
	return false
}

// extraBehavior is ExtraBehavior; extraUnset is the None of an
// Option<ExtraBehavior>.
type extraBehavior uint8

const (
	extraUnset extraBehavior = iota
	extraAllow
	extraForbid
	extraIgnore
)

// debugExtraBehavior is the derived Debug of an ExtraBehavior.
func debugExtraBehavior(e extraBehavior) debugRaw {
	switch e {
	case extraAllow:
		return "Allow"
	case extraForbid:
		return "Forbid"
	}
	return "Ignore"
}

// extraBehaviorOf is ExtraBehavior::from_str: false for an unknown text, for
// which the caller raises the error.
func extraBehaviorOf(s string) (extraBehavior, bool) {
	switch s {
	case "allow":
		return extraAllow, true
	case "forbid":
		return extraForbid, true
	case "ignore":
		return extraIgnore, true
	}
	return extraUnset, false
}

// extraBehaviorFrom is ExtraBehavior::from_schema_or_config.
func extraBehaviorFrom(ts *TS, schema, config Value, def extraBehavior) (extraBehavior, bool) {
	v, ok := schemaOrConfig(ts, schema, config, strExtraBehavior, strExtraFieldsBehavior)
	if !ok {
		return extraUnset, false
	}
	if v.IsNULL() || vm.Is(v, vm.Py_None) {
		return def, true
	}
	s, ok := extractStr(ts, v)
	if !ok {
		return extraUnset, false
	}
	e, ok := extraBehaviorOf(s)
	if !ok {
		raiseSchemaError(ts, "Invalid extra_behavior: `%s`", s)
	}
	return e, ok
}
