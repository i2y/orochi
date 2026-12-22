// Translates src/validators/union.rs: the validator of "tagged-union".

package pydantic

import (
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

func init() { registerValidator("tagged-union", buildTaggedUnion) }

// taggedUnionValidator is TaggedUnionValidator.
type taggedUnionValidator struct {
	discriminator     *discriminator
	lookup            *literalLookup[validator]
	fromAttributes    bool
	customError       *customError
	tagsRepr          string
	discriminatorRepr string
	name              string
}

func buildTaggedUnion(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	raw, ok := schemaReq(ts, schema, strDiscriminator)
	if !ok {
		return nil, false
	}
	t := &taggedUnionValidator{}
	if t.discriminator, ok = newDiscriminator(ts, raw); !ok {
		return nil, false
	}
	if t.discriminatorRepr, ok = t.discriminator.text(ts); !ok {
		return nil, false
	}
	choices, ok := schemaReqDict(ts, schema, strChoices)
	if !ok {
		return nil, false
	}
	// Code of the user's can run while a choice is built and change the dict.
	// orochi: the crate panics then.
	items := vm.PyDict_Items(ts, choices)
	if items.IsNULL() {
		return nil, false
	}
	n := vm.PyList_Size(ts, items)
	tags := make([]Value, n)
	validators := make([]validator, n)
	reprs := make([]string, n)
	names := make([]string, n)
	for i := range n {
		item := vm.PyList_GetItemRef(ts, items, i)
		tags[i] = vm.PyTuple_GetItem(ts, item, 0)
		if validators[i], ok = buildValidator(ts, vm.PyTuple_GetItem(ts, item, 1), config, defs); !ok {
			return nil, false
		}
		repr := vm.PyObject_Repr(ts, tags[i])
		if repr.IsNULL() {
			return nil, false
		}
		reprs[i] = toStringLossy(repr)
		names[i] = validators[i].getName()
	}
	t.tagsRepr = strings.Join(reprs, ", ")
	// No spaces, so that locations are easy to read.
	t.name = "tagged-union[" + strings.Join(names, ",") + "]"

	if t.lookup, ok = newLiteralLookup(ts, tags, validators); !ok {
		return nil, false
	}
	fromAttributes, ok := schemaOrConfigBool(ts, schema, config, strFromAttributes, strFromAttributes)
	if !ok {
		return nil, false
	}
	t.fromAttributes = fromAttributes.or(true)
	t.customError, ok = buildCustomError(ts, schema)
	return t, ok
}

func (t *taggedUnionValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	if !t.discriminator.function.IsNULL() {
		obj := in.toObject(ts)
		if obj.IsNULL() {
			return vm.NULL, errInternal
		}
		tag := vm.PyObject_CallOneArg(ts, t.discriminator.function, obj)
		if tag.IsNULL() {
			return vm.NULL, errInternal
		}
		if vm.Is(tag, vm.Py_None) {
			return vm.NULL, t.tagNotFound(in)
		}
		return t.findCallValidator(ts, tag, in, st)
	}

	dict, err := in.validateModelFields(ts, st.strictOr(false), st.extra.fromAttributes.or(t.fromAttributes))
	if err != nil {
		return vm.NULL, err
	}
	for i := range t.discriminator.paths {
		item, found, err := dict.getItem(ts, &t.discriminator.paths[i])
		if err != nil {
			return vm.NULL, err
		}
		if found {
			tag := item.toObject(ts)
			if tag.IsNULL() {
				return vm.NULL, errInternal
			}
			return t.findCallValidator(ts, tag, in, st)
		}
	}
	return vm.NULL, t.tagNotFound(in)
}

// findCallValidator is find_call_validator: it validates the input with the
// choice for tag.
func (t *taggedUnionValidator) findCallValidator(ts *TS, tag Value, in input, st *validationState) (Value, *valError) {
	choice, found, err := t.lookup.validate(ts, pythonInput(tag))
	if err != nil {
		// A tag that cannot be looked up is as good as an unknown one.
		dropError(ts, err)
	} else if found {
		v, err := choice.validate(ts, in, st)
		if err != nil && err.kind == lineErrors {
			err = err.withOuterLocation(locFromPython(ts, tag))
		}
		return v, err
	}
	if t.customError != nil {
		return vm.NULL, t.customError.asValError(in)
	}
	return vm.NULL, newValError(errUnionTagInvalid(t.discriminatorRepr, displayObject(ts, tag), t.tagsRepr), in)
}

// tagNotFound is tag_not_found.
func (t *taggedUnionValidator) tagNotFound(in input) *valError {
	if t.customError != nil {
		return t.customError.asValError(in)
	}
	return newValError(errUnionTagNotFound(t.discriminatorRepr), in)
}

func (t *taggedUnionValidator) getName() string { return t.name }
