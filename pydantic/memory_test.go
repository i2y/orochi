package pydantic_test

import (
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
)

// heapAfter returns the live heap in KiB.
func heapAfter() int {
	for range 3 {
		runtime.GC()
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int(m.HeapAlloc >> 10)
}

// TestInterpretersFreed checks that nothing of an interpreter that used the
// package stays when it is closed.
func TestInterpretersFreed(t *testing.T) {
	run := func(n int) {
		for range n {
			it, out := open(t)
			exec(t, it, out, "from workload import *\nw = Workload()\nw.check(1)\nw.check(5)")
			if err := it.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
	n := 10
	if os.Getenv("OROCHI_LONG") != "" {
		n = 200
	}
	run(3)
	before := heapAfter()
	run(n)
	after := heapAfter()
	t.Logf("%d KiB, after %d interpreters %d KiB", before, n, after)
	if after > before+200*n {
		t.Errorf("the heap grew from %d to %d KiB in %d interpreters", before, after, n)
	}
}

// TestMemoryKept checks that validations, serializations, schemas and errors
// leave nothing behind.
func TestMemoryKept(t *testing.T) {
	scale := 1
	if os.Getenv("OROCHI_LONG") != "" {
		scale = 100
	}
	it, out := open(t)
	defer it.Close()
	exec(t, it, out, `
import dataclasses, gc
from workload import *
i, s = cs.int_schema(), cs.str_schema()
class M(Base): pass
@dataclasses.dataclass
class D: a: int
fields = {'a': cs.model_field(i), 'b': cs.model_field(cs.with_default_schema(s, default='x'))}
ref = cs.definition_reference_schema('r')
cases = {
    'any': (cs.any_schema(), [1]), 'int': (i, 10**6), 'float': (cs.float_schema(), 1.5), 'str': (cs.str_schema(pattern='^a+$'), 'aaa'),
    'bytes': (cs.bytes_schema(), b'abc'), 'decimal': (cs.decimal_schema(), decimal.Decimal('1.5')), 'uuid': (cs.uuid_schema(), uuid.UUID(int=5)),
    'datetime': (cs.datetime_schema(), datetime.datetime(2020, 1, 1, tzinfo=datetime.timezone.utc)), 'timedelta': (cs.timedelta_schema(), datetime.timedelta(1)),
    'url': (cs.url_schema(), Url('http://a.b/c')), 'enum': (cs.enum_schema(Color, list(Color)), Color.red), 'literal': (cs.literal_schema(['a', 'b']), 'b'),
    'list': (cs.list_schema(i), [1, 2, 3]), 'tuple': (cs.tuple_variable_schema(i), (1, 2)), 'set': (cs.set_schema(i), {1, 2}), 'dict': (cs.dict_schema(s, i), {'a': 1}),
    'union': (cs.union_schema([i, s]), 'x'), 'tagged-union': (cs.tagged_union_schema({'a': cs.typed_dict_schema({'k': cs.typed_dict_field(s)})}, 'k'), {'k': 'a'}),
    'typed-dict': (cs.typed_dict_schema({'k': cs.typed_dict_field(s)}), {'k': 'a'}), 'model': (cs.model_schema(M, cs.model_fields_schema(fields)), {'a': 1}),
    'dataclass': (cs.dataclass_schema(D, cs.dataclass_args_schema('D', [cs.dataclass_field('a', i)]), ['a']), {'a': 1}),
    'function': (cs.no_info_wrap_validator_function(lambda v, h: h(v), i), 3), 'nullable': (cs.nullable_schema(i), None),
    'definitions': (cs.definitions_schema(ref, [cs.list_schema(ref, ref='r')]), [[], [[]]]), 'json': (cs.json_schema(i), '5'), 'generator': (cs.generator_schema(i), [1, 2]),
}
made = {k: (SchemaValidator(x), SchemaSerializer(x), v) for k, (x, v) in cases.items()}
for v, s_, x in made.values():
    json.loads(s_.to_json(v.validate_python(x)))

def use(name, n):
    v, ser, x = made[name]
    text = None if name in ('generator', 'json') else ser.to_json(v.validate_python(x)).decode()
    for _ in range(n):
        r = v.validate_python(x)
        ser.to_python(r); ser.to_json(r)
        if text: v.validate_json(text)
        v.isinstance_python(use)

def schemas(n):
    for k in range(n):
        class Own(Model): pass
        x = make_schema()
        x['schema']['cls'] = Own
        Own.__pydantic_validator__, Own.__pydantic_serializer__ = SchemaValidator(x), SchemaSerializer(x)
        if k % 100 == 0:
            Own.__pydantic_validator__.isinstance_python({})

kept = []
def errors(n):
    v = made['list'][0]
    for k in range(n):
        try:
            v.validate_python([k, 'x', f'y{k}'])
        except ValidationError as e:
            kept.append(e)
`)
	measure := func(name, src string, most int) {
		exec(t, it, out, src+"\ngc.collect()")
		before := heapAfter()
		start := time.Now()
		exec(t, it, out, src+"\ngc.collect()")
		after := heapAfter()
		t.Logf("%-12s %8d KiB, then %+6d KiB in %v", name, before, after-before, time.Since(start).Round(time.Millisecond))
		if after > before+most {
			t.Errorf("%s: the heap grew from %d to %d KiB", name, before, after)
		}
	}
	for _, name := range []string{"any", "int", "float", "str", "bytes", "decimal", "uuid", "datetime", "timedelta", "url", "enum", "literal", "list", "tuple",
		"set", "dict", "union", "tagged-union", "typed-dict", "model", "dataclass", "function", "nullable", "definitions", "json", "generator"} {
		measure(name, fmt.Sprintf("use(%q, %d)", name, 5000*scale), 100)
	}
	measure("schemas", fmt.Sprintf("schemas(%d)", 200*scale), 300)
	measure("errors", fmt.Sprintf("errors(%d)\nkept.clear()", 1000*scale), 300)
	exec(t, it, out, fmt.Sprintf("errors(%d)", 1000*scale))
	t.Logf("with %d errors kept: %d KiB", 1000*scale, heapAfter())
}
