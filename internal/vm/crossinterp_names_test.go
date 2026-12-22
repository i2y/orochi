package vm

import "testing"

// interpLifePrologue is the start of programs that use interpreters: it
// defines step, which returns the result of a call or its
// exception, and th, which starts a thread.
const interpLifePrologue = `
import _interpreters as I, _interpqueues as Q, atexit, gc, threading, time
def step(f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
    except BaseException as e:
        return type(e).__name__, str(e)
    return 'ok', getattr(r, 'formatted', r)
def th(f, **kwargs):
    t = threading.Thread(target=f, **kwargs)
    t.start()
    return t
`

// TestInterpreterNamespaceLength shares values with an interpreter in a dict
// whose __len__ does not tell the truth.
func TestInterpreterNamespaceLength(t *testing.T) {
	checkChildSameAsCPython(t, interpLifePrologue+`
class D(dict):
    def __len__(self):
        return n
i = I.create()
for n in 0, 1, -1, 2**62:
    print(step(I.exec, i, '1', D(a=1)), step(I.set___main___attrs, i, D(a=1)))
I.destroy(i)
`)
}

// TestInterpreterNamespaceValueGone shares a dict with a name that is not
// found under its text. CPython puts a NULL into the dict of __main__ and
// crashes when something reads it.
func TestInterpreterNamespaceValueGone(t *testing.T) {
	checkChild(t, interpLifePrologue+`
class S(str):
    def __hash__(self):
        return 1
i = I.create()
print(step(I.set___main___attrs, i, {S('k'): 1, 'b': 2}), flush=True)
print(step(I.exec, i, 'print({**globals()}.get("k"), len(repr(globals())) > 10, flush=True)'))
I.destroy(i)
`, "('InterpreterError', 'failed to apply namespace to __main__')\nNone True\n('ok', None)\n", "", 0)
}
