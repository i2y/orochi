package vm

import "testing"

// Differential tests of the CPython 3.15 behavior of funcobject.c, run
// against the 3.15 reference through checkSameAsCPython315
// (internal/vm/programs_test.go).

// TestPy315FuncDocModuleGetsets covers the move of function __doc__ and
// __module__ from members to getset descriptors of 3.15: the descriptor
// types change, and reading after deletion gives None.
func TestPy315FuncDocModuleGetsets(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

def f():
    "docstring"
    pass

print('doc-descr-type', type(type(f).__dict__['__doc__']).__name__)
print('module-descr-type', type(type(f).__dict__['__module__']).__name__)
print('doc-initial', f.__doc__)
print('module-initial', f.__module__)

def read_after_del(g, attr):
    delattr(g, attr)
    return getattr(g, attr)
show('doc-after-del', lambda: read_after_del(f, '__doc__'))
g = lambda: None
show('module-after-del', lambda: read_after_del(g, '__module__'))

# setting to arbitrary objects still works
def h():
    pass
h.__doc__ = 42
print('doc-set-int', h.__doc__)
h.__module__ = 42
print('module-set-int', h.__module__)
del h.__doc__
print('doc-del-set-int', h.__doc__)
h.__doc__ = 'again'
print('doc-reset', h.__doc__)
`)
}

// TestPy315ClassmethodNew covers the 3.15 rework of classmethod.__new__
// and staticmethod.__new__: they parse their arguments themselves, so
// __new__ without the callable is a TypeError, and __new__ with it makes
// an initialized object.
func TestPy315ClassmethodNew(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

def f():
    pass

show('cm-noargs', lambda: classmethod())
show('cm-new-noargs', lambda: classmethod.__new__(classmethod))
show('cm-new-f-name', lambda: classmethod.__new__(classmethod, f).__func__.__name__)
show('cm-twoargs', lambda: classmethod(f, f))
show('cm-kwarg', lambda: classmethod(f, x=1))
show('cm-new-kwarg', lambda: classmethod.__new__(classmethod, f, x=1))
show('sm-noargs', lambda: staticmethod())
show('sm-new-noargs', lambda: staticmethod.__new__(staticmethod))
show('sm-new-f-name', lambda: staticmethod.__new__(staticmethod, f).__func__.__name__)

# repr of a properly made one
cm = classmethod(f)
print('cm-repr', repr(cm)[:20])
print('cm-func', cm.__func__ is f)

# subclass creation goes through the same path
class MyCM(classmethod):
    pass
show('cm-sub-noargs', lambda: MyCM())
show('cm-sub-f', lambda: MyCM(f).__func__.__name__)

# re-init rebinds the callable
cm2 = classmethod(f)
def f2():
    pass
cm2.__init__(f2)
print('cm-reinit', cm2.__func__.__name__)
# re-init with the same callable does not rewrap
cm3 = classmethod(f)
cm3.x = 'kept'
cm3.__init__(f)
print('cm-reinit-same', cm3.__func__ is f, cm3.x)

# staticmethod re-init
sm = staticmethod(f)
sm.__init__(f2)
print('sm-reinit', sm.__func__.__name__)
`)
}

// TestPy315FuncAnnotate covers the annotation messages of 3.15's
// funcobject.c: the __annotate__ result validation and the reentrancy of
// the annotations computation.
func TestPy315FuncAnnotate(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

def f():
    pass

# a non-dict annotate result
f.__annotate__ = lambda fmt: [1]
show('annotate-nondict', lambda: f.__annotations__)

def g():
    pass
g.__annotate__ = lambda fmt: 42
show('annotate-int', lambda: g.__annotations__)

# an annotate that replaces the annotations during the call wins
def h():
    pass
def ann(fmt):
    h.__annotations__ = {'winner': int}
    return {'loser': str}
h.__annotate__ = ann
print('annotate-reentrant', h.__annotations__)

# deleting annotations recreates an empty dict
def a(x: int) -> str:
    pass
print('ann-initial-keys', sorted(a.__annotations__))
del a.__annotations__
print('ann-after-del', a.__annotations__)
del a.__annotations__
print('ann-after-del2', a.__annotations__)

# annotate deletion and type errors
show('del-annotate', lambda: delattr(a, '__annotate__'))
show('annotate-noncallable', lambda: setattr(a, '__annotate__', 42))

# type params deletion
show('del-typeparams', lambda: delattr(a, '__type_params__'))
show('set-typeparams-int', lambda: setattr(a, '__type_params__', 42))
print('typeparams-default', a.__type_params__)
`)
}
