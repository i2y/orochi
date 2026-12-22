// Translates src/validators/dict.rs, ordered_dict.rs, counter.rs and
// frozendict.rs, which differ in the inputs that they take and in the class of
// the result, and src/common/frozendict.rs.

package pydantic

import (
	"github.com/i2y/orochi/internal/pydantic/jiter"
	"github.com/i2y/orochi/internal/vm"
)

func init() {
	for i := range dictClasses {
		c := &dictClasses[i]
		registerValidator(c.typ, func(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
			return buildDict(ts, c, schema, config, defs)
		})
	}
}

// dictClass is what one of the four validators has of its own.
type dictClass struct {
	typ       string // EXPECTED_TYPE
	variant   string // of CombinedValidator
	fieldType string // in the errors of the length
	// input says which inputs are taken.
	input func(in input, ts *TS, strict bool) (validatedDict, exactness, *valError)
	// result makes the result from the dict of the validated items, or returns
	// NULL with an exception set.
	result func(ts *TS, items Value) Value
}

var dictClasses = [...]dictClass{
	{"dict", "Dict", "Dictionary",
		func(in input, ts *TS, strict bool) (validatedDict, exactness, *valError) {
			// A dict does not change the exactness.
			d, err := in.validateDict(ts, strict)
			return d, exactnessExact, err
		},
		func(_ *TS, items Value) Value { return items }},
	{"ordered-dict", "OrderedDict", "OrderedDict", input.validateOrderedDict,
		func(ts *TS, items Value) Value { return callClass(ts, getOrderedDictType(ts), items) }},
	{"counter", "Counter", "Counter", input.validateCounter,
		func(ts *TS, items Value) Value { return callClass(ts, getCounterType(ts), items) }},
	{"frozendict", "FrozenDict", "Frozendict", input.validateFrozenDict, vm.PyFrozenDict_New},
}

// callClass calls class, which is NULL when its import failed, with arg.
func callClass(ts *TS, class, arg Value) Value {
	if class.IsNULL() {
		return class
	}
	return vm.PyObject_CallOneArg(ts, class, arg)
}

// dictValidator is DictValidator, OrderedDictValidator, CounterValidator and
// FrozenDictValidator.
type dictValidator struct {
	class          *dictClass
	strict         bool
	keyValidator   validator
	valueValidator validator
	limits         lengthLimits
	name           string
}

func buildDict(ts *TS, class *dictClass, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	key, ok := validatorOrAny(ts, schema, config, defs, strKeysSchema)
	if !ok {
		return nil, false
	}
	value, ok := validatorOrAny(ts, schema, config, defs, strValuesSchema)
	if !ok {
		return nil, false
	}
	v := &dictValidator{class: class, keyValidator: key, valueValidator: value,
		name: class.typ + "[" + key.getName() + "," + value.getName() + "]"}
	if v.strict, ok = isStrict(ts, schema, config); !ok {
		return nil, false
	}
	if v.limits.minLength, ok = schemaUsize(ts, schema, strMinLength); !ok {
		return nil, false
	}
	if v.limits.maxLength, ok = schemaUsize(ts, schema, strMaxLength); !ok {
		return nil, false
	}
	failFast, ok := schemaBool(ts, schema, strFailFast)
	v.limits.failFast = failFast.or(false)
	return v, ok
}

func (v *dictValidator) getName() string { return v.name }

func (v *dictValidator) debugNode() any {
	return debugVariant(v.class.variant, v.class.variant+"Validator",
		debugField{"strict", v.strict},
		debugField{"key_validator", v.keyValidator},
		debugField{"value_validator", v.valueValidator},
		debugField{"min_length", debugOptionalUsize(v.limits.minLength)},
		debugField{"max_length", debugOptionalUsize(v.limits.maxLength)},
		debugField{"fail_fast", v.limits.failFast},
		debugField{"name", v.name})
}

// keyLoc is the key in the location of an error. member is the item when it is
// one of a JSON object.
func (item *dictItem) keyLoc(ts *TS, member *jiter.Member) locItem {
	if member != nil {
		return locText(member.Key)
	}
	return item.key.locItem(ts)
}

func (v *dictValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	dict, e, err := v.class.input(in, ts, st.strictOr(v.strict))
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(e)
	it, err := dict.iterate(ts)
	if err != nil {
		return vm.NULL, err
	}

	// orochi: the crate lets the dict grow; here it is made for the first item,
	// with room for the others.
	room := min(it.length(ts), 1024)
	if v.limits.maxLength >= 0 {
		room = min(room, v.limits.maxLength)
	}
	output := vm.NULL
	var errors []lineError
	allowPartial := st.allowPartial
	it.enumerateLastPartial(allowPartial)
	_, strKeys := v.keyValidator.(*strValidator)
	for {
		var item dictItem
		var isLast bool
		var member *jiter.Member // the item, when it is one of a JSON object
		if it.kind == dictJSON {
			// As step does, which costs more than a short key.
			if it.pos >= len(it.js) {
				break
			}
			if vm.X_Py_CheckVisit(ts) {
				return vm.NULL, errInternal
			}
			member = &it.js[it.pos]
			it.pos++
			item.value = jsonInput(&member.Value)
			isLast = it.partial && it.pos == len(it.js)
		} else if item, isLast = it.step(ts); !item.ok && item.err == nil {
			break
		}
		st.allowPartial = partialOff
		if item.err != nil {
			return vm.NULL, item.err
		}
		var outputKey Value
		var err *valError
		switch {
		case member == nil:
			outputKey, err = v.keyValidator.validate(ts, item.key, st)
		case strKeys:
			// As strValidator does, without an input for the key.
			st.floorExactness(exactnessStrict)
			outputKey, err = newOrError(newPyString(ts, member.Key, false, st.extra.cacheStr))
		default:
			outputKey, err = v.keyValidator.validate(ts, it.jsonKeyInput(member), st)
		}
		if err != nil {
			if err.kind == omitErr {
				continue
			}
			if err.kind != lineErrors {
				return vm.NULL, err
			}
			outputKey = vm.NULL
			errors = appendLines(errors, err.withOuterLocation(locText("[key]")), item.keyLoc(ts, member))
		}
		if isLast {
			st.allowPartial = allowPartial
		}
		if v.limits.failFast && len(errors) != 0 {
			break
		}

		outputValue, err := v.valueValidator.validate(ts, item.value, st)
		if err != nil {
			if err.kind == omitErr {
				continue
			}
			if err.kind != lineErrors {
				return vm.NULL, err
			}
			if !isLast {
				errors = appendLines(errors, err, item.keyLoc(ts, member))
			}
			continue
		}
		if outputKey.IsNULL() {
			continue
		}
		if output.IsNULL() {
			output = vm.PyDict_NewPresized(room, vm.PyUnicode_CheckExact(outputKey))
		}
		if vm.PyDict_SetItem(ts, output, outputKey, outputValue) < 0 {
			return vm.NULL, errInternal
		}
		if v.limits.maxLength >= 0 && vm.PyDict_Size(ts, output) > v.limits.maxLength {
			// See validateToSet for the length that is not given.
			return vm.NULL, newValError(errTooLong(v.class.fieldType, v.limits.maxLength, -1), in)
		}
	}
	if len(errors) != 0 {
		return vm.NULL, newValErrorLines(errors)
	}
	if output.IsNULL() {
		output = vm.PyDict_New()
	}
	if err := checkMinLength(in, v.class.fieldType, v.limits.minLength, vm.PyDict_Size(ts, output)); err != nil {
		return vm.NULL, err
	}
	result := v.class.result(ts, output)
	if result.IsNULL() {
		return vm.NULL, errInternal
	}
	return result, nil
}
