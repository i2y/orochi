// Translates src/validators/json.rs: the schema type "json", whose input is a
// JSON text.

package pydantic

import (
	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

// jsonValidator is JsonValidator.
type jsonValidator struct {
	validator validator // nil: any value
	name      string
}

func init() { registerValidator("json", buildJSONValidator) }

func buildJSONValidator(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	v := &jsonValidator{name: "json[any]"}
	inner, ok := schemaGet(ts, schema, strSchema)
	if !ok {
		return nil, false
	}
	if inner.IsNULL() {
		return v, true
	}
	of, ok := buildValidator(ts, inner, config, defs)
	if !ok {
		return nil, false
	}
	if _, isAny := of.(*anyValidator); !isAny {
		v.validator = of
		v.name = "json[" + of.getName() + "]"
	}
	return v, true
}

func (v *jsonValidator) getName() string { return v.name }

func (v *jsonValidator) debugNode() any {
	inner := any(debugNone)
	if v.validator != nil {
		inner = debugSome{v.validator}
	}
	return debugVariant("Json", "JsonValidator", debugField{"validator", inner}, debugField{"name", v.name})
}

func (v *jsonValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	data, match, verr := jsonBytes(ts, in)
	if verr != nil {
		return vm.NULL, verr
	}
	st.floorExactness(match)
	if v.validator == nil {
		// Straight to Python objects, without a tree.
		o := pythonParse{allowInfNan: true, cacheMode: st.extra.cacheStr, partialMode: st.allowPartial}
		result, err := o.parse(ts, data)
		if err != nil {
			return vm.NULL, mapJSONErr(in, err, data)
		}
		return result, nil
	}
	var tree *jiter.Value
	if tree, verr = parseJSON(ts, in, data, st.allowPartial); verr != nil {
		return vm.NULL, verr
	}
	old := st.extra.inputType
	st.extra.inputType = inputJSON
	result, verr := v.validator.validate(ts, jsonInput(tree), st)
	st.extra.inputType = old
	return result, verr
}
