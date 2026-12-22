package pydantic

import (
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// benchTenFields has a validator for a model with ten fields, and functions
// that call it n times.
const benchTenFields = `
import json, sys
sys.modules['pydantic'] = None
from pydantic_core import SchemaValidator, core_schema as cs

class Model:
    __slots__ = '__dict__', '__pydantic_fields_set__', '__pydantic_extra__', '__pydantic_private__'

f = cs.model_field
v = SchemaValidator(cs.model_schema(Model, cs.model_fields_schema({
    'id': f(cs.int_schema()),
    'name': f(cs.str_schema()),
    'email': f(cs.str_schema(max_length=100)),
    'age': f(cs.int_schema(ge=0, le=150)),
    'score': f(cs.float_schema()),
    'active': f(cs.bool_schema()),
    'city': f(cs.str_schema()),
    'zip': f(cs.str_schema(min_length=2)),
    'tags': f(cs.list_schema(cs.str_schema())),
    'note': f(cs.with_default_schema(cs.nullable_schema(cs.str_schema()), default=None)),
})))
data = {'id': 123, 'name': 'Some Name', 'email': 'name@example.com', 'age': 42, 'score': 1.5, 'active': True,
        'city': 'Tokyo', 'zip': '100-0001', 'tags': ['a', 'b', 'c'], 'note': None}
text = json.dumps(data)

def validate_python(n, f=v.validate_python, x=data):
    for _ in range(n):
        f(x)

def validate_json(n, f=v.validate_json, x=text):
    for _ in range(n):
        f(x)

def errors(n, f=v.isinstance_python, x=dict(data, id='x', age=200)):
    for _ in range(n):
        f(x)
`

// benchPython runs src in a new interpreter and measures its functions, which
// take the number of rounds.
func benchPython(b *testing.B, src string, functions ...string) {
	folder, err := filepath.Abs("testdata")
	if err != nil {
		b.Fatal(err)
	}
	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
	config.Environ = []string{}
	config.Stdin = strings.NewReader("")
	config.Stdout = io.Discard
	config.WriteBytecode = 0
	config.EmbeddedStdlib = stdlib.FS
	config.EmbeddedStdlibCacheDir = bytecodeCache
	ts, status := vm.Py_InitializeFromConfig(&config)
	if vm.PyStatus_Exception(status) {
		b.Fatal(status.Func, status.ErrMsg)
	}
	defer vm.Py_FinalizeEx(ts)
	path := "import sys; sys.path[:0] = [" + strconv.Quote(folder) + ", " + strconv.Quote(filepath.Join(folder, "site")) + "]\n"
	if vm.PyRun_SimpleStringFlags(ts, []byte(path+src), nil) != 0 {
		b.Fatal("the program raised")
	}
	globals := vm.PyModule_GetDict(ts, vm.PyImport_AddModule(ts, "__main__"))
	for _, name := range functions {
		f := vm.PyDict_GetItemString(ts, globals, name)
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			if vm.PyObject_CallOneArg(ts, f, vm.PyLong_FromLong(int64(b.N))).IsNULL() {
				vm.PyErr_Print(ts)
				b.Fatal("the function raised")
			}
		})
	}
}

func BenchmarkTenFields(b *testing.B) {
	benchPython(b, benchTenFields, "validate_python", "validate_json", "errors")
}
