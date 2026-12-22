package pydantic_test

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/vm"
)

// TestMemoryOfJSON checks that JSON that does not fit within the memory limit
// ends with a MemoryError, not with the PydanticSerializationError that other
// exceptions become, and that the serializers work afterwards.
func TestMemoryOfJSON(t *testing.T) {
	it := newInterpreter(t, orochi.Options{})
	defer it.Close()
	if err := it.Exec(context.Background(), doublingSetup+`
import itertools
big = 'a' * 10_000_000
wide = '\xe9' * 10_000_000
numbers = [1, -1.5, 'abc', None] * 50_000
items = {str(i): i for i in range(100_000)}
row = SchemaSerializer(cs.list_schema(cs.list_schema(cs.int_schema())))
ones = [1] * 200_000
small = SchemaSerializer(any)
def exact(f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
    except MemoryError:
        pass
    except Exception as e:
        raise AssertionError('not a MemoryError') from e
    else:
        raise AssertionError(f"{len(r)} bytes")
    assert to_json([1, 'a', 2.5]) == b'[1,"a",2.5]'
    assert small.to_json({'a': [big[:5]]}, indent=1) == b'{\n "a": [\n  "aaaaa"\n ]\n}'
`); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	defer orochi.SetMemoryLimit(orochi.SetMemoryLimit(vm.PyMem_GetMemoryInUse() + 100<<20))
	for _, args := range strings.Split(strings.TrimSpace(`
to_json, [big] * 100
to_json, [wide] * 100
to_json, {big: big, 'a': [big] * 100}
to_json, [numbers] * 1000
to_json, [items] * 1000
to_json, lists
to_json, dicts, indent=1
to_json, odicts
to_json, datas
to_json, [[[1] * 50]], indent=1 << 24
to_json, [1], indent=(1 << 24) + 1
to_json, [1], indent=1 << 62
row.to_json, [ones] * 1000
small.to_json, itertools.repeat({'a': 1})
small.to_json, itertools.repeat(1.5)
SchemaSerializer(cs.json_schema(any)).to_json, [big] * 100
SchemaSerializer(cs.json_schema(any)).to_python, [big] * 100, round_trip=True
SchemaSerializer(model_tree()).to_json, models
`), "\n") {
		t.Run(args, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if err := it.Exec(ctx, "exact("+args+")"); err != nil {
				t.Error(err)
			}
		})
	}

	// What fits does so again and again: no buffer of an earlier call counts.
	if err := it.Exec(context.Background(), `
for _ in range(50):
    assert len(to_json([big] * 4)) == 40_000_013
    assert len(to_json(numbers)) == 900_001
`); err != nil {
		t.Error(err)
	}
}
