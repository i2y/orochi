package gentest_test

import "testing"

// TestComprehensionLocals checks the locals of a frame that a comprehension
// has bound: what a called function sees in them, and what they are in the
// frame of a traceback, where the comprehension's handler has put the old
// values back.
func TestComprehensionLocals(t *testing.T) {
	kernelCompare(t, `
import sys
import comps

def locals_of(f):
    return sorted((k, v) for k, v in f.f_locals.items())

def show(name, *args):
    try:
        print(name, getattr(comps, name)(*args))
    except Exception as e:
        tb = e.__traceback__
        while tb is not None:
            if tb.tb_frame.f_code.co_filename.endswith('comps.py'):
                print(name, repr(e), tb.tb_frame.f_code.co_name, tb.tb_lineno, locals_of(tb.tb_frame))
            tb = tb.tb_next

def all_of_them():
    for xs in ([1, 2, 3], [4, 5], [5, 1], [1, 2.5], []):
        show('calls', xs)
        show('calls_shadow', 77, xs)
        show('calls_in_calls', xs)
        show('raises_caught', 77, xs, 0)
        show('raises_caught', 77, xs, 2)
        show('raises_index', xs, [0, 1, 7])
        show('shadow_unbound', xs, False)
        show('shadow_maybe', xs, True)

for _ in range(3):
    all_of_them()

helper = comps.helper
def hook(x):
    f = sys._getframe(1)
    print('hook', x, f.f_code.co_name, f.f_lineno, locals_of(f))
    if x == 2:
        # A local that the comprehension binds, written through the frame.
        f.f_locals['x'] = 10
    if x == 3:
        raise ValueError(x)
    return helper(x)
comps.helper = hook
all_of_them()
comps.helper = helper
all_of_them()
`)
}
