package vm

import (
	"sync"
	"testing"
)

// The RESUME that a frame starts at is there once, with the location that
// CPython gives it, also where the compiler leaves its instruction out and in
// a copy with another first line. A generator expression has one before its
// GET_ITER too.
func TestCodeUnitsResume(t *testing.T) {
	checkSameAsCPython(t, `
import dis, types, sys
OPS = 'RESUME', 'RETURN_GENERATOR', 'YIELD_VALUE'
def starts(co): return [(i.opname, i.arg, tuple(i.positions)) for i in dis.get_instructions(co) if i.opname in OPS]
def codes(co):
    yield co
    for k in co.co_consts:
        if isinstance(k, types.CodeType): yield from codes(k)
def resume(co):
    # The place of the event that starts a frame.
    seen = []
    mon = sys.monitoring; mon.use_tool_id(3, 'resume')
    mon.register_callback(3, mon.events.PY_START, lambda c, off: seen.append([(i.opname, i.arg) for i in dis.get_instructions(c) if i.offset == off]))
    mon.set_local_events(3, co, mon.events.PY_START)
    f = types.FunctionType(co, {'y': [1]}, 'f', None, tuple(types.CellType() for _ in co.co_freevars))
    try: r = f(*[iter([1])] * co.co_argcount); getattr(r, 'close', print)()
    except Exception as e: pass
    mon.set_local_events(3, co, 0); mon.free_tool_id(3)
    return seen
for src in ('', '# comment\n', 'pass', '\n\npass\npass\n', 'x = 1', '"doc"', 'def f(): pass', 'def f(): pass; x = (\n  y)', 'def f():\n  pass',
            'f = lambda: (\n  y)', 'class C: pass', 'g = (i for i in y)', 'g = (i\n for i in y if i)', 'def f(a): return lambda: (a for x in a)',
            'def f():\n  yield 1', 'def f(): yield 1; yield 2', 'async def f(): pass', 'async def f():\n  yield await x',
            'async def f(): return (i async for i in y)', '@y\ndef f():\n  global z', 'type X[T: int] = list[T]'):
    print(repr(src))
    top = compile(src, 'f', 'exec')
    for co in codes(top):
        print(' ', co.co_name, starts(co), sorted({l for _, _, l in co.co_lines() if l is not None}))
        for first in 1, 7, co.co_firstlineno + 100:
            c = co.replace(co_firstlineno=first)
            print('   ', first, starts(c), c.co_code == co.co_code, c.co_linetable == co.co_linetable, c == co)
        if co is not top:
            args = (co.co_argcount, co.co_posonlyargcount, co.co_kwonlyargcount, co.co_nlocals, co.co_stacksize, co.co_flags, co.co_code, co.co_consts, co.co_names, co.co_varnames, co.co_filename, co.co_name, co.co_qualname)
            tail = (co.co_exceptiontable, co.co_freevars, co.co_cellvars)
            for c in co, types.CodeType(*args, 5, co.co_linetable, *tail), types.CodeType(*args, 5, b'', *tail): print('   ', resume(c))
`)
}

// Lines past the end of a C int wrap around, as they do in CPython.
func TestCodeUnitsFirstLine(t *testing.T) {
	checkSameAsCPython(t, `
def f(a):
    return (a +
        1)
def merged(lines):
    r = []
    for _, _, l in lines:
        if not r or r[-1] != l: r.append(l)
    return r
for first in 2**31 - 1, 2**31 - 2, 2**31 - 3, 2**31 - 4, 0, 1:
    c = f.__code__.replace(co_firstlineno=first)
    print(first, c.co_firstlineno, list(c.co_positions())[-1], merged(c.co_lines()), c == f.__code__)
    c = c.replace(co_name='g', co_firstlineno=3)
    print(list(c.co_positions())[-1], merged(c.co_lines()), c.co_code == f.__code__.co_code)
`)
}

// A break or return in an except clause, or out of an async for loop, drops the
// iterator with POP_TOPs, and the empty self of a call that is computed where an
// iterator was is a PUSH_NULL.
func TestCodeUnitsLeaveLoop(t *testing.T) {
	checkSameAsCPython(t, `
import dis
def f(a, b):
    for i in a:
        try: b(i)
        except KeyError:
            break
        except ValueError:
            return
    for i in a:
        for j in i:
            try: b(b(i), j)
            except KeyError:
                return
            except ValueError:
                b(i)
                break
    return b(a)(b(i) if a else b)
async def g(a, b):
    async for i in a:
        if i:
            break
        b(i)
    async for i in a:
        async for j in i:
            if j:
                return
            try: b(j)
            except KeyError: continue
            except ValueError:
                break
    b(b(a), await b(i))
def h(a, b):
    b(b(b(a)), b(b))
    for i in b(b(a)): b(b(i))
    b(b(b(a)), b(b))
lines = {}
for fn in f, g, h:
    src = fn.__code__.co_firstlineno
    for op, at in ('POP_TOP', {'f': (4, 6, 11, 14), 'g': (3, 8, 12), 'h': ()}[fn.__name__]), ('PUSH_NULL', {'f': (2, 9, 13, 15), 'g': (4, 9), 'h': (1, 2, 3)}[fn.__name__]):
        r = {l: 0 for l in at}
        for i in dis.get_instructions(fn):
            if i.opname == op and i.line_number and i.line_number - src in r: r[i.line_number - src] += 1
        print(fn.__name__, op, r)
`)
}

// The code units are made once, whichever thread asks first.
func TestCodeUnitsFirstUseRace(t *testing.T) {
	ts := newInitializedThreadState(t)
	co := marshalTestCompile(t, ts, `
def f(a):
    for i in a:
        try: x = i.y or i.z
        except KeyError: pass
        finally: g(i)
    return [i for i in a]
`, "<units>")
	var codes []*PyCodeObject
	codePositionsWalk(co, func(c *PyCodeObject) { codes = append(codes, c) })
	for _, c := range codes {
		var wg sync.WaitGroup
		got := make([]*codeUnits, 16)
		for i := range got {
			wg.Go(func() {
				if i%2 == 0 {
					c.liveness()
				}
				got[i] = c.units()
				codeOffset(c, len(c.code)-1)
			})
		}
		wg.Wait()
		for _, u := range got {
			if u != got[0] {
				t.Fatalf("%s: two sets of code units", c.coQualname.goString())
			}
		}
	}
}
