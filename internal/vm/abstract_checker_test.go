package vm

import "testing"

// TestInstanceSubclassCheckersSameAsCPython checks isinstance and
// issubclass through __instancecheck__ and __subclasscheck__ of every kind:
// ABCs, a function (called unbound, see callSpecialCheck), a static and a
// class method, a callable without __get__, a descriptor whose __get__
// raises, a wrong signature, None, recursion, type's own checkers on a
// metaclass, the traceback of a raising checker, a result whose __bool__
// raises, a checker replaced or deleted after use, and an instance whose
// class has a checker.
func TestInstanceSubclassCheckersSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import abc, sys, traceback

def show(label, f):
    try:
        print(label, f())
    except BaseException as e:
        print(label, type(e).__name__, e)

class A(abc.ABC): pass
class B(A): pass
A.register(int)
show('abc', lambda: (isinstance(B(), A), isinstance(3, A), isinstance('', A), issubclass(B, A), issubclass(int, A), issubclass(str, A)))

log = []
class M(type):
    def __instancecheck__(cls, inst):
        log.append(('inst', cls.__name__, type(inst).__name__))
        return 42
    def __subclasscheck__(cls, sub):
        log.append(('sub', cls.__name__, sub.__name__))
        return ''
class C(metaclass=M): pass
show('func', lambda: (isinstance(1, C), issubclass(int, C), isinstance(1, (str, C)), log))

class MS(type):
    @staticmethod
    def __instancecheck__(inst):
        return ('static', inst)
    @classmethod
    def __subclasscheck__(mcls, sub):
        return ('cls', mcls.__name__, sub.__name__)
class CS(metaclass=MS): pass
show('static', lambda: (isinstance(1, CS), issubclass(int, CS)))

class Callable:
    def __call__(self, *a):
        return ('callable', len(a))
class MC(type):
    __instancecheck__ = Callable()
    __subclasscheck__ = Callable()
class CC(metaclass=MC): pass
show('callable', lambda: (isinstance(1, CC), issubclass(int, CC)))

class RaisingDescr:
    def __get__(self, obj, typ):
        raise AttributeError('no checker here')
class MR(type):
    __instancecheck__ = RaisingDescr()
    __subclasscheck__ = RaisingDescr()
class CR(metaclass=MR): pass
show('getraises', lambda: isinstance(1, CR))
show('getraises2', lambda: issubclass(int, CR))

class LookupErrDescr:
    def __get__(self, obj, typ):
        raise LookupError('lookup')
class ML(type):
    __instancecheck__ = LookupErrDescr()
class CL(metaclass=ML): pass
show('getraises3', lambda: isinstance(1, CL))

class MW(type):
    def __instancecheck__(cls):
        return True
    def __subclasscheck__(cls, a, b):
        return True
class CW(metaclass=MW): pass
show('wrongsig', lambda: isinstance(1, CW))
show('wrongsig2', lambda: issubclass(int, CW))

class MN(type):
    __instancecheck__ = None
    __subclasscheck__ = None
class CN(metaclass=MN): pass
show('none', lambda: isinstance(1, CN))
show('none2', lambda: issubclass(int, CN))

class MRec(type):
    def __instancecheck__(cls, inst):
        return isinstance(inst, cls)
    def __subclasscheck__(cls, sub):
        return issubclass(sub, cls)
class CRec(metaclass=MRec): pass
show('recursion', lambda: isinstance(1, CRec))
show('recursion2', lambda: issubclass(int, CRec))

class MT(type): pass
class CT(metaclass=MT): pass
class DT(CT): pass
show('typesub', lambda: (isinstance(DT(), CT), isinstance(1, CT), issubclass(DT, CT), issubclass(int, CT)))

class MRaise(type):
    def __instancecheck__(cls, inst):
        raise ValueError('boom')
class CRaise(metaclass=MRaise): pass
try:
    isinstance(1, CRaise)
except ValueError:
    tb = traceback.extract_tb(sys.exc_info()[2])
    print('tb', [f.name for f in tb])

class BadBool:
    def __bool__(self):
        raise RuntimeError('bad bool')
class MB(type):
    def __instancecheck__(cls, inst):
        return BadBool()
class CB(metaclass=MB): pass
show('badbool', lambda: isinstance(1, CB))

# a method on the metaclass that is replaced after use (cache)
class MX(type):
    def __instancecheck__(cls, inst):
        return 'first'
class CX(metaclass=MX): pass
r1 = isinstance(1, CX)
MX.__instancecheck__ = lambda cls, inst: False
r2 = isinstance(1, CX)
del MX.__instancecheck__
r3 = isinstance(1, CX)
print('replace', r1, r2, r3)

# an instance as the second argument: its class's checker
class CI:
    def __instancecheck__(self, inst):
        return True
show('instattr', lambda: isinstance(1, CI()))
`)
}
