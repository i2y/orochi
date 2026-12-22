package vm

import "testing"

// TestStructSequenceTypeSizesChanged checks that a struct sequence type
// whose n_fields and the like Python code changed raises an exception,
// where the interpreter died. CPython writes past the fields.
func TestStructSequenceTypeSizesChanged(t *testing.T) {
	t.Parallel()
	checkChild(t, `
import grp, os, pwd, resource, time
old = os.stat('/')
def attempt(f):
    try:
        f()
        return 'ok'
    except Exception as e:
        return f'{type(e).__name__}: {e}'
CASES = [
    (os.stat_result, lambda: os.stat('/')),
    (os.stat_result, lambda: os.stat_result(range(10))),
    (os.stat_result, old.__reduce__),
    (os.terminal_size, lambda: os.terminal_size((1, 2))),
    (os.terminal_size, lambda: os.terminal_size((1, 2)).__replace__(lines=3)),
    (time.struct_time, lambda: time.gmtime(0)),
    (resource.struct_rusage, lambda: resource.getrusage(resource.RUSAGE_SELF)),
    (pwd.struct_passwd, lambda: pwd.getpwuid(0)),
    (grp.struct_group, lambda: grp.getgrgid(0)),
]
for tp, f in CASES:
    seen = set()
    for name in 'n_fields', 'n_sequence_fields', 'n_unnamed_fields':
        real = getattr(tp, name)
        for value in 0, 1, 2, 30, -1, 2**60, 2**70, 'a':
            if value == real:
                continue
            setattr(tp, name, value)
            seen.add(attempt(f).partition(':')[0])
        setattr(tp, name, real)
        assert attempt(f) == 'ok'
    print(tp.__name__, sorted(seen))
os.stat_result.n_fields = 3
print(attempt(lambda: os.stat('/')))
del os.stat_result.n_fields
print(attempt(lambda: os.stat('/')))
`, `stat_result ['OverflowError', 'RuntimeError', 'TypeError', 'ok']
stat_result ['OverflowError', 'RuntimeError', 'TypeError']
stat_result ['OverflowError', 'RuntimeError', 'TypeError', 'ok']
terminal_size ['OverflowError', 'RuntimeError', 'TypeError']
terminal_size ['OverflowError', 'RuntimeError', 'TypeError']
struct_time ['OverflowError', 'RuntimeError', 'TypeError', 'ok']
struct_rusage ['OverflowError', 'RuntimeError', 'TypeError', 'ok']
struct_passwd ['OverflowError', 'RuntimeError', 'TypeError', 'ok']
struct_group ['OverflowError', 'RuntimeError', 'TypeError', 'ok']
RuntimeError: attribute 'n_fields' of type os.stat_result was changed
TypeError: Missed attribute 'n_fields' of type os.stat_result
`, "", 0)
}
