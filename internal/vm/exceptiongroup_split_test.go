// Tests of except* with an exception group whose split() is overridden. They
// check orochi's own results: CPython does not check the items of the tuple
// that split() returned, so there is nothing to compare with.

package vm

import "testing"

// TestExceptStarSplitItems checks that an except* clause raises TypeError
// when split() returns a tuple with an item that is neither an exception nor
// None, and that it takes exceptions and None as before.
func TestExceptStarSplitItems(t *testing.T) {
	stdout, stderr, status := runOrochi(`
class G(ExceptionGroup):
    def split(self, matcher): return RESULT
class NotAnException:
    __traceback__ = __context__ = __cause__ = 1
def t(result):
    global RESULT
    RESULT = result
    try:
        try: raise G('g', [ValueError(1), KeyError(2)])
        except* ValueError as e: print('caught', repr(e))
    except BaseException as e: print(type(e).__name__, e)
    else: print('no exception')
for bad in 3, 2.5, 'abc', b'', (), [], int, ValueError, NotAnException(), 10**30:
    t((None, bad))
    t((bad, None))
t((ValueError(1), 3))
t((3, ValueError(1)))
t((None, None))
t((None, None, 3))
t((None, ExceptionGroup('rest', [KeyError(2)])))
t((None, KeyError(2)))
t((ExceptionGroup('match', [ValueError(1)]), None))
t((ValueError(1), None))
`)
	want := ""
	for _, name := range []string{"int", "float", "str", "bytes", "tuple", "list", "type", "type", "NotAnException", "int"} {
		line := "TypeError G.split must return a tuple of exceptions or None, not " + name + "\n"
		want += line + line
	}
	want += `TypeError G.split must return a tuple of exceptions or None, not int
TypeError G.split must return a tuple of exceptions or None, not int
no exception
no exception
ExceptionGroup rest (1 sub-exception)
KeyError 2
caught ExceptionGroup('match', [ValueError(1)])
no exception
caught ValueError(1)
no exception
`
	if stdout != want {
		t.Errorf("stdout differs:\n%s", lineDiff(stdout, want))
	}
	if stderr != "" || status != 0 {
		t.Errorf("stderr %q, exit status %d", stderr, status)
	}
}
