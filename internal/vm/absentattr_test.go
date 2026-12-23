package vm

import (
	"fmt"
	"testing"
)

// TestAbsentAttributeRandom compares what getattr with a default, hasattr
// and getattr do with attributes that objects of random classes have or have
// not: slots that are set, unset and deleted, instance dicts, properties that
// raise, member descriptors put into another class, __getattr__ and
// __getattribute__, classes, modules and super objects. Half of the lookups
// are made while an exception is handled, whose context and that of the next
// exception must be the same too.
func TestAbsentAttributeRandom(t *testing.T) {
	for seed := range 4 {
		checkSameAsCPython(t, fmt.Sprintf("seed = %d\n", seed)+absentAttributeProgram)
	}
}

const absentAttributeProgram = `
import random, sys, types
r = random.Random(seed)
NAMES = ['a', 'b', 'c', 'd', 'long_name_of_a_slot', '\u65e5\u672c', '__dict__', '__weakref__', '__abstractmethods__', '__name__', '__class__']
log = []

def raiser(kind):
    def get(self):
        log.append('get')
        raise kind('from a property')
    return property(get)

class Data:
    def __init__(self, kind): self.kind = kind
    def __get__(self, obj, typ=None):
        log.append('data')
        raise self.kind('from a descriptor')
    def __set__(self, obj, value): pass

class Other:
    __slots__ = ('a', 'b')

def make(i, bases):
    ns = {'__module__': r.choice(['__main__', 'some.module', 'builtins', 3])}
    slots = r.sample(NAMES[:6], r.randrange(4))
    if r.random() < .7:
        ns['__slots__'] = tuple(slots) + (('__dict__',) if r.random() < .2 and not any(hasattr(b, '__dict__') and '__dict__' in dir(b) for b in bases) else ())
    for n in NAMES[:6]:
        if n in slots: continue
        x = r.random()
        if x < .05: ns[n] = raiser(AttributeError)
        elif x < .1: ns[n] = raiser(ValueError)
        elif x < .15: ns[n] = Data(r.choice([AttributeError, KeyError]))
        elif x < .2: ns[n] = Other.a
        elif x < .25: ns[n] = 'class value'
    x = r.random()
    if x < .1:
        def __getattr__(self, name):
            log.append(('getattr', name, repr(sys.exception())))
            if name == 'b': raise AttributeError(name)
            if name == 'c': raise TypeError(name)
            return 'made ' + name
        ns['__getattr__'] = __getattr__
    elif x < .15:
        def __getattribute__(self, name):
            log.append(('getattribute', name))
            return object.__getattribute__(self, name)
        ns['__getattribute__'] = __getattribute__
    return type('C%d' % i, bases, ns)

def show(e):
    out = []
    while e is not None and len(out) < 5:
        out.append((type(e).__name__, str(e), getattr(e, 'name', '-'), type(getattr(e, 'obj', None)).__name__))
        e = e.__context__
    return out

def look(o, n):
    for f in (lambda: getattr(o, n, 'default'), lambda: hasattr(o, n), lambda: getattr(o, n)):
        log.clear()
        try:
            v = f()
            print(' ', ascii(n), ascii(v) if isinstance(v, (str, bool)) else type(v).__name__, ascii(log))
        except Exception as e:
            print(' ', ascii(n), '!', ascii(show(e)), ascii(log))

def look_handled(o, n):
    try:
        {}['handled']
    except KeyError as k:
        before = sys.exception()
        look(o, n)
        print('  same', sys.exception() is before is k, k.__context__)
        try:
            getattr(o, n, None)
            raise RuntimeError('next')
        except Exception as e:
            print('  next', ascii(show(e)))

classes = [object]
for i in range(60):
    try:
        classes.append(make(i, tuple(r.sample(classes, 1 if r.random() < .8 else min(2, len(classes))))))
    except TypeError as e:
        print('no class', i, e)
for c in classes[1:]:
    try:
        o = c()
    except Exception as e:
        print('no object', type(e).__name__)
        continue
    print(c.__name__)
    for n in r.sample(NAMES[:6], 3):
        try:
            setattr(o, n, 'set ' + n)
            if r.random() < .4: delattr(o, n)
        except Exception as e:
            print('  set', ascii(n), type(e).__name__, ascii(str(e)))
    for n in NAMES:
        r.choice([look, look_handled])(o, n)
    for n in r.sample(NAMES, 3):
        look(c, n)
        look(super(c, o), n)
        look(super(c, c), n)
m = types.ModuleType('m')
for n in NAMES: look_handled(m, n)
m.__getattr__ = lambda name: {'a': 1}[name]
for n in NAMES[:3]: look_handled(m, n)
`
