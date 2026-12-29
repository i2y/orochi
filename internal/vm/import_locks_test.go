package vm

import "testing"

// TestImportLocksUnseen checks that no program sees the callbacks of importlib's locks
// (import_locks.go), that their work is done, and that containers that a program has
// put in place of importlib's are left to the callbacks.
func TestImportLocksUnseen(t *testing.T) {
	for _, tt := range []struct{ name, src, want string }{
		{"events", `
import colorsys, textwrap
events = []
sys.setprofile(lambda frame, event, arg: events.append(frame.f_code.co_name))
gc.collect()
sys.setprofile(None)
print({'cb', 'remove'} & set(events), B._module_locks, B._blocking_on.data)`, "set() {} {}\n"},
		{"the recursion limit", `
def at(n):
    if n: return at(n - 1)
    gc.collect()
    for i in range(100): pass
sys.setrecursionlimit(200)
for n in range(150, 200):
    B._lock_unlock_module('m%d' % n)
    try: at(n)
    except RecursionError: pass
sys.setrecursionlimit(1000)
gc.collect()
print(B._module_locks, B._blocking_on.data)`, "{} {}\n"},
		{"a lock that lives", `
lock = B._get_module_lock('m')
B._lock_unlock_module('n')
gc.collect()
print(list(B._module_locks), B._module_locks['m']() is lock)`, "['m'] True\n"},
		{"a lock in the place of a dead one", `
B._get_module_lock('m')
gc.disable()
first = B._module_locks['m']
B._module_locks['m'] = other = w.ref(B)
gc.collect()
print(first(), B._module_locks['m'] is other)`, "None True\n"},
		{"another dict", `
class D(dict):
    def __delitem__(self, key): print('del', key); super().__delitem__(key)
B._module_locks = D()
B._lock_unlock_module('m')
gc.collect()
print(B._module_locks)`, "del m\n{}\n"},
		{"an iteration", `
B._blocking_on._iterating.add(1)
B._lock_unlock_module('m')
gc.collect()
print(len(B._blocking_on._pending_removals) > 0, len(B._blocking_on.data))`, "True 1\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, errOut, status := runOrochi("import gc, sys, _frozen_importlib as B, _weakref as w\ngc.collect()" + tt.src)
			if out != tt.want || errOut != "" || status != 0 {
				t.Errorf("status %d, output %q, want %q\n%.600s", status, out, tt.want, errOut)
			}
		})
	}
}
