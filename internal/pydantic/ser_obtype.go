// Translates pydantic-core's src/serializers/ob_type.rs: which of the types
// that the inference knows a value has.

package pydantic

import (
	"github.com/i2y/orochi/internal/vm"
)

// obType is ObType.
type obType uint8

const (
	obUnknown obType = iota
	obNone
	obInt
	obIntSubclass
	obBool
	obFloat
	obFloatSubclass
	obDecimal
	obFraction
	obStr
	obStrSubclass
	obBytes
	obBytearray
	obList
	obTuple
	obSet
	obFrozenset
	obDeque
	obDict
	obFrozendict
	obOrderedDict
	obCounter
	obDatetime
	obDate
	obTime
	obTimedelta
	obUrl
	obMultiHostUrl
	obPydanticSerializable
	obDataclass
	obEnum
	obGenerator
	obPath
	obPattern
	obUuid
	obComplex
	obIpv4Address
	obIpv6Address
	obIpv4Network
	obIpv6Network
)

// obTypeNames are the texts of Display.
var obTypeNames = [...]string{
	obUnknown: "unknown", obNone: "none", obInt: "int", obIntSubclass: "int_subclass", obBool: "bool",
	obFloat: "float", obFloatSubclass: "float_subclass", obDecimal: "decimal", obFraction: "fraction",
	obStr: "str", obStrSubclass: "str_subclass", obBytes: "bytes", obBytearray: "bytearray", obList: "list",
	obTuple: "tuple", obSet: "set", obFrozenset: "frozenset", obDeque: "deque", obDict: "dict",
	obFrozendict: "frozendict", obOrderedDict: "ordered_dict", obCounter: "counter", obDatetime: "datetime",
	obDate: "date", obTime: "time", obTimedelta: "timedelta", obUrl: "url", obMultiHostUrl: "multi_host_url",
	obPydanticSerializable: "pydantic_serializable", obDataclass: "dataclass", obEnum: "enum",
	obGenerator: "generator", obPath: "path", obPattern: "pattern", obUuid: "uuid", obComplex: "complex",
	obIpv4Address: "ipv4_address", obIpv6Address: "ipv6_address", obIpv4Network: "ipv4_network",
	obIpv6Network: "ipv6_network",
}

func (t obType) String() string { return obTypeNames[t] }

// isLeaf is is_leaf: values of these types cannot contain others.
func (t obType) isLeaf() bool { return t == obNone || t == obBool || t == obInt || t == obStr }

// obTypeLookup is ObTypeLookup: the types that an interpreter has by import,
// and the table of all that are found by identity.
type obTypeLookup struct {
	exact map[*vm.TypeObject]obType

	orderedDict, counter, decimal, fraction, deque, enum, path, pattern, uuid Value
	ipv4Address, ipv6Address, ipv4Network, ipv6Network                        Value

	enumMeta *vm.TypeObject
}

var obTypeLookupSlot = vm.NewInterpSlot[obTypeLookup]()

// getObTypeLookup is ObTypeLookup::cached. It returns nil with an exception
// set when an import fails (where the crate panics).
func getObTypeLookup(ts *TS) *obTypeLookup {
	if l := obTypeLookupSlot.Get(ts); l != nil {
		return l
	}
	l := &obTypeLookup{exact: map[*vm.TypeObject]obType{
		vm.Py_TYPE(vm.Py_None):       obNone,
		&vm.PyLong_Type:              obInt,
		&vm.PyBool_Type:              obBool,
		&vm.PyFloat_Type:             obFloat,
		&vm.PyUnicode_Type:           obStr,
		&vm.PyList_Type:              obList,
		&vm.PyDict_Type:              obDict,
		&vm.PyFrozenDict_Type:        obFrozendict,
		&vm.PyBytes_Type:             obBytes,
		&vm.PyByteArray_Type:         obBytearray,
		&vm.PyTuple_Type:             obTuple,
		&vm.PySet_Type:               obSet,
		&vm.PyFrozenSet_Type:         obFrozenset,
		&vm.PyDateTime_DateTimeType:  obDatetime,
		&vm.PyDateTime_DateType:      obDate,
		&vm.PyDateTime_TimeType:      obTime,
		&vm.PyDateTime_DeltaType:     obTimedelta,
		&vm.PyComplex_Type:           obComplex,
		&vm.PyGen_Type:               obGenerator,
		class(ts, classUrl):          obUrl,
		class(ts, classMultiHostUrl): obMultiHostUrl,
	}}
	for _, imp := range [...]struct {
		to           *Value
		module, name string
		// known is the type that lookup_by_ob_type finds; the others are only
		// found by isinstance().
		known obType
	}{
		{&l.orderedDict, "collections", "OrderedDict", obOrderedDict},
		{&l.counter, "collections", "Counter", obCounter},
		{&l.decimal, "decimal", "Decimal", obDecimal},
		{&l.fraction, "fractions", "Fraction", obFraction},
		{&l.deque, "collections", "deque", obDeque},
		{&l.enum, "enum", "Enum", obUnknown},
		{&l.path, "pathlib", "Path", obPath},
		{&l.pattern, "re", "Pattern", obPattern},
		{&l.uuid, "uuid", "UUID", obUuid},
		{&l.ipv4Address, "ipaddress", "IPv4Address", obIpv4Address},
		{&l.ipv6Address, "ipaddress", "IPv6Address", obIpv6Address},
		{&l.ipv4Network, "ipaddress", "IPv4Network", obUnknown},
		{&l.ipv6Network, "ipaddress", "IPv6Network", obUnknown},
	} {
		*imp.to = vm.PyImport_ImportModuleAttrString(ts, imp.module, imp.name)
		if imp.to.IsNULL() {
			return nil
		}
		if !vm.PyType_Check(*imp.to) {
			notInstance(ts, *imp.to, "type")
			return nil
		}
		if imp.known != obUnknown {
			l.exact[vm.AsType(*imp.to)] = imp.known
		}
	}
	l.enumMeta = vm.Py_TYPE(l.enum)
	obTypeLookupSlot.Set(ts, l)
	return l
}

// typeOf is get_type.
func (l *obTypeLookup) typeOf(ts *TS, value Value) obType {
	t := vm.Py_TYPE(value)
	switch t {
	case &vm.PyUnicode_Type:
		return obStr
	case &vm.PyLong_Type:
		return obInt
	case &vm.PyFloat_Type:
		return obFloat
	case &vm.PyBool_Type:
		return obBool
	case &vm.PyList_Type:
		return obList
	case &vm.PyDict_Type:
		return obDict
	}
	if ob, found := l.exact[t]; found {
		return ob
	}
	return l.typeOfOther(ts, value, t)
}

// typeOfOther is typeOf for a value whose type is none of the known ones.
func (l *obTypeLookup) typeOfOther(ts *TS, value Value, t *vm.TypeObject) obType {
	isType := vm.PyType_Check(value)
	switch {
	case !isType && hasAttr(ts, value, strDunderPydanticSerializer):
		return obPydanticSerializable
	case !isType && hasAttr(ts, value, strDunderDataclassFields):
		return obDataclass
	case vm.Py_TYPE(vm.TypeValue(t)) == l.enumMeta:
		return obEnum
	case vm.PyIter_Check(value):
		return obGenerator
	}
	// The bases of the class (tp_base), without the tests above.
	for t = t.TpBase; t != nil; t = t.TpBase {
		if ob, found := l.exact[t]; found {
			switch ob {
			case obInt:
				return obIntSubclass
			case obFloat:
				return obFloatSubclass
			case obStr:
				return obStrSubclass
			}
			return ob
		}
	}
	return l.fallbackIsInstance(ts, value)
}

// hasAttr is hasattr(...).unwrap_or(false).
func hasAttr(ts *TS, value Value, name internedString) bool {
	r := vm.PyObject_HasAttrWithError(ts, value, name.value(ts))
	if r < 0 {
		vm.X_PyErr_Clear(ts)
	}
	return r > 0
}

// isInstanceQuiet is is_instance(...).unwrap_or(false).
func isInstanceQuiet(ts *TS, value, cls Value) bool {
	r := vm.PyObject_IsInstance(ts, value, cls)
	if r < 0 {
		vm.X_PyErr_Clear(ts)
	}
	return r > 0
}

// fallbackIsInstance is fallback_isinstance, which finds types that tp_base
// does not lead to, and classes with an __instancecheck__.
func (l *obTypeLookup) fallbackIsInstance(ts *TS, value Value) obType {
	switch {
	case vm.PyLong_Check(value):
		return obIntSubclass
	case vm.PyUnicode_Check(value):
		return obStrSubclass
	case vm.PyBytes_Check(value):
		return obBytes
	case vm.PyList_Check(value):
		return obList
	case vm.PyTuple_Check(value):
		return obTuple
	case isInstanceQuiet(ts, value, l.orderedDict):
		return obOrderedDict
	case isInstanceQuiet(ts, value, l.counter):
		return obCounter
	case vm.PyDict_Check(value):
		return obDict
	case vm.PyFrozenDict_Check(value):
		return obFrozendict
	case vm.PyFloat_Check(value):
		return obFloatSubclass
	case vm.PyByteArray_Check(value):
		return obBytearray
	case vm.PySet_Check(value):
		return obSet
	case vm.PyObject_TypeCheck(value, &vm.PyFrozenSet_Type):
		return obFrozenset
	case isInstanceQuiet(ts, value, l.deque):
		return obDeque
	case vm.PyDateTime_Check(value):
		return obDatetime
	case vm.PyDate_Check(value):
		return obDate
	case vm.PyTime_Check(value):
		return obTime
	case vm.PyDelta_Check(value):
		return obTimedelta
	case vm.PyObject_TypeCheck(value, class(ts, classUrl)):
		return obUrl
	case vm.PyObject_TypeCheck(value, class(ts, classMultiHostUrl)):
		return obMultiHostUrl
	case isInstanceQuiet(ts, value, l.decimal):
		return obDecimal
	case isInstanceQuiet(ts, value, l.fraction):
		return obFraction
	case isInstanceQuiet(ts, value, l.uuid):
		return obUuid
	case isInstanceQuiet(ts, value, l.enum):
		return obEnum
	case isInstanceQuiet(ts, value, vm.TypeValue(&vm.PyGen_Type)):
		return obGenerator
	case isInstanceQuiet(ts, value, l.path):
		return obPath
	case isInstanceQuiet(ts, value, l.pattern):
		return obPattern
	case vm.PyComplex_Check(value):
		return obComplex
	case isInstanceQuiet(ts, value, l.ipv4Address):
		return obIpv4Address
	case isInstanceQuiet(ts, value, l.ipv6Address):
		return obIpv6Address
	case isInstanceQuiet(ts, value, l.ipv4Network):
		return obIpv4Network
	case isInstanceQuiet(ts, value, l.ipv6Network):
		return obIpv6Network
	}
	return obUnknown
}

// isType is IsType.
type isType uint8

const (
	isTypeFalse isType = iota
	isTypeExact
	isTypeSubclass
)

// isType is is_type for the expected types that serializers ask for: obInt,
// obBool, obFloat, obStr, obUuid, obDecimal, obFraction, obUrl and
// obMultiHostUrl.
func (l *obTypeLookup) isType(ts *TS, value Value, expected obType) isType {
	t := vm.Py_TYPE(value)
	switch {
	case t == &vm.PyLong_Type && expected == obInt,
		t == &vm.PyFloat_Type && expected == obFloat,
		t == &vm.PyBool_Type && expected == obBool:
		return isTypeExact
	case t == &vm.PyLong_Type && expected == obFloat:
		// An int may be the value of a float serializer.
		return isTypeSubclass
	}
	known, found := l.exact[t]
	if found && known == expected {
		return isTypeExact
	}
	for t = t.TpBase; t != nil; t = t.TpBase {
		ob, found := l.exact[t]
		if found && (ob == expected || expected == obFloat && ob == obInt) {
			return isTypeSubclass
		}
	}
	if found {
		return isTypeFalse // the tests by isinstance() find the known type again
	}
	ob := l.fallbackIsInstance(ts, value)
	switch ob {
	case obUnknown:
		return isTypeFalse // Unknown is not equal to anything
	case obIntSubclass:
		ob = obInt
	case obFloatSubclass:
		ob = obFloat
	case obStrSubclass:
		ob = obStr
	}
	if ob == expected {
		return isTypeSubclass
	}
	return isTypeFalse
}
