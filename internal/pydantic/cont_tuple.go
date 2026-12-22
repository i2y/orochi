// Translates src/validators/tuple.rs.

package pydantic

import (
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

func init() { registerValidator("tuple", buildTuple) }

// tupleValidator is TupleValidator.
type tupleValidator struct {
	strict     bool
	validators []validator
	// variadicItemIndex is the index of the validator that takes any number of
	// items, or -1.
	variadicItemIndex int
	limits            lengthLimits
	name              string
}

func buildTuple(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	items, ok := schemaReqList(ts, schema, strItemsSchema)
	if !ok {
		return nil, false
	}
	v := &tupleValidator{}
	var names []string
	for i := 0; i < len(vm.ObjectOf[vm.ListObject](items).ObItem); i++ {
		item, ok := buildValidator(ts, vm.ObjectOf[vm.ListObject](items).ObItem[i], config, defs)
		if !ok {
			return nil, false
		}
		v.validators = append(v.validators, item)
	}
	for _, item := range v.validators {
		names = append(names, item.getName())
	}
	if v.variadicItemIndex, ok = schemaUsize(ts, schema, strVariadicItemIndex); !ok {
		return nil, false
	}
	if v.variadicItemIndex >= len(v.validators) {
		// orochi: the crate panics.
		return nil, raiseSchemaError(ts, "variadic_item_index %d is out of range", v.variadicItemIndex)
	}
	if v.variadicItemIndex >= 0 {
		names = slices.Insert(names, v.variadicItemIndex+1, "...")
	}
	v.name = "tuple[" + strings.Join(names, ", ") + "]"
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

func (v *tupleValidator) getName() string { return v.name }

func (v *tupleValidator) debugNode() any {
	list := make(debugList, len(v.validators))
	for i, item := range v.validators {
		list[i] = item
	}
	return debugVariant("Tuple", "TupleValidator",
		debugField{"strict", v.strict},
		debugField{"validators", list},
		debugField{"variadic_item_index", debugOptionalUsize(v.variadicItemIndex)},
		debugField{"min_length", debugOptionalUsize(v.limits.minLength)},
		debugField{"max_length", debugOptionalUsize(v.limits.maxLength)},
		debugField{"name", v.name},
		debugField{"fail_fast", v.limits.failFast})
}

func (v *tupleValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	// This validator does not support partial validation yet.
	st.allowPartial = partialOff

	collection, e, err := in.validateTuple(ts, st.strictOr(v.strict))
	if err != nil {
		return vm.NULL, err
	}
	st.floorExactness(e)
	actualLength := collection.length(ts)
	it, err := collection.iterate(ts)
	if err != nil {
		return vm.NULL, err
	}
	t := tupleItems{v: v, in: in, st: st, it: it, actualLength: actualLength}
	capacity := len(v.validators)
	if v.variadicItemIndex >= 0 && actualLength >= 0 {
		capacity = collection.capacity(actualLength)
	}
	if v.limits.maxLength >= 0 {
		// orochi: a longer input ends with an error.
		capacity = min(capacity, v.limits.maxLength+1)
	}
	t.output = make([]Value, 0, capacity)
	if err := t.validateVariable(ts); err != nil {
		return vm.NULL, err
	}
	if t.iterationErr != nil {
		return vm.NULL, t.iterationErr
	}
	if len(t.output) < v.limits.minLength {
		short := newValError(errTooShort("Tuple", v.limits.minLength, len(t.output)), in)
		t.errors = append(t.errors, short.lines...)
	}
	if len(t.errors) != 0 {
		return vm.NULL, newValErrorLines(t.errors)
	}
	return vm.PyTuple_FromSlice(t.output), nil
}

// tupleItems is the state of one validation of a tuple: ValidateToTuple and
// the NextCountingIterator over the items of the input.
type tupleItems struct {
	v            *tupleValidator
	in           input
	st           *validationState
	it           seqIter
	actualLength int
	output       []Value
	errors       []lineError

	// asked is how often the iterator was asked for an item; the location of
	// its exception has this number.
	asked int
	// iterationErr is the error of the iterator, which ends the items.
	iterationErr *valError
	// count is next_calls of NextCountingIterator.
	count int
}

// take is the next of the inner iterator, which does not count. fatal says
// that an exception is set that ends the validation.
func (t *tupleItems) take(ts *TS) (item input, ok, fatal bool) {
	if t.iterationErr != nil {
		return input{}, false, false
	}
	t.asked++
	item, ok, failed := t.it.next(ts)
	if failed {
		err := t.it.iterationError(ts, t.in, t.asked)
		if err.kind == internalErr {
			return input{}, false, true
		}
		t.iterationErr = err
	}
	return item, ok, false
}

// validateItem validates one item, whose index is index.
func (t *tupleItems) validateItem(ts *TS, v validator, item input, index int) *valError {
	value, err := v.validate(ts, item, t.st)
	if err == nil {
		// push_output_item.
		t.output = append(t.output, value)
		if t.v.limits.maxLength >= 0 && len(t.output) > t.v.limits.maxLength {
			return newValError(errTooLong("Tuple", t.v.limits.maxLength, t.actualLength), t.in)
		}
		return nil
	}
	switch err.kind {
	case lineErrors:
		t.errors = appendLines(t.errors, err, locInt(int64(index)))
	case omitErr:
	default:
		return err
	}
	return nil
}

// stop reports whether an error ends the validation.
func (t *tupleItems) stop() bool { return t.v.limits.failFast && len(t.errors) != 0 }

// missing gives the default of an item that the input does not have, or adds
// the error for it.
func (t *tupleItems) missing(ts *TS, v validator, index int) *valError {
	loc := locInt(int64(index))
	value, ok, err := defaultValue(ts, v, &loc, t.st)
	if err != nil {
		return err
	}
	if ok {
		t.output = append(t.output, value)
	} else {
		t.errors = append(t.errors, newValErrorLoc(errMissing(), t.in, loc).lines...)
	}
	return nil
}

// validateItems is validate_tuple_items: one item for each of validators.
func (t *tupleItems) validateItems(ts *TS, validators []validator) *valError {
	for _, v := range validators {
		index := t.count
		t.count++
		item, ok, fatal := t.take(ts)
		if fatal {
			return errInternal
		}
		var err *valError
		if ok {
			err = t.validateItem(ts, v, item, index)
		} else {
			err = t.missing(ts, v, index)
		}
		if err != nil {
			return err
		}
		if t.stop() {
			return nil
		}
	}
	return nil
}

// validateVariable is validate_tuple_variable.
func (t *tupleItems) validateVariable(ts *TS) *valError {
	variadic := t.v.variadicItemIndex
	if variadic < 0 {
		// All items are positional.
		if err := t.validateItems(ts, t.v.validators); err != nil || t.stop() {
			return err
		}
		_, more, fatal := t.take(ts)
		if fatal {
			return errInternal
		}
		if more {
			return newValError(errTooLong("Tuple", len(t.v.validators), t.actualLength), t.in)
		}
		return nil
	}

	head, v, tail := t.v.validators[:variadic], t.v.validators[variadic], t.v.validators[variadic+1:]
	if err := t.validateItems(ts, head); err != nil || t.stop() {
		return err
	}
	if len(tail) == 0 {
		for {
			index := t.count
			t.count++
			item, ok, fatal := t.take(ts)
			if fatal {
				return errInternal
			}
			if !ok {
				return nil
			}
			if err := t.validateItem(ts, v, item, index); err != nil || t.stop() {
				return err
			}
		}
	}

	// buffer has the last items that were read, which are those of the tail if
	// no other comes; it is a ring that starts at first.
	buffer := make([]input, 0, len(tail))
	first := 0
	for len(buffer) < len(tail) {
		item, ok, fatal := t.take(ts)
		if fatal {
			return errInternal
		}
		if !ok {
			break
		}
		buffer = append(buffer, item)
	}
	// As in the crate, the items of the tail are counted from the index of the
	// last item before them, not from the one after it.
	tailIndex := t.count
	for {
		index := t.count
		t.count++
		item, ok, fatal := t.take(ts)
		if fatal {
			return errInternal
		}
		if !ok || len(buffer) == 0 {
			// orochi: an iterator that has an item after its end makes the
			// crate panic when the buffer is empty.
			break
		}
		tailIndex = index
		oldest := buffer[first]
		buffer[first] = item
		first = (first + 1) % len(buffer)
		if err := t.validateItem(ts, v, oldest, index); err != nil || t.stop() {
			return err
		}
	}
	for i, v := range tail {
		var err *valError
		if i < len(buffer) {
			err = t.validateItem(ts, v, buffer[(first+i)%len(buffer)], tailIndex+i)
		} else {
			err = t.missing(ts, v, tailIndex+i)
		}
		if err != nil {
			return err
		}
		if t.stop() {
			return nil
		}
	}
	return nil
}
