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
