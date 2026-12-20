// Differential tests of the static methods of static types in CPython
// 3.15, while most of the tree still compares with CPython 3.14.

package vm

import "testing"

// TestPy315StaticMethodOfStaticType checks what 3.15 gives the static
// methods that type_add_method makes: the function gets the module of the
// type, and PyStaticMethod_New copies __module__, __name__, __qualname__
// and __doc__ of the function into the staticmethod, as staticmethod()
// does for a Python function.
func TestPy315StaticMethodOfStaticType(t *testing.T) {
	checkSameAsCPython315(t, `
import array
for tp in (bytes, bytearray, str):
    sm = tp.__dict__['maketrans']
    print(tp.__name__, type(sm).__name__, sorted(vars(sm)))
    print(' ', sm.__module__, sm.__name__, sm.__qualname__, sm.__doc__ == tp.maketrans.__doc__)
    print(' ', tp.maketrans.__module__, tp.maketrans.__self__ is tp, sm.__func__ is tp.maketrans)
    sm.x = 1
    print(' ', sorted(vars(sm)), vars(tp.__dict__['maketrans']) is vars(sm))
    del sm.x
class C:
    @staticmethod
    def f():
        "doc"
print(sorted(vars(C.__dict__['f']).items()))
print(array.array.byteswap.__doc__)
`)
}
