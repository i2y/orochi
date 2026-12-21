package vm

// Tests of typesmodule.go: Python programs that use the _types module run
// with orochi and with CPython 3.15, whose outputs must be the same.

import "testing"

// TestTypesModuleExports checks the names that _types exports, what they
// are, and that they are the objects that Lib/types.py would compute when
// _types is missing.
func TestTypesModuleExports(t *testing.T) {
	checkSameAsCPython(t, `
import _types, types, sys

names = sorted(n for n in dir(_types) if not n.startswith('_'))
print(len(names), names)
for n in names:
    o = getattr(_types, n)
    print(n, o, o.__module__, o.__qualname__, getattr(types, n) is o)
print(_types.__name__, repr(_types.__doc__))
print(sorted(n for n in vars(_types) if n.startswith('_') and n not in
             ('__loader__', '__spec__', '__file__', '__cached__', '__package__')))

# the objects that types.py computes without _types
def _f(): pass
def _cell_factory():
    a = 1
    def f():
        nonlocal a
    return f.__closure__[0]
def _g():
    yield 1
async def _c(): pass
_c = _c()
async def _ag():
    yield
_ag = _ag()
class _C:
    def _m(self): pass
try:
    raise TypeError
except TypeError as exc:
    tb = exc.__traceback__
fallback = dict(
    FunctionType=type(_f),
    LambdaType=type(lambda: None),
    CodeType=type(_f.__code__),
    MappingProxyType=type(type.__dict__),
    SimpleNamespace=type(sys.implementation),
    CellType=type(_cell_factory()),
    GeneratorType=type(_g()),
    CoroutineType=type(_c),
    AsyncGeneratorType=type(_ag),
    MethodType=type(_C()._m),
    BuiltinFunctionType=type(len),
    BuiltinMethodType=type([].append),
    WrapperDescriptorType=type(object.__init__),
    MethodWrapperType=type(object().__str__),
    MethodDescriptorType=type(str.join),
    ClassMethodDescriptorType=type(dict.__dict__['fromkeys']),
    ModuleType=type(sys),
    TracebackType=type(tb),
    FrameType=type(tb.tb_frame),
    GetSetDescriptorType=type(type(_f).__code__),
    MemberDescriptorType=type(type(_f).__globals__),
    GenericAlias=type(list[int]),
    UnionType=type(int | str),
    EllipsisType=type(Ellipsis),
    NoneType=type(None),
    NotImplementedType=type(NotImplemented),
)
_c.close()
for n, o in sorted(fallback.items()):
    print(n, getattr(_types, n) is o)
print(sorted(set(names) - set(fallback)))
print(_types.BuiltinMethodType is _types.BuiltinFunctionType,
      _types.LambdaType is _types.FunctionType)
`)
}

// TestTypesModuleCapsuleType checks the capsule type that _types exports,
// the one thing that Lib/types.py cannot compute.
func TestTypesModuleCapsuleType(t *testing.T) {
	checkSameAsCPython(t, `
import types, _types
C = types.CapsuleType
print(C, C.__name__, C.__module__, C is _types.CapsuleType)
print(isinstance(C, type), C.__flags__ & (1 << 9) != 0)  # not a heap type
try:
    C()
except TypeError as e:
    print(e)
try:
    class D(C): pass
except TypeError as e:
    print(e)
`)
}

// TestTypesModuleImport checks the import machinery's view of _types.
func TestTypesModuleImport(t *testing.T) {
	checkSameAsCPython(t, `
import sys
import _types
print(sys.modules['_types'] is _types, type(_types).__name__)
from _types import *
print(sorted(n for n in globals() if n[0].isupper()))
try:
    _types.NoSuchType
except AttributeError as e:
    print(e)
_types.Foo = 1
del _types.Foo
`)
}
