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
		{"fails after mro() has changed the old base", `
A3 = make('A3', make('R'))
class G(A3): pass
class H(G, metaclass=M): pass
class I(G): pass
def h(): A3.__bases__ = (B2,); raise KeyError
state(G); hook.append(h); assign(G, (B,))
state(G); state(I); print(names(A3.__subclasses__()), names(B.__subclasses__()))
B.x = text('new x of B'); B.m = lambda self: text('new m of B'); gc.collect(); state(G); state(I)
`, `['A3'] ['G', 'A3', 'R', 'object'] <x of A3> <x of A3> <m of A3>
KeyError
['B'] ['G', 'B', 'object'] <x of B> <x of B> <m of B>
['G'] ['I', 'G', 'B', 'object'] <x of B> <x of B> <m of B>
[] ['G']
['B'] ['G', 'B', 'object'] <new x of B> <new x of B> <new m of B>
['G'] ['I', 'G', 'B', 'object'] <new x of B> <new x of B> <new m of B>
`},
		{"fails after that of another thread has ended", `
import threading
inside, changed = threading.Event(), threading.Event()
def h1(): inside.set(); changed.wait(30)
def h2(): changed.set(); t.join(); print('in mro()', look(C)); raise KeyError
hook.append(h1); t = threading.Thread(target=assign, args=(C, (B,))); t.start(); inside.wait(30)
B.__len__ = lambda self: 5; hook.append(h2); assign(C, (B2,)); print(len(C()))
state(C); state(E); print(names(B.__subclasses__()), names(B2.__subclasses__()))
B.x = text('new x of B'); B2.m = B.m = lambda self: text('new m'); gc.collect(); state(C); state(E)
`, `in mro() <x of B2> <x of B2> <m of B2>
KeyError
5
['B'] ['C', 'B', 'object'] <x of B> <x of B> <m of B>
['C'] ['E', 'C', 'B2', 'object'] <x of B2> <x of B2> <m of B2>
['C'] []
['B'] ['C', 'B', 'object'] <new x of B> <new x of B> <new m>
['C'] ['E', 'C', 'B2', 'object'] <x of B2> <x of B2> <new m>
`},
		{"the metaclass looks mro up while the MRO changes", `
class Key:
    def __hash__(self): return hash('mro')
    def __eq__(self, other):
        if other == 'mro' and acts: acts.pop()()
        return False
acts = []
import warnings; warnings.simplefilter('ignore', RuntimeWarning) # non-string key in the __dict__
Meta = type('Meta', (type,), {Key(): 1})
class F(A, metaclass=Meta): pass
def of_other(o): return o.other
def show(): return ' '.join([look(F), [of_other(F()) for _ in range(9)][-1]])
A.other = text('other of A'); B.other = text('other of B')
def again(): Meta.z = 1
def change():
    print('in __eq__()', look(F), of_other(F())); B.other = text('new other of B'); B.x = text('new x of B'); gc.collect(); print('in __eq__()', look(F), of_other(F()))
print(look(F)); Meta.z = 0
acts += [change, again]; assign(F, (B,)); print(len(acts))
print(names(F.__mro__), show()); B.other = text('newer other of B'); gc.collect(); print(show())
`, `<x of A> <x of A> <m of A>
in __eq__() <x of A> <x of A> <m of A> <other of A>
in __eq__() <x of A> <x of A> <m of A> <other of A>
0
['F', 'B', 'object'] <new x of B> <new x of B> <m of B> <new other of B>
<new x of B> <new x of B> <m of B> <newer other of B>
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

// TestMroOfOtherClasses changes a class that is in the MRO of another one and above none
// of its bases, so that nothing leads from it to there. What a caller finds from then on
// is what the class has now.
func TestMroOfOtherClasses(t *testing.T) {
	const prologue = `
import gc
words = ['old', 'new', 'newer']
def text(s): return ''.join(['<', s, '>'])
def give(k, word):
    k.x, k.m, k.p = text('x of ' + word), lambda self: text('m of ' + word), property(lambda self: text('p of ' + word))
    k.c, k.__getitem__ = classmethod(lambda cls: text('c of ' + word)), lambda self, i: text('g of ' + word)
    k.__len__ = lambda self: words.index(word)
uses = [lambda o: o.x, lambda o: type(o).x, lambda o: o.m(), lambda o: o.p, lambda o: o.c(), lambda o: type(o).c(), lambda o: o[0],
        lambda o: text('l of ' + words[len(o)]), lambda o: super(type(o), o).x, lambda o: super(type(o), o).m()]
def look(o): return {w[5:-1] for w in [[f(o) for _ in range(9)][-1] for f in uses]}
def check(k):
    o = k(); all = [look(o)]
    for word in words[1:]: give(Z, word); gc.collect(); all.append(look(o))
    print([c.__name__ for c in k.__mro__], *all)
class Z: pass
class A: pass
class T(A): pass
class C(T): pass
class M(type):
    def mro(cls):
        if acts: acts.pop()()
        return super().mro()
acts = []
class S(T, metaclass=M): pass
give(Z, 'old')
`
	const rest = `'Z', 'object'] {' old'} {' new'} {' newer'}
`
	cases := []struct{ name, src, want string }{
		{"mro() takes itself away", `
class Meta(type):
    def mro(cls): del Meta.mro; return cls, Z, object
check(Meta('C', (), {}))
`, "['C', " + rest},
		{"mro() gives the class another metaclass", `
class Plain(type): pass
class Meta(type):
    def mro(cls): cls.__class__ = Plain; return cls, Z, object
check(Meta('C', (), {}))
`, "['C', " + rest},
		{"made while the base is assigned bases, which fails", `
def act(): global C; C = type('C', (T,), {}); raise KeyError
acts.append(act)
try: T.__bases__ = (Z,)
except KeyError: check(C); print(T.__mro__ == (T, A, object))
`, "['C', 'T', " + rest + "True\n"},
		{"assigned bases while the base is, which fails", `
def act(): C.__bases__ = (T,); raise KeyError
acts.append(act)
try: T.__bases__ = (Z,)
except KeyError: check(C); print(T.__mro__ == (T, A, object))
`, "['C', 'T', " + rest + "True\n"},
		{"the new base gets other bases meanwhile", `
class X(Z): pass
def act(): X.__bases__ = (A,)
acts.append(act)
T.__bases__ = (X,); check(T); check(C); print(X.__mro__ == (X, A, object))
`, "['T', 'X', " + rest + "['C', 'T', 'X', 'Z', 'object'] {' newer'} {' new'} {' newer'}\nTrue\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stdout, stderr, status := runOrochi(prologue + c.src)
			if status != 0 || stderr != "" {
				t.Errorf("exit status %d, stderr:\n%s", status, stderr)
			}
			if stdout != c.want {
				t.Errorf("stdout differs:\n%s", lineDiff(stdout, c.want))
			}
		})
	}
}

// TestBasesCycle tries to make a class a base of itself while __bases__ is being assigned
// or a class is being made, and looks at the lists of subclasses that such assignments
// leave. The walks over the bases and the subclasses of a class would not end with a cycle.
func TestBasesCycle(t *testing.T) {
	const prologue = `
import os
hook = []
class M(type):
    def mro(cls):
        if hook: hook.pop()(cls)
        return super().mro()
def assign(k, *bases):
    try: k.__bases__ = bases
    except (TypeError, KeyError) as e: print(repr(e))
    seen, todo = [], [k]
    while todo:
        for b in todo.pop().__bases__:
            if b is k: print('a cycle', flush=True); os._exit(1)
            if b not in seen: seen.append(b); todo.append(b)
def names(l): return ''.join([k.__name__ for k in l if k is not object])
def show(*classes): print(*[f'{names([k])}: {names(k.__bases__)} {names(k.__mro__)} [{names(k.__subclasses__())}] {k().x}' for k in classes], sep='\n')
class R: x = 1
class A(R): x = 'a'
class B(R): x = 'b'
class C(R): x = 'c'
class T(A): pass
class S(T, metaclass=M): pass
def fails(k, *bases): assign(k, *bases); raise KeyError
`
	const refused = "TypeError('a __bases__ item causes an inheritance cycle')\n"
	cases := []struct{ name, src, want string }{
		{"through a second base", `
class U(A, metaclass=M): pass
hook.append(lambda cls: assign(T, U)); assign(U, B, T); show(T, U)
`, refused + "T: A TAR [SU] a\nU: BT UBTAR [] b\n"},
		{"through a class that is being made", `
class Own(type):
    def mro(cls): return [cls, *A.__mro__]
class D(R, metaclass=Own): x = 'd'
class Meta(Own):
    def mro(cls): assign(D, cls); return type.mro(cls)
class N(B, D, metaclass=Meta): pass
show(D, N)
`, refused + "D: R DAR [N] d\nN: BD NBDAR [] b\n"},
		{"through bases that a failed assignment gives back", `
hook += [lambda cls: fails(B, T), lambda cls: assign(T, C)]; assign(T, B); show(T, B, C)
`, refused + "KeyError()\nT: B TBR [S] b\nB: R BR [T] b\nC: R CR [] c\n"},
		{"through an old base", `
hook.append(lambda cls: assign(A, T)); assign(T, B); show(T, A, B)
`, refused + "T: B TBR [S] b\nA: R AR [] a\nB: R BR [T] b\n"},
		{"through an old base whose assignment fails", `
hook.append(lambda cls: fails(A, T)); assign(T, B); show(T, A, B)
`, refused + "KeyError()\nT: A TAR [S] a\nA: R AR [T] a\nB: R BR [] b\n"},
		{"of subclasses", `
hook.append(lambda cls: assign(T, C)); assign(T, B); show(T, A, B, C)
assign(A, T); assign(T, B); show(T, A, B, C)
`, "T: C TCR [S] c\nA: R AR [] a\nB: R BR [] b\nC: R CR [T] c\n" +
			"T: B TBR [SA] b\nA: T ATBR [] a\nB: R BR [T] b\nC: R CR [] c\n"},
		{"of subclasses, after one that fails", `
hook.append(lambda cls: fails(T, C)); assign(T, B); show(T, A, B, C)
assign(A, T); assign(T, B); show(T, A, B, C)
`, "KeyError()\nT: C TCR [S] c\nA: R AR [] a\nB: R BR [] b\nC: R CR [T] c\n" +
			"T: B TBR [SA] b\nA: T ATBR [] a\nB: R BR [T] b\nC: R CR [] c\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { checkChildProgram(t, prologue+c.src, c.want) })
	}
}
