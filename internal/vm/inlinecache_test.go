//go:build darwin || linux

package vm

import "testing"

// The cache entries are private and instruction-local, so these tests warm
// a site in a loop, mutate the guarded state, and compare the visible
// behavior with CPython.

func TestInlineCacheTypeInvalidation(t *testing.T) {
	checkSameAsCPython(t, shapeTestPrelude+`
class Base:
    x = 'base'
    def method(self):
        return 'base-method'

class C(Base):
    pass

c = C()
for _ in range(10):
    before = (c.x, c.method())
print('warm', before)
C.x = 'subclass'
print('type-changed', c.x)
Base.x = 'base-changed'
del C.x
print('base-changed', c.x)
C.method = lambda self: 'new-method'
print('method-changed', c.method())

class D:
    pass

d = D()
d.x = 1
for _ in range(10):
    before = d.x
print('shape-warm', before)
D.__getattribute__ = lambda self, name: 'hooked-' + name
print('getattribute-added', d.x)

class E:
    pass

e = E()
e.x = 2
for _ in range(10):
    e.x = 3
print('store-warm', e.x)
E.__setattr__ = lambda self, name, value: object.__setattr__(self, name, value * 10)
e.x = 4
print('setattr-added', e.x)
`)
}

func TestInlineCacheDescriptorPrecedence(t *testing.T) {
	checkSameAsCPython(t, shapeTestPrelude+`
class Payload:
    pass

class C:
    x = Payload()

c = C()
c.x = 'instance'
for _ in range(10):
    before = c.x
print('warm-instance', before)

def become_descriptor(cls):
    def __set__(self, obj, value):
        obj.__dict__['set-seen'] = value
    cls.__set__ = __set__

become_descriptor(Payload)
print('payload-type-changed', c.x)
c2 = C()
print('new-instance-before', c2.x.__class__.__name__)
c2.x = 'through-data-descriptor'
print('data-descriptor-store', c2.__dict__.get('set-seen'), 'x' in c2.__dict__)

class Data:
    def __get__(self, obj, owner):
        return 'data'
    def __set__(self, obj, value):
        obj.__dict__['stored'] = value

class D:
    pass

D.x = Data()
d = D()
d.__dict__['x'] = 'hidden'
for _ in range(10):
    seen = d.x
print('data-wins', seen)
del D.x
print('data-deleted', d.x)
`)
}

func TestInlineCacheGlobalAndBuiltinInvalidation(t *testing.T) {
	checkSameAsCPython(t, shapeTestPrelude+`
import builtins

value = 1
def read_global():
    return value

for _ in range(10):
    before = read_global()
print('global-warm', before)
value = 2
print('global-set', read_global())
del value
show('global-deleted', read_global)
value = 3
print('global-recreated', read_global())

def read_builtin():
    return cache_test_builtin_name

for _ in range(10):
    missing = True
    try:
        read_builtin()
    except NameError:
        pass
builtins.cache_test_builtin_name = 'added'
print('builtin-added', read_builtin())
builtins.cache_test_builtin_name = 'changed'
print('builtin-changed', read_builtin())
del builtins.cache_test_builtin_name
show('builtin-deleted', read_builtin)

shadow_target = 'global'
def read_shadowed():
    return shadow_target

for _ in range(10):
    before = read_shadowed()
print('shadow-warm', before)
del shadow_target
builtins.shadow_target = 'builtin'
print('shadow-fallback', read_shadowed())
shadow_target = 'again'
print('shadow-restored', read_shadowed())
`)
}

// TestLoadNameModuleCacheSameAsCPython exercises the module-level LOAD_NAME
// form of the global and builtin cache. The loops keep each load at one call
// site while values, shapes and shadowing change around it.
// TestModuleAttrCacheReleasesModule checks that a module object whose
// attribute a specialized instruction loads dies once nothing else holds it,
// and runs its weak references' callbacks, as in CPython, whose
// LOAD_ATTR_MODULE keeps the version of the module dict's keys and not the
// module: the frame sweep drops the entry here.
// TestNameCacheReleasesValues checks that the caches of global names do
// not keep alive the values of a table that their dict has left, by a
// resize or a clear: CPython frees the table, and its caches hold only its
// version.
func TestNameCacheReleasesValues(t *testing.T) {
	checkSameAsCPython(t, `import gc, weakref
class C: pass
obj = C()
w = weakref.ref(obj)
obj
for i in range(40):
    globals()['g%d' % i] = i
obj = None
gc.collect()
print('module level, resized', w() is None)
src = 'def read():\n    return obj\n'
for how in ('resized', 'cleared'):
    ns = {}
    exec(src, ns)
    ns['obj'] = C()
    w = weakref.ref(ns['obj'])
    read = ns['read']
    read()
    if how == 'resized':
        for i in range(40):
            ns['g%d' % i] = i
        ns['obj'] = None
    else:
        ns.clear()
    gc.collect()
    print('function, %s' % how, w() is None)
`)
}

func TestModuleAttrCacheReleasesModule(t *testing.T) {
	checkSameAsCPython(t, `import gc, sys, types, weakref
def total(m):
    n = 0
    for _ in range(8):
        n += m.v
    return n
m = types.ModuleType('transient')
m.v = 2
w = weakref.ref(m)
sys.modules['transient'] = weakref.proxy(m, lambda p: sys.modules.pop('transient', None))
print(total(m))
m = None
gc.collect()
print('module dead', w() is None, 'transient' in sys.modules)
`)
}

func TestLoadNameModuleCacheSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import builtins

out = []
module_cache_value = 1
for _ in range(5):
    out.append(module_cache_value)
    module_cache_value += 1
print('module-global-mutating', out)

missing_result = []
for _ in range(3):
    try:
        module_cache_missing
    except NameError as e:
        missing_result.append((type(e).__name__, str(e)))
print('module-missing', missing_result)

builtins.module_cache_builtin = 'added'
builtin_seen = []
for _ in range(3):
    builtin_seen.append(module_cache_builtin)
builtins.module_cache_builtin = 'changed'
for _ in range(3):
    builtin_seen.append(module_cache_builtin)
del builtins.module_cache_builtin
try:
    module_cache_builtin
except NameError as e:
    builtin_seen.append((type(e).__name__, str(e)))
print('module-builtin', builtin_seen)

shadowed_module_builtin = 'global'
shadowed_seen = []
for _ in range(3):
    shadowed_seen.append(shadowed_module_builtin)
del shadowed_module_builtin
builtins.shadowed_module_builtin = 'builtin'
for _ in range(3):
    shadowed_seen.append(shadowed_module_builtin)
shadowed_module_builtin = 'restored'
for _ in range(3):
    shadowed_seen.append(shadowed_module_builtin)
del builtins.shadowed_module_builtin
print('module-shadow', shadowed_seen)
`)
}
