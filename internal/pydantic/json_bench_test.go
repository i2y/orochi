package pydantic

import (
	"path/filepath"
	"strconv"
	"testing"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// benchmarkShapes makes a dict of names, each with the method validate_json of
// a schema and a text: the shapes that a web service sees.
const benchmarkShapes = `
import sys
sys.path.insert(0, SITE)
import json
from pydantic_core import SchemaValidator, core_schema as cs

f = cs.typed_dict_field
flat = cs.typed_dict_schema({k: f(s) for k, s in {'id': cs.int_schema(), 'a': cs.str_schema(), 'b': cs.str_schema(), 'c': cs.int_schema(),
    'd': cs.float_schema(), 'e': cs.bool_schema(), 'f': cs.str_schema(), 'g': cs.int_schema()}.items()})
row = lambda i: {'id': i, 'a': f'name {i}', 'b': 'constant', 'c': i * 7, 'd': i / 8, 'e': True, 'f': f'x{i}', 'g': 5}
inner = cs.typed_dict_schema({'x': f(cs.int_schema()), 'y': f(cs.int_schema())})
mid = cs.typed_dict_schema({'p': f(inner), 'q': f(inner), 'label': f(cs.str_schema())})
nested = cs.typed_dict_schema({'m1': f(mid), 'm2': f(mid), 'items': f(cs.list_schema(mid))})
m = lambda i: {'p': {'x': i, 'y': 2}, 'q': {'x': 3, 'y': i}, 'label': f'label {i}'}
SHAPES = {name: (SchemaValidator(schema).validate_json, json.dumps(value, ensure_ascii=False).encode()) for name, schema, value in [
    ('flat1', flat, row(3)),
    ('flat100', cs.list_schema(flat), [row(i) for i in range(100)]),
    ('int1', cs.int_schema(), 1),
    ('dict10', cs.dict_schema(cs.str_schema(), cs.int_schema()), {f'key_{i}': i for i in range(10)}),
    ('dict1000', cs.dict_schema(cs.str_schema(), cs.int_schema()), {f'key_{i}': i for i in range(1000)}),
    ('ints', cs.list_schema(cs.int_schema()), list(range(1000, 2000))),
    ('floats', cs.list_schema(cs.float_schema()), [i * 0.37 for i in range(1000)]),
    ('strs', cs.list_schema(cs.str_schema()), [f'some text {i}' for i in range(1000)]),
    ('nested', nested, {'m1': m(1), 'm2': m(2), 'items': [m(i) for i in range(50)]}),
    ('escapes', cs.list_schema(cs.str_schema()), [f'line "one"\n\tline two \\ end {i}' for i in range(200)]),
    ('nonascii', cs.list_schema(cs.str_schema()), [f'日本語のテキスト é {i}' for i in range(200)]),
    ('nonascii_long', cs.dict_schema(cs.str_schema(), cs.str_schema()), {'本文': '吾輩は猫である。名前はまだ無い。' * 100, 'title': 'é' * 200}),
]}
`

func BenchmarkValidateJSON(b *testing.B) {
	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
	config.WriteBytecode = 0
	config.EmbeddedStdlib = stdlib.FS
	config.EmbeddedStdlibCacheDir = bytecodeCache
	ts, status := vm.Py_InitializeFromConfig(&config)
	if vm.PyStatus_Exception(status) {
		b.Fatal(status.ErrMsg)
	}
	defer vm.Py_FinalizeEx(ts)
	site, err := filepath.Abs("testdata/site")
	if err != nil {
		b.Fatal(err)
	}
	if vm.PyRun_SimpleStringFlags(ts, []byte("SITE = "+strconv.Quote(site)+benchmarkShapes), nil) != 0 {
		b.Fatal("the program raised")
	}
	shapes := vm.PyObject_GetAttr(ts, vm.PyImport_AddModule(ts, "__main__"), vm.PyUnicode_FromString("SHAPES"))
	var name, shape Value
	for pos := 0; vm.PyDict_Next(shapes, &pos, &name, &shape); {
		pair := vm.ObjectOf[vm.TupleObject](shape).ObItem
		b.Run(vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](name)), func(b *testing.B) {
			b.SetBytes(int64(vm.PyBytes_Size(ts, pair[1])))
			b.ReportAllocs()
			for b.Loop() {
				if vm.PyObject_CallOneArg(ts, pair[0], pair[1]).IsNULL() {
					b.Fatal(takeErrorText(ts))
				}
			}
		})
	}
}
