// The validator arguments. Translates src/validators/arguments.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() { registerValidator("arguments", buildArguments) }

// argumentsValidator is ArgumentsValidator.
type argumentsValidator struct{ callParameters }

func buildArguments(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	list, ok := schemaReqList(ts, schema, strArgumentsSchema)
	if !ok {
		return nil, false
	}
	a := &argumentsValidator{}
	hadDefault, hadKeywordOnly := false, false
	// Building a validator can run Python code, which can change the list.
	for i := 0; i < vm.PyList_Size(ts, list); i++ {
		arg := vm.PyList_GetItemRef(ts, list, i)
		p, ok := newCallParameter(ts, arg)
		if !ok {
			return nil, false
		}
		mode, found, ok := schemaStr(ts, arg, strMode)
		if !ok {
			return nil, false
		}
		if !found {
			mode = "positional_or_keyword"
		}
		// The crate takes any other mode for a variadic parameter, which can
		// be given in no way.
		p.positional = mode == "positional_only" || mode == "positional_or_keyword"
		p.keyword = mode == "keyword_only" || mode == "positional_or_keyword"
		if p.positional {
			a.positionalCount = i + 1
		}
		if mode == "keyword_only" {
			hadKeywordOnly = true
		}
		if p.keyword {
			if !p.buildLookup(ts, arg) {
				return nil, false
			}
		}
		if !p.buildValidator(ts, arg, config, defs) {
			return nil, false
		}
		if hasDefault(p.validator) {
			hadDefault = true
		} else if hadDefault && !hadKeywordOnly {
			return nil, raiseSchemaError(ts, "Non-default argument '%s' follows default argument", p.name)
		}
		a.parameters = append(a.parameters, p)
	}

	mode, found, ok := schemaStr(ts, schema, strVarKwargsMode)
	if !ok {
		return nil, false
	}
	switch {
	case !found || mode == "uniform":
	case mode == "unpacked-typed-dict":
		a.unpacked = true
	default:
		return nil, raiseSchemaError(ts, "Invalid var_kwargs mode: `%s`, expected `uniform` or `unpacked-typed-dict`", mode)
	}
	if a.varKwargs, ok = buildOptionalValidator(ts, schema, strVarKwargsSchema, config, defs); !ok {
		return nil, false
	}
	if a.unpacked && a.varKwargs == nil {
		return nil, raiseSchemaError(ts, "`var_kwargs_schema` must be specified when `var_kwargs_mode` is `'unpacked-typed-dict'`")
	}
	if a.varArgs, ok = buildOptionalValidator(ts, schema, strVarArgsSchema, config, defs); !ok {
		return nil, false
	}
	var lookups []*lookupPathCollection
	for i := range a.parameters {
		if p := &a.parameters[i]; p.keyword {
			lookups = append(lookups, &p.lookup)
		}
	}
	a.keys = newKeyIndex(lookups)
	if !a.buildOptions(ts, schema, config) {
		return nil, false
	}
	return a, true
}

// buildOptionalValidator builds the validator of the schema at key, or returns
// nil when there is none.
func buildOptionalValidator(ts *TS, schema Value, key internedString, config Value, defs *definitionsBuilder) (validator, bool) {
	inner, ok := schemaGet(ts, schema, key)
	if !ok || inner.IsNULL() {
		return nil, ok
	}
	return buildValidator(ts, inner, config, defs)
}

func (a *argumentsValidator) getName() string { return "arguments" }

func (a *argumentsValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	args, err := a.validateCallArgs(ts, in, st)
	return args.pack(err)
}

func (a *argumentsValidator) validateCallArgs(ts *TS, in input, st *validationState) (callArgs, *valError) {
	// The arguments have no partial validation.
	st.allowPartial = partialOff
	args, err := in.validateArgs(ts)
	if err != nil {
		return callArgs{}, err
	}
	return a.callParameters.validate(ts, in, &args, st, a.extra, true)
}

func (a *argumentsValidator) debugNode() any {
	parameters := debugList{}
	for i := range a.parameters {
		p := &a.parameters[i]
		key, lookup := any(debugNone), any(debugNone)
		if p.keyword {
			key, lookup = debugSome{p.nameV}, debugSome{&p.lookup}
		}
		parameters = append(parameters, debugStruct{"Parameter", []debugField{
			{"positional", p.positional}, {"name", p.name}, {"kwarg_key", key}, {"validator", p.validator}, {"lookup_path_collection", lookup},
		}})
	}
	mode := debugRaw("Uniform")
	if a.unpacked {
		mode = "UnpackedTypedDict"
	}
	return debugVariant("Arguments", "ArgumentsValidator", debugField{"parameters", parameters},
		debugField{"positional_params_count", a.positionalCount}, debugField{"var_args_validator", debugOptionalValidator(a.varArgs)},
		debugField{"var_kwargs_mode", mode}, debugField{"var_kwargs_validator", debugOptionalValidator(a.varKwargs)},
		debugField{"loc_by_alias", a.locByAlias}, debugField{"extra", a.extra},
		debugField{"validate_by_alias", a.validateByAlias}, debugField{"validate_by_name", a.validateByName})
}
