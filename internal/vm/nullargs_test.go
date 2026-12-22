package vm

import "testing"

// TestLongAsFixedWidthLeavesValue checks that PyLong_AsInt32, AsUInt32,
// AsInt64 and AsUInt64 leave the value as it was when they fail, as C's do.
func TestLongAsFixedWidthLeavesValue(t *testing.T) {
	ts := listThreadState(t)
	huge, _ := PyLong_FromString(ts, "123456789012345678901234567890", 10)
	i32, u32, i64, u64 := int32(7), uint32(7), int64(7), uint64(7)
	for _, obj := range []Value{huge, MakeFloat(1.5)} {
		for name, res := range map[string]int{
			"PyLong_AsInt32":  PyLong_AsInt32(ts, obj, &i32),
			"PyLong_AsUInt32": PyLong_AsUInt32(ts, obj, &u32),
			"PyLong_AsInt64":  PyLong_AsInt64(ts, obj, &i64),
			"PyLong_AsUInt64": PyLong_AsUInt64(ts, obj, &u64),
		} {
			if res != -1 {
				t.Errorf("%s = %d, want -1", name, res)
			}
		}
		PyErr_Clear(ts)
	}
	if i32 != 7 || u32 != 7 || i64 != 7 || u64 != 7 {
		t.Errorf("a failed conversion stores a value: %d %d %d %d", i32, u32, i64, u64)
	}
	if PyLong_AsInt32(ts, MakeInt(-5), &i32) != 0 || PyLong_AsUInt32(ts, MakeInt(5), &u32) != 0 ||
		PyLong_AsInt64(ts, MakeInt(-6), &i64) != 0 || PyLong_AsUInt64(ts, MakeInt(6), &u64) != 0 ||
		i32 != -5 || u32 != 5 || i64 != -6 || u64 != 6 {
		t.Errorf("a conversion stores %d %d %d %d", i32, u32, i64, u64)
	}
}

// TestSentinelNewNull checks that PySentinel_New tells an empty module name
// and repr from NULL ones, as C's does.
func TestSentinelNewNull(t *testing.T) {
	ts := listThreadState(t)
	for _, c := range []struct {
		module, repr         cstring
		wantModule, wantRepr string
	}{
		{cstring{}, cstring{}, "None", "S"},
		{cstr(""), cstr(""), "''", ""},
		{cstr("m"), cstr("r"), "'m'", "r"},
	} {
		s := PySentinel_New(ts, "S", c.module, c.repr)
		module := asStr(PyObject_Repr(ts, PyObject_GetAttrString(ts, s, "__module__"))).goString()
		repr := asStr(PyObject_Repr(ts, s)).goString()
		if module != c.wantModule || repr != c.wantRepr {
			t.Errorf("module %+v, repr %+v: __module__ %s, repr() %q", c.module, c.repr, module, repr)
		}
	}
}
