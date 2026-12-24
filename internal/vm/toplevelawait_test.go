package vm

import "testing"

// TestInterruptHelpers checks the functions of PyInterruptHelpers_New: with
// coroutines that wait, and with other arguments, as Python code can find the
// functions in the frames of the event loop.
func TestInterruptHelpers(t *testing.T) {
	g := newGILTest(t)
	outside, handles, waiting := PyInterruptHelpers_New()
	if err := g.run(g.ts, "given = {}"); err != "" {
		t.Fatal(err)
	}
	for name, fn := range map[string]Value{"outside": outside, "handles": handles, "waiting": waiting} {
		if PyDict_SetItemString(g.ts, g.get("given"), name, fn) < 0 {
			t.Fatal("the dict cannot be set")
		}
	}
	if err := g.run(g.ts, `
import types
globals().update(given)
@types.coroutine
def pause(): yield
async def inner(exc):
    try: raise exc
    except BaseException: await pause()
async def outer(exc): await inner(exc)

exc, other = KeyError(1), KeyError(2)
coro = outer(exc)
assert waiting(coro) is None and not handles(coro, exc), 'not begun'
coro.send(None)
assert handles(coro, exc) and not handles(coro, other), 'handles'
tb, names = waiting(coro), []
while tb is not None:
    names.append((tb.tb_frame.f_code.co_name, tb.tb_lineno))
    tb = tb.tb_next
assert names == [('outer', 9), ('inner', 8), ('pause', 5)], names
coro.close()
assert waiting(coro) is None and not handles(coro, exc), 'closed'

gen = (i for i in range(3)); next(gen)
for x in None, 1, gen, len, coro, [], exc:
    waiting(x)
    for y in None, 1, exc: assert not handles(x, y), (x, y)
assert outside(int, '5') == 5
for f, args in (outside, ()), (outside, (1,)), (handles, ()), (handles, (1, 2, 3)):
    try: f(*args)
    except TypeError: pass
    else: raise AssertionError(f)
`); err != "" {
		t.Fatal(err)
	}
}
