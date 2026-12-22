// Translates src/validators/list.rs, src/validators/deque.rs and new_deque of
// src/common/deque.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() {
	registerValidator("list", func(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
		v := &listValidator{}
		return v, v.build(ts, schema, config, defs)
	})
	registerValidator("deque", func(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
		v := &dequeValidator{}
		return v, v.build(ts, schema, config, defs)
	})
}

// listOptions are the fields that ListValidator and DequeValidator have both.
type listOptions struct {
	strict        bool
	itemValidator validator // nil takes anything
	limits        lengthLimits
	name          string // once it is known: see lazyName
	names         *nameBudget
}

func (v *listOptions) build(ts *TS, schema, config Value, defs *definitionsBuilder) bool {
	v.names = defs.names
	var ok bool
	if v.itemValidator, ok = getItemsSchema(ts, schema, config, defs); !ok {
		return false
	}
	if v.strict, ok = isStrict(ts, schema, config); !ok {
		return false
	}
	if v.limits.minLength, ok = schemaUsize(ts, schema, strMinLength); !ok {
		return false
	}
	if v.limits.maxLength, ok = schemaUsize(ts, schema, strMaxLength); !ok {
		return false
	}
	failFast, ok := schemaBool(ts, schema, strFailFast)
	v.limits.failFast = failFast.or(false)
	return ok
}

// lazyName is get_name: the name is kept once the validator of the items has
// one.
func (v *listOptions) lazyName(kind string) string {
	if v.name != "" {
		return v.name
	}
	b := v.names
	if b.left <= 0 || b.depth >= maxNameDepth {
		return kind + "[...]"
	}
	name := "any"
	if v.itemValidator != nil {
		b.depth++
		name = v.itemValidator.getName()
		b.depth--
	}
	if name == "..." || b.left < len(name) {
		return kind + "[...]"
	}
	v.name = kind + "[" + name + "]"
	b.left -= len(v.name)
	return v.name
}

func (v *listOptions) debug(variant string) any {
	return debugVariant(variant, variant+"Validator",
		debugField{"strict", v.strict},
		debugField{"item_validator", debugOptionalValidator(v.itemValidator)},
		debugField{"min_length", debugOptionalUsize(v.limits.minLength)},
		debugField{"max_length", debugOptionalUsize(v.limits.maxLength)},
		debugField{"name", debugOnceLock(v.name)},
		debugField{"fail_fast", v.limits.failFast})
}

// debugOptionalValidator is an Option<Arc<CombinedValidator>>.
func debugOptionalValidator(v validator) any {
	if v == nil {
		return debugNone
	}
	return debugSome{v}
}

// debugOnceLock is a OnceLock<String>, which is not filled when s is empty.
func debugOnceLock(s string) any {
	if s == "" {
		return debugTuple{"OnceLock", []any{debugRaw("<uninit>")}}
	}
	return debugTuple{"OnceLock", []any{s}}
}

// listValidator is ListValidator.
type listValidator struct{ listOptions }

func (v *listValidator) getName() string { return v.lazyName("list") }
func (v *listValidator) debugNode() any  { return v.debug("List") }

func (v *listValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	seq, e, err := in.validateList(ts, st.strictOr(v.strict))
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(e)
	actualLength := seq.length(ts)
	if v.itemValidator == nil {
		if list := seq.asPyList(); !list.IsNULL() {
			if err := checkLength(in, "List", &v.limits, actualLength); err != nil {
				return vm.NULL, err
			}
			list = vm.PyList_GetSlice(ts, list, 0, actualLength)
			if list.IsNULL() {
				return vm.NULL, errInternal
			}
			return list, nil
		}
	}
	output, err := validateToVec(ts, in, &seq, actualLength, "List", &v.limits, v.itemValidator, st)
	if err != nil {
		return vm.NULL, err
	}
	if err := checkMinLength(in, "List", v.limits.minLength, len(output)); err != nil {
		return vm.NULL, err
	}
	return vm.PyList_FromSlice(output), nil
}

// dequeValidator is DequeValidator.
type dequeValidator struct{ listOptions }

func (v *dequeValidator) getName() string { return v.lazyName("deque") }
func (v *dequeValidator) debugNode() any  { return v.debug("Deque") }

func (v *dequeValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	seq, maxlen, e, err := in.validateDeque(ts, st.strictOr(v.strict))
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(e)
	output, err := validateToVec(ts, in, &seq, seq.length(ts), "Deque", &v.limits, v.itemValidator, st)
	if err != nil {
		return vm.NULL, err
	}
	if err := checkMinLength(in, "Deque", v.limits.minLength, len(output)); err != nil {
		return vm.NULL, err
	}
	// The result has the maxlen of the input. It cannot have more items than
	// the input, so none is lost.
	deque := newDeque(ts, vm.PyList_FromSlice(output), maxlen)
	if deque.IsNULL() {
		return vm.NULL, errInternal
	}
	return deque, nil
}

// newDeque is new_deque: a deque of the items of a list, or NULL with an
// exception set. A maxlen of -1 is None.
func newDeque(ts *TS, items Value, maxlen int) Value {
	class := getDequeType(ts)
	if class.IsNULL() {
		return class
	}
	if maxlen < 0 {
		return vm.PyObject_CallOneArg(ts, class, items)
	}
	return vm.PyObject_Vectorcall(ts, class, []Value{items, vm.PyLong_FromLong(int64(maxlen))}, nil)
}
