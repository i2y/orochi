package vm

import "testing"

// Tools find the names that a function uses in its co_code: cloudpickle the
// globals to send with a function, modulefinder the imports of a module.
func TestCodeUnitsNames(t *testing.T) {
	checkSameAsCPython(t, `
import dis, opcode, types
GLOBAL_OPS = [opcode.opmap[n] for n in ('LOAD_GLOBAL', 'STORE_GLOBAL', 'DELETE_GLOBAL')]
def names(code):
    return sorted({(i.opname, i.argval) for i in dis.get_instructions(code) if i.opcode in GLOBAL_OPS})
def f(a):
    global st, de
    st = len(a) + other.attr(third)
    del de
    try: raise Err(a)
    except* (E1, E2) as e: return [inner(x) for x in a if cond]
    with ctx() as c, d: yield from gen(c)
    return lambda: hidden
async def g(a):
    async with actx as b:
        async for x in aiter_(b): await h(x)
    match a:
        case Klass(attr=Other.const): return 1
        case {'k': v, **rest}: return use(v)
class C:
    def m(self): return super().m(glob, __private)
for fn in f, g, C.m: print(fn.__name__, names(fn.__code__))
src = 'def many():\n' + ''.join(f'  name{i}()\n' for i in range(700))
ns = {}; exec(src, ns); r = names(ns['many'].__code__); print(len(r), r[0], r[-1])
src = '''
import a, b.c as d, e.f
from . import g
from ..h import i as j, k
from l import *
if x: import m
lazy import n
lazy from o import p
def fn():
    global q
    import q, inner
    from r.s import t
try: import u
except ImportError: u = None
class K: v = 1
w: int = 2
del w
'''
def walk(code):
    print(code.co_name, list(dis._find_imports(code)), sorted(set(dis._find_store_names(code))))
    for c in code.co_consts:
        if isinstance(c, types.CodeType) and c.co_name in ('fn', 'K'): walk(c)
walk(compile(src, 's', 'exec'))
src = ''.join(f'import mod{i}\n' for i in range(300))
r = list(dis._find_imports(compile(src, 's', 'exec'))); print(len(r), r[0], r[-1])
import modulefinder, tempfile, os, sys
with tempfile.TemporaryDirectory() as d:
    for n, s in ('main.py', 'import one\nfrom two import x, three\nimport missing\n'), ('one.py', 'y = 1\n'), ('two/__init__.py', 'x = 2\nfrom .four import z\n'), ('two/three.py', 'def f():\n    import one, gone\n'), ('two/four.py', 'z = 1\n'):
        os.makedirs(os.path.dirname(os.path.join(d, n)), exist_ok=True)
        with open(os.path.join(d, n), 'w') as fp: fp.write(s)
    m = modulefinder.ModuleFinder([d]); m.run_script(os.path.join(d, 'main.py'))
    print({k: sorted(v.globalnames) for k, v in sorted(m.modules.items())}, m.any_missing_maybe(), m.badmodules)
`)
}

// A code object that is made from the co_code of another runs, also when it
// comes from a pickle, and one that is no co_code is refused.
func TestCodeUnitsCopies(t *testing.T) {
	checkSameAsCPython(t, `
import types, sys
def copy(co):
    consts = tuple(copy(c) if isinstance(c, types.CodeType) else c for c in co.co_consts)
    return types.CodeType(co.co_argcount, co.co_posonlyargcount, co.co_kwonlyargcount, co.co_nlocals,
        co.co_stacksize, co.co_flags, bytes(bytearray(co.co_code)), consts, co.co_names, co.co_varnames,
        co.co_filename, co.co_name, co.co_qualname, co.co_firstlineno, co.co_linetable,
        co.co_exceptiontable, co.co_freevars, co.co_cellvars)
import textwrap, string, heapq, bisect, json.encoder, json.decoder, dataclasses, enum, inspect, asyncio.taskgroups
n = 0
def check(co):
    global n
    c = copy(co); n += 1
    if not (c == co and c.co_code == co.co_code and c._co_code_adaptive[:0] == b'' and hash(c) == hash(co)): print('differs', co)
    if not co.replace(co_code=co.co_code) == co == co.replace(): print('replace', co)
    for k in co.co_consts:
        if isinstance(k, types.CodeType): check(k)
for m in textwrap, string, heapq, bisect, json.encoder, json.decoder, dataclasses, enum, inspect, asyncio.taskgroups:
    with open(m.__file__) as fp: check(compile(fp.read(), 'f', 'exec'))
print(n > 500)
def f(a, *b, c=1, **d):
    t = 0
    for i in range(a):
        if i % 3 and i % 2: continue
        t += i
    while t > 10: t -= 3
    try: return t, b, c, d, [x for x in b if x], (lambda: t)()
    finally: t = None
for i in range(200): f(i)
g = types.FunctionType(copy(f.__code__), globals(), 'g', f.__defaults__); g.__kwdefaults__ = f.__kwdefaults__
print(g(40, 1, 0, 2, z=3), f(40, 1, 0, 2, z=3))
co = f.__code__
for bad in b'x', co.co_code + b'\0', co.co_code[:-1]:
    try: co.replace(co_code=bad); print('no error')
    except ValueError as e: print(e)
hooks = []
sys.addaudithook(lambda e, a: hooks.append(a[0] == co.co_code) if e == 'code.__new__' else None)
co.replace(co_name='x'); co.replace(co_code=co.co_code); print(hooks)
`)
}

// Tools read the kind of an event off the instruction at f_lasti, and follow
// the jumps between lines, as coverage does.
func TestCodeUnitsEvents(t *testing.T) {
	checkSameAsCPython(t, `
import dis, sys, opcode
RESUME, YIELD_VALUE = opcode.opmap['RESUME'], opcode.opmap['YIELD_VALUE']
def gen(n):
    for i in range(n):
        x = yield i
        if x:
            continue
        yield -i
    return n
def outer(n):
    r = yield from gen(n)
    return r
async def co(): return [x async for x in ag()]
async def ag():
    yield 1
    yield 2
def cond(a):
    if a: return 1
    while a is not None:
        if not a:
            break
    return 2
log = []
def trace(f, event, arg):
    if f.f_code.co_filename != gen.__code__.co_filename: return
    code, lasti = f.f_code.co_code, f.f_lasti
    if event == 'call': log.append((f.f_code.co_name, 'start' if code[lasti + 1] == 0 else 'resume'))
    if event == 'return': log.append((f.f_code.co_name, 'yields' if code[lasti + 2] == RESUME else 'returns'))
    return trace
def drive(c):
    try:
        while True: c.send(None)
    except StopIteration as e: return e.value
sys.settrace(trace)
list(outer(2)); drive(co()); cond(1); cond(0)
sys.settrace(None)
for l in log: print(*l)
def jumps(fn):
    code = fn.__code__; first = code.co_firstlineno; r = set()
    for i in dis.get_instructions(code):
        if i.jump_target is not None and not i.opname.startswith('JUMP'): r.add(i.line_number - first)
    return sorted(r)
print(jumps(gen), jumps(cond))
`)
}

// While the event of a resumption is reported, f_lasti is at the RESUME, also
// for an exception that throw() or close() raises there.
func TestCodeUnitsLastiOfResumption(t *testing.T) {
	checkSameAsCPython(t, `
import opcode, sys, types
log = []
def at(f):
    code, i = f.f_code.co_code, f.f_lasti
    return f.f_code.co_name, f.f_lineno - f.f_code.co_firstlineno, opcode.opname[code[i]], code[i + 1]
def gen():
    try:
        x = yield 1
        yield x
    except KeyError:
        yield 2
def bare(): yield 1
def outer(): return (yield from gen())
@types.coroutine
def wait(): yield 3
async def ag():
    yield 4
    await wait()
    yield 5
async def co(): return [x async for x in ag()]
names = {f.__name__ for f in (gen, bare, outer, wait, ag, co)}
def hook(f, event, arg):
    if f.f_code.co_name in names and event in ('call', 'return'): log.append((event, *at(f)))
    if f.f_code.co_name == 'bare' and event == 'exception': log.append((event, *at(f)))
    return hook
def drive():
    list(gen()); list(outer())
    g = outer(); next(g); g.throw(KeyError()); g.close()
    g = bare(); next(g)
    try: g.throw(ValueError())
    except ValueError as e: tb = e.__traceback__.tb_next; log.append(('tb', *at(tb.tb_frame), tb.tb_lasti == tb.tb_frame.f_lasti))
    g = bare(); next(g); g.close()
    c = co(); c.send(None)
    try: c.send(None)
    except StopIteration as e: log.append(e.value)
for name in 'settrace', 'setprofile':
    getattr(sys, name)(hook); drive(); getattr(sys, name)(None)
    print(name, *log, sep='\n'); log.clear()
M = sys.monitoring; E = M.events
M.use_tool_id(3, 't')
def cb(event):
    def f(code, offset, *a):
        if code.co_name in names: log.append((event, *at(sys._getframe(1)), event == 'PY_UNWIND' or offset == sys._getframe(1).f_lasti))
    return f
for e in 'PY_START', 'PY_RESUME', 'PY_THROW', 'PY_YIELD', 'PY_RETURN', 'PY_UNWIND': M.register_callback(3, getattr(E, e), cb(e))
M.set_events(3, E.PY_START | E.PY_RESUME | E.PY_THROW | E.PY_YIELD | E.PY_RETURN | E.PY_UNWIND); drive(); M.set_events(3, 0)
print('monitoring', *log, sep='\n')
`)
}

// dis decodes the co_code of every function: it raises no exception, its
// jumps go to instructions.
func TestCodeUnitsDis(t *testing.T) {
	checkSameAsCPython(t, `
import dis, types, io, inspect, typing, argparse, _pydecimal, tarfile, asyncio.base_events
n = 0
def check(co):
    global n
    n += 1
    instrs = list(dis.get_instructions(co)); offsets = {i.offset for i in instrs}
    lines = {l for _, _, l in co.co_lines() if l is not None}
    if not {i.line_number for i in instrs if i.line_number} <= lines: print('lines', co)
    for i in instrs:
        if i.jump_target is not None and not 0 <= i.jump_target < len(co.co_code): print('jump', co, i)
    if not any(i.opname in ('RETURN_VALUE', 'RAISE_VARARGS', 'RERAISE', 'JUMP_BACKWARD', 'JUMP_BACKWARD_NO_INTERRUPT', 'JUMP_FORWARD') for i in instrs) and 'raise' not in co.co_name: print('no end', co.co_qualname)
    for k in co.co_consts:
        if isinstance(k, types.CodeType): check(k)
for m in inspect, typing, argparse, _pydecimal, tarfile, asyncio.base_events:
    with open(m.__file__) as fp: check(compile(fp.read(), 'f', 'exec'))
print(n > 800)
dis.dis(check, file=io.StringIO()); dis.dis(check, file=io.StringIO(), show_caches=True, adaptive=True)
`)
}
