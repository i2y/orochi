package pydantic_test

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/vm"
	_ "github.com/i2y/orochi/pydantic"
)

func newInterpreter(t *testing.T, opts orochi.Options) *orochi.Interpreter {
	t.Helper()
	for _, dir := range []string{"../third_party/cpython-src/Lib", "../internal/pydantic/testdata/site"} {
		dir, err := filepath.Abs(dir)
		if err != nil {
			t.Fatal(err)
		}
		opts.Path = append(opts.Path, dir)
	}
	it, err := orochi.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

// doublingSetup makes objects that a computer needs years to walk through: each
// container has the next one twice, for 60 levels.
const doublingSetup = `
import collections, dataclasses
from pydantic_core import SchemaSerializer, SchemaValidator, ValidationError, to_json, to_jsonable_python, core_schema as cs
from pydantic_core import ArgsKwargs
import pydantic_core

@dataclasses.dataclass
class D:
    a: object
    b: object
class Model:
    pass
def model(a, b):
    m = Model()
    m.__dict__ = {'a': a, 'b': b}
    m.__pydantic_fields_set__, m.__pydantic_extra__, m.__pydantic_private__ = {'a'}, None, None
    return m
Model.__pydantic_complete__ = True

def double(make, inner=1, n=60):
    for _ in range(n):
        inner = make(inner)
    return inner
lists = double(lambda x: [x, x], [])
bad = double(lambda x: [x, x], ['x'])
tuples = double(lambda x: (x, x), ())
dicts = double(lambda x: {'a': x, 'b': x}, {})
odicts = double(lambda x: collections.OrderedDict(a=x, b=x), {})
deques = double(lambda x: collections.deque([x, x]))
datas = double(lambda x: D(x, x))
filters = double(lambda x: {'__all__': x, 0: x, 1: x}, {5: True})

def shared(make, n=60):
    return SchemaValidator, double(make, cs.int_schema(), n)
def tree(schema):
    return cs.definitions_schema(cs.definition_reference_schema('t'), [{**schema, 'ref': 't'}])
t = cs.definition_reference_schema('t')
def refs(kind):
    'Definitions of which each refers to the next one twice.'
    make = {'union': lambda r: cs.union_schema([r, r]), 'left': lambda r: cs.union_schema([r, r], mode='left_to_right'), 'chain': lambda r: cs.chain_schema([r, r]),
        'tuple': lambda r: cs.tuple_schema([r, r])}[kind]
    all = [{**make(cs.definition_reference_schema(f't{i + 1}')), 'ref': f't{i}'} for i in range(60)]
    return cs.definitions_schema(cs.definition_reference_schema('t0'), all + [cs.int_schema(ref='t60')])
def fields(kind):
    if kind == 'typed-dict':
        return cs.typed_dict_schema({n: cs.typed_dict_field(t, required=False) for n in 'ab'})
    return cs.dataclass_schema(D, cs.dataclass_args_schema('D', [cs.dataclass_field(n, cs.union_schema([t, cs.int_schema()])) for n in 'ab']), ['a', 'b'])
def error(x):
    return ValidationError.from_exception_data('T', [{'type': 'int_type', 'input': x}])
any = cs.any_schema()
def model_tree():
    return tree(cs.model_schema(Model, cs.model_fields_schema({n: cs.model_field(cs.nullable_schema(t)) for n in 'ab'})))
Model.__pydantic_serializer__ = SchemaSerializer(model_tree())
models = double(lambda x: model(x, x), None)
`

// TestBoundsDoubling checks that the end of the context stops every operation on
// such objects.
func TestBoundsDoubling(t *testing.T) {
	it := newInterpreter(t, orochi.Options{CancelGrace: 10 * time.Second})
	defer it.Close()
	if err := it.Exec(context.Background(), doublingSetup); err != nil {
		t.Fatal(err)
	}
	for _, src := range strings.Split(strings.TrimSpace(`
SchemaValidator(tree(cs.list_schema(t))).validate_python(lists)
SchemaValidator(tree(cs.list_schema(cs.union_schema([t, cs.int_schema()])))).validate_python(bad)
SchemaValidator(tree(cs.set_schema(t))).validate_python(lists)
SchemaValidator(tree(cs.tuple_variable_schema(t))).validate_python(tuples)
SchemaValidator(tree(cs.dict_schema(values_schema=t))).validate_python(dicts)
SchemaValidator(tree(cs.dict_schema(values_schema=t))).validate_python(odicts)
SchemaValidator(tree(fields('typed-dict'))).validate_python(dicts)
SchemaValidator(tree(fields('dataclass'))).validate_python(dicts)
SchemaValidator(tree(cs.list_schema(cs.nullable_schema(t)))).isinstance_python(lists)
SchemaValidator(refs('union')).validate_python('x')
SchemaValidator(refs('union')).validate_json('"x"')
SchemaValidator(refs('left')).validate_python('x')
SchemaValidator(refs('left')).validate_strings('x')
SchemaValidator(refs('chain')).validate_python(1)
SchemaValidator(cs.literal_schema([1, 'a'])).validate_python(tuples)
SchemaValidator(cs.str_schema()).validate_python(lists)
SchemaValidator(double(lambda s: cs.union_schema([s, s]), cs.int_schema()))
SchemaValidator(double(lambda s: cs.chain_schema([s, s]), cs.int_schema()))
SchemaValidator(double(lambda s: cs.tuple_schema([s, s]), cs.int_schema()))
SchemaValidator(double(lambda s: cs.dict_schema(s, s), cs.int_schema()))
SchemaValidator(double(lambda s: cs.lax_or_strict_schema(s, s), cs.int_schema()))
SchemaValidator(double(lambda s: cs.tagged_union_schema({'a': s, 'b': s}, 'x'), cs.int_schema()))
SchemaValidator(double(lambda s: cs.typed_dict_schema({'a': cs.typed_dict_field(s), 'b': cs.typed_dict_field(s)}), cs.int_schema()))
SchemaSerializer(double(lambda s: cs.union_schema([s, s]), cs.int_schema()))
SchemaSerializer(double(lambda s: cs.tuple_schema([s, s]), cs.int_schema()))
SchemaSerializer(double(lambda s: cs.dict_schema(s, s), cs.int_schema()))
SchemaSerializer(double(lambda s: cs.typed_dict_schema({'a': cs.typed_dict_field(s), 'b': cs.typed_dict_field(s)}), cs.int_schema()))
to_json(lists)
to_json(tuples)
to_json(dicts)
to_json(odicts)
to_json(deques)
to_json(datas)
to_json({tuples: 1})
to_json([1], fallback=None) + to_json(lists, indent=2)
to_jsonable_python(lists)
to_jsonable_python(dicts)
to_jsonable_python(datas)
to_jsonable_python({tuples: 1})
to_json(double(lambda x: iter([x, x]), 1, 1)) + to_json(lists)
SchemaSerializer(any).to_python(lists)
SchemaSerializer(any).to_python(dicts, exclude_none=True)
SchemaSerializer(any).to_python(datas)
SchemaSerializer(any).to_python(lists, include=filters)
SchemaSerializer(any).to_python(lists, exclude=filters)
SchemaSerializer(any).to_json(models)
SchemaSerializer(any).to_python(models)
SchemaSerializer(model_tree()).to_json(models)
SchemaSerializer(model_tree()).to_python(models)
to_jsonable_python(models)
SchemaSerializer(tree(cs.list_schema(t))).to_python(lists)
SchemaSerializer(tree(cs.list_schema(t))).to_json(lists)
SchemaSerializer(tree(cs.dict_schema(any, t))).to_python(dicts)
SchemaSerializer(tree(cs.dict_schema(any, t))).to_json(dicts)
SchemaSerializer(tree(fields('typed-dict'))).to_python(dicts)
SchemaSerializer(tree(fields('typed-dict'))).to_json(dicts)
SchemaSerializer(tree(fields('dataclass'))).to_python(datas)
SchemaSerializer(tree(fields('dataclass'))).to_json(datas)
SchemaSerializer(refs('union')).to_python('x')
SchemaSerializer(refs('union')).to_json('x')
SchemaSerializer(cs.list_schema(cs.int_schema())).to_json([1, lists])
SchemaSerializer(cs.int_schema()).to_python(lists)
str(error(lists))
error(lists).json()
error(dicts).json()
error(datas).json()
repr(ArgsKwargs(tuples))
ArgsKwargs((lists,)) == ArgsKwargs((double(lambda x: [x, x], []),))
pydantic_core.PydanticCustomError('x', '{a}', {'a': lists}).message()
str(pydantic_core.PydanticCustomError('x', 'y {a}', {'a': 1, 'b': dicts}))
ValidationError.from_exception_data('T', [{'type': pydantic_core.PydanticCustomError('x', 'y', {'a': lists}), 'input': 1}]).json()
`), "\n") {
		name, _, _ := strings.Cut(src, "\n")
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
			defer cancel()
			watchdog := time.AfterFunc(time.Minute, func() { panic("the Run did not end with its context: " + src) })
			defer watchdog.Stop()
			if err := it.Exec(ctx, src); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%s: Exec returned %v", src, err)
			}
		})
	}
}

// TestBoundsEndless checks that a step budget and the end of the context stop
// the operations on iterators that never end.
func TestBoundsEndless(t *testing.T) {
	const setup = `
import collections, itertools
from pydantic_core import SchemaSerializer, SchemaValidator, to_json, to_jsonable_python, core_schema as cs
class Items(collections.abc.Mapping):
    def items(self): return zip(itertools.repeat(1), itertools.repeat(2))
    def keys(self): return itertools.repeat(1)
    __iter__ = __len__ = __getitem__ = None
class Again:
    def __init__(self): self.n = 0
    def __iter__(self): return self
    def __next__(self): self.n += 1; return self.n % 7
any = cs.any_schema()
def generator():
    return cs.generator_schema(cs.bool_schema())
`
	for _, src := range strings.Split(strings.TrimSpace(`
SchemaValidator(cs.set_schema()).validate_python(itertools.repeat(True))
SchemaValidator(cs.set_schema(cs.int_schema())).validate_python(Again())
SchemaValidator(cs.frozenset_schema(cs.int_schema())).validate_python(itertools.cycle([1, 'x']), allow_partial=True)
SchemaValidator(cs.set_schema(cs.int_schema())).validate_python(map(int, itertools.repeat(True)))
SchemaValidator(cs.dict_schema()).validate_python(Items())
SchemaValidator(cs.typed_dict_schema({}, extra_behavior='ignore')).validate_python(Items(), allow_partial=True)
SchemaValidator(cs.list_schema(cs.with_default_schema(cs.int_schema(), default=1, on_error='omit'))).validate_python(itertools.repeat('x'))
collections.deque(SchemaValidator(generator()).validate_python(itertools.repeat(True)), 0)
collections.deque(SchemaSerializer(any).to_python(itertools.repeat(1)), 0)
collections.deque(SchemaSerializer(cs.generator_schema(cs.int_schema())).to_python(itertools.repeat(1)), 0)
SchemaSerializer(any).to_python(itertools.repeat(1), mode='json', exclude={0: True})
`), "\n") {
		t.Run(src, func(t *testing.T) {
			run := func(name string, want error, opts orochi.Options, limit time.Duration) {
				it := newInterpreter(t, opts)
				defer it.Close()
				if err := it.Exec(context.Background(), setup); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(context.Background(), limit)
				defer cancel()
				watchdog := time.AfterFunc(time.Minute, func() { panic(name + " did not stop the Run: " + src) })
				defer watchdog.Stop()
				if err := it.Exec(ctx, src); !errors.Is(err, want) {
					t.Errorf("%s: Exec returned %v", name, err)
				}
			}
			run("the context", context.DeadlineExceeded, orochi.Options{}, 5*time.Millisecond)
			run("the step budget", orochi.ErrMaxSteps, orochi.Options{MaxSteps: 200_000}, 50*time.Second)
		})
	}
}

// TestBoundsMemory checks that the memory limit stops the operations that take
// memory without end, also when they drop the exceptions of the Python code
// that they call, and those whose text is much longer than what they get.
func TestBoundsMemory(t *testing.T) {
	it := newInterpreter(t, orochi.Options{})
	defer it.Close()
	const setup = doublingSetup + `
import itertools
big = 'a' * 10_000_000
custom = pydantic_core.PydanticCustomError
def raises(f):
    try:
        r = f()
    except MemoryError:
        return
    except Exception as e:
        assert 'MemoryError' in str(e), str(e)[:200]
        return
    raise AssertionError(f'{r!r:.200}')
`
	if err := it.Exec(context.Background(), setup); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	defer orochi.SetMemoryLimit(orochi.SetMemoryLimit(vm.PyMem_GetMemoryInUse() + 100<<20))
	for _, src := range strings.Split(strings.TrimSpace(`
SchemaValidator(tree(cs.list_schema(cs.union_schema([t, cs.int_schema()])))).validate_python(bad)
SchemaValidator(tree(fields('dataclass'))).validate_python(dicts)
SchemaValidator(cs.list_schema()).validate_python(itertools.repeat('x'))
SchemaValidator(double(lambda s: cs.union_schema([s, s]), cs.int_schema()))
SchemaSerializer(double(lambda s: cs.union_schema([s, s]), cs.int_schema()))
SchemaSerializer(refs('union')).to_python('x')
to_json([big] * 100)
to_json({'a': {big: 1, 'b': [big] * 100}})
to_jsonable_python(lists)
custom('x', '{a}' * 1000, {'a': big}).message()
custom('x', '{0}', {str(i): '{%d}{%d}' % (i + 1, i + 1) for i in range(60)}).message()
str(ValidationError.from_exception_data('T', [{'type': 'int_type', 'loc': (big,), 'input': 1}] * 100))
ValidationError.from_exception_data('T', [{'type': 'int_type', 'loc': (big,), 'input': 1}] * 100).json()
`), "\n") {
		t.Run(src, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if err := it.Exec(ctx, "raises(lambda: "+src+")"); err != nil {
				t.Error(err)
			}
		})
	}
}
