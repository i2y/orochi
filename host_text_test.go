package orochi

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
)

// TestTextOfLateException: the host gets the text of an exception that the code
// raised as its context ended, but no text that it would take long to make: the items
// of the containers count, and so do the characters of their texts, each of which goes
// into that of the container around it, while the text grows. In the cases with 1100
// times the same value only the items of the value, 1000 or so, make too many.
func TestTextOfLateException(t *testing.T) {
	const failed = "<exception str() failed>"
	var ctx *endableContext
	it := startTestInterpreter(t, func(o *Options) {
		o.Modules = []*Module{NewModule("host", Members{
			"end": Func("end", func(*Thread, Args) (Object, error) {
				ctx.end(context.DeadlineExceeded)
				return None, nil
			}),
		})}
	})
	defer closeTestInterpreter(t, it)
	for _, test := range []struct {
		name, value string
		want        string
		most        uint64 // MB of the objects that it takes
	}{
		{"a small list", "[[i, str(i)] for i in range(1000)]", "[[0, '0'], [1, '1'], ", 4},
		{"a long string", "['a' * 10_000_000]", "['aaaa", 100},
		{"numbers", "[0] * 8_000_000", failed, 4},
		{"items of a tuple", "('abc',) * 8_000_000", failed, 4},
		{"items of a dict", "dict.fromkeys(range(2_000_000), 'abc')", failed, 4},
		{"long strings", "['a' * 1_000_000] * 80", failed, 800},
		{"long items", "('a' * 1_000_000,) * 80", failed, 800},
		{"long keys", "{'a' * 1_000_000 + str(i): 0 for i in range(80)}", failed, 800},
		{"many long strings", "['a' * 1_000_000] * 1000", failed, 600},
		{"arguments of a partial", "[functools.partial(print, *[0] * 1000)] * 1100", failed, 600},
		{"keywords of a partial", "[functools.partial(print, **names)] * 1100", failed, 600},
		{"the text of a partial", "functools.partial(print, *[0] * 20_000)", "functools.partial(<built-in function print>, 0, 0", 4},
		{"arguments of a methodcaller", "[operator.methodcaller('f', *[0] * 1000)] * 1100", failed, 600},
		{"keywords of a methodcaller", "[operator.methodcaller('f', **names)] * 1100", failed, 600},
		{"long arguments of a methodcaller", "operator.methodcaller('f', *['a' * 1_000_000] * 200)", failed, 150},
		{"a namespace", "[types.SimpleNamespace(**names)] * 1100", failed, 600},
		{"long strings in a namespace", "types.SimpleNamespace(**dict.fromkeys(names, 'a' * 1_000_000))", failed, 600},
		{"a generic alias", "[types.GenericAlias(list, (0,) * 1000)] * 1100", failed, 600},
		{"a list in a generic alias", "[types.GenericAlias(list, ([0] * 1000,))] * 1100", failed, 600},
		{"a union", "[typing.Union[tuple(type(name, (), {'__module__': 'builtins'}) for name in names)]] * 1100", failed, 600},
		{"struct sequences", "[time.struct_time([0] * 9)] * 100_000", failed, 100},
		{"nested struct sequences", "nested(lambda v: time.struct_time(v[:9]), 7)", failed, 600},
		{"a node with many fields", "[Node()] * 1100", failed, 600},
		{"nested errors", "doubled()", failed, 600},
		{"nested lists", "nested(list)", failed, 200},
		{"nested tuples", "nested(tuple)", failed, 200},
		{"nested dicts", "nested(lambda v: dict(enumerate(v)))", failed, 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := it.Exec(context.Background(), `
import ast, functools, operator, time, types, typing
names = {f'k{i}': 0 for i in range(1000)}
class Node(ast.AST):
    _fields = ('x',) * 1000
    x = 0
def doubled(): # the text of each error has that of the one before twice
    e = OSError(1, 'abc')
    for _ in range(22):
        e = OSError(e, e)
    return e
def nested(make, levels=10): # 100 items in each level
    v = 0
    for _ in range(levels):
        v = make([v] * 100)
    return v
a = `+test.value); err != nil {
				t.Fatal(err)
			}
			// Without the traceback, which a Run makes of the error that its function
			// returns, in the time that it has for that.
			var made uint64
			ctx = newEndableContext()
			if err := it.Run(ctx, func(th *Thread) error {
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				err := th.Exec(`
import host
try:
    host.end()
    while True: pass
except KeyboardInterrupt:
    raise ValueError(a) from None
`)
				runtime.ReadMemStats(&after)
				made = after.TotalAlloc - before.TotalAlloc
				var exc *Exception
				if !errors.As(err, &exc) || exc.Type != "ValueError" || !strings.HasPrefix(exc.Message, test.want) {
					t.Errorf("Exec returned %.300v, want a ValueError with %s", err, test.want)
				}
				return nil
			}); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Run returned %v", err)
			}
			if made > test.most<<20 {
				t.Errorf("the text took objects of %d MB", made>>20)
			}
		})
	}
}
