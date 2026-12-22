// Translates src/tools.rs and src/build_tools.rs as far as the declarations of
// the package need them: reading the core schema and the config. SchemaError
// itself is a class of the errors.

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

// schemaGet is SchemaDict::get_as for any object: the value of key in d, a
// schema or a config, or NULL when d does not have it or is NULL (no config).
// The second result is false when an exception is set.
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

// schemaReq is SchemaDict::get_as_req for any object: a missing key raises
// KeyError.
func schemaReq(ts *TS, d Value, key internedString) (Value, bool) {
	v, ok := schemaGet(ts, d, key)
	if ok && v.IsNULL() {
		vm.PyErr_SetObject(ts, vm.PyExc_KeyError, key.value(ts))
		return vm.NULL, false
	}
	return v, ok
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
