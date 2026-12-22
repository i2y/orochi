// Translates src/input/input_abstract.rs: the input of a validator.

package pydantic

import "github.com/i2y/orochi/internal/pydantic/jiter"

// inputKind is InputType, and says which of the crate's three implementations
// of the trait Input an input is.
type inputKind uint8

const (
	inputPython  inputKind = iota // a Python object (input_python.rs)
	inputJSON                     // a JSON value (input_json.rs)
	inputStrings                  // a StringMapping: a str or a dict of them (input_string.rs)
)

// input is what a validator validates. It is passed by value, so that no item
// of a list or a dict needs an allocation of its own.
type input struct {
	kind inputKind
	py   Value        // the object, unless kind is inputJSON
	js   *jiter.Value // the value when kind is inputJSON
}

func pythonInput(v Value) input           { return input{kind: inputPython, py: v} }
func jsonInput(v *jiter.Value) input      { return input{kind: inputJSON, js: v} }
func stringsInput(v Value) input          { return input{kind: inputStrings, py: v} }
func (in input) asErrorValue() inputValue { return inputValue{py: in.py, js: in.js} }
