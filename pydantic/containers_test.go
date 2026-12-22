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

// TestCancelContainers checks that the end of the context stops validators of
// containers whose input never ends.
func TestCancelContainers(t *testing.T) {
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
import itertools
from collections.abc import Mapping
from pydantic_core import SchemaValidator, ValidationError, core_schema as cs
class Items(Mapping):
    def items(self): return zip(itertools.repeat(1), itertools.repeat(2))
    def keys(self): return itertools.repeat(1)
    __iter__ = __len__ = __getitem__ = None
endless = itertools.repeat(True)
`
	if err := it.Exec(context.Background(), setup); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"set":       "SchemaValidator(cs.set_schema(cs.bool_schema())).validate_python(endless)",
		"frozenset": "SchemaValidator(cs.frozenset_schema()).validate_python(endless)",
		"mapping":   "SchemaValidator(cs.dict_schema()).validate_python(Items())",
		"swallowed": "while True:\n    try: SchemaValidator(cs.set_schema()).validate_python(endless)\n    except BaseException: pass",
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			watchdog := time.AfterFunc(time.Minute, func() { panic("the Run did not end with its context: " + src) })
			defer watchdog.Stop()
			if err := it.Exec(ctx, src); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Exec returned %v", err)
			}
		})
	}
	if err := it.Exec(context.Background(), "assert SchemaValidator(cs.set_schema()).validate_python([1]) == {1}"); err != nil {
		t.Errorf("after the Runs: %v", err)
	}
}
