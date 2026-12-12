//go:build darwin || linux

package vm

import "testing"

// The programs of this file exercise the Python-visible semantics of
// shape-stored instance attributes. They are differential rather than
// white-box tests: shape storage must be invisible except in speed.

const shapeTestPrelude = `
def show(label, fn):
    try:
        print(label, fn())
    except Exception as e:
        print(label, type(e).__name__, str(e))
`

func TestShapeAttributesAndOrder(t *testing.T) {
	checkSameAsCPython(t, shapeTestPrelude+`
class C:
    pass

a = C()
b = C()
for i in range(40):
    setattr(a, 'a' + str(i), i)
print('many-first-last', a.a0, a.a17, a.a39)
print('many-order', list(a.__dict__.keys())[:4], list(a.__dict__.keys())[-4:], len(a.__dict__))
b.a39 = 390
b.a0 = 300
print('shared-independent', list(b.__dict__.items()), 'a0' in b.__dict__, a.a0)

c = C()
c.x = 1
c.y = 2
c.z = 3
del c.y
print('delete-order', list(c.__dict__.items()))
c.y = 4
print('reinsert-order', list(c.__dict__.items()))
show('delete-missing', lambda: c.__delattr__('missing'))
print('after-error-order', list(c.__dict__.items()))

d = C()
d.x = 1
d.y = 2
v = vars(d)
print('vars-same', v is d.__dict__, v is vars(d))
v['z'] = 3
print('vars-mutate', d.z, list(d.__dict__.items()))
del v['x']
show('vars-delete-read', lambda: d.x)
print('vars-delete-order', list(d.__dict__.items()))
`)
}

func TestShapeDictAccessAndReplacement(t *testing.T) {
	checkSameAsCPython(t, shapeTestPrelude+`
class C:
    pass

c = C()
c.x = 1
c.y = 2
d = c.__dict__
print('materialize', d, list(d.items()))
d['x'] = 10
d['w'] = 3
print('dict-mutated', c.x, c.w, list(c.__dict__.items()))

c.__dict__ = {'r': 5}
show('replaced-old', lambda: c.x)
print('replaced-new', c.r, list(c.__dict__.items()))
c.z = 6
print('after-replacement-store', list(c.__dict__.items()))
show('replace-non-dict', lambda: setattr(c, '__dict__', []))
show('delete-dict', lambda: delattr(c, '__dict__'))
print('after-delete-dict', list(c.__dict__.items()))

odd = C()
odd.__dict__ = {1: 'one', 'x': 2}
print('non-string-keys', odd.x, odd.__dict__[1], list(odd.__dict__.items()))
`)
}

func TestShapeSlotsAndDescriptors(t *testing.T) {
	checkSameAsCPython(t, shapeTestPrelude+`
class S:
    __slots__ = ('x', 'y')

s = S()
s.x = 1
print('slot', s.x)
show('slot-no-dict-store', lambda: setattr(s, 'z', 2))
show('slot-no-dict-read', lambda: s.__dict__)
del s.x
show('slot-delete-read', lambda: s.x)

class SD:
    __slots__ = ('x', '__dict__')

sd = SD()
sd.x = 'slot'
sd.other = 'shape'
print('slot-and-dict', sd.x, sd.other, list(sd.__dict__.items()))
sd.__dict__['x'] = 'dict'
print('slot-beats-dict', sd.x, sd.__dict__['x'])

class NonData:
    def __get__(self, obj, owner):
        return 'nondata'

class Data:
    def __get__(self, obj, owner):
        return 'data-get'
    def __set__(self, obj, value):
        obj.__dict__['stored'] = value
    def __delete__(self, obj):
        obj.__dict__['deleted'] = True

class D:
    nd = NonData()
    data = Data()

d = D()
print('nondatainitial', d.nd)
d.nd = 'instance'
print('nondata-shadowed', d.nd, list(d.__dict__.items()))
d.__dict__['data'] = 'hidden'
print('data-wins-read', d.data)
d.data = 'through-setter'
print('data-wins-store', d.__dict__['stored'], d.__dict__['data'])
del d.data
print('data-wins-delete', d.__dict__['deleted'])
`)
}

func TestShapeOverridesAndClassShadowing(t *testing.T) {
	checkSameAsCPython(t, shapeTestPrelude+`
class GA:
    def __getattr__(self, name):
        return 'fallback-' + name

g = GA()
g.real = 1
print('getattr', g.real, g.missing)

class GA2:
    def __getattribute__(self, name):
        if name == 'x':
            return 'intercepted'
        return object.__getattribute__(self, name)

g2 = GA2()
g2.x = 1
print('getattribute', g2.x, object.__getattribute__(g2, 'x'))

class SA:
    def __setattr__(self, name, value):
        if name == 'blocked':
            raise RuntimeError('blocked')
        object.__setattr__(self, name, value * 2)

sa = SA()
sa.x = 3
print('setattr', sa.x, sa.__dict__['x'])
show('setattr-override', lambda: setattr(sa, 'blocked', 1))

class Shadow:
    x = 'class'

h = Shadow()
print('class-initial', h.x)
h.x = 'instance'
print('shadowed', h.x, Shadow.x, list(h.__dict__.items()))
del h.x
print('unshadowed', h.x)
Shadow.x = 'changed'
print('class-changed', h.x)
del Shadow.x
show('class-deleted', lambda: h.x)
`)
}
