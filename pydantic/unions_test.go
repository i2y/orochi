package pydantic_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/i2y/orochi"
	_ "github.com/i2y/orochi/pydantic"
)

// TestCancelUnions checks that the end of the context stops the validation of
// one small input with a schema that takes 2**60 steps, also when each step
// replaces the exception of the step below it.
func TestCancelUnions(t *testing.T) {
	var path []string
	for _, dir := range []string{"../third_party/cpython-src/Lib", "../internal/pydantic/testdata/site"} {
		dir, err := filepath.Abs(dir)
		if err != nil {
			t.Fatal(err)
		}
		path = append(path, dir)
	}
	it, err := orochi.New(orochi.Options{Path: path, CancelGrace: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer it.Close()
	const setup = `
from pydantic_core import SchemaValidator, core_schema as cs
ref = cs.definition_reference_schema
def steps(wrap=lambda s: s, mode='smart'):
    d = [cs.bool_schema(ref='d60')]
    for i in range(60):
        d.append({**wrap(cs.union_schema([ref(f'd{i + 1}')] * 2, mode=mode)), 'ref': f'd{i}'})
    return SchemaValidator(cs.definitions_schema(ref('d0'), d))
`
	if err := it.Exec(context.Background(), setup); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"smart":         "steps().validate_json('\"x\"')",
		"left_to_right": "steps(mode='left_to_right').validate_python('x')",
		"custom-error":  "steps(lambda s: cs.custom_error_schema(s, 'missing')).validate_json('\"x\"')",
		"default":       "steps(lambda s: cs.with_default_schema(s, on_error='omit')).validate_json('\"x\"')",
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			watchdog := time.AfterFunc(time.Minute, func() { panic("the Run did not end with its context: " + src) })
			defer watchdog.Stop()
			if err := it.Exec(ctx, src); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Exec returned %v", err)
			}
		})
	}
}
