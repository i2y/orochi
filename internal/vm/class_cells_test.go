package vm

import "testing"

// TestClassImplicitCellNamesSameAsCPython checks a class body's own uses of
// the names of its implicit cells, __classdict__ and
// __conditional_annotations__: they are names of the class namespace, as
// codegen_nameop takes the scope from the symbol table, while the
// annotations and the methods still read the cells, and an annotation scope
// loads __classdict__ through a free variable that the compiler adds when
// the symbol table has none (a class body that assigns the name).
func TestClassImplicitCellNamesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def t(label, src):
    ns = {}
    try:
        exec(src, ns)
        print(label, 'ok', {k: v for k, v in ns.items() if k in ('r', 'C')}.get('r'))
    except Exception as e:
        print(label, type(e).__name__, e)
t('read classdict', 'class C:\n    r = __classdict__\n')
t('read classdict2', 'class C:\n    x: int\n    r = __classdict__\n')
t('assign classdict', 'class C:\n    __classdict__ = 5\n    x: int\nr = C.__annotations__\n')
t('assign classdict generic', 'class C[T]:\n    __classdict__ = 5\n    x: T\nr = (C.__dict__.get("__classdict__"), C.__annotations__)\n')
t('read cond', 'class C:\n    if True:\n        x: int\n    r = __conditional_annotations__\n')
t('read cond2', 'class C:\n    if True:\n        x: int\n    r = sorted(__conditional_annotations__)\n')
t('assign cond', 'class C:\n    __conditional_annotations__ = 1\n    if True:\n        x: int = 1\nr = C.__annotations__\n')
t('assign cond after', 'class C:\n    if True:\n        y: str\n    __conditional_annotations__ = set()\nr = C.__annotations__\n')
t('del cond', 'class C:\n    __conditional_annotations__ = 1\n    del __conditional_annotations__\n    if True:\n        y: str\nr = C.__annotations__\n')
t('class __class__', 'class C:\n    __class__ = 3\n    def f(self): return __class__\nr = (C.__dict__["__class__"], C().f())\n')
t('class read __class__', 'class C:\n    def f(self): return __class__\n    r2 = 1\nr = C().f().__name__\n')
t('method reads classdict', 'class C:\n    x: int\n    def f(self):\n        return __classdict__\ntry:\n    r = type(C().f()).__name__\nexcept NameError as e:\n    r = str(e)\n')
t('annotation names classdict', 'class C:\n    x: __classdict__\na = C.__annotations__["x"]\nr = (type(a).__name__, a["__firstlineno__"], "x" in a)\n')
t('annotation names assigned classdict', 'class C:\n    __classdict__ = 5\n    x: __classdict__\nr = C.__annotations__\n')
t('annotation names cond', 'class C:\n    __conditional_annotations__ = "v"\n    if True:\n        x: __conditional_annotations__\nr = C.__annotations__\n')
t('module reads cond', 'if True:\n    z: int\nr = sorted(__conditional_annotations__)\n')
t('class global cond', 'class C:\n    if True:\n        x: int\n    def f(self):\n        return __conditional_annotations__\ntry:\n    C().f()\nexcept NameError as e:\n    r = str(e)\n')
t('generic method classdict', 'class C[T]:\n    x: T\n    def f(self):\n        return T\nr = (C.__annotations__, C().f())\n')
t('nested class cells', 'class C:\n    __classdict__ = 1\n    class D:\n        __classdict__ = 2\n        y: int\n    x: str\nr = (C.__annotations__, C.D.__annotations__, C.__dict__["__classdict__"], C.D.__dict__["__classdict__"])\n')
`)
	checkSameAsCPython(t, `
class C:
    __conditional_annotations__ = 1
    if True:
        x: int = 1
print(C.__annotations__ if hasattr(C, '__annotations__') else None)
class D:
    if True:
        y: str
    __conditional_annotations__ = set()
print(D.__annotations__)
`)
}

// TestModuleConditionalAnnotationsRebound checks a module that rebinds
// __conditional_annotations__ before a conditional annotation: SET_ADD
// raises TypeError for an object that is not a set (gh-154902), where
// CPython 3.14 crashed.
func TestModuleConditionalAnnotationsRebound(t *testing.T) {
	checkSameAsCPython(t, `
for src in ("__conditional_annotations__ = 1\nif True:\n    z: int\n",
            "__conditional_annotations__ = [0]\nif True:\n    z: int\n",
            "__conditional_annotations__ = 1\ndel __conditional_annotations__\nif True:\n    z: int\n",
            "__conditional_annotations__ = {5}\nif True:\n    z: int\nprint(sorted(__conditional_annotations__))\n"):
    try:
        exec(src, {})
    except Exception as e:
        print(type(e).__name__, e)
`)
}
