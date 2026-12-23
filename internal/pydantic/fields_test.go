package pydantic

import "testing"

// runFieldPrograms runs a program for the validators with fields once all
// schema types that it uses are translated.
func runFieldPrograms(t *testing.T, program string, types ...string) {
	for _, typ := range types {
		if validatorBuilders[typ] == nil {
			t.Skipf("the schema type %s is not translated yet", typ)
		}
	}
	runPrograms(t, program)
}

func TestAliases(t *testing.T) { runFieldPrograms(t, "fields_aliases", "int") }

func TestTypedDict(t *testing.T) {
	runFieldPrograms(t, "fields_typed_dict", "int", "str", "function-plain", "union")
}

func TestDataclass(t *testing.T) {
	runFieldPrograms(t, "fields_dataclass", "int", "str", "function-plain", "function-wrap", "union")
}

func TestNamedTuple(t *testing.T) {
	runFieldPrograms(t, "fields_named_tuple", "int", "str", "function-plain", "union")
}

func TestAttributes(t *testing.T) { runFieldPrograms(t, "fields_attributes", "model-fields") }

func TestHostileFields(t *testing.T) {
	runFieldPrograms(t, "fields_hostile", "int", "function-plain", "nullable", "definitions", "dataclass")
}

// TestFieldsOfChangingDict has a validator of an extra item that changes the
// dict in work. The original panics there, so there is no output of it to
// compare with.
func TestFieldsOfChangingDict(t *testing.T) {
	if out, err := runPython(typingExtensions + `
from collections import UserDict
from pydantic_core import SchemaValidator, core_schema as cs

def grow(v):
    given[f'more{len(given)}'] = v
    return v

grows = cs.no_info_plain_validator_function(grow)
extra = {'extra_behavior': 'allow', 'extras_schema': grows}
schemas = [
    {**cs.typed_dict_schema({'a': cs.typed_dict_field(cs.any_schema())}), **extra},
    {**cs.dataclass_args_schema('A', [cs.dataclass_field('a', cs.any_schema())]), **extra},
]
for schema in schemas:
    v = SchemaValidator(schema)
    given = {'a': 1, 'b': 2, 'c': 3}
    try:
        print(v.validate_python(given))
    except RuntimeError as e:
        assert str(e) == 'dictionary changed size during iteration', e
    else:
        raise AssertionError('no error')
    if schema['type'] == 'typed-dict':
        # The items of a mapping are in a list of their own.
        given = UserDict(a=1, b=2, c=3)
        r = v.validate_python(given)
        assert r == {'a': 1, 'b': 2, 'c': 3}, r
        assert len(given) == 5, given
    # The validator still works.
    given = {}
    v.validate_python({'a': 1, 'b': 2})
`); err != nil {
		t.Error(err, out)
	}
}
