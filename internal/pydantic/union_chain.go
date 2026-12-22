// Translates src/validators/chain.rs.

package pydantic

import (
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

func init() { registerValidator("chain", buildChain) }

// chainValidator is ChainValidator. It has two steps or more.
type chainValidator struct {
	steps []validator
	name  string
}

func buildChain(ts *TS, schema, config Value, defs *definitionsBuilder) (validator, bool) {
	list, ok := schemaReqList(ts, schema, strSteps)
	if !ok {
		return nil, false
	}
	var steps []validator
	// Code of the user's can run while a step is built and change the list.
	for i := 0; i < vm.PyList_Size(ts, list); i++ {
		v, ok := buildValidator(ts, vm.PyList_GetItemRef(ts, list, i), config, defs)
		if !ok {
			return nil, false
		}
		// The steps of a chain in a chain become steps of the outer one.
		if chain, ok := v.(*chainValidator); ok {
			steps = append(steps, chain.steps...)
		} else {
			steps = append(steps, v)
		}
	}
	switch len(steps) {
	case 0:
		return nil, raiseSchemaError(ts, "One or more steps are required for a chain validator")
	case 1:
		return steps[0], true
	}
	names := make([]string, len(steps))
	for i, step := range steps {
		names[i] = step.getName()
	}
	return &chainValidator{steps: steps, name: "chain[" + strings.Join(names, ",") + "]"}, true
}

func (c *chainValidator) validate(ts *TS, in input, st *validationState) (Value, *valError) {
	value, err := c.steps[0].validate(ts, in, st)
	for _, step := range c.steps[1:] {
		if err != nil {
			return vm.NULL, err
		}
		value, err = step.validate(ts, pythonInput(value), st)
	}
	return value, err
}

func (c *chainValidator) getName() string { return c.name }
