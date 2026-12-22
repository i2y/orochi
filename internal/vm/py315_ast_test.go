package vm

// Differential tests of the CPython 3.15 run-time behavior of the AST node
// classes: their constructor, copy.replace, pickling and the abstract node
// classes. Every program runs with orochi and with CPython 3.15 and their
// standard output, standard error and exit status must be the same.

import "testing"

func TestPy315ASTConstructorMissingFields(t *testing.T) {
	checkSameAsCPython(t, `
import ast

def show(label, f):
    try:
        f()
    except Exception as e:
        print(label, type(e).__name__ + ':', e)
    else:
        print(label, 'ok')

# One, two and three required fields, in the order of _fields.
show('one', lambda: ast.Name())
show('two', lambda: ast.Attribute())
show('three', lambda: ast.BinOp())
`)
}

func TestPy315ASTConstructorKeywords(t *testing.T) {
	checkSameAsCPython(t, `
import ast

def show(label, f):
    try:
        f()
    except Exception as e:
        print(label, type(e).__name__ + ':', e)
    else:
        print(label, 'ok')

class MyName(ast.Name):
    pass

for cls in (ast.Name, MyName):
    show(cls.__name__ + ' unknown', lambda cls=cls: cls('x', foo=1))
    show(cls.__name__ + ' twice', lambda cls=cls: cls('x', id='y'))
`)
}

func TestPy315ASTConstructorFieldTypes(t *testing.T) {
	checkSameAsCPython(t, `
import ast

class Typed(ast.AST):
    _fields = ('a', 'b', 'c')
    _field_types = {'a': int, 'c': int | None}

try:
    Typed()
except Exception as e:
    print(type(e).__name__ + ':', e)
else:
    print('ok')
`)
}

func TestPy315ASTAbstractTypes(t *testing.T) {
	checkSameAsCPython(t, `
import _ast
import ast
import warnings

def instantiate(cls):
    with warnings.catch_warnings(record=True) as caught:
        warnings.simplefilter('always')
        try:
            obj = cls()
        except Exception as e:
            print(cls.__name__, 'error', type(e).__name__ + ':', e)
        else:
            print(cls.__name__, 'ok', type(obj).__name__)
    print(cls.__name__, 'warnings',
          [(type(w.message).__name__, str(w.message)) for w in caught])

for cls in (ast.AST, ast.expr, ast.expr_context):
    instantiate(cls)

for cls in (ast.AST, ast.mod, ast.stmt, ast.expr, ast.expr_context,
            ast.boolop, ast.operator, ast.unaryop, ast.cmpop,
            ast.excepthandler, ast.pattern, ast.type_ignore,
            ast.type_param, ast.Name, ast.Load, int):
    print(cls.__name__, _ast._is_abstract(cls))
print('object', _ast._is_abstract(object()))
print('none', _ast._is_abstract(None))
`)
}

func TestPy315ASTCopyReplace(t *testing.T) {
	checkSameAsCPython(t, `
import ast
import copy

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', e)
    else:
        print(label, '=', r)

n = ast.Name('x', ast.Store(), lineno=1, col_offset=2)
show('valid', lambda: sorted((k, repr(v)) for k, v in vars(copy.replace(n, id='y', ctx=ast.Load(), lineno=7)).items()))
show('unknown', lambda: copy.replace(n, foo=1))
m = ast.Name.__new__(ast.Name)
show('missing', lambda: copy.replace(m))
show('missing given', lambda: sorted((k, repr(v)) for k, v in vars(copy.replace(m, id='z', ctx=ast.Load())).items()))
`)
}

func TestPy315ASTPickleAndDeepcopy(t *testing.T) {
	checkSameAsCPython(t, `
import ast
import copy
import pickle

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', e)
    else:
        print(label, '=', r)

n = ast.Name('x', ast.Store(), lineno=1, col_offset=2)
nodes = [
    ('name', n),
    ('module', ast.Module(body=[ast.Expr(ast.Constant(1, lineno=1), lineno=1)],
                          type_ignores=[])),
    ('empty', ast.Name.__new__(ast.Name)),
]
for label, node in nodes:
    def unpickle(node=node):
        x = pickle.loads(pickle.dumps(node))
        return type(x).__name__, sorted(vars(x).items())
    def deepcopy_node(node=node):
        x = copy.deepcopy(node)
        return type(x).__name__, sorted(vars(x).items())
    show('pickle ' + label, unpickle)
    show('deepcopy ' + label, deepcopy_node)
`)
}

func TestPy315ASTCompileFuncType(t *testing.T) {
	checkSameAsCPython(t, `
import _ast
import ast

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', e)
    else:
        print(label, '=', r)

loc = {'lineno': 1, 'col_offset': 0, 'end_lineno': 1, 'end_col_offset': 1}
ft = ast.FunctionType(
    argtypes=[ast.Name('int', ast.Load(), **loc)],
    returns=ast.Name('str', ast.Load(), **loc))
show('compile', lambda: repr(compile(ft, '<t>', 'func_type', _ast.PyCF_ONLY_AST)))
show('wrong node', lambda: compile(ast.Module([], []), '<t>', 'func_type', _ast.PyCF_ONLY_AST))
`)
}

func TestPy315ASTReprMissingFieldsAttribute(t *testing.T) {
	checkSameAsCPython(t, `
import ast

class M(type):
    def __getattribute__(cls, name):
        if name == '_fields':
            raise AttributeError(name)
        return super().__getattribute__(name)

class X(ast.AST, metaclass=M):
    pass

def show(label, f):
    try:
        print(label, '=', f())
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', e)

x = X.__new__(X)
show('reduce', lambda: x.__reduce__())
show('repr', lambda: repr(x))
`)
}

// TestASTTypeIsMutable sets and deletes the attributes of ast.AST, which
// CPython makes with PyType_FromSpec without Py_TPFLAGS_IMMUTABLETYPE.
func TestASTTypeIsMutable(t *testing.T) {
	checkSameAsCPython(t, `
import ast, warnings, pickle, copy
warnings.simplefilter('ignore')
print(ast.AST, repr(ast.AST.__module__), ast.AST.__flags__ & ~(1 << 12))
ast.AST.extra = 5
print(ast.Name.extra, ast.Name('x').extra)
del ast.AST.extra
print(hasattr(ast.Name, 'extra'))
def show(f):
    try:
        print(f())
    except Exception as e:
        print(type(e).__name__, e)
old = ast.AST._fields
del ast.AST._fields
show(lambda: ast.AST(arg1=123))
show(lambda: ast.AST())
show(lambda: ast.Name('x').id)
ast.AST._fields = ('a', 'b')
show(lambda: vars(ast.AST(1, b=2)))
show(lambda: ast.AST(1, 2, 3))
ast.AST._fields = 5
show(lambda: ast.AST())
ast.AST._fields = old
old = ast.AST._attributes
del ast.AST._attributes
show(lambda: ast.AST(x=1))
ast.AST._attributes = old
class Node(ast.AST):
    _fields = ('p', 'q')
n = Node(1, q=2)
print(vars(pickle.loads(pickle.dumps(ast.Name('x')))), vars(copy.copy(n)), n.__reduce__()[1:])
print(ast.AST.__weakrefoffset__, ast.AST.__dictoffset__, ast.AST.__basicsize__)
show(lambda: setattr(ast.AST, '__name__', 'X') or ast.AST)
`)
}
