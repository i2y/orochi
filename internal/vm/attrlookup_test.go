package vm

import "testing"

// lookupKeys has key(name, act), a class of keys that hash as name and equal
// nothing. While its on is set, the first comparison with name calls act: a lookup
// of the attribute name in a class that has a base with such a key runs it.
const lookupKeys = `
def key(name, act):
    class Key:
        on = False
        def __hash__(self): return hash(name)
        def __eq__(self, other):
            if Key.on and other == name:
                Key.on = False
                act()
            return False
    return Key
def site(line):
    d = {}
    exec('def use(x):\n    ' + line, d)
    return d['use']
`

// TestAttrLookupChangesClass: the lookup of an attribute runs the __eq__ of a key in
// the dict of a base, which gives the class other bases or attributes, or the object
// another class. What follows at the same instruction is what the class has then.
func TestAttrLookupChangesClass(t *testing.T) {
	checkSameAsCPython(t, lookupKeys+`
class Stored:
    def __init__(self): self.log = []
    def __get__(self, x, tp): return lambda: 'property'
    def __set__(self, x, value): self.log.append(value)
def make(word): return lambda self=None: word
def attempt(use, x):
    try: r = use(x)
    except AttributeError: return 'AttributeError'
    if callable(r): r = r()
    return r if type(r) is str else type(r).__name__

lines = ['return x.attr', 'return x.attr()', 'x.attr = lambda: "stored"; return x.attr', 'return x.__class__.attr']
def getattribute(self, name): return lambda: 'getattr ' + name
hooks = {'plain': {}, '__getattr__': {'__getattr__': getattribute}}
olds = {'function': {'attr': make('old')}, 'nothing': {}, 'slot': {'__slots__': ('attr',)}, 'property': {'attr': property(make(make('old property')))}}
news = {'function': {'attr': make('new')}, 'nothing': {}, 'descriptor': {'attr': Stored()}}
objects = {'empty': lambda x: None, 'own': lambda x: x.__dict__.update(attr=lambda: 'own'),
           'dict': lambda x: (x.__dict__.update(attr=lambda: 'own'), x.__dict__.pop('attr'), setattr(x, '__dict__', dict(x.__dict__)))}

def bases(): T.__bases__ = (A2, C)
def basesLookup(): T.__bases__ = (A2, C); getattr(T, 'other', None)
def attribute():
    if 'attr' in C.__dict__: T.attr = C.__dict__['attr']
    getattr(T, 'other', None)
def otherClass(): x.__class__ = U

for line in lines:
    for hook in hooks:
        for old in olds:
            for new in news:
                for fill in objects:
                    row = []
                    for act in bases, basesLookup, attribute, otherClass:
                        if old == 'slot' and (fill != 'empty' or act in (bases, basesLookup, otherClass)): continue
                        empty = {'__slots__': ()} if old == 'slot' else {}
                        Key = key('attr', act)
                        A, A2 = type('A', (), {Key(): 1, **empty}), type('A2', (), dict(empty))
                        B, C = type('B', (), dict(olds[old])), type('C', (), {**news[new], **empty})
                        T = type('T', (A, B), {**hooks[hook], **empty})
                        U = type('U', (), {'attr': make('other class')})
                        U.attr
                        x = T()
                        objects[fill](x)
                        use = site(line)
                        Key.on = True
                        attempt(use, x)
                        row.append((act.__name__, Key.on, [attempt(use, x) for i in range(4)]))
                    if row: print(line, hook, old, new, fill, *row)
print(len(news['descriptor']['attr'].log) > 9)
`)
}

// TestSpecialMethodsLookupChangesClass: the lookup of a special method runs the __eq__
// of a key in the dict of a base, which modifies the class, or writes the variable
// that holds the object. The class does not keep the method that the lookup finds,
// which is the old one, and the instruction goes on with its object.
func TestSpecialMethodsLookupChangesClass(t *testing.T) {
	checkSameAsCPython(t, `
import sys
def item(x): return x[0]
def length(x): return len(x)
def jump(x): return True if x else False
def neg(x): return not x
def twice(x): return not not x
def init(x): return type(x)().made
def key(name, act):
    class Key:
        on = False
        def __hash__(self): return hash(name)
        def __eq__(self, other):
            if Key.on and other == name:
                Key.on = False
                act(sys._getframe(1))
            return False
    return Key
def make(name, value, act):
    Key = key(name, act)
    A = type('A', (), {Key(): 1})
    B = type('B', (), {name: value, 'made': 'nothing'})
    return Key, B, type('T', (A, B), {})
def old_init(self): self.made = 'old'
def new_init(self): self.made = 'new'
rows = [('__getitem__', item, lambda self, i: 'old', lambda self, i: 'new'),
        ('__len__', length, lambda self: 1, lambda self: 2),
        ('__len__', jump, lambda self: 1, lambda self: 0),
        ('__bool__', jump, lambda self: True, lambda self: False),
        ('__bool__', neg, lambda self: True, lambda self: False),
        ('__bool__', twice, lambda self: True, lambda self: False),
        ('__init__', init, old_init, new_init)]
for name, use, old, new in rows:
    def act(frame):
        setattr(T, name, new)
        getattr(T, 'nothing', None)   # has T take a version again
    Key, B, T = make(name, old, act)
    x = T()
    print(name, use.__name__, {use(x) for i in range(5)}, end=' ')
    B.other = 1
    Key.on = True
    use(x)
    print(Key.on, [use(x) for i in range(5)])

class Empty:
    def __len__(self): return 0
for use in jump, neg, twice:
    def act(frame): frame.f_locals['x'] = Empty()
    Key, B, T = make('__bool__', lambda self: True, act)
    x = T()
    for i in range(5): use(x)
    B.other = 1
    Key.on = True
    print(use.__name__, use(x), Key.on, use(x))
`)
}
