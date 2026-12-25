// Translates asyncpg/pgproto/uuid.pyx and tohex.h's two functions.

package asyncpg

import (
	"bytes"
	"encoding/hex"

	"github.com/i2y/orochi/internal/vm"
)

// uuidObject is an instance of UUID.
type uuidObject struct {
	vm.Object
	data     [16]byte
	number   Value // int, NULL until it is asked for (_int)
	hash     vm.Py_hash_t
	hashed   bool
	weaklist *vm.WeakrefList
}

// newUUID is pg_uuid_from_buf.
func newUUID(ts *TS, data [16]byte) Value {
	return vm.ValueOf(&uuidObject{Object: vm.Object{ObType: stateOf(ts).uuidClass}, data: data})
}

// uuidFromStr is pg_uuid_bytes_from_str.
func uuidFromStr(ts *TS, u Value) (out [16]byte, ok bool) {
	s, ok := vm.PyUnicode_AsUTF8AndCheck(ts, vm.ObjectOf[vm.StrObject](u))
	if !ok {
		return out, false
	}
	if len(s) > 36 || len(s) < 32 {
		valueError(ts, "invalid UUID %R: length must be between 32..36 characters, got %d", u, len(s))
		return out, false
	}
	n := 0 // half bytes
	for i := range len(s) {
		c := s[i]
		var part byte
		switch {
		case c == '-':
			continue
		case '0' <= c && c <= '9':
			part = c - '0'
		case 'a' <= c && c <= 'f':
			part = c - 'a' + 10
		case 'A' <= c && c <= 'F':
			part = c - 'A' + 10
		case c >= 0x20 && c <= 0x7e:
			valueError(ts, "invalid UUID %R: unexpected character %R", u, str(string(rune(c))))
			return out, false
		default:
			valueError(ts, "invalid UUID {u!r}: unexpected character") // sic
			return out, false
		}
		if n >= 32 {
			valueError(ts, "invalid UUID %R: decodes to more than 16 bytes", u)
			return out, false
		}
		out[n/2] = out[n/2]<<4 | part
		n++
	}
	if n < 32 {
		valueError(ts, "invalid UUID %R: decodes to less than 16 bytes", u)
		return out, false
	}
	return out, true
}

func (u *uuidObject) hex() string { return hex.EncodeToString(u.data[:]) }

func (u *uuidObject) text() string {
	h := u.hex()
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// int is the property int.
func (u *uuidObject) int(ts *TS) Value {
	if u.number.IsNULL() {
		var le [16]byte
		for i, c := range u.data {
			le[15-i] = c
		}
		u.number = vm.PyLong_FromUnsignedNativeBytes(ts, le[:], 1) // Py_ASNATIVEBYTES_LITTLE_ENDIAN
	}
	return u.number
}

// bits returns the n bits of the number that begin at bit from, which are whole
// bytes.
func (u *uuidObject) bits(from, n int) int64 {
	var v int64
	for _, c := range u.data[16-(from+n)/8 : 16-from/8] {
		v = v<<8 | int64(c)
	}
	return v
}

func uuidCompare(ts *TS, self, other Value, op int) Value {
	u := vm.ObjectOf[uuidObject](self)
	st := stateOf(ts)
	if vm.Py_IS_TYPE(other, st.uuidClass) {
		return vm.Py_RETURN_RICHCOMPARE(bytes.Compare(u.data[:], vm.ObjectOf[uuidObject](other).data[:]), 0, op)
	}
	switch vm.PyObject_IsInstance(ts, other, st.stdUUID) {
	case -1:
		return vm.NULL
	case 0:
		return vm.Py_NotImplemented
	}
	n := attr(ts, other, strInt)
	if n.IsNULL() {
		return vm.NULL
	}
	return vm.PyObject_RichCompare(ts, u.int(ts), n, op)
}

func uuidInit(ts *TS, self Value, args *vm.TupleObject, kwds *vm.DictObject) int {
	var a [1]Value
	if !tupleArgs(ts, "__init__", []string{"inp"}, 1, args, kwds, a[:]) {
		return -1
	}
	u := vm.ObjectOf[uuidObject](self)
	switch {
	case vm.PyBytes_Check(a[0]):
		b := vm.PyBytes_AS_STRING(a[0])
		if len(b) != 16 {
			valueError(ts, "16 bytes were expected, got %d", len(b))
			return -1
		}
		copy(u.data[:], b)
	case vm.PyUnicode_Check(a[0]):
		data, ok := uuidFromStr(ts, a[0])
		if !ok {
			return -1
		}
		u.data = data
	default:
		typeError(ts, "a bytes or str object expected, got %R", a[0])
		return -1
	}
	return 0
}

func (u *uuidObject) variant() internedString {
	switch c := u.data[8]; {
	case c&0x80 == 0:
		return strReservedNCS
	case c&0x40 == 0:
		return strRFC4122
	case c&0x20 == 0:
		return strReservedMicrosoft
	}
	return strReservedFuture
}

func uuidSlots(t *vm.TypeObject) {
	t.TpNew = func(ts *TS, t *vm.TypeObject, _ *vm.TupleObject, _ *vm.DictObject) Value {
		return vm.ValueOf(&uuidObject{Object: vm.Object{ObType: t}})
	}
	t.TpInit = uuidInit
	t.TpStr = func(_ *TS, self Value) Value { return str(vm.ObjectOf[uuidObject](self).text()) }
	t.TpRepr = func(_ *TS, self Value) Value { return str("UUID('" + vm.ObjectOf[uuidObject](self).text() + "')") }
	t.TpRichcompare = uuidCompare
	t.TpHash = func(ts *TS, self Value) vm.Py_hash_t {
		u := vm.ObjectOf[uuidObject](self)
		if !u.hashed {
			u.hash, u.hashed = vm.PyObject_Hash(ts, u.int(ts)), true
		}
		return u.hash
	}
	t.OwnSlots().NbInt = func(ts *TS, self Value) Value { return vm.ObjectOf[uuidObject](self).int(ts) }
	t.TpMethods = []vm.PyMethodDef{
		noargs("__reduce__", func(_ *TS, self Value) Value {
			u := vm.ObjectOf[uuidObject](self)
			return vm.PyTuple_Pack(vm.TypeValue(vm.Py_TYPE(self)), vm.PyTuple_Pack(vm.PyBytes_FromStringAndSize(string(u.data[:]))))
		}),
	}
	number := func(name string, f func(u *uuidObject) int64) vm.PyGetSetDef {
		return getter(name, func(_ *TS, u *uuidObject) Value { return vm.MakeInt(f(u)) })
	}
	timeLow := func(u *uuidObject) int64 { return u.bits(96, 32) }
	timeMid := func(u *uuidObject) int64 { return u.bits(80, 16) }
	timeHigh := func(u *uuidObject) int64 { return u.bits(64, 16) }
	clockHigh := func(u *uuidObject) int64 { return u.bits(56, 8) }
	clockLow := func(u *uuidObject) int64 { return u.bits(48, 8) }
	node := func(u *uuidObject) int64 { return u.bits(0, 48) }
	t.TpGetset = []vm.PyGetSetDef{
		getter("bytes", func(_ *TS, u *uuidObject) Value { return vm.PyBytes_FromStringAndSize(string(u.data[:])) }),
		getter("int", func(ts *TS, u *uuidObject) Value { return u.int(ts) }),
		getter("is_safe", func(ts *TS, _ *uuidObject) Value { return stateOf(ts).safeUnknown }),
		getter("hex", func(_ *TS, u *uuidObject) Value { return str(u.hex()) }),
		getter("bytes_le", func(_ *TS, u *uuidObject) Value {
			d := u.data
			d[0], d[1], d[2], d[3], d[4], d[5], d[6], d[7] = d[3], d[2], d[1], d[0], d[5], d[4], d[7], d[6]
			return vm.PyBytes_FromStringAndSize(string(d[:]))
		}),
		getter("fields", func(_ *TS, u *uuidObject) Value {
			return vm.PyTuple_Pack(vm.MakeInt(timeLow(u)), vm.MakeInt(timeMid(u)), vm.MakeInt(timeHigh(u)),
				vm.MakeInt(clockHigh(u)), vm.MakeInt(clockLow(u)), vm.MakeInt(node(u)))
		}),
		number("time_low", timeLow),
		number("time_mid", timeMid),
		number("time_hi_version", timeHigh),
		number("clock_seq_hi_variant", clockHigh),
		number("clock_seq_low", clockLow),
		number("time", func(u *uuidObject) int64 { return timeHigh(u)&0x0fff<<48 | timeMid(u)<<32 | timeLow(u) }),
		number("clock_seq", func(u *uuidObject) int64 { return clockHigh(u)&0x3f<<8 | clockLow(u) }),
		number("node", node),
		getter("urn", func(_ *TS, u *uuidObject) Value { return str("urn:uuid:" + u.text()) }),
		getter("variant", func(ts *TS, u *uuidObject) Value { return attr(ts, stateOf(ts).uuidModule, u.variant()) }),
		getter("version", func(ts *TS, u *uuidObject) Value {
			// The version bits are only meaningful for RFC 4122 UUIDs.
			if u.variant() != strRFC4122 {
				return vm.Py_None
			}
			return vm.MakeInt(int64(u.data[6] >> 4))
		}),
	}
}

// makeUUIDClass makes UUID, whose base in __bases__ and __mro__ is uuid.UUID,
// but whose instances do not have the layout of that class: the original
// replaces the entries of the two tuples too.
func makeUUIDClass(ts *TS, std Value) *vm.TypeObject {
	replaceMe := makeClass(ts, &classSpec{module: pgprotoName, name: "__UUIDReplaceMe", subclass: true, slots: func(*vm.TypeObject) {}})
	if replaceMe == nil {
		return nil
	}
	t := makeClass(ts, &classSpec{
		module: pgprotoName, name: "UUID", base: replaceMe,
		layout: vm.LayoutOfWeak(0, func(u *uuidObject) **vm.WeakrefList { return &u.weaklist }),
		slots:  uuidSlots,
	})
	if t == nil {
		return nil
	}
	if len(t.TpBases.ObItem) != 1 || len(t.TpMro.ObItem) < 2 {
		vm.PyErr_SetString(ts, vm.PyExc_AssertionError, "")
		return nil
	}
	t.TpBases.ObItem[0] = std
	t.TpMro.ObItem[1] = std
	vm.PyType_ModifiedInPlace(ts, t)
	return t
}
