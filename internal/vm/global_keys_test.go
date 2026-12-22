package vm

import "testing"

// TestGlobalsWithKeysThatAreNotStrings checks that a global that shadows a
// builtin is found on every execution of the instruction that loads it, also
// when the dict of the globals has keys that are not exact strs, before or
// after the instruction ran for the first time.
func TestGlobalsWithKeysThatAreNotStrings(t *testing.T) {
	checkSameAsCPython(t, `
import builtins
SRC = '''
def f(): return len
def loop(): return [len for _ in range(4)]
def call(x): return len(x)
def setlen(v):
    global len
    len = v
def dellen():
    global len
    del len
'''
def show(v): return v if isinstance(v, str) else 'builtin' if v is builtins.len else getattr(v, '__name__', v)
def look(g): return [show(g['f']()) for _ in range(4)], [show(v) for v in g['loop']()]
class S(str): pass
class Same:
    def __hash__(self): return hash('len')
    def __eq__(self, other): return False
class Is:
    def __hash__(self): return hash('len')
    def __eq__(self, other): return other == 'len'

print('exec')
for odd in 1, None, (1, 2), 2.5, b'len', S('other'), Same():
    for g in {odd: 0, 'len': 'mine'}, {'len': 'mine', odd: 0}, {odd: 0}:
        exec(SRC, g)
        print(type(odd).__name__, look(g))
        g['setlen']('set'); print(look(g))
        g['dellen'](); print(look(g))
        g['len'] = 'again'; print(look(g))
        del g['len']; print(look(g), g['call']('abc'))

print('module-level code')
exec('''
out = [len for _ in range(3)]
for i in range(3): out.append(len)
len = 'mine'
for i in range(3): out.append(len)
del len
for i in range(3): out.append(len)
print([v if v == 'mine' else 'builtin' for v in out])
''', {1: 2})

print('the key is added after the function has run')
for odd in 1, S('other'), Same():
    g = {}
    exec(SRC, g)
    print(look(g))
    g[odd] = 0; print(look(g))
    g['len'] = 'mine'; print(look(g))
    del g[odd]; print(look(g))
    del g['len']; print(look(g))
    g[odd] = 0; g['len'] = 'mine2'; print(look(g))
    g.pop(odd); g.pop('len'); print(look(g))
g = {}
exec(SRC, g)
g['len'] = 'mine'; print(look(g)); g[1] = 2; print(look(g)); del g['len']; print(look(g)); del g[1]; print(look(g))

print('the key is equal to the name')
for odd in S('len'), Is():
    g = {odd: 'odd'}
    exec(SRC, g)
    print(look(g))
    g['setlen']('set'); print(look(g), type(list(g)[0]).__name__)
    g['dellen'](); print(look(g))
    g[odd] = 'odd again'; print(look(g))

print('a module')
globals()[1] = 2
def f(): return len
print([show(f()) for _ in range(4)])
len = 'module'; print([show(f()) for _ in range(4)])
del globals()[1]; print([show(f()) for _ in range(4)])
del len; print([show(f()) for _ in range(4)])
globals()[S('len')] = 'sub'; print([show(f()) for _ in range(4)])
del len; print([show(f()) for _ in range(4)], f()('abcd'))

print('the builtins change')
old = builtins.len
def new(x): return 'new'
for g in {}, {1: 2}, {Same(): 1}:
    exec(SRC, g)
    try:
        print(look(g))
        builtins.len = new; print(look(g), g['call']('ab'))
        g['x'] = 1; print(look(g))
        del builtins.len
        for _ in range(2):
            try: g['f']()
            except NameError as e: print(e)
        g['len'] = 'mine'; print(g['f'](), g['f']())
        builtins.len = old; del g['len']; print(look(g))
    finally: builtins.len = old
for b in {'len': 'b', 'range': range}, {'len': 'b', 'range': range, 1: 2}:
    g = {'__builtins__': b, 3: 4}
    exec(SRC, g)
    print(look(g)); b['len'] = 'b2'; print(look(g)); g['len'] = 'g'; print(look(g)); del g['len']; print(look(g))

print('the comparison with a key changes the builtins')
class Change:
    def __hash__(self): return hash('len')
    def __eq__(self, other):
        if on: on.pop(); builtins.len = new
        return False
on = []
g = {Change(): 1}
exec(SRC, g)
f = g['f']
try:
    print([show(f()) for _ in range(3)])
    for i in range(3):
        g[i] = g['k%d' % i] = 1; on.append(1); print(show(f()), show(f()))
        builtins.len = old; print(show(f()))
finally: builtins.len = old
`)
}
