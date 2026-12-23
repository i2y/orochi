package vm

import "testing"

// TestCallNonStringKeywords calls many callables with a dict of keywords
// whose keys are not all str: a callable that has a vectorcall refuses
// them (_PyStack_UnpackDict), and the tp_call of any other sees the dict as
// it is (_PyObject_Call of Objects/call.c).
func TestCallNonStringKeywords(t *testing.T) {
	checkSameAsCPython(t, `
import _asyncio, _io, ast, functools, collections, types, warnings
warnings.simplefilter('ignore')
class P:
    def __init__(self,*a,**k): pass
class M(type):
    def __call__(cls,*a,**k): return k
class Q(metaclass=M): pass
class C2:
    def __call__(self,*a,**k): return k
class E(Exception): pass
class N:
    def __new__(cls,*a,**k): return object.__new__(cls)
def f(**k): pass
class S(str): pass
for g in [ast.Name, ast.Name('x').__replace__, ast.AST, P, Q, C2(), E, N, f, C2().__call__, dict, list, int, functools.partial, functools.partial(f), functools.partial(dict),
          collections.OrderedDict, collections.Counter, types.SimpleNamespace, print, max, sorted, str.format, 'x'.format, 'x'.encode, type, object, set, frozenset, tuple, bytes, bytearray, _io.BytesIO, _io.StringIO, range, slice, Exception, OSError, ImportError, NameError, super, property, staticmethod, classmethod, enumerate, zip, map, types.MethodType(f,1), collections.deque, collections.namedtuple('A','b'), complex, float, bool, str, memoryview, reversed, open, compile, __import__, __build_class__, types.FunctionType, types.GenericAlias(dict,int), list[int], C2().__init__, P(1).__init__, dict().update, collections.OrderedDict().update, type('Z',(),{}), types.new_class, collections.ChainMap,
          _asyncio.Future, functools.lru_cache(dict), functools.lru_cache(f), staticmethod(dict), dict.__init__, object.__init__, int.__add__, dict.fromkeys, 'x'.__add__]:
    for kw in [{1: 2}, {'a': 1, 2: 3}, {S('a'): 1}, {'a': 1, frozenset(): 2, None: 3}]:
      for pos in [(), (1,), ([],)]:
        try: r=g(*pos, **kw); print(getattr(g,'__name__',type(g).__name__), pos, 'ok', type(r).__name__, r if isinstance(r, (dict, str)) else '')
        except BaseException as e: print(getattr(g,'__name__',type(g).__name__), pos, type(e).__name__, str(e)[:120])
`)
}
