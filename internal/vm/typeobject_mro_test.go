package vm

import "testing"

// TestSetBasesFailingMro: a custom mro() that raises while __bases__ is
// assigned. type_set_bases rolls back the MROs it set (E's and D's) and
// must not call mro() again with the exception set.
func TestSetBasesFailingMro(t *testing.T) {
	checkSameAsCPython(t, `
class WorkOnce(type):
    def __new__(self, name, bases, ns):
        self.flag = 0
        return super(WorkOnce, self).__new__(WorkOnce, name, bases, ns)
    def mro(self):
        if self.flag > 0:
            raise RuntimeError("bozo")
        self.flag += 1
        return type.mro(self)
class WorkAlways(type):
    def mro(self):
        return type.mro(self)
class C(object): pass
class C2(object): pass
class D(C): pass
class E(D): pass
class F(D, metaclass=WorkOnce): pass
class G(D, metaclass=WorkAlways): pass
E_mro_before = E.__mro__
D_mro_before = D.__mro__
try:
    D.__bases__ = (C2,)
except RuntimeError as e:
    print('RuntimeError', e)
print(E.__mro__ == E_mro_before, D.__mro__ == D_mro_before, D.__bases__, D.__base__)
print([c.__name__ for c in C.__subclasses__()], [c.__name__ for c in C2.__subclasses__()])
`)
}

// TestSetBasesReentrant: custom mro() methods that assign __bases__ again
// (test_descr's MroTest): a cycle through the tp_base chain is refused, and
// a reentrant assignment is kept, on success and on error.
func TestSetBasesReentrant(t *testing.T) {
	checkSameAsCPython(t, `
class DebugHelperMeta(type):
    def __repr__(cls):
        return repr(cls.__name__)

state = {'ready': False}

# tp_base cycle
class M1(DebugHelperMeta):
    def mro(cls):
        if state['ready']:
            if cls.__name__ == 'B1':
                B2.__bases__ = (B1,)
            if cls.__name__ == 'B2':
                B1.__bases__ = (B2,)
        return type.mro(cls)
class A(metaclass=M1): pass
class B1(A): pass
class B2(A): pass
state['ready'] = True
try:
    B1.__bases__ += ()
except TypeError as e:
    print('TypeError', e)
state['ready'] = False
print(B1.__bases__, B2.__bases__, B1.__mro__, B2.__mro__)

# a reentrant assignment in mro() wins over the outer one
class M2(DebugHelperMeta):
    def mro(cls):
        if state['ready'] and cls.__name__ == 'C':
            state['ready'] = False
            C.__bases__ = (B2,)
        return type.mro(cls)
class A(metaclass=M2): pass
class B1(A): pass
class B2(A): pass
class C(A): pass
state['ready'] = True
C.__bases__ = (B1,)
B1.__bases__ = (C,)
print(C.__bases__, B2.__subclasses__(), B1.__subclasses__(), B1.__bases__, C.__subclasses__())

# the same on the error path
class E(Exception): pass
class M3(DebugHelperMeta):
    def mro(cls):
        if state['ready'] and cls.__name__ == 'C':
            if C.__bases__ == (B2,):
                state['ready'] = False
            else:
                C.__bases__ = (B2,)
                raise E
        return type.mro(cls)
class A(metaclass=M3): pass
class B1(A): pass
class B2(A): pass
class C(A): pass
state['ready'] = True
try:
    C.__bases__ = (B1,)
except E:
    print('E raised')
B1.__bases__ = (C,)
print(C.__bases__, B2.__subclasses__(), B1.__subclasses__(), B1.__bases__, C.__subclasses__())
`)
}
