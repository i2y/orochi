package pydantic

import "github.com/i2y/orochi/internal/vm"

// Stand-ins for build_validator and the test for the validator any, until
// those are translated.

func buildInnerOfJSON(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	if !vm.PyDict_Check(schema) {
		notInstance(ts, schema, "dict")
		return nil, false
	}
	typ, ok := schemaReq(ts, schema, strType)
	if !ok {
		return nil, false
	}
	name, ok := extractStr(ts, typ)
	if !ok {
		return nil, false
	}
	build := validatorBuilders[name]
	if build == nil {
		return nil, raiseSchemaError(ts, "Unknown schema type: \"%s\"", name)
	}
	return build(ts, schema, config, defs)
}

func isAnyOfJSON(v validator) bool { return v.getName() == "any" }
