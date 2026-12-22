package vm

// Differential tests of the types of object.go: NoneType and
// NotImplementedType.

import "testing"

// TestNoneTypePatternAndSignature checks that a class pattern of NoneType takes
// no positional sub-pattern, and the text signatures of the two types.
func TestNoneTypePatternAndSignature(t *testing.T) {
	checkSameAsCPython(t, `
def show(f, *a, **k):
    try:
        print('ok', repr(f(*a, **k)))
    except BaseException as e:
        print(type(e).__name__, e)

N = type(None)
NI = type(NotImplemented)
for c in (N, NI):
    print(c.__text_signature__, repr(c.__doc__))

def one(v, c):
    match v:
        case c(x): return x
    return 'no match'
def none(v, c):
    match v:
        case c(): return 'match'
    return 'no match'
def keyword(v, c):
    match v:
        case c(__class__=x): return x
    return 'no match'
for f in (one, none, keyword):
    for v in (None, 3, NotImplemented):
        for c in (N, NI, int):
            show(f, v, c)
for c in (N, NI):
    show(c)
    show(c, 1)
    show(c, a=1)
`)
}
