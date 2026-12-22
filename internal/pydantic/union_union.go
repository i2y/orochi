// Translates src/validators/union.rs: the validator of "union".

package pydantic

import (
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

func init() { registerValidator("union", buildUnion) }

// smallUnionThreshold is SMALL_UNION_THRESHOLD: a union with more choices
// allocates to collect their errors.
const smallUnionThreshold = 4

// unionChoice is one choice of a union, with its label if the schema has one.
type unionChoice struct {
	validator validator
	label     string
	hasLabel  bool
}

// name is the name of the choice in the locations of its errors.
func (c *unionChoice) name() string {
	if c.hasLabel {
		return c.label
	}
	return c.validator.getName()
}

// unionValidator is UnionValidator.
type unionValidator struct {
	leftToRight bool // UnionMode
	choices     []unionChoice
	customError *customError
	name        string
}

func buildUnion(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	list, ok := schemaReqList(ts, schema, strChoices)
	if !ok {
		return nil, false
	}
	var choices []unionChoice
	// Code of the user's can run while a choice is built and change the list.
	for i := 0; i < vm.PyList_Size(ts, list); i++ {
		c, ok := buildUnionChoice(ts, vm.PyList_GetItemRef(ts, list, i), config, defs)
		if !ok {
			return nil, false
		}
		choices = append(choices, c)
	}

	u := &unionValidator{choices: choices}
	mode, found, ok := schemaStr(ts, schema, strMode)
	switch {
	case !ok:
		return nil, false
	case !found || mode == "smart":
	case mode == "left_to_right":
		u.leftToRight = true
	default:
		return nil, raiseSchemaError(ts, "Invalid union mode: `%s`, expected `smart` or `left_to_right`", mode)
	}
	switch len(choices) {
	case 0:
		return nil, raiseSchemaError(ts, "One or more union choices required")
	case 1:
		collapse, ok := schemaBool(ts, schema, strAutoCollapse)
		if !ok {
			vm.X_PyErr_Clear(ts)
		}
		if !ok || collapse.or(true) {
			return choices[0].validator, true
		}
	}
	if u.customError, ok = buildCustomError(ts, schema); !ok {
		return nil, false
	}
	names := make([]string, len(choices))
	for i := range choices {
		names[i] = choices[i].name()
	}
	u.name = "union[" + strings.Join(names, ",") + "]"
	return u, true
}

// buildUnionChoice builds a choice: a schema, or a tuple of a schema and a
// label.
func buildUnionChoice(ts *TS, item, config Value, defs *definitionsBuilder) (c unionChoice, ok bool) {
	schema := item
	if vm.PyTuple_Check(item) {
		if schema = vm.PyTuple_GetItem(ts, item, 0); schema.IsNULL() {
			return c, false
		}
		label := vm.PyTuple_GetItem(ts, item, 1)
		if label.IsNULL() {
			return c, false
		}
		c.label, c.hasLabel = displayObject(ts, label), true
	}
	c.validator, ok = buildValidator(ts, schema, config, defs)
	return c, ok
}

func (u *unionValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	if u.leftToRight {
		return u.validateLeftToRight(ts, in, st)
	}
	return u.validateSmart(ts, in, st)
}

// choiceLineErrors is ChoiceLineErrors: the errors of a choice.
type choiceLineErrors struct {
	choice *unionChoice
	lines  []lineError
}

// validateSmart is validate_smart: the choice that fits best wins.
func (u *unionValidator) validateSmart(ts *TS, in input, st *validationState) (Value, *valError) {
	oldExactness := st.exactness
	oldCount, oldHasCount := st.fieldsSetCount, st.hasFieldsSetCount

	var space [smallUnionThreshold]choiceLineErrors
	errors := space[:0]
	shouldOmit := false

	// The best match so far; bestExactness is noExactness when there is none.
	var best Value
	bestExactness := noExactness
	bestCount, bestHasCount := 0, false

	for i := range u.choices {
		choice := &u.choices[i]
		st.exactness = exactnessExact
		st.fieldsSetCount, st.hasFieldsSetCount = 0, false
		v, err := choice.validator.validate(ts, in, st)
		if err != nil {
			switch err.kind {
			case omitErr:
				if bestExactness == noExactness {
					shouldOmit = true
				}
			case lineErrors:
				// The errors matter only as long as nothing fits.
				if bestExactness == noExactness && u.customError == nil {
					errors = append(errors, choiceLineErrors{choice, err.lines})
				}
			default:
				// As in the crate, st keeps the exactness of this choice.
				return vm.NULL, err
			}
			continue
		}
		if st.exactness == exactnessExact && !st.hasFieldsSetCount {
			// Nothing can fit better.
			st.exactness = oldExactness
			st.fieldsSetCount, st.hasFieldsSetCount = oldCount, oldHasCount
			return v, nil
		}
		exactness := max(st.exactness, exactnessLax)
		// The number of fields set decides first, if both have one, and then
		// the exactness.
		better := bestExactness < exactness
		if bestHasCount && st.hasFieldsSetCount && bestCount != st.fieldsSetCount {
			better = bestCount < st.fieldsSetCount
		}
		if better {
			best, bestExactness = v, exactness
			bestCount, bestHasCount = st.fieldsSetCount, st.hasFieldsSetCount
		}
	}

	st.exactness = oldExactness
	st.fieldsSetCount, st.hasFieldsSetCount = oldCount, oldHasCount

	if bestExactness != noExactness {
		st.floorExactness(bestExactness)
		if bestHasCount {
			st.addFieldsSet(bestCount)
		}
		return best, nil
	}
	if shouldOmit {
		return vm.NULL, errOmit
	}
	return vm.NULL, u.valError(errors, in)
}

// validateLeftToRight is validate_left_to_right: the first choice that fits
// wins.
func (u *unionValidator) validateLeftToRight(ts *TS, in input, st *validationState) (Value, *valError) {
	var space [smallUnionThreshold]choiceLineErrors
	errors := space[:0]
	for i := range u.choices {
		choice := &u.choices[i]
		v, err := choice.validator.validate(ts, in, st)
		if err == nil || err.kind != lineErrors {
			return v, err
		}
		if u.customError == nil {
			errors = append(errors, choiceLineErrors{choice, err.lines})
		}
	}
	return vm.NULL, u.valError(errors, in)
}

// valError is MaybeErrors::into_val_error: the custom error, or the errors of
// all choices, each below the name of its choice.
func (u *unionValidator) valError(errors []choiceLineErrors, in input) *valError {
	if u.customError != nil {
		return u.customError.asValError(in)
	}
	n := 0
	for i := range errors {
		n += len(errors[i].lines)
	}
	lines := make([]lineError, 0, n)
	for i := range errors {
		name := locText(errors[i].choice.name())
		for _, line := range errors[i].lines {
			line.loc = append(line.loc, name)
			lines = append(lines, line)
		}
	}
	return newValErrorLines(lines)
}

func (u *unionValidator) getName() string { return u.name }
