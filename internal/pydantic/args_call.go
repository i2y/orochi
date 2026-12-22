// The validation of the arguments of a call, for the validators arguments and
// arguments-v3: ArgumentsValidator::validate of src/validators/arguments.rs
// and validate_from_argskwargs of src/validators/arguments_v3.rs, which do the
// same but for what callParameters says. Also src/validators/call.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

// callParameters are the parameters of a function.
type callParameters struct {
	aliasOptions
	// parameters are those that are not variadic, in order.
	parameters []callParameter
	// keys are the keys under which keyword arguments are looked up.
	keys keyIndex
	// positionalCount is positional_params_count: the positional arguments
	// from here on are for varArgs.
	positionalCount int
	varArgs         validator // nil: more positional arguments are an error
	varKwargs       validator // nil: unknown keyword arguments follow extra
	// unpacked says that varKwargs validates the unknown keyword arguments as
	// one dict (Unpack[TypedDict]), not each value.
	unpacked bool
	extra    extraBehavior
}

// callParameter is Parameter.
type callParameter struct {
	name  string
	nameV Value   // the name as a str
	loc   locItem // the name as a location
	// positional and keyword say how the argument can be given.
	positional bool
	keyword    bool
	lookup     lookupPathCollection
	validator  validator
}

// newCallParameter reads the name of a parameter from arg, one item of
// arguments_schema.
func newCallParameter(ts *TS, arg Value) (callParameter, bool) {
	var p callParameter
	arg, ok := asDict(ts, arg)
	if !ok {
		return p, false
	}
	p.nameV, p.name, ok = schemaReqName(ts, arg)
	p.loc = locText(p.name)
	return p, ok
}

// buildValidator builds the validator of the parameter from arg and checks its
// default.
func (p *callParameter) buildValidator(ts *TS, arg, config Value, defs *definitionsBuilder) bool {
	var ok bool
	if p.validator, ok = buildFieldValidator(ts, arg, config, "Parameter '%s'", p.name, defs); !ok {
		return false
	}
	if omitsOnError(p.validator) {
		return raiseSchemaError(ts, "Parameter '%s': omit_on_error cannot be used with arguments", p.name)
	}
	return true
}

// buildLookup builds the lookup paths of the parameter from arg.
func (p *callParameter) buildLookup(ts *TS, arg Value) bool {
	alias, ok := schemaGet(ts, arg, strAlias)
	if ok {
		p.lookup, ok = newLookupPathCollection(ts, alias, p.nameV)
	}
	return ok
}

// buildOptions reads the options that both validators have.
func (c *callParameters) buildOptions(ts *TS, schema, config Value) bool {
	locByAlias, ok := schemaBool(ts, config, strLocByAlias)
	if !ok {
		return false
	}
	c.locByAlias = locByAlias.or(true)
	if c.extra, ok = extraBehaviorFrom(ts, schema, config, extraForbid); !ok {
		return false
	}
	if c.validateByAlias, ok = schemaOrConfigBool(ts, schema, config, strValidateByAlias, strValidateByAlias); !ok {
		return false
	}
	c.validateByName, ok = schemaOrConfigBool(ts, schema, config, strValidateByName, strValidateByName)
	return ok
}

// callResult collects what the validation of arguments gives.
type callResult struct {
	// args are the positional arguments, in the items of tuple as long as
	// they have room there.
	args   []Value
	tuple  *vm.TupleObject
	kwargs Value // a dict
	used   usedKeys
	errors fieldErrors
}

// expect makes the tuple for n positional arguments. When there are more, from
// defaults, or fewer, finish makes another one.
func (r *callResult) expect(n int) {
	r.tuple = vm.PyTuple_New(n)
	r.args = r.tuple.ObItem[:0]
}

func (r *callResult) setKwarg(ts *TS, key, value Value) *valError {
	if vm.PyDict_SetItem(ts, r.kwargs, key, value) < 0 {
		return errInternal
	}
	return nil
}

// addDict adds the items of value, the result of the validator of a typed dict
// for the keyword arguments.
func (r *callResult) addDict(ts *TS, value Value) *valError {
	if !vm.PyDict_Check(value) {
		// orochi: the crate panics (PyO3's PanicException).
		notInstance(ts, value, "dict")
		return errInternal
	}
	if vm.PyDict_Update(ts, r.kwargs, value) < 0 {
		return errInternal
	}
	return nil
}

// callArgs are the arguments of a call, once they are validated.
type callArgs struct {
	args   *vm.TupleObject
	kwargs Value // a dict
}

// pack returns the tuple (args, kwargs), the result of the validators.
func (c callArgs) pack(err *valError) (Value, *valError) {
	if err != nil {
		return vm.NULL, err
	}
	return vm.PyTuple_Pack(vm.ValueOf(c.args), c.kwargs), nil
}

// finish returns the arguments, or the errors.
func (r *callResult) finish() (callArgs, *valError) {
	if err := r.errors.err(); err != nil {
		return callArgs{}, err
	}
	if len(r.args) != len(r.tuple.ObItem) {
		r.tuple = vm.PyTuple_New(len(r.args))
		copy(r.tuple.ObItem, r.args)
	}
	return callArgs{r.tuple, r.kwargs}, nil
}

// validate validates the arguments a, which are those of the input in.
// setFieldName says that the validators of the parameters see the names of the
// parameters as field names, as only those of the first version do.
func (c *callParameters) validate(ts *TS, in input, a *arguments, st *validationState, extra extraBehavior, setFieldName bool) (callArgs, *valError) {
	lookup, ok := c.lookupType(ts, st)
	if !ok {
		return callArgs{}, errInternal
	}
	size := 0
	if a.hasKwargs {
		size = a.kwargsLen(ts)
	}
	r := callResult{kwargs: vm.PyDict_NewPresized(size, true)}
	r.used.init(&c.keys)
	given := a.argsLen()
	if c.varArgs == nil {
		given = min(given, c.positionalCount)
	}
	r.expect(given)

	fieldName := st.fieldName
	for i := range c.parameters {
		p := &c.parameters[i]
		if setFieldName {
			st.fieldName = p.nameV
		}
		err := c.validateParameter(ts, in, a, i, p, lookup, st, &r)
		st.fieldName = fieldName
		if err != nil {
			return callArgs{}, err
		}
	}

	// The positional arguments that no parameter has taken.
	for i := c.positionalCount; i < a.argsLen(); i++ {
		if vm.X_Py_CheckVisit(ts) {
			return callArgs{}, errInternal
		}
		item := a.arg(i)
		if c.varArgs == nil {
			r.errors.add(errUnexpectedPositionalArgument(), item, location{locInt(int64(i))})
			continue
		}
		v, err := c.varArgs.validate(ts, item, st)
		switch {
		case err == nil:
			r.args = append(r.args, v)
		case err.kind == lineErrors:
			r.errors.extendAt(err, locInt(int64(i)))
		default:
			return callArgs{}, err
		}
	}

	var remaining Value
	if c.unpacked {
		remaining = vm.PyDict_New()
	}
	if size > r.used.count {
		it, _ := a.kwargs.iterate(ts) // which fails for other kinds only
		for {
			key, value, ok, err := it.next(ts)
			if err != nil {
				return callArgs{}, err
			}
			if !ok {
				break
			}
			if err := c.validateKwarg(ts, key, value, remaining, st, extra, &r); err != nil {
				return callArgs{}, err
			}
		}
	}
	if c.unpacked {
		v, err := c.varKwargs.validate(ts, pythonInput(remaining), st)
		switch {
		case err == nil:
			if err := r.addDict(ts, v); err != nil {
				return callArgs{}, err
			}
		case err.kind == lineErrors:
			r.errors.extend(err)
		default:
			return callArgs{}, err
		}
	}
	return r.finish()
}

// validateParameter finds the argument of the parameter p, the one at index,
// and validates it.
func (c *callParameters) validateParameter(ts *TS, in input, a *arguments, index int, p *callParameter, lookup lookupType,
	st *validationState, r *callResult) *valError {
	hasPos := p.positional && index < a.argsLen()
	var path *lookupPath
	var kw input
	if p.keyword && a.hasKwargs {
		var err *valError
		if path, kw, err = a.lookupKwarg(ts, &p.lookup, lookup); err != nil {
			return err
		}
		if path != nil {
			r.used.insert(path)
		}
	}
	switch {
	case hasPos && path != nil:
		r.errors.add(errMultipleArgumentValues(), kw, location{p.loc})
	case hasPos:
		v, err := p.validator.validate(ts, a.arg(index), st)
		switch {
		case err == nil:
			r.args = append(r.args, v)
		case err.kind == lineErrors:
			r.errors.extendAt(err, locInt(int64(index)))
		default:
			return err
		}
	case path != nil:
		v, err := p.validator.validate(ts, kw, st)
		switch {
		case err == nil:
			return r.setKwarg(ts, p.nameV, v)
		case err.kind == lineErrors:
			r.errors.extendPath(err, path, c.locByAlias, p.name)
		default:
			return err
		}
	default:
		v, ok, err := defaultValue(ts, p.validator, &p.loc, st)
		switch {
		case err != nil:
			return err
		case ok && p.keyword:
			return r.setKwarg(ts, p.nameV, v)
		case ok:
			r.args = append(r.args, v)
		case !p.keyword:
			r.errors.add(errMissingPositionalOnlyArgument(), in, location{locInt(int64(index))})
		case p.positional:
			r.errors.add(errMissingArgument(), in, p.lookup.errorLoc(lookup, c.locByAlias))
		default:
			r.errors.add(errMissingKeywordOnlyArgument(), in, p.lookup.errorLoc(lookup, c.locByAlias))
		}
	}
	return nil
}

// validateKwarg validates a keyword argument unless a parameter has taken it.
// With unpacked it goes into remaining.
func (c *callParameters) validateKwarg(ts *TS, key, value input, remaining Value, st *validationState, extra extraBehavior,
	r *callResult) *valError {
	k, bad, err := validateKey(ts, key)
	if err != nil {
		return err
	}
	if bad != nil {
		r.errors.invalidKey(ts, bad, key)
		return nil
	}
	if used, _ := r.used.contains(&c.keys, k.text); used {
		return nil
	}
	switch {
	case c.varKwargs == nil:
		if extra == extraForbid {
			r.errors.add(errUnexpectedKeywordArgument(), value, location{key.locItem(ts)})
		}
	case c.unpacked:
		v := value.toObject(ts)
		if v.IsNULL() || vm.PyDict_SetItem(ts, remaining, k.toObject(ts, st), v) < 0 {
			return errInternal
		}
	default:
		v, err := c.varKwargs.validate(ts, value, st)
		switch {
		case err == nil:
			return r.setKwarg(ts, k.toObject(ts, st), v)
		case err.kind == lineErrors:
			r.errors.extendAt(err, key.locItem(ts))
		default:
			return err
		}
	}
	return nil
}

/* ----- call */

func init() { registerValidator("call", buildCall) }

// callValidator is CallValidator: it validates arguments, calls a function
// with them and can validate what that returns.
type callValidator struct {
	function  Value
	arguments validator
	returns   validator // or nil
	name      string
}

var strUnknown = newInterned("<unknown>")

func buildCall(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	c := &callValidator{}
	argumentsSchema, ok := schemaReq(ts, schema, strArgumentsSchema)
	if !ok {
		return nil, false
	}
	if c.arguments, ok = buildValidator(ts, argumentsSchema, config, defs); !ok {
		return nil, false
	}
	returnSchema, ok := schemaGet(ts, schema, strReturnSchema)
	if !ok {
		return nil, false
	}
	if !returnSchema.IsNULL() {
		if c.returns, ok = buildValidator(ts, returnSchema, config, defs); !ok {
			return nil, false
		}
	}
	if c.function, ok = schemaReq(ts, schema, strFunction); !ok {
		return nil, false
	}
	name, ok := calledFunctionName(ts, schema, c.function)
	if !ok {
		return nil, false
	}
	c.name = "call[" + displayObject(ts, name) + "]"
	return c, true
}

// calledFunctionName returns the name of the function of a call schema, a str.
func calledFunctionName(ts *TS, schema, function Value) (Value, bool) {
	name, ok := schemaGet(ts, schema, strFunctionName)
	if !ok {
		return vm.NULL, false
	}
	if name.IsNULL() {
		if name = vm.PyObject_GetAttr(ts, function, strDunderName.value(ts)); name.IsNULL() {
			vm.X_PyErr_Clear(ts)
			// The function of a partial.
			f := vm.PyObject_GetAttr(ts, function, strFunc.value(ts))
			if f.IsNULL() {
				vm.X_PyErr_Clear(ts)
				return strUnknown.value(ts), true
			}
			if name = vm.PyObject_GetAttr(ts, f, strDunderName.value(ts)); name.IsNULL() {
				return vm.NULL, false
			}
		}
	}
	if !vm.PyUnicode_Check(name) {
		notInstance(ts, name, "str")
		return vm.NULL, false
	}
	return name, true
}

func (c *callValidator) getName() string { return c.name }

// callArgsValidator is a validator that can give the arguments of a call
// without the tuple around them.
type callArgsValidator interface {
	validateCallArgs(ts *TS, in input, st *validationState) (callArgs, *valError)
}

func (c *callValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	var args *vm.TupleObject
	var kwargs *vm.DictObject
	if v, ok := c.arguments.(callArgsValidator); ok {
		a, err := v.validateCallArgs(ts, in, st)
		if err != nil {
			return vm.NULL, err
		}
		args, kwargs = a.args, vm.ObjectOf[vm.DictObject](a.kwargs)
	} else {
		arguments, err := c.arguments.validate(ts, in, st)
		if err != nil {
			return vm.NULL, err
		}
		if args, kwargs, ok = argsAndKwargs(arguments); !ok {
			setError(ts, vm.PyExc_TypeError, "Arguments validator should return a tuple of (args, kwargs) or a dict of kwargs")
			return vm.NULL, errInternal
		}
	}
	result := vm.PyObject_Call(ts, c.function, args, kwargs)
	if result.IsNULL() {
		return vm.NULL, errInternal
	}
	if c.returns == nil {
		return result, nil
	}
	v, err := c.returns.validate(ts, pythonInput(result), st)
	if err != nil {
		return vm.NULL, err.withOuterLocation(locText("return"))
	}
	return v, nil
}

// argsAndKwargs takes the tuple (args, kwargs) or the dict kwargs apart.
func argsAndKwargs(v Value) (*vm.TupleObject, *vm.DictObject, bool) {
	if vm.PyDict_Check(v) {
		return vm.PyTuple_New(0), vm.ObjectOf[vm.DictObject](v), true
	}
	if !vm.PyTuple_Check(v) {
		return nil, nil, false
	}
	items := vm.ObjectOf[vm.TupleObject](v).ObItem
	if len(items) != 2 || !vm.PyTuple_Check(items[0]) || !vm.PyDict_Check(items[1]) {
		return nil, nil, false
	}
	return vm.ObjectOf[vm.TupleObject](items[0]), vm.ObjectOf[vm.DictObject](items[1]), true
}

func (c *callValidator) debugNode() any {
	return debugVariant("FunctionCall", "CallValidator", debugField{"function", c.function}, debugField{"arguments_validator", c.arguments},
		debugField{"return_validator", debugOptionalValidator(c.returns)}, debugField{"name", c.name})
}
