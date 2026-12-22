package pydantic_test

import (
	"runtime"
	"testing"
)

// TestDeepTrees goes down trees of validators and serializers that are deeper
// than any schema can be: the depth of each part is limited, but not that of a
// chain of them. The end of the stack would end the process.
func TestDeepTrees(t *testing.T) {
	if raceEnabled {
		t.Skip("a million validators take too much memory with the race detector")
	}
	it, out := open(t)
	defer it.Close()
	exec(t, it, out, `
import sys
from pydantic_core import SchemaSerializer, SchemaValidator, core_schema as cs
sys.setrecursionlimit(10**9)
ref, i = cs.definition_reference_schema, cs.int_schema()
class M:
    __slots__ = '__dict__', '__pydantic_fields_set__', '__pydantic_extra__', '__pydantic_private__'

def nest(s, n, wrap):
    for _ in range(n):
        s = wrap(s)
    return s

def error(f, *args):
    try:
        return f'returned {f(*args)!r:.100}'
    except Exception as e:
        return f'{type(e).__name__}: {e}'

def check(f, *args):
    e = error(f, *args)
    assert 'RecursionError' in e or 'Stack overflow' in e or 'recursion depth' in e, e[:300]
`)
	for name, src := range map[string]string{
		"prebuilt": `
inner = i
for _ in range(120):
    class C(M): pass
    schema = cs.model_schema(C, nest(inner, 4500, lambda s: cs.model_schema(M, s, root_model=True)), root_model=True)
    C.__pydantic_validator__, C.__pydantic_serializer__, C.__pydantic_complete__ = v, s, _ = SchemaValidator(schema), SchemaSerializer(schema), True
    inner = cs.model_schema(C, i, root_model=True)
check(v.validate_python, 5)
check(v.validate_json, '5')
`,
		"definitions": `
v = SchemaValidator(cs.definitions_schema(ref('a'), [{**nest(ref('a'), 9000, lambda s: cs.model_schema(M, s, root_model=True)), 'ref': 'a'}]))
check(v.validate_json, '5')
`,
		"names": `
defs = [{**nest(ref(f'd{k + 1}') if k < 1000 else i, 20, cs.list_schema), 'ref': f'd{k}'} for k in range(1001)]
v = SchemaValidator(cs.definitions_schema(ref('d0'), defs))
assert len(error(v.validate_python, 'x')) < 50_000
`,
	} {
		t.Run(name, func(t *testing.T) {
			exec(t, it, out, src+"\nv = s = inner = C = schema = defs = None")
			runtime.GC()
		})
	}
}
