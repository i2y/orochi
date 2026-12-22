// Translates src/validators/with_default.rs.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func init() { registerValidator("default", buildWithDefault) }

// deepcopySlot holds copy.deepcopy once an interpreter has needed it
// (COPY_DEEPCOPY).
var deepcopySlot = vm.NewInterpSlot[Value]()

// deepcopy is copy.deepcopy(v).
func deepcopy(ts *TS, v Value) Value {
	f := deepcopySlot.Get(ts)
	if f == nil {
		found := vm.PyImport_ImportModuleAttrString(ts, "copy", "deepcopy")
		if found.IsNULL() {
			return vm.NULL
		}
		f = &found
		deepcopySlot.Set(ts, f)
	}
	return vm.PyObject_CallOneArg(ts, *f, v)
}

// defaultType is DefaultType, the default of a schema.
type defaultType struct {
	kind defaultKind
	// value is the default or the factory.
	value Value
	// takesData says that the factory takes the data validated so far.
	takesData bool
}

type defaultKind uint8

const (
	noDefault defaultKind = iota
	defaultObject
	defaultFactory
)

// newDefaultType is DefaultType::new.
func newDefaultType(ts *TS, schema Value) (defaultType, bool) {
	value, ok := schemaGet(ts, schema, strDefault)
	if !ok {
		return defaultType{}, false
	}
	factory, ok := schemaGet(ts, schema, strDefaultFactory)
	if !ok {
		return defaultType{}, false
	}
	switch {
	case !value.IsNULL() && !factory.IsNULL():
		return defaultType{}, raiseSchemaError(ts, "'default' and 'default_factory' cannot be used together")
	case !value.IsNULL():
		return defaultType{kind: defaultObject, value: value}, true
	case !factory.IsNULL():
		takesData, ok := schemaBool(ts, schema, strDefaultFactoryTakesData)
		return defaultType{kind: defaultFactory, value: factory, takesData: takesData.or(false)}, ok
	}
	return defaultType{}, true
}

// defaultValue is default_value: the default, or NULL when there is none.
// validatedData is a dict or NULL. It returns false when the factory raises.
func (d *defaultType) defaultValue(ts *TS, validatedData Value) (Value, bool) {
	if d.kind != defaultFactory {
		return d.value, true
	}
	var v Value
	switch {
	case !d.takesData:
		v = vm.PyObject_CallNoArgs(ts, d.value)
	case validatedData.IsNULL():
		// The crate's ({},) is a tuple that holds an empty tuple.
		v = vm.PyObject_CallOneArg(ts, d.value, vm.ValueOf(vm.PyTuple_New(0)))
	default:
		v = vm.PyObject_CallOneArg(ts, d.value, validatedData)
	}
	return v, !v.IsNULL()
}

// onError is OnError.
type onError uint8

const (
	onErrorRaise onError = iota
	onErrorOmit
	onErrorDefault
)

// withDefaultValidator is WithDefaultValidator.
type withDefaultValidator struct {
	def             defaultType
	onError         onError
	validator       validator
	validateDefault bool
	copyDefault     bool
	name            string
	undefined       Value
}

func buildWithDefault(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	def, ok := newDefaultType(ts, schema)
	if !ok {
		return nil, false
	}
	w := &withDefaultValidator{def: def, undefined: stateOf(ts).undefined}
	mode, found, ok := schemaStr(ts, schema, strOnError)
	switch {
	case !ok:
		return nil, false
	case !found || mode == "raise":
	case mode == "omit":
		w.onError = onErrorOmit
	case mode == "default":
		if def.kind == noDefault {
			return nil, raiseSchemaError(ts, "'on_error = default' requires a `default` or `default_factory`")
		}
		w.onError = onErrorDefault
	default:
		// orochi: the crate panics.
		return nil, raiseSchemaError(ts, "Invalid on_error: `%s`, expected `raise`, `omit` or `default`", mode)
	}
	if w.validator, ok = buildSubValidator(ts, schema, config, strSchema, defs); !ok {
		return nil, false
	}
	if def.kind == defaultObject && vm.PyObject_Hash(ts, def.value) == -1 {
		vm.X_PyErr_Clear(ts)
		w.copyDefault = true
	}
	w.name = "default[" + w.validator.getName() + "]"
	validateDefault, ok := schemaOrConfigBool(ts, schema, config, strValidateDefault, strValidateDefault)
	if !ok {
		return nil, false
	}
	w.validateDefault = validateDefault.or(false)
	return w, true
}

func (w *withDefaultValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	if in.kind == inputPython && vm.Is(in.py, w.undefined) {
		v, found, err := w.defaultValue(ts, nil, st)
		if err == nil && !found {
			// orochi: the crate panics.
			setError(ts, vm.PyExc_SystemError, "PydanticUndefined as the input of a `default` validator without a default")
			err = errInternal
		}
		return v, err
	}
	v, err := w.validator.validate(ts, in, st)
	if err == nil {
		return v, nil
	}
	if err.kind != useDefaultErr {
		switch w.onError {
		case onErrorRaise:
			return vm.NULL, err
		case onErrorOmit:
			dropError(ts, err)
			return vm.NULL, errOmit
		}
		// There is a default: the builder checked it.
		dropError(ts, err)
	}
	v, found, defaultErr := w.defaultValue(ts, nil, st)
	if defaultErr == nil && !found {
		return vm.NULL, err
	}
	return v, defaultErr
}

func (w *withDefaultValidator) defaultValue(ts *TS, outerLoc *locItem, st *validationState) (Value, bool, *valError) {
	if w.def.kind == defaultFactory && w.def.takesData && st.hasFieldError {
		// The factory may want the data of a field that did not validate,
		// and its own error would not help.
		err := newValErrorValue(errDefaultFactoryNotCalled(), inputValue{py: w.undefined})
		return vm.NULL, false, withOptionalLocation(err, outerLoc)
	}
	v, ok := w.def.defaultValue(ts, st.data)
	if !ok {
		return vm.NULL, false, errInternal
	}
	if v.IsNULL() {
		return vm.NULL, false, nil
	}
	if w.copyDefault {
		if v = deepcopy(ts, v); v.IsNULL() {
			return vm.NULL, false, errInternal
		}
	}
	if !w.validateDefault {
		return v, true, nil
	}
	v, err := w.validator.validate(ts, pythonInput(v), st)
	switch {
	case err == nil:
		return v, true, nil
	case err.kind == useDefaultErr:
		return vm.NULL, false, err
	case w.onError == onErrorOmit:
		dropError(ts, err)
		return vm.NULL, false, errOmit
	}
	return vm.NULL, false, withOptionalLocation(err, outerLoc)
}

func withOptionalLocation(err *valError, item *locItem) *valError {
	if item == nil {
		return err
	}
	return err.withOuterLocation(*item)
}

func (w *withDefaultValidator) getName() string { return w.name }

// hasDefault is has_default.
func (w *withDefaultValidator) hasDefault() bool { return w.def.kind != noDefault }

// omitOnError is omit_on_error.
func (w *withDefaultValidator) omitOnError() bool { return w.onError == onErrorOmit }
