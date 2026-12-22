// Translates src/validators/generator.rs, except InternalValidator, which is
// with the functions.

package pydantic

import (
	"strconv"

	"github.com/i2y/orochi/internal/vm"
)

func init() { registerValidator("generator", buildGenerator) }

// generatorValidator is GeneratorValidator.
type generatorValidator struct {
	itemValidator        validator // nil takes anything
	minLength, maxLength int       // -1 is None
	name                 string
	hideInputInErrors    bool
	validationErrorCause bool
}

func buildGenerator(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	v := &generatorValidator{name: "generator[any]"}
	var ok bool
	if v.itemValidator, ok = getItemsSchema(ts, schema, config, defs); !ok {
		return nil, false
	}
	if v.itemValidator != nil {
		v.name = "generator[" + v.itemValidator.getName() + "]"
	}
	hide, ok := schemaBool(ts, config, strHideInputInErrors)
	if !ok {
		return nil, false
	}
	cause, ok := schemaBool(ts, config, strValidationErrorCause)
	if !ok {
		return nil, false
	}
	v.hideInputInErrors, v.validationErrorCause = hide.or(false), cause.or(false)
	if v.minLength, ok = schemaUsize(ts, schema, strMinLength); !ok {
		return nil, false
	}
	v.maxLength, ok = schemaUsize(ts, schema, strMaxLength)
	return v, ok
}

func (v *generatorValidator) getName() string { return v.name }

func (v *generatorValidator) debugNode() any {
	return debugVariant("Generator", "GeneratorValidator",
		debugField{"item_validator", debugOptionalValidator(v.itemValidator)},
		debugField{"min_length", debugOptionalUsize(v.minLength)},
		debugField{"max_length", debugOptionalUsize(v.maxLength)},
		debugField{"name", v.name},
		debugField{"hide_input_in_errors", v.hideInputInErrors},
		debugField{"validation_error_cause", v.validationErrorCause})
}

func (v *generatorValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	// This validator does not support partial validation yet.
	st.allowPartial = partialOff

	iterator, err := in.validateIter(ts)
	if err != nil {
		return vm.NULL, err
	}
	self := vm.PyType_GenericAlloc(ts, class(ts, classValidatorIterator), 0)
	if self.IsNULL() {
		return vm.NULL, errInternal
	}
	it := vm.ObjectOf[validatorIterator](self)
	it.iterator = iterator
	it.generator = v
	if v.itemValidator != nil {
		iv := newInternalValidator("ValidatorIterator", v.itemValidator, st, v.hideInputInErrors, v.validationErrorCause)
		it.validator = &iv
	}
	return self, nil
}

/* ----- ValidatorIterator */

// validatorIterator is ValidatorIterator, which validates an item when it is
// asked for it.
type validatorIterator struct {
	vm.Object
	iterator  genericIterator
	validator *internalValidator // nil takes anything
	generator *generatorValidator
	// running says that __next__ is at work: it has the object for itself
	// (PyRefMut).
	running bool
}

func init() {
	registerClass(classValidatorIterator, &classSpec{
		name:      "ValidatorIterator",
		basicsize: 464,
		layout:    vm.LayoutOf[validatorIterator](0),
		slots: func(t *vm.TypeObject) {
			t.TpIter = func(ts *TS, self Value) Value {
				if !vm.ObjectOf[validatorIterator](self).borrow(ts) {
					return vm.NULL
				}
				return self
			}
			t.TpIternext = func(ts *TS, self Value) Value {
				it := vm.ObjectOf[validatorIterator](self)
				if it.running {
					setError(ts, vm.PyExc_RuntimeError, "Already borrowed")
					return vm.NULL
				}
				it.running = true
				v := it.next(ts)
				it.running = false
				return v
			}
			repr := func(ts *TS, self Value) Value {
				it := vm.ObjectOf[validatorIterator](self)
				if !it.borrow(ts) {
					return vm.NULL
				}
				return vm.PyUnicode_FromString("ValidatorIterator(index=" + strconv.Itoa(it.iterator.index) +
					", schema=" + debugText(debugOptionalValidator(it.generator.itemValidator), false) + ")")
			}
			t.TpRepr = repr
			t.TpStr = repr
			t.TpGetset = []vm.PyGetSetDef{{
				Name: "index",
				Get: func(ts *TS, self Value, _ any) Value {
					it := vm.ObjectOf[validatorIterator](self)
					if !it.borrow(ts) {
						return vm.NULL
					}
					return vm.PyLong_FromLong(int64(it.iterator.index))
				},
			}}
		},
	})
}

// borrow returns false with the RuntimeError of PyO3 set while __next__ is at
// work.
func (it *validatorIterator) borrow(ts *TS) bool {
	if it.running {
		setError(ts, vm.PyExc_RuntimeError, "Already mutably borrowed")
		return false
	}
	return true
}

// next is __next__: the next item, or NULL at the end or with an exception
// set.
func (it *validatorIterator) next(ts *TS) Value {
	g := it.generator
	index := it.iterator.index
	item, status := it.iterator.next(ts)
	switch status {
	case iterRaised:
		return vm.NULL
	case iterEnd:
		if index < g.minLength {
			return it.raise(ts, errTooShort("Generator", g.minLength, index))
		}
		return vm.NULL
	}
	if g.maxLength >= 0 && index >= g.maxLength {
		return it.raise(ts, errTooLong("Generator", g.maxLength, -1))
	}
	if it.validator == nil {
		return item.toObject(ts)
	}
	loc := locInt(int64(index))
	return it.validator.validate(ts, item, &loc)
}

func (it *validatorIterator) raise(ts *TS, typ errorType) Value {
	return raiseValError(ts, vm.PyUnicode_FromString("ValidatorIterator"), inputPython,
		newValError(typ, it.iterator.obj), nil, it.generator.hideInputInErrors, it.generator.validationErrorCause)
}
