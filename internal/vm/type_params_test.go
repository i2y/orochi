package vm

import "testing"

// TestTypeParamsSetterSameAsCPython checks type_set_type_params, which takes
// any value and refuses, through check_set_special_type_attr, only an
// immutable type and a deletion.
func TestTypeParamsSetterSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

class A:
    pass
def setp(v):
    A.__type_params__ = v
    return A.__type_params__
show('empty', lambda: A.__type_params__)
show('int', lambda: setp(1))
show('tuple', lambda: setp((int, str)))
show('none', lambda: setp(None))
show('list', lambda: setp([1]))
show('in-dict', lambda: sorted(k for k in A.__dict__ if k == '__type_params__'))
def delp():
    del A.__type_params__
show('del', delp)
show('after-del', lambda: A.__type_params__)
def setint():
    int.__type_params__ = (1,)
show('immutable', setint)
def delint():
    del int.__type_params__
show('immutable-del', delint)
show('type', lambda: type.__type_params__)
def settype():
    type.__type_params__ = 1
show('type-set', settype)
class M(type): pass
class B(metaclass=M): pass
def setb():
    B.__type_params__ = 'x'
    return B.__type_params__
show('meta', setb)
show('inherit', lambda: type('C', (B,), {}).__type_params__)
`)
}
