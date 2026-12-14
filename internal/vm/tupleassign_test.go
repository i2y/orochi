package vm

import "testing"

// The tuple-assignment transformation removes the transient tuple of an
// exact small unpacking. These tests compare the shapes whose order or
// failure behavior the transformation must preserve with CPython.

func TestTupleAssignOverlapSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def swap(a, b):
    a, b = b, a
    return a, b
print(swap(1, 2))

def rotate(a, b, c):
    a, b, c = c, a, b
    return a, b, c
print(rotate(1, 2, 3))

def reverse_rotate(a, b, c):
    a, b, c = b, c, a
    return a, b, c
print(reverse_rotate(1, 2, 3))

def repeated(a, b):
    a, b = b, b
    return a, b
print(repeated(1, 2))

def self_assign(a, b):
    a, b = a, b
    return a, b
print(self_assign(1, 2))

def constants():
    a, b, c = 1, 2, 3
    a, b, c = c, a, b
    return a, b, c
print(constants())
`)
}

func TestTupleAssignFailureAtomicitySameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def missing_second():
    a = 'old-a'
    b = 'old-b'
    try:
        a, b = 1, missing_name
    except NameError as e:
        return a, b, str(e)
print(missing_second())

def missing_first():
    a = 'old-a'
    b = 'old-b'
    try:
        a, b = missing_name, 1
    except NameError as e:
        return a, b, str(e)
print(missing_first())

def unbound_local():
    try:
        a, b = b, 1
    except UnboundLocalError as e:
        return 'caught', str(e)
print(unbound_local())

def unbound_last():
    x = 3
    try:
        x, y = 1, y
    except UnboundLocalError as e:
        return 'caught', x, str(e)
print(unbound_last())
`)
}

func TestTupleAssignNestedAndStarredSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def nested():
    a, (b, c) = 1, (2, 3)
    [d, e] = [b, c]
    f, *g = 1, 2, 3
    *h, i = [4, 5, 6]
    return a, b, c, d, e, f, g, h, i
print(nested())

def nested_overlap():
    a = 0
    b = 1
    a, (b, a) = b, (a, b)
    return a, b
print(nested_overlap())

for source in [(1,), (1, 2, 3), [], 'x']:
    try:
        a, b = source
        print('no error', a, b)
    except ValueError as e:
        print(type(e).__name__ + ':', e)
    except TypeError as e:
        print(type(e).__name__ + ':', e)
`)
}

func TestTupleAssignTargetSideEffectOrderSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
log = []
class AttrTarget:
    def __init__(self, name):
        self.name = name
    def __setattr__(self, name, value):
        if name != 'name':
            log.append(('setattr', self.name, name, value))
        object.__setattr__(self, name, value)
class ItemTarget:
    def __init__(self, name):
        self.name = name
    def __setitem__(self, key, value):
        log.append(('setitem', self.name, key, value))

at = AttrTarget('at')
bt = ItemTarget('bt')
ct = AttrTarget('ct')
def obj(x):
    log.append(('obj', x))
    return {'a': at, 'b': bt, 'c': ct}[x]
def key(x):
    log.append(('key', x))
    return x
def rhs(x):
    log.append(('rhs', x))
    return x

def target_order():
    del log[:]
    obj('a').x, obj('b')[key('k')], z = rhs(1), rhs(2), rhs(3)
    return z, list(log)
print(target_order())

def raises_in_second_target():
    class NoSet:
        def __setattr__(self, name, value):
            raise RuntimeError('no set')
    a = 'old-a'
    z = 'old-z'
    ns = NoSet()
    try:
        a, ns.x, z = 1, 2, 3
    except RuntimeError as e:
        return a, z, str(e)
print(raises_in_second_target())
`)
}

func TestTupleAssignMultilineSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def multiline():
    a = 'old-a'
    b = 'old-b'
    try:
        a, b = (
            1,
            missing_name
        )
    except NameError as e:
        return a, b, str(e)
print(multiline())

def multiline_values(x):
    a, b = (
        1,
        x
    )
    return a, b
print(multiline_values(9))
`)
}

func TestTupleAssignTracebackSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def f():
    a, b = (
        1,
        missing_name
    )
f()
`)
}
