package vm

import (
	"fmt"
	"strings"
	"testing"
)

// TestIsinstanceRandom compares isinstance and issubclass for random classes,
// ABCs with registered classes and hooks, tuples of them that can hold
// tuples, unions, and objects whose __class__ is another class than their
// type. The metaclasses with checks in Python log each call, which must be
// as many as in CPython; one of them changes the type of the object while a
// tuple is gone through.
func TestIsinstanceRandom(t *testing.T) {
	for seed := range 6 {
		src := fmt.Sprintf("seed = %d\n", seed) + isinstanceProgram
		checkSameAsCPython(t, src)
		if out, stderr, _ := runOrochi(src); !strings.HasSuffix(out, "end\n") {
			t.Errorf("seed %d: the program did not reach its end:\n%s", seed, stderr)
		}
	}
}

const isinstanceProgram = `
import abc, collections.abc, random, sys
r = random.Random(seed)
log = []

class A: pass
class B: pass

class Checked(type):
    def __instancecheck__(cls, inst):
        log.append(('inst', cls.__name__))
        if cls.__name__.endswith('swap') and type(inst) in (A, B):
            inst.__class__ = B if type(inst) is A else A
        if cls.__name__.endswith('error'): raise ValueError('from a check')
        return r.random() < .2
    def __subclasscheck__(cls, sub):
        log.append(('sub', cls.__name__))
        return [] if r.random() < .8 else [1]

class Plain(type): pass

class Renamed(type):
    __instancecheck__ = type.__subclasscheck__
    __subclasscheck__ = type.__instancecheck__

class NotAClass:
    __instancecheck__ = type.__instancecheck__
    __subclasscheck__ = type.__subclasscheck__

class Fake:
    def __init__(self, c): self.c = c
    @property
    def __class__(self):
        log.append('class')
        if self.c is None: raise AttributeError('no class')
        if self.c is ...: raise KeyError('a class')
        return self.c

class Getattribute(A):
    def __getattribute__(self, name):
        log.append(name)
        return B if name == '__class__' else object.__getattribute__(self, name)

class Getattr(A):
    def __getattr__(self, name):
        log.append(name)
        raise AttributeError(name)

class Property(A):
    __class__ = property(lambda self: log.append('property') or B)

class Slot:
    __slots__ = ('__class__',)

def hook(cls, c):
    log.append(('hook', cls.__name__))
    return r.choice([True, False, NotImplemented, NotImplemented, NotImplemented])

classes = [object, int, str, tuple, type, A, B, Fake, Getattribute, Getattr, Property, Slot, collections.abc.Sized, collections.abc.Sequence]
for i in range(30):
    bases = tuple(r.sample(classes[4:], 1 if r.random() < .7 else 2))
    x = r.random()
    meta = Checked if x < .15 else Plain if x < .35 else Renamed if x < .4 else abc.ABCMeta if x < .6 else type
    ns = {'__subclasshook__': classmethod(hook)} if meta is abc.ABCMeta and r.random() < .3 else {}
    try:
        c = meta('C%d%s' % (i, r.choice(['', 'swap', 'error', ''])), bases, ns)
    except TypeError as e:
        print('no class', i, e)
        continue
    classes.append(c)

def objects():
    out = [1, True, 'a', (), [], None, A(), B(), A, int, Fake(int), Fake(A), Fake(None), Fake(...), Fake(3), Getattribute(), Getattr(), Property(), Slot()]
    s = Slot()
    s.__class__ = B
    out.append(s)
    for c in classes[14:]:
        try: out.append(c())
        except Exception as e: print('no object', type(e).__name__, e)
    return out

def spec(depth=0):
    x = r.random()
    if x < .5 or depth > 2: return r.choice(classes)
    if x < .55: return r.choice([3, 'a', [int], list[int], Fake(int), NotAClass()])
    if x < .65:
        try: return r.choice(classes) | r.choice(classes) | r.choice([None, int])
        except TypeError: return int
    return tuple(spec(depth + 1) for _ in range(r.randrange(6)))

def ask(f, *args):
    log.clear()
    try: v = f(*args)
    except Exception as e: v = type(e).__name__, str(e)[:200]
    print(v, log)

abcs = [c for c in classes if isinstance(c, abc.ABCMeta) and c.__module__ == '__main__']
print(len(classes), len(abcs))
objs = objects()
for i in range(1500):
    o, s = r.choice(objs), spec()
    if r.random() < .1:
        o = r.choice([A(), B()])
    ask(isinstance, o, s)
    if r.random() < .3: ask(isinstance, o, s)
    print(type(o).__name__)
    ask(issubclass, r.choice(classes), s)
    if abcs and r.random() < .03: ask(r.choice(abcs).register, r.choice(classes))
    if r.random() < .03: setattr(r.choice([A, B, Slot, Getattr]), 'other', i)
print('end')
`
