// Translates the consumers of src/input/return_enums.rs, which validate the
// items of a container, and what src/validators/list.rs shares with the other
// containers.

package pydantic

import "github.com/i2y/orochi/internal/vm"

// lengthLimits are the options that every container has. A length of -1 is
// None.
type lengthLimits struct {
	minLength, maxLength int
	failFast             bool
}

// getItemsSchema is get_items_schema: the validator of the key items_schema,
// or nil when there is none or it takes anything.
func getItemsSchema(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	d, ok := schemaGet(ts, schema, strItemsSchema)
	if !ok || d.IsNULL() {
		return nil, ok
	}
	v, ok := buildValidator(ts, d, config, defs)
	if !ok {
		return nil, false
	}
	if _, isAny := v.(*anyValidator); isAny {
		return nil, true
	}
	return v, true
}

// validatorOrAny is the validator of the key key, or one that takes anything.
func validatorOrAny(ts *TS, schema, config Value, defs *definitionsBuilder, key internedString) (validator, bool) {
	d, ok := schemaGet(ts, schema, key)
	if !ok {
		return nil, false
	}
	if d.IsNULL() {
		return &anyValidator{}, true
	}
	return buildValidator(ts, d, config, defs)
}

// checkMinLength is min_length_check!.
func checkMinLength(in input, fieldType string, minLength, actualLength int) *valError {
	if actualLength < minLength {
		return newValError(errTooShort(fieldType, minLength, actualLength), in)
	}
	return nil
}

// checkLength is length_check!.
func checkLength(in input, fieldType string, limits *lengthLimits, actualLength int) *valError {
	if limits.maxLength >= 0 && actualLength > limits.maxLength && actualLength >= limits.minLength {
		return newValError(errTooLong(fieldType, limits.maxLength, actualLength), in)
	}
	return checkMinLength(in, fieldType, limits.minLength, actualLength)
}

// maxLengthCheck is MaxLengthCheck: it counts items, and gives an error once
// there are more than maxLength.
type maxLengthCheck struct {
	currentLength, maxLength int
	// actualLength is what the error says about the length of the input; -1 is
	// None.
	actualLength int
	fieldType    string
	in           input
}

func (c *maxLengthCheck) incr() *valError {
	if c.maxLength < 0 {
		return nil
	}
	c.currentLength++
	if c.currentLength > c.maxLength {
		return newValError(errTooLong(c.fieldType, c.maxLength, c.actualLength), c.in)
	}
	return nil
}

// appendLines adds the lines of err, whose locations get the outer item loc,
// to errors.
func appendLines(errors []lineError, err *valError, loc locItem) []lineError {
	return append(errors, err.withOuterLocation(loc).lines...)
}

// validateToVec is ValidateToVec with validate_iter_to_vec: the validated items
// of seq, in a slice that the caller owns. v validates an item; without it
// (ToVec, no_validator_iter_to_vec) the items are taken as they are. in is the
// input that has the items, and actualLength what seq.length returned.
func validateToVec(ts *TS, in input, seq *validatedSeq, actualLength int, fieldType string, limits *lengthLimits, v validator, st *validationState) ([]Value, *valError) {
	it, err := seq.iterate(ts)
	if err != nil {
		return nil, err
	}
	// orochi: the crate asks an iterator for its __length_hint__ as well when it
	// makes room for more items without a validator.
	const defaultCapacity = 10 // DEFAULT_CAPACITY
	capacity := defaultCapacity
	if actualLength >= 0 {
		capacity = seq.capacity(actualLength)
	}
	if limits.maxLength >= 0 {
		// orochi: a longer input ends with an error.
		capacity = min(capacity, limits.maxLength)
	}
	output := make([]Value, 0, capacity)
	check := maxLengthCheck{maxLength: limits.maxLength, actualLength: actualLength, fieldType: fieldType, in: in}

	if v == nil {
		for index := 0; ; index++ {
			item, ok, failed := it.next(ts)
			if failed {
				return nil, it.iterationError(ts, in, index)
			}
			if !ok {
				return output, nil
			}
			if err := check.incr(); err != nil {
				return nil, err
			}
			object := item.toObject(ts)
			if object.IsNULL() {
				return nil, errInternal
			}
			output = append(output, object)
		}
	}

	var errors []lineError
	allowPartial := st.allowPartial
	it.enumerateLastPartial(allowPartial)
	for index := 0; ; index++ {
		var item input
		var isLast bool
		if it.kind == seqJSON {
			// As step does, which costs more than an int or a short str.
			if index >= len(it.js) {
				break
			}
			if vm.X_Py_CheckVisit(ts) {
				return nil, errInternal
			}
			item, isLast = jsonInput(&it.js[index]), it.partial && index == len(it.js)-1
		} else {
			next, last := it.step(ts)
			if next.status == iterEnd {
				break
			}
			if next.status != iterItem {
				st.allowPartial = partialOff
				if last {
					st.allowPartial = allowPartial
				}
				return nil, next.stepError(ts, in, index)
			}
			item, isLast = next.in, last
		}
		st.allowPartial = partialOff
		if isLast {
			st.allowPartial = allowPartial
		}
		validated, err := v.validate(ts, item, st)
		switch {
		case err == nil:
			if err := check.incr(); err != nil {
				return nil, err
			}
			output = append(output, validated)
		case err.kind == lineErrors:
			if err := check.incr(); err != nil {
				return nil, err
			}
			if !isLast {
				errors = appendLines(errors, err, locInt(int64(index)))
				if limits.failFast {
					return nil, newValErrorLines(errors)
				}
			}
		case err.kind != omitErr:
			return nil, err
		}
	}
	if len(errors) != 0 {
		return nil, newValErrorLines(errors)
	}
	return output, nil
}

// validateToSet is validate_iter_to_set: it adds the validated items of seq to
// set, a new set or frozenset.
func validateToSet(ts *TS, set Value, in input, seq *validatedSeq, fieldType string, limits *lengthLimits, v validator, st *validationState) *valError {
	it, err := seq.iterate(ts)
	if err != nil {
		return err
	}
	var errors []lineError
	allowPartial := st.allowPartial
	it.enumerateLastPartial(allowPartial)
	for index := 0; ; index++ {
		item, isLast := it.step(ts)
		if item.status == iterEnd {
			break
		}
		st.allowPartial = partialOff
		if isLast {
			st.allowPartial = allowPartial
		}
		if item.status != iterItem {
			return item.stepError(ts, in, index)
		}
		err := validateAdd(ts, set, item.in, v, st)
		switch {
		case err == nil:
			if limits.maxLength >= 0 && vm.PySet_Size(ts, set) > limits.maxLength {
				// The length of the input does not matter: all we know is that
				// it had too many different items.
				return newValError(errTooLong(fieldType, limits.maxLength, -1), in)
			}
		case err.kind == lineErrors:
			if !isLast {
				errors = appendLines(errors, err, locInt(int64(index)))
			}
		case err.kind != omitErr:
			return err
		}
		if limits.failFast && len(errors) != 0 {
			break
		}
	}
	if len(errors) != 0 {
		return newValErrorLines(errors)
	}
	return nil
}

// validateAdd is validate_add.
func validateAdd(ts *TS, set Value, item input, v validator, st *validationState) *valError {
	validated, err := v.validate(ts, item, st)
	if err != nil {
		return err
	}
	if vm.PySet_Add(ts, set, validated) < 0 {
		if !vm.PyErr_ExceptionMatches(ts, vm.PyExc_TypeError) {
			return errInternal
		}
		vm.X_PyErr_Clear(ts)
		return newValError(errSetItemNotHashable(), item)
	}
	return nil
}
