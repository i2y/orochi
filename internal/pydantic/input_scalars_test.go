package pydantic

import "testing"

// needSchemaTypes skips a test as long as a schema type of its programs is not
// translated.
func needSchemaTypes(t *testing.T, types ...string) {
	for _, typ := range types {
		if validatorBuilders[typ] == nil {
			t.Skipf("the schema type %s is not translated yet", typ)
		}
	}
}

func TestInputScalars(t *testing.T) {
	needSchemaTypes(t, "bool", "int", "float", "str")
	runPrograms(t, "input_scalars")
}

func TestInputUnion(t *testing.T) {
	needSchemaTypes(t, "bool", "int", "float", "str", "union")
	runPrograms(t, "input_union")
}

func TestInputKeys(t *testing.T) { runPrograms(t, "input_keys") }
