// Translates Modules/_decimal/_decimal.c of CPython 3.14.6: the built-in
// module _decimal, over internal/mpdec, a Go translation of vendored
// libmpdec 2.5.1.
//
// orochi: as in the other built-in modules, Decimal, Context,
// ContextManager and SignalDictMixin are static types shared by the
// interpreters, where CPython 3.14 makes heap types per module object.
// The interpreter's exceptions, SignalDict class, context templates,
// DecimalTuple and context variable are in decimalState (the zlib module
// has the same pattern). Allocation-failure branches and reference
// counting have no counterparts in Go. CPython 3.14.6 is commonly built
// against system libmpdec 4.x; this translation follows the vendored
// 2.5.1 source, as __libmpdec_version__ reports.
package vm

import (
	"runtime"
	"sync"
	"weak"

	"github.com/i2y/orochi/internal/mpdec"
)

const (
	decInvalidSignals = uint32(mpdec.MPD_Max_status + 1)
	decErrOccurred    = decInvalidSignals << 1
	decErrors         = decInvalidSignals | decErrOccurred
	signalMapLen      = 9
)

type decCondMap struct {
	name   string
	fqname string
	flag   uint32
	ex     Value
}

var decSignalMapTemplate = []decCondMap{
	{"InvalidOperation", "decimal.InvalidOperation", mpdec.MPD_IEEE_Invalid_operation, NULL},
	{"FloatOperation", "decimal.FloatOperation", mpdec.MPD_Not_implemented, NULL},
	{"DivisionByZero", "decimal.DivisionByZero", mpdec.MPD_Division_by_zero, NULL},
	{"Overflow", "decimal.Overflow", mpdec.MPD_Overflow, NULL},
	{"Underflow", "decimal.Underflow", mpdec.MPD_Underflow, NULL},
	{"Subnormal", "decimal.Subnormal", mpdec.MPD_Subnormal, NULL},
	{"Inexact", "decimal.Inexact", mpdec.MPD_Inexact, NULL},
	{"Rounded", "decimal.Rounded", mpdec.MPD_Rounded, NULL},
	{"Clamped", "decimal.Clamped", mpdec.MPD_Clamped, NULL},
}

var decCondMapTemplate = []decCondMap{
	{"InvalidOperation", "decimal.InvalidOperation", mpdec.MPD_Invalid_operation, NULL},
	{"ConversionSyntax", "decimal.ConversionSyntax", mpdec.MPD_Conversion_syntax, NULL},
	{"DivisionImpossible", "decimal.DivisionImpossible", mpdec.MPD_Division_impossible, NULL},
	{"DivisionUndefined", "decimal.DivisionUndefined", mpdec.MPD_Division_undefined, NULL},
	{"InvalidContext", "decimal.InvalidContext", mpdec.MPD_Invalid_context, NULL},
}

// PyDecObject is decimal.Decimal.
type PyDecObject struct {
	Object
	hash int64
	dec  mpdec.Mpd
}

// PyDecSignalDictObject is the storage of a context's traps or flags.
type PyDecSignalDictObject struct {
	Object
	flags *uint32
	state *decimalState
}

// PyDecContextObject is decimal.Context.
type PyDecContextObject struct {
	Object
	ctx      mpdec.Context
	traps    Value
	flags    Value
	capitals int
	state    *decimalState
}

// PyDecContextManagerObject is the object localcontext() returns.
type PyDecContextManagerObject struct {
	Object
	local  Value
	global Value
}

type decimalState struct {
	defaultContextTemplate  Value
	basicContextTemplate    Value
	extendedContextTemplate Value
	currentContextVar       Value
	decimalException        Value
	signalTuple             Value
	signalMap               []decCondMap
	condMap                 []decCondMap
	roundMap                [mpdec.MPD_ROUND_GUARD - 1]Value
	decimalTuple            *TypeObject
	signalDictType          *TypeObject
	rational                Value
}

var (
	PyDec_Type                TypeObject
	PyDecContext_Type         TypeObject
	PyDecContextManager_Type  TypeObject
	PyDecSignalDictMixin_Type TypeObject
)

func asDecimal(v Value) *PyDecObject { return cast[PyDecObject](v.O) }
func asDecContext(v Value) *PyDecContextObject {
	return cast[PyDecContextObject](v.O)
}
func asSignalDict(v Value) *PyDecSignalDictObject {
	return cast[PyDecSignalDictObject](v.O)
}

func PyDec_Check(v Value) bool        { return PyObject_TypeCheck(v, &PyDec_Type) }
func PyDec_CheckExact(v Value) bool   { return Py_IS_TYPE(v, &PyDec_Type) }
func PyDecContext_Check(v Value) bool { return PyObject_TypeCheck(v, &PyDecContext_Type) }
func PyDecSignalDict_Check(v Value) bool {
	return PyObject_TypeCheck(v, &PyDecSignalDictMixin_Type)
}

// decimalStates maps each interpreter to the state of its _decimal module.
var decimalStates struct {
	sync.Mutex
	m map[weak.Pointer[Interpreter]]*decimalState
}

func decimal_get_state(ts *ThreadState) *decimalState {
	interp := ts.interp
	key := weak.Make(interp)
	decimalStates.Lock()
	state := decimalStates.m[key]
	decimalStates.Unlock()
	if state != nil {
		return state
	}
	state = makeDecimalState(ts)
	if state == nil {
		panic("orochi: cannot make decimal state: " + formatExceptionForPanic(ts))
	}
	decimalStates.Lock()
	defer decimalStates.Unlock()
	if prev := decimalStates.m[key]; prev != nil {
		return prev
	}
	if decimalStates.m == nil {
		decimalStates.m = make(map[weak.Pointer[Interpreter]]*decimalState)
	}
	decimalStates.m[key] = state
	runtime.AddCleanup(interp, func(key weak.Pointer[Interpreter]) {
		decimalStates.Lock()
		delete(decimalStates.m, key)
		decimalStates.Unlock()
	}, key)
	return state
}

func getDecimalModuleState(module Value) *decimalState {
	return asModule(module).mdState.(*decimalState)
}
