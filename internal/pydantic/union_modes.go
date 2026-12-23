// Translates src/validators/json_or_python.rs and
// src/validators/lax_or_strict.rs.

package pydantic

func init() {
	registerValidator("json-or-python", buildJSONOrPython)
	registerValidator("lax-or-strict", buildLaxOrStrict)
}

// buildSubValidator builds the validator of the schema at key.
func buildSubValidator(ts *TS, schema, config Value, key internedString, defs *definitionsBuilder) (validator, bool) {
	sub, ok := schemaReq(ts, schema, key)
	if !ok {
		return nil, false
	}
	return buildValidator(ts, sub, config, defs)
}

// jsonOrPython is JsonOrPython.
type jsonOrPython struct {
	json, python validator
	name         string
}

func buildJSONOrPython(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	jsonSchema, ok := schemaReq(ts, schema, strJsonSchema)
	if !ok {
		return nil, false
	}
	pythonSchema, ok := schemaReq(ts, schema, strPythonSchema)
	if !ok {
		return nil, false
	}
	json, ok := buildValidator(ts, jsonSchema, config, defs)
	if !ok {
		return nil, false
	}
	python, ok := buildValidator(ts, pythonSchema, config, defs)
	if !ok {
		return nil, false
	}
	return &jsonOrPython{
		json:   json,
		python: python,
		name:   "json-or-python[json=" + json.getName() + ",python=" + python.getName() + "]",
	}, true
}

func (j *jsonOrPython) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	if st.extra.inputType == inputPython {
		return j.python.validate(ts, in, st)
	}
	return j.json.validate(ts, in, st)
}

func (j *jsonOrPython) getName() string { return j.name }

// laxOrStrictValidator is LaxOrStrictValidator.
type laxOrStrictValidator struct {
	strict          bool
	laxValidator    validator
	strictValidator validator
	name            string
}

func buildLaxOrStrict(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	lax, ok := buildSubValidator(ts, schema, config, strLaxSchema, defs)
	if !ok {
		return nil, false
	}
	strict, ok := buildSubValidator(ts, schema, config, strStrictSchema, defs)
	if !ok {
		return nil, false
	}
	strictOnly, ok := isStrict(ts, schema, config)
	if !ok {
		return nil, false
	}
	return &laxOrStrictValidator{
		strict:          strictOnly,
		laxValidator:    lax,
		strictValidator: strict,
		name:            "lax-or-strict[lax=" + lax.getName() + ",strict=" + strict.getName() + "]",
	}, true
}

func (l *laxOrStrictValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	if st.strictOr(l.strict) {
		return l.strictValidator.validate(ts, in, st)
	}
	// A union in smart mode prefers what the strict validator takes, so that
	// one has the first try.
	if st.exactness != noExactness {
		v, err := l.strictValidator.validate(ts, in, st)
		if err == nil {
			return v, nil
		}
		dropError(ts, err)
		st.floorExactness(exactnessLax)
	}
	return l.laxValidator.validate(ts, in, st)
}

func (l *laxOrStrictValidator) getName() string { return l.name }
