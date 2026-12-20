package vm

import "testing"

// TestStructSeq compares struct sequences (structseq.go), on the types of
// sys, with CPython's.
func TestStructSeq(t *testing.T) {
	st := newSysTestState(t)
	ts := st.ts
	attr := func(name string) Value { return _PySys_GetRequiredAttrString(ts, name) }
	typ := func(name string) Value {
		v := attr(name)
		if v.IsNULL() {
			return NULL
		}
		return typeValue(Py_TYPE(v))
	}
	item := func(o, key Value) Value {
		if o.IsNULL() {
			return NULL
		}
		return PyObject_GetItem(ts, o, key)
	}
	slice := func(start, stop, step Value) Value {
		return st.call(t, typeValue(&PySlice_Type), start, stop, step)
	}
	rangeOf := func(n int64) Value { return st.call(t, typeValue(&PyRange_Type), MakeInt(n)) }
	sorted := func(v Value) Value {
		if v.IsNULL() {
			return NULL
		}
		return PyObject_CallOneArg(ts, st.builtin(t, "sorted"), v)
	}
	tuple := func(v Value) Value {
		if v.IsNULL() {
			return NULL
		}
		return PyObject_CallOneArg(ts, typeValue(&PyTuple_Type), v)
	}
	hashEq := func(a, b Value) Value {
		if a.IsNULL() || b.IsNULL() {
			return NULL
		}
		ha, hb := PyObject_Hash(ts, a), PyObject_Hash(ts, b)
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		return PyBool_FromLong(ha == hb)
	}
	compareWithCPython(t, ts, "", []exprCase{
		{"sys.version_info[0]", func() Value { return item(attr("version_info"), MakeInt(0)) }},
		{"sys.version_info[-1]", func() Value { return item(attr("version_info"), MakeInt(-1)) }},
		{"sys.version_info[5]", func() Value { return item(attr("version_info"), MakeInt(5)) }},
		{"sys.version_info[1:3]", func() Value { return item(attr("version_info"), slice(MakeInt(1), MakeInt(3), Py_None)) }},
		{"sys.version_info[::2]", func() Value { return item(attr("version_info"), slice(Py_None, Py_None, MakeInt(2))) }},
		{"sys.version_info['x']", func() Value { return item(attr("version_info"), ustr("x")) }},
		{"sys.version_info.major", func() Value { return attrOf(ts, attr("version_info"), "major") }},
		{"sys.version_info.n_sequence_fields", func() Value { return attrOf(ts, attr("version_info"), "n_sequence_fields") }},
		{"sys.version_info.n_unnamed_fields", func() Value { return attrOf(ts, attr("version_info"), "n_unnamed_fields") }},
		{"len(sys.version_info)", func() Value {
			n := PyObject_Size(ts, attr("version_info"))
			if n < 0 {
				return NULL
			}
			return MakeInt(int64(n))
		}},
		{"tuple(sys.version_info)", func() Value { return tuple(attr("version_info")) }},
		{"sys.version_info == (3, 14, 6, 'final', 0)", func() Value {
			return PyObject_RichCompare(ts, attr("version_info"), PyTuple_Pack(MakeInt(3), MakeInt(14), MakeInt(6), ustr("final"), MakeInt(0)), Py_EQ)
		}},
		{"sys.version_info >= (3, 14)", func() Value {
			return PyObject_RichCompare(ts, attr("version_info"), PyTuple_Pack(MakeInt(3), MakeInt(14)), Py_GE)
		}},
		{"hash(sys.int_info) == hash(tuple(sys.int_info))", func() Value { return hashEq(attr("int_info"), tuple(attr("int_info"))) }},
		{"sys.version_info.__reduce__()", func() Value { return callMethod(ts, attr("version_info"), "__reduce__", nil) }},
		{"sys.flags[17]", func() Value { return item(attr("flags"), MakeInt(17)) }},
		{"sys.flags[18]", func() Value { return item(attr("flags"), MakeInt(18)) }},
		{"sys.flags.gil", func() Value { return attrOf(ts, attr("flags"), "gil") }},
		{"sys.flags.nonexistent", func() Value { return attrOf(ts, attr("flags"), "nonexistent") }},
		{"type(sys.hash_info)(range(9))", func() Value { return PyObject_CallOneArg(ts, typ("hash_info"), rangeOf(9)) }},
		{"type(sys.hash_info)(range(8))", func() Value { return PyObject_CallOneArg(ts, typ("hash_info"), rangeOf(8)) }},
		{"type(sys.hash_info)(range(10))", func() Value { return PyObject_CallOneArg(ts, typ("hash_info"), rangeOf(10)) }},
		{"type(sys.hash_info)(1)", func() Value { return PyObject_CallOneArg(ts, typ("hash_info"), MakeInt(1)) }},
		{"type(sys.int_info)(range(4), {})", func() Value {
			return PyObject_Vectorcall(ts, typ("int_info"), []Value{rangeOf(4), PyDict_New()}, nil)
		}},
		{"type(sys.int_info)(range(4), 1)", func() Value {
			return PyObject_Vectorcall(ts, typ("int_info"), []Value{rangeOf(4), MakeInt(1)}, nil)
		}},
		{"type(sys.int_info)(sequence=range(4))", func() Value { return callKw(ts, typ("int_info"), []Value{rangeOf(4)}, "sequence") }},
		{"type(sys.int_info)(range(4), dict=None)", func() Value { return callKw(ts, typ("int_info"), []Value{rangeOf(4), Py_None}, "dict") }},
		{"type(sys.int_info)(['a', 'b', 'c', 'd']).bits_per_digit", func() Value {
			l := PyList_New(0).value()
			for _, s := range []string{"a", "b", "c", "d"} {
				PyList_Append(ts, l, ustr(s))
			}
			return attrOf(ts, PyObject_CallOneArg(ts, typ("int_info"), l), "bits_per_digit")
		}},
		{"type(type(sys.int_info)(range(4))) is type(sys.int_info)", func() Value {
			v := PyObject_CallOneArg(ts, typ("int_info"), rangeOf(4))
			if v.IsNULL() {
				return NULL
			}
			return PyBool_FromLong(Is(typeValue(Py_TYPE(v)), typ("int_info")))
		}},
		{"sys.int_info.__replace__(bits_per_digit=15)", func() Value {
			return callMethod(ts, attr("int_info"), "__replace__", []Value{MakeInt(15)}, "bits_per_digit")
		}},
		{"sys.int_info.__replace__(foo=1)", func() Value { return callMethod(ts, attr("int_info"), "__replace__", []Value{MakeInt(1)}, "foo") }},
		{"sys.int_info.__replace__(1)", func() Value { return callMethod(ts, attr("int_info"), "__replace__", []Value{MakeInt(1)}) }},
		{"sys.version_info.__replace__()", func() Value { return callMethod(ts, attr("version_info"), "__replace__", nil) }},
		{"sys.version_info.__match_args__", func() Value { return attrOf(ts, attr("version_info"), "__match_args__") }},
		{"sys.flags.__match_args__", func() Value { return attrOf(ts, attr("flags"), "__match_args__") }},
		{"type(sys.flags).n_unnamed_fields", func() Value { return attrOf(ts, typ("flags"), "n_unnamed_fields") }},
		{"type(sys.flags).__mro__", func() Value { return attrOf(ts, typ("flags"), "__mro__") }},
		{"type(sys.flags).__base__", func() Value { return attrOf(ts, typ("flags"), "__base__") }},
		{"type(sys.version_info).major", func() Value { return attrOf(ts, typ("version_info"), "major") }},
		{"type(sys.thread_info).name.__doc__", func() Value { return attrOf(ts, attrOf(ts, typ("thread_info"), "name"), "__doc__") }},
		{"sys.thread_info.__doc__", func() Value { return attrOf(ts, attr("thread_info"), "__doc__") }},
		{"type(sys.flags)", func() Value { return typ("flags") }},
		{"sorted(type(sys.version_info).__dict__)", func() Value { return sorted(attrOf(ts, typ("version_info"), "__dict__")) }},
		{"sorted(type(sys.hash_info).__dict__)", func() Value { return sorted(attrOf(ts, typ("hash_info"), "__dict__")) }},
		{"type(sys.hash_info).__new__.__doc__", func() Value { return attrOf(ts, attrOf(ts, typ("hash_info"), "__new__"), "__doc__") }},
		{"type(sys.flags).__flags__ & (1 << 9)", func() Value { // Py_TPFLAGS_BASETYPE
			return PyNumber_And(ts, attrOf(ts, typ("flags"), "__flags__"), MakeInt(1<<9))
		}},
		{"type('S', (type(sys.flags),), {})", func() Value {
			return PyObject_Vectorcall(ts, typeValue(&PyType_Type), []Value{ustr("S"), PyTuple_Pack(typ("flags")), PyDict_New()}, nil)
		}},
		{"sys.float_info.max", func() Value { return attrOf(ts, attr("float_info"), "max") }},
		{"sys.float_info.epsilon", func() Value { return attrOf(ts, attr("float_info"), "epsilon") }},
		{"sys.int_info.str_digits_check_threshold", func() Value { return attrOf(ts, attr("int_info"), "str_digits_check_threshold") }},
		{"sys.hash_info.modulus", func() Value { return attrOf(ts, attr("hash_info"), "modulus") }},
		{"sys.thread_info.version", func() Value { return attrOf(ts, attr("thread_info"), "version") }},
	})

	// sys.flags of 3.15 has lazy_imports as a name-only field, which its
	// reduce and type dictionary show. The reduce embeds the
	// runtime's flag values, so its oracle runs with the UTF-8 mode off:
	// 3.15 enables it by default and orochi does not yet.
	compareWithCPythonRun(t, ts, "", []exprCase{
		{"sys.flags.__reduce__()", func() Value { return callMethod(ts, attr("flags"), "__reduce__", nil) }},
	}, runCPython315UTF8Off)
	compareWithCPython315(t, ts, "", []exprCase{
		{"sorted(type(sys.flags).__dict__)", func() Value { return sorted(attrOf(ts, typ("flags"), "__dict__")) }},
	})
}
