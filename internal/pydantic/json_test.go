package pydantic

import (
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

func TestJSON(t *testing.T) {
	runPrograms(t, "json_from", "json_any")
}

func TestJSONSchema(t *testing.T) {
	needSchemaTypes(t, "bytes", "int", "list", "str", "union")
	runPrograms(t, "json_schema")
}

// TestJSONValidator calls the schema type json without a SchemaValidator. The
// values and errors are what the original gives, as in testdata/json_any.out;
// the exactness is that of validate_bytes in the crate's source, as no program
// can see it but through a union.
func TestJSONValidator(t *testing.T) {
	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
	config.WriteBytecode = 0
	config.EmbeddedStdlib = stdlib.FS
	config.EmbeddedStdlibCacheDir = bytecodeCache
	ts, status := vm.Py_InitializeFromConfig(&config)
	if vm.PyStatus_Exception(status) {
		t.Fatal(status.ErrMsg)
	}
	defer vm.Py_FinalizeEx(ts)
	// The import makes the module's state.
	site, err := filepath.Abs("testdata/site")
	if err != nil {
		t.Fatal(err)
	}
	if vm.PyRun_SimpleStringFlags(ts, []byte("import sys; sys.path.insert(0, "+strconv.Quote(site)+"); import pydantic_core"), nil) != 0 {
		t.Fatal("the import raised")
	}

	str := vm.PyUnicode_FromString
	build := func(depth int) validator {
		schema := vm.NULL
		for range depth {
			outer := vm.PyDict_New()
			vm.PyDict_SetItem(ts, outer, str("type"), str("json"))
			if !schema.IsNULL() {
				vm.PyDict_SetItem(ts, outer, str("schema"), schema)
			}
			schema = outer
		}
		v, ok := buildJSONValidator(ts, schema, vm.NULL, newDefinitionsBuilder[validator](true))
		if !ok {
			t.Fatal(takeErrorText(ts))
		}
		return v
	}
	one, two := build(1), build(2)
	if one.getName() != "json[any]" || two.getName() != "json[json[any]]" {
		t.Errorf("names %s, %s", one.getName(), two.getName())
	}
	bytes := vm.PyBytes_FromStringAndSize
	invalid := func(message string) errorType { return errJsonInvalid(message) }
	for _, c := range []struct {
		v       validator
		in      Value
		partial partialMode
		want    string // the repr
		err     errorType
		exact   exactness
	}{
		{v: one, in: str("1"), want: "1", exact: exactnessLax},
		{v: one, in: bytes(`{"a": 1, "a": 2}`), want: "{'a': 2}", exact: exactnessExact},
		{v: one, in: str(`[NaN]`), want: "[nan]", exact: exactnessLax},
		{v: one, in: str(`[1, "a`), partial: partialOn, want: "[1]", exact: exactnessLax},
		{v: one, in: str(`[1, "a`), partial: partialTrailingStrings, want: "[1, 'a']", exact: exactnessLax},
		{v: one, in: vm.PyLong_FromLong(1), err: errJsonType(), exact: exactnessExact},
		{v: one, in: vm.Py_None, err: errJsonType(), exact: exactnessExact},
		{v: one, in: str(""), err: invalid("EOF while parsing a value at line 1 column 0"), exact: exactnessLax},
		{v: one, in: str("[1,\n x]"), err: invalid("expected value at line 2 column 2"), exact: exactnessLax},
		{v: two, in: str(`"[1, 2]"`), want: "[1, 2]", exact: exactnessLax},
		{v: two, in: bytes(`"5"`), want: "5", exact: exactnessStrict},
		{v: two, in: str(`5`), err: errJsonType(), exact: exactnessLax},
		{v: two, in: str(`"x"`), err: invalid("expected value at line 1 column 1"), exact: exactnessLax},
	} {
		st := validationState{exactness: exactnessExact, allowPartial: c.partial}
		got, verr := c.v.validate(ts, pythonInput(c.in), &st)
		name := c.v.getName() + " " + safeRepr(ts, c.in)
		if c.want != "" {
			if verr != nil || safeRepr(ts, got) != c.want {
				t.Errorf("%s: got %v, error %v, want %s", name, got, verr, c.want)
			}
		} else if verr == nil || len(verr.lines) != 1 || !reflect.DeepEqual(verr.lines[0].typ, c.err) {
			t.Errorf("%s: got error %+v, want %+v", name, verr, c.err)
		}
		if st.exactness != c.exact {
			t.Errorf("%s: exactness %d, want %d", name, st.exactness, c.exact)
		}
		if st.extra.inputType != inputPython {
			t.Errorf("%s: the state keeps the input type %d", name, st.extra.inputType)
		}
	}
}
