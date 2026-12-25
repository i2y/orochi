// Tests of attribute lookups while __bases__ is being assigned and after such
// an assignment has failed. They check orochi's own results: CPython finds the
// attributes of the new bases after an assignment that failed.

package vm

import "testing"

// basesLookupPrologue has a metaclass whose mro() runs a hook, and functions
// that look attributes up often enough for the caches of their instructions.
const basesLookupPrologue = `
import gc
hook = []
class M(type):
    def mro(cls):
        if hook: hook.pop()()
        return super().mro()
def of_instance(o): return o.x
def of_class(k): return k.x
def of_method(o): return o.m()
def look(k):
    o = k()
    return ' '.join([[f(a) for _ in range(9)][-1] for f, a in ((of_instance, o), (of_class, k), (of_method, o))])
def text(s): return ''.join(['<', s, '>'])
def make(name, *bases, **kw):
    def m(self): return text('m of ' + name)
    return M(name, bases, dict(x=text('x of ' + name), m=m)) if kw else type(name, bases, dict(x=text('x of ' + name), m=m))
def names(l): return [k.__name__ for k in l]
def assign(k, bases):
    try: k.__bases__ = bases
    except KeyError: print('KeyError')
def state(k): print(names(k.__bases__), names(k.__mro__), look(k))
A, B, B2 = make('A'), make('B'), make('B2')
class C(A): pass
class D(C, metaclass=M): pass
class E(C): pass
`

func TestBasesAssignmentAttributeLookup(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"fails", `
def h(): print('in mro()', look(C), names(B.__subclasses__())); raise KeyError
state(C)
hook.append(h); assign(C, (B,))
state(C); state(E); state(D)
del B.x, B.m; gc.collect()
state(C); state(E)
A.x = text('new x of A'); state(C); state(E)
`, `['A'] ['C', 'A', 'object'] <x of A> <x of A> <m of A>
in mro() <x of B> <x of B> <m of B> []
KeyError
['A'] ['C', 'A', 'object'] <x of A> <x of A> <m of A>
['C'] ['E', 'C', 'A', 'object'] <x of A> <x of A> <m of A>
['C'] ['D', 'C', 'A', 'object'] <x of A> <x of A> <m of A>
['A'] ['C', 'A', 'object'] <x of A> <x of A> <m of A>
['C'] ['E', 'C', 'A', 'object'] <x of A> <x of A> <m of A>
['A'] ['C', 'A', 'object'] <new x of A> <new x of A> <m of A>
['C'] ['E', 'C', 'A', 'object'] <new x of A> <new x of A> <m of A>
`},
		{"new base changes in mro()", `
def h():
    print('in mro()', look(C)); B.x = text('new x of B'); gc.collect(); print('in mro()', look(C))
state(C)
hook.append(h); assign(C, (B,))
state(C); state(E); state(D)
B.x = text('newer x of B'); state(C); state(E)
`, `['A'] ['C', 'A', 'object'] <x of A> <x of A> <m of A>
in mro() <x of B> <x of B> <m of B>
in mro() <new x of B> <new x of B> <m of B>
['B'] ['C', 'B', 'object'] <new x of B> <new x of B> <m of B>
['C'] ['E', 'C', 'B', 'object'] <new x of B> <new x of B> <m of B>
['C'] ['D', 'C', 'B', 'object'] <new x of B> <new x of B> <m of B>
['B'] ['C', 'B', 'object'] <newer x of B> <newer x of B> <m of B>
['C'] ['E', 'C', 'B', 'object'] <newer x of B> <newer x of B> <m of B>
`},
		{"assigned in mro() to other bases", `
def h(): C.__bases__ = (B2,); print('in mro()', look(C)); raise KeyError
hook.append(h); assign(C, (B,))
state(C); state(E)
B2.x = text('new x of B2'); state(C); state(E)
B.x = text('new x of B'); state(C)
`, `in mro() <x of B2> <x of B2> <m of B2>
KeyError
['B2'] ['C', 'B2', 'object'] <x of B2> <x of B2> <m of B2>
['C'] ['E', 'C', 'B2', 'object'] <x of B2> <x of B2> <m of B2>
['B2'] ['C', 'B2', 'object'] <new x of B2> <new x of B2> <m of B2>
['C'] ['E', 'C', 'B2', 'object'] <new x of B2> <new x of B2> <m of B2>
['B2'] ['C', 'B2', 'object'] <new x of B2> <new x of B2> <m of B2>
`},
		{"assigned in mro() to the same bases", `
bases = (B,)
def h(): C.__bases__ = bases; print('in mro()', look(C)); raise KeyError
hook.append(h); assign(C, bases)
state(C); state(E); print(names(B.__subclasses__()))
B.x = text('new x of B'); gc.collect(); state(C); state(E)
assign(C, (A, B)); state(C); A.x = text('new x of A'); state(C); state(E)
`, `in mro() <x of B> <x of B> <m of B>
KeyError
['B'] ['C', 'B', 'object'] <x of B> <x of B> <m of B>
['C'] ['E', 'C', 'B', 'object'] <x of B> <x of B> <m of B>
['C']
['B'] ['C', 'B', 'object'] <new x of B> <new x of B> <m of B>
['C'] ['E', 'C', 'B', 'object'] <new x of B> <new x of B> <m of B>
['A', 'B'] ['C', 'A', 'B', 'object'] <x of A> <x of A> <m of A>
['A', 'B'] ['C', 'A', 'B', 'object'] <new x of A> <new x of A> <m of A>
['C'] ['E', 'C', 'A', 'B', 'object'] <new x of A> <new x of A> <m of A>
`},
		{"fails, with a new base that has an mro() of its own", `
def of_len(o): return len(o)
X = make('X', own=True)
C.__len__ = lambda self: 1
e = E(); print([of_len(e) for _ in range(9)][-1])
def h(): C.x = text('x of C'); print('in mro()', look(C), look(E)); raise KeyError
state(C); state(E)
hook.append(h); assign(C, (X,))
state(C); state(E)
C.x = text('new x of C'); C.__len__ = lambda self: 2; A.m = lambda self: text('new m of A'); gc.collect()
state(C); state(E); print(of_len(e))
assign(C, (X,)); state(C); state(E); X.m = lambda self: text('new m of X'); state(E)
`, `1
['A'] ['C', 'A', 'object'] <x of A> <x of A> <m of A>
['C'] ['E', 'C', 'A', 'object'] <x of A> <x of A> <m of A>
in mro() <x of C> <x of C> <m of X> <x of C> <x of C> <m of A>
KeyError
['A'] ['C', 'A', 'object'] <x of C> <x of C> <m of A>
['C'] ['E', 'C', 'A', 'object'] <x of C> <x of C> <m of A>
['A'] ['C', 'A', 'object'] <new x of C> <new x of C> <new m of A>
['C'] ['E', 'C', 'A', 'object'] <new x of C> <new x of C> <new m of A>
2
['X'] ['C', 'X', 'object'] <new x of C> <new x of C> <m of X>
['C'] ['E', 'C', 'X', 'object'] <new x of C> <new x of C> <m of X>
['C'] ['E', 'C', 'X', 'object'] <new x of C> <new x of C> <new m of X>
`},
		{"another thread changes the new base", `
import threading
inside, changed = threading.Event(), threading.Event()
def h(): print('in mro()', look(C)); inside.set(); changed.wait(30); print('in mro()', look(C)); raise KeyError
hook.append(h)
t = threading.Thread(target=assign, args=(C, (B,))); t.start(); inside.wait(30)
print(look(C)); B.x = text('new x of B'); gc.collect(); print(look(C)); changed.set(); t.join()
state(C); state(E)
`, `in mro() <x of B> <x of B> <m of B>
<x of B> <x of B> <m of B>
<new x of B> <new x of B> <m of B>
in mro() <new x of B> <new x of B> <m of B>
KeyError
['A'] ['C', 'A', 'object'] <x of A> <x of A> <m of A>
['C'] ['E', 'C', 'A', 'object'] <x of A> <x of A> <m of A>
`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stdout, stderr, status := runOrochi(basesLookupPrologue + c.src)
			if status != 0 || stderr != "" {
				t.Errorf("exit status %d, stderr:\n%s", status, stderr)
			}
			if stdout != c.want {
				t.Errorf("stdout differs:\n%s", lineDiff(stdout, c.want))
			}
		})
	}
}
