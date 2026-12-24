package pydantic_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi"
)

// stopCallsSetup makes the objects of stopCalls. A function of a schema that
// is stop ends the Run in the middle of a call.
const stopCallsSetup = `
import collections, dataclasses
from pydantic_core import (ArgsKwargs, MultiHostUrl, PydanticCustomError, SchemaSerializer, SchemaValidator, Url, ValidationError,
    core_schema as cs, to_json, to_jsonable_python)
from pydantic_core import _pydantic_core
gather_schemas_for_cleaning = _pydantic_core._schema_gather.gather_schemas_for_cleaning

@dataclasses.dataclass
class D:
    a: int = 1
    b: int = 2
class M:
    __slots__ = '__dict__', '__pydantic_fields_set__', '__pydantic_extra__', '__pydantic_private__'
m = M()
object.__setattr__(m, '__dict__', {str(i): i for i in range(100)})
for name, value in ('fields_set', {'0'}), ('extra', None), ('private', None):
    object.__setattr__(m, f'__pydantic_{name}__', value)
i, s = cs.int_schema(), cs.str_schema()
halt = cs.no_info_plain_validator_function(stop)
def V(s): return SchemaValidator(s).validate_python
def J(s): return SchemaValidator(s).validate_json
def P(s): return SchemaSerializer(s).to_python
def T(s): return SchemaSerializer(s).to_json
fields = cs.model_fields_schema({'a': cs.model_field(i), 'b': cs.model_field(i, validation_alias=['b', 0]), 'c': cs.model_field(i, validation_alias=[['c'], ['d']])}, extras_schema=i, extra_behavior='allow')
def fields_of(first, **k): return cs.model_fields_schema({'a': cs.model_field(first), 'b': cs.model_field(i)}, **k)
arguments = cs.arguments_schema([cs.arguments_parameter('a', i), cs.arguments_parameter('b', i)])
data_class = cs.dataclass_args_schema('D', [cs.dataclass_field('a', i, kw_only=False), cs.dataclass_field('b', i, kw_only=False)])
serializers = cs.typed_dict_schema({str(k): cs.typed_dict_field(i) for k in range(100)})
loop = cs.definitions_schema(cs.definition_reference_schema('r'), [cs.nullable_schema(cs.list_schema(cs.definition_reference_schema('r')), ref='r')])
hosts = MultiHostUrl('http://a,b,c/')
url = Url('http://a/?' + 'a=b&' * 100)
errors = None
try: V(cs.list_schema(i))(['x'] * 100)
except ValidationError as e: errors = e
custom = PydanticCustomError('t', '{a} {b}', {'a': 1, 'b': 2})
wrong_items = [{'type': 'int_type', 'input': 1}] * 100
warned = SchemaSerializer(cs.list_schema(i)).to_python
`

// stopCalls are functions and their arguments. Each call visits some items or
// some schemas. A loop over the fields of a validator does not look, as it is
// no longer than the schema.
var stopCalls = []struct{ name, src string }{
	{"build a validator", "SchemaValidator, cs.list_schema(i)"},
	{"build fields", "SchemaValidator, fields"},
	{"build a typed dict", "SchemaValidator, serializers"},
	{"build arguments", "SchemaValidator, arguments"},
	{"build definitions", "SchemaValidator, loop"},
	{"build a serializer", "SchemaSerializer, cs.list_schema(i)"},
	{"build a serializer of fields", "SchemaSerializer, serializers"},
	{"gather", "gather_schemas_for_cleaning, loop, {'r': loop['definitions'][0]}"},
	{"gather steps", "gather_schemas_for_cleaning, cs.union_schema([i, s]), {}"},
	{"list", "V(cs.list_schema(i)), [1, 2]"},
	{"tuple", "V(cs.tuple_schema([i, i])), (1, 2)"},
	{"tuple of any length", "V(cs.tuple_variable_schema(i)), (1, 2)"},
	{"set", "V(cs.set_schema(i)), {1, 2}"},
	{"frozenset", "V(cs.frozenset_schema(i)), frozenset({1, 2})"},
	{"deque", "V({'type': 'deque', 'items_schema': i}), collections.deque([1, 2])"},
	{"dict", "V(cs.dict_schema(s, i)), {'a': 1, 'b': 2}"},
	{"model fields", "V(fields), {'a': 1, 'b': [2], 'c': 3, 'z': 4}"},
	{"dataclass arguments", "V(data_class), ArgsKwargs((1, 2, 3, 4))"},
	{"arguments", "V(arguments), ArgsKwargs((1, 2, 3, 4))"},
	{"json fields", "J(fields), '{\"a\": 1, \"b\": [2], \"c\": 3, \"z\": 4}'"},
	{"json list", "J(cs.list_schema()), '[1, 2]'"},
	{"stop in the first extra", "V(cs.model_fields_schema({}, extras_schema=halt, extra_behavior='allow')), {'a': 1, 'b': 2}"},
	{"stop in the first extra of json", "J(cs.model_fields_schema({}, extras_schema=halt, extra_behavior='allow')), '{\"a\": 1, \"b\": 2}'"},
	{"stop before the extras of json", "J(fields_of(halt, extra_behavior='forbid')), '{\"a\": 1, \"c\": 2, \"d\": 2}'"},
	{"stop in the first item", "V(cs.list_schema(halt)), [1, 2, 3]"},
	{"stop in the first item of json", "J(cs.list_schema(halt)), '[1, 2, 3]'"},
	{"stop in the first key", "V(cs.dict_schema(halt, i)), {'a': 1, 'b': 2}"},
	{"stop before an error", "V(cs.tuple_schema([halt, i])), (1, 'x')"},
	{"stop in a function and any value", "J(cs.typed_dict_schema({'a': cs.typed_dict_field(halt), 'b': cs.typed_dict_field(cs.any_schema())})), '{\"a\": 1, \"b\": [1, {\"a\": [2]}]}'"},
	{"pattern", "V(cs.str_schema(pattern='(a|aa)*b$')), 'a' * 2_000_000"},
	{"multi host url", "V(cs.multi_host_url_schema()), 'http://a,b,c/'"},
	{"query of a url", "url.query_params"},
	{"hosts of a url", "hosts.hosts"},
	{"str of errors", "str, errors"},
	{"errors()", "errors.errors"},
	{"errors as json", "errors.json"},
	{"errors from python", "ValidationError.from_exception_data, 'x', wrong_items"},
	{"message of a custom error", "str, custom"},
	{"to_python", "to_jsonable_python, [1, 2]"},
	{"to_python of dicts", "to_jsonable_python, {'a': {'b': 1}}"},
	{"to_json", "to_json, [1, [2]]"},
	{"to_json of dicts", "to_json, {'a': {'b': 1}}"},
	{"to_json of keys", "to_json, {((1, 2), 3): 1}"},
	{"serialize a list", "P(cs.list_schema(i)), [1, 2]"},
	{"serialize a list as json", "T(cs.list_schema(i)), [1, 2]"},
	{"serialize a dict", "P(cs.dict_schema(s, i)), {'a': 1}"},
	{"serialize a dict as json", "T(cs.dict_schema(s, i)), {'a': 1}"},
	{"serialize fields", "P(serializers), {str(k): k for k in range(100)}"},
	{"serialize fields as json", "T(serializers), {str(k): k for k in range(100)}"},
	{"serialize a union as json", "T(cs.union_schema([i, s])), 1.5"},
	{"serialize a union from the left", "P(cs.union_schema([i, s], mode='left_to_right')), 1.5"},
	{"serialize definitions", "P(loop), [[None]]"},
	{"serialize definitions as json", "T(loop), [[None]]"},
	{"serialize a filter", "lambda: SchemaSerializer(cs.list_schema(cs.dict_schema())).to_python([{'a': 1}], include={'__all__': {'a': {'b'}}, 0: {'a': {'c'}}})"},
	{"warnings", "warned, ['x'] * 100"},
}

// TestStopBeforeCall ends the context of the Run and then calls a function
// from Go: no check of the interpreter comes before the loops of the function,
// which have to look themselves.
func TestStopBeforeCall(t *testing.T) {
	cancel := func() {}
	ends := false
	var failure error
	halt := func(th *orochi.Thread) {
		if !ends {
			return
		}
		cancel()
		// The thread learns of it from another goroutine: then every call fails.
		for end := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Microsecond) {
			if _, err := th.Eval("len(())"); err != nil {
				return
			}
			if time.Now().After(end) {
				t.Error("the thread does not learn of the end")
				return
			}
		}
	}
	call := func(th *orochi.Thread, args orochi.Args) (orochi.Object, error) {
		var rest []orochi.Object
		for i := 1; i < args.Len(); i++ {
			rest = append(rest, args.Arg(i))
		}
		r, err := th.Call(args.Arg(0), rest...)
		failure = err
		return r, err
	}
	it, out := open(t, orochi.NewModule("stopping", orochi.Members{
		"called": orochi.Func("called", call),
		"stopped": orochi.Func("stopped", func(th *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			halt(th)
			return call(th, args)
		}),
		"stop": orochi.Func("stop", func(th *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			halt(th)
			return args.Arg(0), nil
		}),
	}))
	defer it.Close()
	exec(t, it, out, "from stopping import called, stop, stopped\n"+stopCallsSetup)
	if t.Failed() {
		return
	}
	for _, c := range stopCalls {
		t.Run(c.name, func(t *testing.T) {
			name := "stopped"
			if strings.HasPrefix(c.name, "stop ") {
				name = "called" // a function of the schema ends the Run
			}
			out.Reset()
			failure = nil
			ctx, end := context.WithCancel(context.Background())
			cancel, ends = end, true
			err := it.Exec(ctx, name+"("+c.src+")")
			end()
			ends = false
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Exec returned %v\n%s", err, out)
			}
			if failure == nil {
				t.Error("the call ended as if the Run had not")
			}
			exec(t, it, out, "assert V(cs.list_schema(i))([1, 2]) == [1, 2] and T(cs.list_schema(i))([1, 2]) == b'[1,2]' and V(fields)({'a': 1, 'b': [2], 'c': 3})[0] == {'a': 1, 'b': 2, 'c': 3}")
		})
	}
}
