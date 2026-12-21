// A check of the method tables of the built-in modules: every PyMethodDef
// must hold a function of the Go type that its flags name. C cannot see
// such a mismatch, where every function is cast to PyCFunction; in Go the
// type assertion of the call path panics on the first call.

package vm

import "testing"

// methodDefMatchesFlags reports whether the function of ml has the Go type
// of its calling convention (MlFlags without METH_CLASS, METH_STATIC and
// METH_COEXIST).
func methodDefMatchesFlags(ml *PyMethodDef) bool {
	var ok bool
	switch ml.MlFlags &^ (METH_CLASS | METH_STATIC | METH_COEXIST) {
	case METH_NOARGS:
		_, ok = ml.MlMeth.(methNoargs)
	case METH_O:
		_, ok = ml.MlMeth.(methO)
	case METH_VARARGS:
		_, ok = ml.MlMeth.(methVarargs)
	case METH_VARARGS | METH_KEYWORDS:
		_, ok = ml.MlMeth.(methVarargsKw)
	case METH_FASTCALL:
		_, ok = ml.MlMeth.(methFastcall)
	case METH_FASTCALL | METH_KEYWORDS:
		_, ok = ml.MlMeth.(methFastcallKw)
	case METH_METHOD | METH_FASTCALL | METH_KEYWORDS:
		_, ok = ml.MlMeth.(methMethod)
	}
	return ok
}

// TestMethodDefFlags imports every module of the table of built-in modules
// and checks the functions of their dicts, the methods of the types in
// them, and the methods of the static built-in types.
func TestMethodDefFlags(t *testing.T) {
	ts := newInitializedThreadState(t)
	seen := map[*TypeObject]bool{}
	checked := 0
	checkDef := func(ml *PyMethodDef, where string) {
		checked++
		if !methodDefMatchesFlags(ml) {
			t.Errorf("%s.%s: flags %#x, function %T", where, ml.MlName, ml.MlFlags, ml.MlMeth)
		}
	}
	checkType := func(tp *TypeObject) {
		if tp == nil || seen[tp] {
			return
		}
		seen[tp] = true
		for i := range tp.TpMethods {
			if tp.TpMethods[i].MlName != "" {
				checkDef(&tp.TpMethods[i], tp.TpName)
			}
		}
	}
	for _, e := range PyImport_Inittab {
		m := PyImport_ImportModule(ts, e.name)
		if m.IsNULL() {
			t.Logf("import %s: %s", e.name, marshalTestError(ts))
			continue
		}
		d := PyModule_GetDict(ts, m)
		var pos int
		var k, v Value
		for PyDict_Next(d, &pos, &k, &v) {
			switch {
			case PyCFunction_Check(v):
				if ml := cast[PyCFunctionObject](v.O).mMl; ml != nil {
					checkDef(ml, e.name)
				}
			case PyType_Check(v):
				checkType(asType(v))
			}
		}
	}
	for _, tp := range staticDictTypes {
		checkType(tp)
	}
	if checked < 1000 {
		t.Fatalf("checked only %d method definitions", checked)
	}
	t.Logf("%d method definitions of %d types", checked, len(seen))
}
