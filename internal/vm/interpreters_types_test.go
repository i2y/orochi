package vm

import "testing"

// TestInterpreterCallArgumentTypes checks that the arguments of a call in
// another interpreter that __reduce__ makes something else than a tuple
// and a dict raise TypeError. CPython crashes.
func TestInterpreterCallArgumentTypes(t *testing.T) {
	t.Parallel()
	checkChild(t, `
import _interpreters
class T(tuple):
    def __reduce__(self):
        return int, ('5',)
class D(dict):
    def __reduce__(self):
        return list, ((1, 2),)
class T2(tuple):
    def __reduce__(self):
        return tuple, (('11',),)
class D2(dict):
    def __reduce__(self):
        return dict, ([('base', 2)],)
i = _interpreters.create()
def call(args, kwargs):
    res = _interpreters.call(i, int, args, kwargs)
    print(type(args).__name__, type(kwargs).__name__, res[0], res[1] and res[1].formatted)
call(T((1,)), {})
call(('1',), D(base=2))
call(T2((1,)), D2(a=2))
_interpreters.destroy(i)
`, `T dict None TypeError: argument list must be a tuple, not int
tuple D None TypeError: keyword list must be a dictionary, not list
T2 D2 3 None
`, "", 0)
}
