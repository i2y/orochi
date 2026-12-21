package vm

// Differential tests of the docstrings and text signatures of built-in
// types.

import "testing"

// TestBuiltinTypeMemberDocs checks the docstrings of the attributes of
// BaseException and super.
func TestBuiltinTypeMemberDocs(t *testing.T) {
	checkSameAsCPython(t, `
def show(f, *a, **k):
    try:
        print('ok', repr(f(*a, **k)))
    except BaseException as e:
        print(type(e).__name__, e)

for c in (BaseException, super):
    for n, d in sorted(c.__dict__.items()):
        if n != '__doc__':
            print(c.__name__, n, repr(getattr(d, '__doc__', None)), getattr(d, '__text_signature__', None))
`)
}

// TestInstanceMethodSignature checks the text signature of instancemethod,
// which only _testcapi gives to Python code.
func TestInstanceMethodSignature(t *testing.T) {
	const want = "instancemethod(function, /)\n--\n\nBind a function to a class."
	if got := PyInstanceMethod_Type.TpDoc; got != want {
		t.Errorf("doc = %q, want %q", got, want)
	}
}
