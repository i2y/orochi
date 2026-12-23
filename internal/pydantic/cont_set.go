// Translates src/validators/set.rs and src/validators/frozenset.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() {
	registerValidator("set", func(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
		return buildSet(ts, false, schema, config, defs)
	})
	registerValidator("frozenset", func(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
		return buildSet(ts, true, schema, config, defs)
	})
}

// setValidator is SetValidator, and FrozenSetValidator with frozen.
type setValidator struct {
	frozen        bool
	strict        bool
	itemValidator validator
	limits        lengthLimits
	name          string
}

// buildSet is set_build!.
func buildSet(ts *TS, frozen bool, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	item, ok := validatorOrAny(ts, schema, config, defs, strItemsSchema)
	if !ok {
		return nil, false
	}
	v := &setValidator{frozen: frozen, itemValidator: item, name: "set[" + item.getName() + "]"}
	if frozen {
		v.name = "frozen" + v.name
	}
	if v.limits.maxLength, ok = schemaUsize(ts, schema, strMaxLength); !ok {
		return nil, false
	}
	if v.strict, ok = isStrict(ts, schema, config); !ok {
		return nil, false
	}
	if v.limits.minLength, ok = schemaUsize(ts, schema, strMinLength); !ok {
		return nil, false
	}
	failFast, ok := schemaBool(ts, schema, strFailFast)
	v.limits.failFast = failFast.or(false)
	return v, ok
}

func (v *setValidator) getName() string { return v.name }

func (v *setValidator) debugNode() any {
	variant := "Set"
	if v.frozen {
		variant = "FrozenSet"
	}
	return debugVariant(variant, variant+"Validator",
		debugField{"strict", v.strict},
		debugField{"item_validator", v.itemValidator},
		debugField{"min_length", debugOptionalUsize(v.limits.minLength)},
		debugField{"max_length", debugOptionalUsize(v.limits.maxLength)},
		debugField{"name", v.name},
		debugField{"fail_fast", v.limits.failFast})
}

func (v *setValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	fieldType, validateInput, newSet := "Set", input.validateSet, vm.PySet_New
	if v.frozen {
		fieldType, validateInput, newSet = "Frozenset", input.validateFrozenSet, vm.PyFrozenSet_New
	}
	collection, e, err := validateInput(in, ts, st.strictOr(v.strict))
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(e)
	set := newSet(ts, vm.NULL)
	if set.IsNULL() {
		return vm.NULL, errInternal
	}
	if err := validateToSet(ts, set, in, &collection, fieldType, &v.limits, v.itemValidator, st); err != nil {
		return vm.NULL, err
	}
	if err := checkMinLength(in, fieldType, v.limits.minLength, vm.PySet_Size(ts, set)); err != nil {
		return vm.NULL, err
	}
	return set, nil
}
