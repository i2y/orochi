package pydantic

import (
	"path/filepath"
	"strconv"
	"testing"
)

// typingExtensions lets a program find typing_extensions, which
// pydantic_core imports.
var typingExtensions = func() string {
	folder, _ := filepath.Abs("testdata/site")
	return "import sys\nsys.path.insert(0, " + strconv.Quote(folder) + ")\n"
}()

// TestUnionWithoutPanic runs what ends the process of the original, or panics
// in it.
func TestUnionWithoutPanic(t *testing.T) {
	got, err := runPython(typingExtensions + `
from pydantic_core import SchemaValidator, PydanticUndefined, ValidationError, core_schema as cs

i, ref = cs.bool_schema(), cs.definition_reference_schema


def say(f, *args):
    try:
        print(f(*args))
    except BaseException as e:
        print(type(e).__name__, str(e)[:90].replace('\n', ' '))


loop = SchemaValidator(cs.definitions_schema(ref('a'), [cs.union_schema([i, ref('a')], ref='a')]))
for f, x in (loop.validate_json, '"x"'), (loop.validate_strings, 'x'), (loop.validate_python, 'x'):
    say(f, x)
    say(f, x)
say(loop.get_default_value)
say(SchemaValidator(cs.with_default_schema(i)).validate_python, PydanticUndefined)
say(SchemaValidator, {'type': 'default', 'schema': i, 'on_error': 'x'})
say(SchemaValidator, {'type': 'custom-error', 'schema': i})

choices = [i, cs.none_schema()]


class Grows:
    def __hash__(self):
        if len(choices) < 5:
            choices.append(cs.any_schema())
        return 1


choices[0] = cs.with_default_schema(i, default=Grows())
print(SchemaValidator(cs.union_schema(choices)).title)
tags = {'a': i}


class Adds:
    def __hash__(self):
        tags['b'] = i
        return 1


tags['a'] = cs.with_default_schema(i, default=Adds())
print(SchemaValidator(cs.tagged_union_schema(tags, 'k')).title)


class Empties:
    def __hash__(self):
        steps.clear()
        return 1


steps = [cs.with_default_schema(i, default=Empties()), i, i]
print(SchemaValidator(cs.chain_schema(steps)).title)
deep = i
for _ in range(100000):
    deep = {'type': 'union', 'choices': [deep, i]}
say(SchemaValidator, deep)
`)
	if err != nil {
		t.Error(err)
	}
	compareLines(t, `RecursionError maximum recursion depth exceeded while validating
RecursionError maximum recursion depth exceeded while validating
RecursionError maximum recursion depth exceeded while validating
RecursionError maximum recursion depth exceeded while validating
ValidationError 2 validation errors for union[bool,...] bool   Input should be a valid boolean, unable to 
ValidationError 2 validation errors for union[bool,...] bool   Input should be a valid boolean, unable to 
None
SystemError PydanticUndefined as the input of a `+"`default`"+` validator without a default
SchemaError Error building "default" validator:   SchemaError: Invalid on_error: `+"`x`, expected `raise`"+`
SchemaError Error building "custom-error" validator:   KeyError: 'custom_error_type'
union[default[bool],none,any]
tagged-union[default[bool]]
default[bool]
RecursionError maximum recursion depth exceeded while building a validator
`, got)
}

// TestUnionPrograms runs the programs for unions, tagged unions, defaults and
// the validators that choose between others.
func TestUnionPrograms(t *testing.T) { runPrograms(t, "union_modes") }
