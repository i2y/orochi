package vm

import "testing"

// TestSuperNotInitialized checks a super object whose __init__ has not run. It
// checks orochi's own result: CPython 3.15.3 dereferences a null pointer.
func TestSuperNotInitialized(t *testing.T) {
	stdout, stderr, status := runOrochi(`
def t(f, *a):
    try: print(f(*a))
    except Exception as e: print(type(e).__name__, e)
class S(super): pass
for k in super, S:
    s = k.__new__(k)
    t(s.__get__, 3)
    t(s.__get__, None, int)
    t(getattr, s, 'x')
    class A: attr = s
    t(lambda: A().attr)
    print(s.__thisclass__, s.__self__, s.__self_class__, repr(s))
    s.__init__(bool)
    t(lambda: s.__get__(True).__add__(4))
`)
	const want = `RuntimeError super.__get__(): the super object is not initialized
<super: <class 'NULL'>, NULL>
AttributeError 'super' object has no attribute 'x'
RuntimeError super.__get__(): the super object is not initialized
None None None <super: <class 'NULL'>, NULL>
5
TypeError super() argument 1 must be type, not None
<super: <class 'NULL'>, NULL>
AttributeError 'S' object has no attribute 'x'
TypeError super() argument 1 must be type, not None
None None None <super: <class 'NULL'>, NULL>
5
`
	if status != 0 || stderr != "" || stdout != want {
		t.Errorf("exit status %d, stderr:\n%sstdout differs:\n%s", status, stderr, lineDiff(stdout, want))
	}
}
