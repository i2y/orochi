package pydantic

import (
	"path/filepath"
	"strconv"
	"testing"
)

// The tests of schemas, inputs and hosts that try to break the module. Where
// the original panics or runs out of stack there is no output to compare with,
// so the programs of these tests say themselves what they expect.

// runChecks runs src after a few names that the programs of these tests use,
// and fails when it raises or writes anything.
func runChecks(t *testing.T, src string) {
	t.Helper()
	folder, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	out, err := runPython("import sys\nsys.path[:0] = [" + strconv.Quote(folder) + ", " + strconv.Quote(filepath.Join(folder, "site")) + "]\n" + robustPrelude + src)
	if err != nil || out != "" {
		t.Errorf("%v\n%s", err, out)
	}
}

const robustPrelude = `
from pydantic_core import SchemaError, SchemaSerializer, SchemaValidator, ValidationError, to_json, to_jsonable_python

def raises(kind, function, *args, **kwargs):
    'The exception of type kind that the call raises.'
    try:
        r = function(*args, **kwargs)
    except BaseException as e:
        if type(e) is not kind:
            raise
        return e
    raise AssertionError(f'{function} returned {r!r:.200}')

def nest(n, wrap, inner):
    for _ in range(n):
        inner = wrap(inner)
    return inner
`

func TestDeepSchemas(t *testing.T) {
	runChecks(t, `
wraps = {
    'list': lambda s: {'type': 'list', 'items_schema': s},
    'dict': lambda s: {'type': 'dict', 'keys_schema': s},
    'tuple': lambda s: {'type': 'tuple', 'items_schema': [s]},
    'union': lambda s: {'type': 'union', 'choices': [s, {'type': 'none'}]},
    'nullable': lambda s: {'type': 'nullable', 'schema': s},
    'typed-dict': lambda s: {'type': 'typed-dict', 'fields': {'a': {'type': 'typed-dict-field', 'schema': s}}},
    'default': lambda s: {'type': 'default', 'schema': s, 'default': 1},
    'definitions': lambda s: {'type': 'definitions', 'schema': s, 'definitions': []},
}
loop = {'type': 'list'}
loop['items_schema'] = loop
for name, wrap in wraps.items():
    for schema in nest(10_000, wrap, {'type': 'any'}), wrap(loop):
        for make in SchemaValidator, SchemaSerializer:
            assert 'recursion depth' in str(raises(RecursionError, make, schema)), (name, make)
        # What failed leaves nothing behind.
        SchemaSerializer(wrap({'type': 'any'}))
`)
}
