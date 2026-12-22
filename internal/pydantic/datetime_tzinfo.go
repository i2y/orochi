// Translates the class TzInfo of src/input/datetime.rs.

package pydantic

import (
	"fmt"
	"math"
	"math/bits"
	"strconv"

	"github.com/i2y/orochi/internal/vm"
)

// tzInfo is TzInfo, a time zone with a fixed offset from UTC.
type tzInfo struct {
	vm.PyDateTime_TZInfo
	seconds int32
}

func init() {
	registerClass(classTzInfo, &classSpec{
		name:          "TzInfo",
		base:          func(*TS) *vm.TypeObject { return &vm.PyDateTime_TZInfoType },
		basicsize:     24,
		layout:        vm.LayoutOf[tzInfo](0),
		textSignature: "(seconds=0.0)",
		slots: func(t *vm.TypeObject) {
			t.TpNew = tzInfoNew
			t.TpRepr = tzInfoRepr
			t.TpStr = tzInfoStr
			t.TpHash = tzInfoHash
			t.TpRichcompare = tzInfoRichcompare
			t.TpMethods = tzInfoMethods
		},
	})
}

var tzInfoMethods = []vm.PyMethodDef{
	tzInfoMethod("utcoffset", func(ts *TS, self *tzInfo, _ Value) Value { return self.utcoffset(ts) }),
	tzInfoMethod("tzname", func(ts *TS, self *tzInfo, _ Value) Value { return vm.PyUnicode_FromString(self.name()) }),
	tzInfoMethod("dst", func(*TS, *tzInfo, Value) Value { return vm.Py_None }),
	tzInfoMethod("fromutc", tzInfoFromutc),
	tzInfoDeepcopyMethod,
	{MlName: "__reduce__", MlFlags: vm.METH_NOARGS, MlDoc: "__reduce__($self)\n--\n\n", MlMeth: vm.MethNoargs(tzInfoReduce)},
}

// tzInfoDeepcopyMethod is a variable of its own for its parameter's name.
var tzInfoDeepcopyMethod = tzInfoMethodWith("__deepcopy__", "_memo", func(ts *TS, self *tzInfo, memo Value) Value {
	if !vm.PyDict_Check(memo) {
		notInstance(ts, memo, "dict")
		argumentError(ts, "_memo")
		return vm.NULL
	}
	return newTzInfo(ts, self.seconds)
})

func tzInfoMethod(name string, f func(ts *TS, self *tzInfo, dt Value) Value) vm.PyMethodDef {
	return tzInfoMethodWith(name, "dt", f)
}

// tzInfoMethodWith makes a method with one parameter, which can be a keyword.
func tzInfoMethodWith(name, parameter string, f func(ts *TS, self *tzInfo, arg Value) Value) vm.PyMethodDef {
	sig := signature{function: "TzInfo." + name, positional: []string{parameter}, required: 1}
	return vm.PyMethodDef{
		MlName:  name,
		MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
		MlDoc:   name + "($self, " + parameter + ")\n--\n\n",
		MlMeth: vm.MethFastcallKw(func(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
			t := vm.ObjectOf[tzInfo](self)
			if len(args) == 1 && kwnames == nil {
				return f(ts, t, args[0])
			}
			var out [1]Value
			if !sig.parse(ts, args, kwnames, out[:]) {
				return vm.NULL
			}
			return f(ts, t, out[0])
		}),
	}
}

// tzState is UTC_TZINFO and TIME_LOCALTIME of an interpreter.
type tzState struct {
	utc       Value // the only TzInfo without an offset, or NULL
	localtime Value // time.localtime, or NULL
}

var tzSlot = vm.NewInterpSlot[tzState]()

func tzStateOf(ts *TS) *tzState {
	st := tzSlot.Get(ts)
	if st == nil {
		st = &tzState{}
		tzSlot.Set(ts, st)
	}
	return st
}

// newTzInfo is TzInfo::new.
func newTzInfo(ts *TS, seconds int32) Value {
	if seconds == 0 {
		st := tzStateOf(ts)
		if st.utc.IsNULL() {
			st.utc = vm.PyType_GenericAlloc(ts, class(ts, classTzInfo), 0)
		}
		return st.utc
	}
	// As in the crate, abs() of the smallest i32 stays negative.
	if a := max(seconds, -seconds); a >= 86_400 {
		setError(ts, vm.PyExc_ValueError,
			fmt.Sprintf("TzInfo offset must be strictly between -86400 and 86400 (24 hours) seconds, got %d", seconds))
		return vm.NULL
	}
	v := vm.PyType_GenericAlloc(ts, class(ts, classTzInfo), 0)
	if !v.IsNULL() {
		vm.ObjectOf[tzInfo](v).seconds = seconds
	}
	return v
}

var tzInfoNewSignature = signature{function: "TzInfo.__new__", positional: []string{"seconds"}}

func tzInfoNew(ts *TS, _ *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
	var out [1]Value
	if !tzInfoNewSignature.parseTuple(ts, args, kwds, out[:]) {
		return vm.NULL
	}
	var seconds float32
	if !out[0].IsNULL() {
		f, ok := extractF64(ts, out[0])
		if !ok {
			argumentError(ts, "seconds")
			return vm.NULL
		}
		seconds = float32(f)
	}
	return newTzInfo(ts, satInt32(math.Trunc(float64(seconds))))
}

func (z *tzInfo) utcoffset(ts *TS) Value { return vm.PyDelta_FromDSU(ts, 0, int(z.seconds), 0) }

func tzInfoFromutc(ts *TS, self *tzInfo, dt Value) Value {
	if !vm.PyDateTime_Check(dt) {
		notInstance(ts, dt, "datetime")
		argumentError(ts, "dt")
		return vm.NULL
	}
	offset := self.utcoffset(ts)
	if offset.IsNULL() {
		return vm.NULL
	}
	return vm.PyObject_CallMethodOneArg(ts, dt, strDunderAdd.value(ts), offset)
}

var strDunderAdd = newInterned("__add__")

func tzInfoReduce(ts *TS, self Value) Value {
	seconds := vm.PyLong_FromLong(int64(vm.ObjectOf[tzInfo](self).seconds))
	return vm.PyTuple_Pack(vm.TypeValue(vm.Py_TYPE(self)), vm.PyTuple_Pack(seconds))
}

func tzInfoRepr(ts *TS, self Value) Value {
	return vm.PyUnicode_FromString("TzInfo(" + strconv.Itoa(int(vm.ObjectOf[tzInfo](self).seconds)) + ")")
}

func tzInfoStr(ts *TS, self Value) Value {
	return vm.PyUnicode_FromString(vm.ObjectOf[tzInfo](self).name())
}

// name is __str__: "UTC", "+05:30" or "-00:00:01".
func (z *tzInfo) name() string {
	if z.seconds == 0 {
		return "UTC"
	}
	buf := make([]byte, 0, 16)
	sign, n := byte('+'), int64(z.seconds)
	if n < 0 {
		sign, n = '-', -n
	}
	two := func(n int64) {
		if n < 10 {
			buf = append(buf, '0')
		}
		buf = strconv.AppendInt(buf, n, 10)
	}
	buf = append(buf, sign)
	two(n / 3600)
	buf = append(buf, ':')
	two(n / 60 % 60)
	if n%60 != 0 {
		buf = append(buf, ':')
		two(n % 60)
	}
	return string(buf)
}

func tzInfoHash(ts *TS, self Value) vm.Py_hash_t {
	h := vm.Py_hash_t(rustHashInt32(vm.ObjectOf[tzInfo](self).seconds))
	if h == -1 {
		return -2
	}
	return h
}

// rustHashInt32 is the hash of an i32 by DefaultHasher::new(): SipHash-1-3
// with a key of zeros.
func rustHashInt32(n int32) uint64 {
	v0, v1 := uint64(0x736f6d6570736575), uint64(0x646f72616e646f6d)
	v2, v3 := uint64(0x6c7967656e657261), uint64(0x7465646279746573)
	round := func() {
		v0 += v1
		v1 = bits.RotateLeft64(v1, 13) ^ v0
		v0 = bits.RotateLeft64(v0, 32)
		v2 += v3
		v3 = bits.RotateLeft64(v3, 16) ^ v2
		v0 += v3
		v3 = bits.RotateLeft64(v3, 21) ^ v0
		v2 += v1
		v1 = bits.RotateLeft64(v1, 17) ^ v2
		v2 = bits.RotateLeft64(v2, 32)
	}
	const length = 4
	last := length<<56 | uint64(uint32(n))
	v3 ^= last
	round()
	v0 ^= last
	v2 ^= 0xff
	round()
	round()
	round()
	return v0 ^ v1 ^ v2 ^ v3
}

func tzInfoRichcompare(ts *TS, self, other Value, op int) Value {
	if !vm.PyTZInfo_Check(other) {
		return vm.Py_NotImplemented
	}
	offset, ok := tzOffsetFromTzinfo(ts, other, vm.Py_None)
	if !ok {
		return vm.NULL
	}
	if !offset.Valid {
		return vm.Py_NotImplemented
	}
	a, b := vm.ObjectOf[tzInfo](self).seconds, offset.Seconds
	var r bool
	switch op {
	case vm.Py_LT:
		r = a < b
	case vm.Py_LE:
		r = a <= b
	case vm.Py_EQ:
		r = a == b
	case vm.Py_NE:
		r = a != b
	case vm.Py_GT:
		r = a > b
	case vm.Py_GE:
		r = a >= b
	}
	return vm.PyBool_FromLong(r)
}
