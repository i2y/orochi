// The validator arguments-v3. Translates src/validators/arguments_v3.rs; its
// validate_from_argskwargs is callParameters.validate.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() { registerValidator("arguments-v3", buildArgumentsV3) }

// parameterMode is ParameterMode.
type parameterMode uint8

const (
	positionalOnly parameterMode = iota
	positionalOrKeyword
	varArgs
	keywordOnly
	varKwargsUniform
	varKwargsUnpackedTypedDict
)

// parameterModeNames has the names of the schema and of the crate.
var parameterModeNames = [...]struct{ schema, debug string }{
	{"positional_only", "PositionalOnly"},
	{"positional_or_keyword", "PositionalOrKeyword"},
	{"var_args", "VarArgs"},
	{"keyword_only", "KeywordOnly"},
	{"var_kwargs_uniform", "VarKwargsUniform"},
	{"var_kwargs_unpacked_typed_dict", "VarKwargsUnpackedTypedDict"},
}

// v3Parameter is Parameter: a callParameter with its mode, also a variadic
// one.
type v3Parameter struct {
	callParameter
	mode parameterMode
}

// argumentsV3Validator is ArgumentsV3Validator.
type argumentsV3Validator struct {
	parameters []v3Parameter
	// call has the parameters in the form in which an ArgsKwargs is validated,
	// the options, and the keys of all parameters.
	call callParameters
}

func buildArgumentsV3(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	list, ok := schemaReqList(ts, schema, strArgumentsSchema)
	if !ok {
		return nil, false
	}
	a := &argumentsV3Validator{}
	hadDefault := false
	var had [len(parameterModeNames)]bool
	names := map[string]struct{}{}
	// Building a validator can run Python code, which can change the list.
	for i := 0; i < vm.PyList_Size(ts, list); i++ {
		arg := vm.PyList_GetItemRef(ts, list, i)
		q, ok := newCallParameter(ts, arg)
		if !ok {
			return nil, false
		}
		p := v3Parameter{callParameter: q}
		if _, found := names[p.name]; found {
			return nil, raiseSchemaError(ts, "Duplicate parameter '%s'", p.name)
		}
		names[p.name] = struct{}{}
		if p.mode, ok = parameterModeOf(ts, arg); !ok || !checkParameterOrder(ts, p.name, p.mode, &had) {
			return nil, false
		}
		p.positional = p.mode == positionalOnly || p.mode == positionalOrKeyword
		p.keyword = p.mode == keywordOnly || p.mode == positionalOrKeyword
		if !p.buildValidator(ts, arg, config, defs) {
			return nil, false
		}
		if hasDefault(p.validator) {
			hadDefault = true
		} else if hadDefault && !had[keywordOnly] {
			return nil, raiseSchemaError(ts, "Required parameter '%s' follows parameter with default", p.name)
		}
		if !p.buildLookup(ts, arg) {
			return nil, false
		}
		a.parameters = append(a.parameters, p)
	}
	var lookups []*lookupPathCollection
	for i := range a.parameters {
		p := &a.parameters[i]
		lookups = append(lookups, &p.lookup)
		switch p.mode {
		case varArgs:
			a.call.varArgs = p.validator
		case varKwargsUniform, varKwargsUnpackedTypedDict:
			a.call.varKwargs = p.validator
			a.call.unpacked = p.mode == varKwargsUnpackedTypedDict
		default:
			if p.positional {
				a.call.positionalCount++
			}
			a.call.parameters = append(a.call.parameters, p.callParameter)
		}
	}
	a.call.keys = newKeyIndex(lookups)
	if !a.call.buildOptions(ts, schema, config) {
		return nil, false
	}
	return a, true
}

// parameterModeOf reads the mode of the parameter arg.
func parameterModeOf(ts *TS, arg Value) (parameterMode, bool) {
	name, found, ok := schemaStr(ts, arg, strMode)
	if !ok {
		return 0, false
	}
	if !found {
		return positionalOrKeyword, true
	}
	for mode := range parameterModeNames {
		if parameterModeNames[mode].schema == name {
			return parameterMode(mode), true
		}
	}
	return 0, raiseSchemaError(ts, "Invalid var_kwargs mode: `%s`", name)
}

// checkParameterOrder checks that a parameter with mode can follow those whose
// modes are in had, and adds the mode.
func checkParameterOrder(ts *TS, name string, mode parameterMode, had *[len(parameterModeNames)]bool) bool {
	hadVarKwargs := had[varKwargsUniform] || had[varKwargsUnpackedTypedDict]
	format := ""
	switch mode {
	case positionalOnly:
		if had[positionalOrKeyword] || had[varArgs] || had[keywordOnly] || hadVarKwargs {
			format = "Positional only parameter '%s' cannot follow other parameter kinds"
		}
	case positionalOrKeyword:
		if had[varArgs] || had[keywordOnly] || hadVarKwargs {
			format = "Positional or keyword parameter '%s' cannot follow variadic or keyword only parameters"
		}
	case varArgs:
		if had[varArgs] {
			format = "Duplicate variadic positional parameter '%s'"
		} else if had[keywordOnly] || hadVarKwargs {
			format = "Variadic positional parameter '%s' cannot follow variadic or keyword only parameters"
		}
	case keywordOnly:
		if hadVarKwargs {
			format = "Keyword only parameter '%s' cannot follow variadic keyword only parameter"
		}
	default:
		if hadVarKwargs {
			format = "Duplicate variadic keyword parameter '%s'"
		}
	}
	if format != "" {
		return raiseSchemaError(ts, format, name)
	}
	had[mode] = true
	return true
}

func (a *argumentsV3Validator) getName() string { return "arguments-v3" }

func (a *argumentsV3Validator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	args, err := a.validateCallArgs(ts, in, st)
	return args.pack(err)
}

func (a *argumentsV3Validator) validateCallArgs(ts *TS, in input, st *validationState) (callArgs, *valError) {
	// The arguments have no partial validation.
	st.allowPartial = partialOff
	dict, err := in.validateDict(ts, false)
	if err == nil {
		return a.validateMapping(ts, in, &dict, st)
	}
	if err.kind == internalErr {
		vm.X_PyErr_Clear(ts)
	}
	args, err := in.validateArgsV3(ts)
	if err != nil {
		return callArgs{}, err
	}
	return a.call.validate(ts, in, &args, st, st.extraBehaviorOr(a.call.extra), false)
}

// validateMapping is validate_from_mapping: the names of the parameters are
// the keys of dict, and the variadic ones have a tuple and a dict as values.
func (a *argumentsV3Validator) validateMapping(ts *TS, in input, dict *validatedDict, st *validationState) (callArgs, *valError) {
	lookup, ok := a.call.lookupType(ts, st)
	if !ok {
		return callArgs{}, errInternal
	}
	r := callResult{kwargs: vm.PyDict_New()}
	r.expect(a.call.positionalCount)
	r.used.init(&a.call.keys)
	extra := st.extraBehaviorOr(a.call.extra)
	for i := range a.parameters {
		p := &a.parameters[i]
		var path *lookupPath
		var value input
		paths := p.lookup.lookupPaths(lookup)
		for i := range paths {
			v, found, err := dict.getItem(ts, &paths[i])
			if err != nil {
				return callArgs{}, err
			}
			if found {
				path, value = &paths[i], v
				break
			}
		}
		var err *valError
		if path == nil {
			err = a.missingValue(ts, in, p, lookup, st, &r)
		} else {
			// The key counts as used also when its value is wrong.
			r.used.insert(path)
			err = a.validateValue(ts, p, path, value, st, &r)
		}
		if err != nil {
			return callArgs{}, err
		}
	}
	if extra != extraIgnore && !dict.isPyGetAttr() {
		if err := a.checkExtra(ts, dict, extra, &r); err != nil {
			return callArgs{}, err
		}
	}
	return r.finish()
}

// validateValue validates value, which the parameter p has at path.
func (a *argumentsV3Validator) validateValue(ts *TS, p *v3Parameter, path *lookupPath, value input, st *validationState, r *callResult) *valError {
	switch p.mode {
	case varArgs:
		return a.validateVarArgs(ts, p, path, value, st, r)
	case varKwargsUniform:
		return a.validateVarKwargs(ts, p, path, value, st, r)
	}
	v, err := p.validator.validate(ts, value, st)
	if err != nil {
		if err.kind != lineErrors {
			return err
		}
		r.errors.extendPath(err, path, a.call.locByAlias, p.name)
		return nil
	}
	return r.addValue(ts, p, v)
}

// addValue adds the validated value of a parameter that is not variadic, or of
// an unpacked typed dict.
func (r *callResult) addValue(ts *TS, p *v3Parameter, v Value) *valError {
	switch {
	case p.positional:
		r.args = append(r.args, v)
		return nil
	case p.mode == varKwargsUnpackedTypedDict:
		return r.addDict(ts, v)
	}
	return r.setKwarg(ts, p.nameV, v)
}

func (a *argumentsV3Validator) validateVarArgs(ts *TS, p *v3Parameter, path *lookupPath, value input, st *validationState, r *callResult) *valError {
	seq, exact, err := value.validateTuple(ts, false)
	if err != nil {
		if err.kind == internalErr {
			vm.X_PyErr_Clear(ts)
		}
		r.errors.extendPath(newValError(errTupleType(), value), path, a.call.locByAlias, p.name)
		return nil
	}
	st.floorExactness(exact)
	it, err := seq.iterate(ts)
	if err != nil {
		return err
	}
	for i := int64(0); ; i++ {
		item, ok, failed := it.next(ts)
		if failed {
			// orochi: the crate panics when the iterator raises.
			return errInternal
		}
		if !ok {
			return nil
		}
		v, err := p.validator.validate(ts, item, st)
		switch {
		case err == nil:
			r.args = append(r.args, v)
		case err.kind == lineErrors:
			r.errors.extendPath(err.withOuterLocation(locInt(i)), path, a.call.locByAlias, p.name)
		default:
			return err
		}
	}
}

func (a *argumentsV3Validator) validateVarKwargs(ts *TS, p *v3Parameter, path *lookupPath, value input, st *validationState, r *callResult) *valError {
	kwargs, ok := value.asKwargs(ts)
	if !ok {
		return errInternal
	}
	if kwargs.IsNULL() {
		r.errors.extendPath(newValError(errDictType(), value), path, a.call.locByAlias, p.name)
		return nil
	}
	items := validatedDict{kind: dictExact, py: kwargs}
	it, err := items.iterate(ts)
	if err != nil {
		return err
	}
	for {
		key, item, ok, err := it.next(ts)
		if !ok {
			return err
		}
		// A str without UTF-8 is fine: nobody asks for its text.
		if _, bad, _ := validateKey(ts, key); bad != nil {
			bad.withOuterLocation(key.locItem(ts)).withOuterLocation(p.loc)
			for i := range bad.lines {
				bad.lines[i].typ = errInvalidKey()
			}
			r.errors.extend(bad)
			continue
		}
		v, err := p.validator.validate(ts, item, st)
		switch {
		case err == nil:
			if err := r.setKwarg(ts, key.py, v); err != nil {
				return err
			}
		case err.kind == lineErrors:
			r.errors.extendPath(err.withOuterLocation(key.locItem(ts)), path, a.call.locByAlias, p.name)
		default:
			return err
		}
	}
}

// missingValue takes the default of the parameter p, which has no value, or
// adds an error. in is the input.
func (a *argumentsV3Validator) missingValue(ts *TS, in input, p *v3Parameter, lookup lookupType, st *validationState, r *callResult) *valError {
	switch p.mode {
	case varArgs, varKwargsUniform:
		return nil
	case varKwargsUnpackedTypedDict:
		v, err := p.validator.validate(ts, pythonInput(vm.PyDict_New()), st)
		if err != nil {
			if err.kind != lineErrors {
				return err
			}
			r.errors.extendAt(err, p.loc)
			return nil
		}
		return r.addDict(ts, v)
	}
	v, ok, err := defaultValue(ts, p.validator, &p.loc, st)
	if err != nil {
		return err
	}
	if ok {
		return r.addValue(ts, p, v)
	}
	typ := errMissingArgument()
	switch p.mode {
	case positionalOnly:
		typ = errMissingPositionalOnlyArgument()
	case keywordOnly:
		typ = errMissingKeywordOnlyArgument()
	}
	r.errors.add(typ, in, p.lookup.errorLoc(lookup, a.call.locByAlias))
	return nil
}

// checkExtra looks at the items of dict that no parameter has used.
func (a *argumentsV3Validator) checkExtra(ts *TS, dict *validatedDict, extra extraBehavior, r *callResult) *valError {
	it, err := dict.iterate(ts)
	if err != nil {
		return err
	}
	for {
		key, value, ok, err := it.next(ts)
		if !ok {
			return err
		}
		k, bad, err := validateKey(ts, key)
		if err != nil {
			return err
		}
		if bad != nil {
			r.errors.invalidKey(ts, bad, key)
			continue
		}
		if used, _ := r.used.contains(&a.call.keys, k.text); !used && extra == extraForbid {
			r.errors.add(errExtraForbidden(), value, location{key.locItem(ts)})
		}
	}
}

func (a *argumentsV3Validator) debugNode() any {
	parameters := debugList{}
	for i := range a.parameters {
		p := &a.parameters[i]
		parameters = append(parameters, debugStruct{"Parameter", []debugField{
			{"name", p.name}, {"mode", debugRaw(parameterModeNames[p.mode].debug)}, {"lookup_path_collection", &p.lookup}, {"validator", p.validator},
		}})
	}
	c := &a.call
	return debugVariant("ArgumentsV3", "ArgumentsV3Validator", debugField{"parameters", parameters},
		debugField{"positional_params_count", c.positionalCount}, debugField{"loc_by_alias", c.locByAlias}, debugField{"extra", c.extra},
		debugField{"validate_by_alias", c.validateByAlias}, debugField{"validate_by_name", c.validateByName})
}
