//go:build darwin || linux

// Tests of the _symtable module (symtablemodule.go), whose programs run
// with orochi and with CPython 3.15 (checkSameAsCPython), which must
// print the same. The ids of the entries are pointers in CPython and
// synthetic keys in orochi, both arbitrary integers: they are printed
// only in relation to one another.

package vm

import "testing"

// symtablePrelude defines the helpers of the _symtable tests: describe
// prints an entry and its children recursively, with the ids as small
// numbers in first-seen order; show prints what a call returns or the
// exception it raises.
const symtablePrelude = `import _symtable
def show(f, *args):
    try:
        r = f(*args)
    except Exception as e:
        print(type(e).__name__, e)
    else:
        print(repr(r))
ids = {}
def idnum(st):
    if st.id not in ids:
        ids[st.id] = len(ids)
    return ids[st.id]
def describe(st, indent=0):
    if indent == 0:
        ids.clear()
    p = '  ' * indent
    print(p, 'type', st.type, 'name', repr(st.name), 'id', idnum(st), 'lineno', st.lineno, 'nested', st.nested)
    print(p, 'symbols', st.symbols)
    print(p, 'varnames', st.varnames)
    for c in st.children:
        describe(c, indent + 1)
`

// TestSymtableModule compares the module's interface with CPython's:
// names, constants, the documentation and the argument errors.
func TestSymtableModule(t *testing.T) {
	checkSameAsCPython(t, symtablePrelude+`
print(sorted(k for k in vars(_symtable) if not k.startswith('__')))
for k in sorted(vars(_symtable)):
    v = getattr(_symtable, k)
    if type(v) is int:
        print(k, v)
print(repr(_symtable.symtable.__doc__), repr(_symtable.symtable.__text_signature__))
print(_symtable.symtable.__name__, _symtable.symtable.__qualname__, _symtable.symtable.__module__)
print(repr(_symtable.__doc__), repr(_symtable.__loader__), _symtable.__name__)
show(_symtable.symtable)
show(_symtable.symtable, 'x=1')
show(_symtable.symtable, 'x=1', '<s>')
show(_symtable.symtable, 'x=1', '<s>', 'bad')
show(_symtable.symtable, 'x=1', '<s>', 5)
show(_symtable.symtable, 'x=1', 5, 'exec')
show(_symtable.symtable, 5, '<s>', 'exec')
show(_symtable.symtable, 'x=1', '<s>', 'exec', 'extra')
st = _symtable.symtable('x=1', '<s>', 'exec')
t = type(st)
print(t.__name__, t.__module__, t.__basicsize__ > 0, repr(t.__doc__))
for n in ('id', 'lineno', 'name', 'nested', 'symbols', 'type', 'varnames', 'children'):
    d = t.__dict__.get(n)
    print(n, type(d).__name__, repr(getattr(d, '__doc__', None)))
show(t)
show(lambda: setattr(st, 'name', 'x'))
show(lambda: delattr(st, 'name') if False else setattr(st, 'nested', 1))
try:
    del st.symbols
except AttributeError as e:
    print('del symbols', e)
print(sorted(dir(st)))
`)
}

// TestSymtableEntries compares the entries of sources: their types,
// names, symbols, scopes, parameters and children.
func TestSymtableEntries(t *testing.T) {
	checkSameAsCPython(t, symtablePrelude+`
src = '''
x = 1
def f(a, b=2, *args, **kw):
    global x
    y = x
    return y + a
class C:
    z = 5
    def m(self):
        return self.z
'''
st = _symtable.symtable(src, '<test>', 'exec')
describe(st)
st = _symtable.symtable('1 + 2', '<e>', 'eval')
describe(st)
st = _symtable.symtable('print(1)', '<i>', 'single')
describe(st)
src2 = '''
def g():
    x = 1
    def inner():
        nonlocal x
        x += 1
    return inner
xs = [i for i in range(3)]
ys = {k: v for k, v in []}
def f[T](x: T) -> T:
    return x
type X = int
'''
describe(_symtable.symtable(src2, '<t2>', 'exec'))
`)
}

// TestSymtableStdlib compares the stdlib symtable module over _symtable:
// the SymbolTable objects, their methods and the Symbol flags.
func TestSymtableStdlib(t *testing.T) {
	checkSameAsCPython(t, symtablePrelude+`
import symtable
src = '''
x = 1
def f(a):
    global x
    return a + x
class C:
    def m(self):
        return self
'''
top = symtable.symtable(src, '<st>', 'exec')
print(repr(top))
print(top.get_type(), top.get_name(), top.get_id() >= 0, top.get_lineno())
syms = sorted(top.get_symbols(), key=lambda s: s.get_name())
for s in syms:
    print(s.get_name(), s.is_global(), s.is_local(), s.is_free(), s.is_assigned(),
          s.is_referenced(), s.is_imported(), s.is_parameter(), s.is_namespace(), s.is_annotated() if hasattr(s, 'is_annotated') else '-')
print(top.has_children(), len(top.get_children()))
for c in top.get_children():
    print(type(c).__name__, repr(c.get_name()), c.get_type())
    for s in sorted(c.get_symbols(), key=lambda s: s.get_name()):
        print(' ', s.get_name(), s.is_global(), s.is_local(), s.is_free(), s.is_assigned(), s.is_referenced(), s.is_parameter())
print([m for m in dir(top) if not m.startswith('_')])
f = [c for c in top.get_children() if c.get_name() == 'f'][0]
print(f.is_nested() if hasattr(f, 'is_nested') else '-', f.get_parameters() if hasattr(f, 'get_parameters') else '-')
print(f.get_locals(), f.get_globals(), f.get_frees(), f.get_nonlocals())
print(sorted(top.get_identifiers()), sorted(s.get_name() for s in top.get_symbols()))
print(symtable.SymbolTableType.MODULE, symtable.SymbolTableType.FUNCTION, symtable.SymbolTableType.CLASS)
`)
}

// The start symbol of _symtable.symtable is converted to UTF-8 and may not have a null character.
func TestSymtableStartArgument(t *testing.T) {
	checkSameAsCPython(t, `import _symtable
for start in ('exec', 'eval', 'single', 'x', '', 'ex\0ec', 'exec\0', '\ud800', 'exec\udfff\0', '\u00e9', '\U0001f600', b'exec', None):
    for source in ('1', 'def', 3, 'x\0'):
        try: print(ascii(start), ascii(source), type(_symtable.symtable(source, '?', start)).__name__)
        except Exception as e: print(ascii(start), ascii(source), type(e).__name__, ascii(e.args))
`)
}
