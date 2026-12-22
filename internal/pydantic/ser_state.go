// Translates pydantic-core's src/serializers/extra.rs: the state that is handed
// down while a value is serialized.

package pydantic

import (
	"maps"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

// serMode is SerMode.
type serMode uint8

const (
	serModePython serMode = iota
	serModeJSON
	serModeOther // serExtra.modeName has its name
)

// serCheck is SerCheck: whether a union tries its choices.
type serCheck uint8

const (
	serCheckNone serCheck = iota
	serCheckStrict
	serCheckLax
)

// incEx is IncludeExclude: NULL stands for None.
type incEx struct{ include, exclude Value }

func (ie incEx) empty() bool { return ie.include.IsNULL() && ie.exclude.IsNULL() }

// serExtra is Extra: what does not change during a serialization.
type serExtra struct {
	mode     serMode
	modeName string
	lookup   *obTypeLookup

	byAlias                  optBool
	excludeUnset             bool
	excludeDefaults          bool
	excludeNone              bool
	excludeComputedFields    bool
	roundTrip                bool
	serializeUnknown         bool
	serializeAsAny           bool
	polymorphicSerialization optBool

	fallback Value // NULL: none
	context  Value // NULL: none
}

func (e *serExtra) serializeByAliasOr(serializeByAlias optBool) bool {
	return e.byAlias.orOpt(serializeByAlias).or(false)
}

// modeText returns the name of the mode.
func (e *serExtra) modeText() string {
	switch e.mode {
	case serModePython:
		return "python"
	case serModeJSON:
		return "json"
	}
	return e.modeName
}

// serModeOf is From<Option<&str>> for SerMode.
func serModeOf(name string) serMode {
	switch name {
	case "json":
		return serModeJSON
	case "python":
		return serModePython
	}
	return serModeOther
}

// serState is SerializationState. Rust's scoped_set is: keep the field, set
// it, call, and put it back whatever the result.
type serState struct {
	warnings collectWarnings
	guard    recursionState
	config   serConfig

	model     Value // the model that is being serialized, or NULL
	fieldName Value // the str of its field, or NULL
	check     serCheck
	incEx     // the include and exclude arguments for the current value

	extra serExtra
}

// setIncEx sets the include and exclude for the current value. Mostly there are
// none before and after: then it stores nothing, as a store of pointers costs
// more while the garbage collector marks.
func (st *serState) setIncEx(v incEx) {
	if !v.empty() || !st.incEx.empty() {
		st.incEx = v
	}
}

// owned is ExtraOwned::new and to_state: a copy that a function or an iterator
// keeps, whose warnings and recursion guard are its own.
func (st *serState) owned() *serState {
	c := *st
	c.warnings.list = append([]*unexpectedValue(nil), st.warnings.list...)
	c.guard = st.guard.clone()
	return &c
}

// clone is Clone for RecursionState.
func (s *recursionState) clone() recursionState {
	return recursionState{keys: slices.Clone(s.keys), set: maps.Clone(s.set), depth: s.depth}
}

// serDefinition is a serializer that a schema shares by reference.
type serDefinition = definition[typeSerializer]

// inferNode is the node of the recursion guard that stands for the inference
// (INFER_DEF_REF_ID).
var inferNode = new(serDefinition)

// raiseRecursion sets the exception for e.
func raiseRecursion(ts *TS, e recursionError) {
	if e == recursionCyclic {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "Circular reference detected (id repeated)")
	} else {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "Maximum serialization depth exceeded")
	}
}

// warningsMode is WarningsMode.
type warningsMode uint8

const (
	warningsNone warningsMode = iota
	warningsWarn
	warningsError
)

// collectWarnings is CollectWarnings.
type collectWarnings struct {
	mode warningsMode
	list []*unexpectedValue
}

func (c *collectWarnings) register(w *unexpectedValue) {
	if c.mode != warningsNone {
		c.list = append(c.list, w)
	}
}

// registerText registers a warning that is a message only.
func (c *collectWarnings) registerText(message string) {
	c.register(&unexpectedValue{message: message, hasMessage: true})
}

// warnFallback is warn_fallback_py: it notes that value was not of the type
// fieldType, or raises PydanticSerializationUnexpectedValue inside a union.
func (st *serState) warnFallback(ts *TS, fieldType string, value Value) bool {
	switch {
	case vm.Is(value, vm.Py_None):
		// None is very common, for example as a default value.
	case st.check != serCheckNone:
		return raiseUnexpectedValue(ts, st.unexpected(fieldType, value))
	case st.warnings.mode != warningsNone:
		st.warnings.register(st.unexpected(fieldType, value))
	}
	return true
}

// warnFallbackJSON is warn_fallback_ser.
func (st *serState) warnFallbackJSON(ts *TS, w *jsonWriter, fieldType string, value Value) bool {
	if st.check != serCheckNone && !vm.Is(value, vm.Py_None) {
		return w.fail(unexpectedTypeMarker)
	}
	return st.warnFallback(ts, fieldType, value)
}

func (st *serState) unexpected(fieldType string, value Value) *unexpectedValue {
	return &unexpectedValue{fieldName: st.fieldName, fieldType: fieldType, hasFieldType: true, inputValue: value}
}

// finalCheck is final_check: it warns of, or raises, what was collected.
func (c *collectWarnings) finalCheck(ts *TS) bool {
	if c.mode == warningsNone || len(c.list) == 0 {
		return true
	}
	texts := make([]string, len(c.list))
	for i, w := range c.list {
		if vm.X_Py_CheckVisit(ts) {
			return false
		}
		texts[i] = w.repr(ts)
	}
	message := "Pydantic serializer warnings:\n  " + strings.Join(texts, "\n  ")
	if c.mode == warningsWarn {
		if strings.IndexByte(message, 0) >= 0 {
			// The conversion to a C string fails (NulError).
			return raiseNulError(ts, message)
		}
		return vm.PyErr_WarnEx(ts, vm.PyExc_UserWarning, message, 0) >= 0
	}
	return raiseSerializationError(ts, message)
}
