package vm

import "testing"

// TestStaticTemplateDicts checks that the templates of the dicts of the
// static types, whose tables are made in the size that they need, have no
// room to spare for twice their items, and that an interpreter's copy of one
// has the same keys in the same order, with descriptors of its own.
func TestStaticTemplateDicts(t *testing.T) {
	_, errs := marshalInterpreter(t, func(ts *ThreadState) {
		for _, typ := range staticTypes {
			tmpl := typ.TpDict
			if size := DK_SIZE(tmpl.maKeys); size > PyDict_MINSIZE && USABLE_FRACTION(size/4) >= tmpl.maUsed {
				t.Errorf("%s: %d items in a table of %d slots", typ.TpName, tmpl.maUsed, size)
			}
			d := lookup_tp_dict(ts, typ)
			if d == tmpl {
				t.Fatalf("%s: the interpreter uses the template", typ.TpName)
			}
			var pos, dpos int
			var k, v, dk, dv Value
			for PyDict_Next(tmpl.value(), &pos, &k, &v) {
				if !PyDict_Next(d.value(), &dpos, &dk, &dv) || !Is(k, dk) {
					t.Fatalf("%s: the copy has other keys", typ.TpName)
				}
				if Py_TYPE(v) != Py_TYPE(dv) {
					t.Errorf("%s.%s: the copy is of another type", typ.TpName, PyUnicode_AsUTF8(asStr(k)))
				}
				if Py_TYPE(v) == &PyMethodDescr_Type && Is(v, dv) {
					t.Errorf("%s.%s: the interpreter shares the descriptor", typ.TpName, PyUnicode_AsUTF8(asStr(k)))
				}
			}
		}
	})
	if errs != "" {
		t.Error(errs)
	}
}

// TestSharedNamesHashed checks that the names that all interpreters look up
// have their hashes before the first interpreter runs: no two goroutines may
// write them.
func TestSharedNamesHashed(t *testing.T) {
	initStaticTypes()
	for _, s := range []*StrObject{abcNames.subclasscheck, abcNames.instancecheck} {
		if s.hash == -1 {
			t.Errorf("%s has no hash", s.data)
		}
	}
}
