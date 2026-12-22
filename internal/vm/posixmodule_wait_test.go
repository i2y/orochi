//go:build darwin || linux

package vm

import "testing"

// TestWaitWithReplacedStructRusage checks that os.wait3 and os.wait4 raise
// TypeError when resource.struct_rusage is not the type of the results.
// CPython crashes.
func TestWaitWithReplacedStructRusage(t *testing.T) {
	t.Parallel()
	checkChild(t, `
import os, resource, subprocess, sys, types
def child():
    p = subprocess.Popen(['/usr/bin/true'])
    p.returncode = 0
    return p.pid
real = resource.struct_rusage
class Few(tuple):
    n_fields = n_sequence_fields = 16
    n_unnamed_fields = 0
def attempt(bad):
    pid = child()
    resource.struct_rusage = bad
    try:
        os.wait4(pid, 0)
    except TypeError as e:
        print('wait4', e)
    pid = child()
    try:
        os.wait3(0)
    except TypeError as e:
        print('wait3', e)
    finally:
        resource.struct_rusage = real
for bad in 5, None, len, int, Few, os.terminal_size:
    attempt(bad)
sys.modules['resource'] = types.SimpleNamespace(struct_rusage='x')
pid = child()
try:
    os.wait4(pid, 0)
except TypeError as e:
    print(e)
sys.modules['resource'] = resource
pid = child()
print(os.wait4(pid, 0)[1], type(os.wait4(child(), 0)[2]) is real)
`, `wait4 resource.struct_rusage must be a type, not int
wait3 resource.struct_rusage must be a type, not int
wait4 resource.struct_rusage must be a type, not NoneType
wait3 resource.struct_rusage must be a type, not NoneType
wait4 resource.struct_rusage must be a type, not builtin_function_or_method
wait3 resource.struct_rusage must be a type, not builtin_function_or_method
wait4 Missed attribute 'n_fields' of type int
wait3 Missed attribute 'n_fields' of type int
wait4 Few is not a struct sequence type
wait3 Few is not a struct sequence type
wait4 resource.struct_rusage must have 16 fields, not 2
wait3 resource.struct_rusage must have 16 fields, not 2
resource.struct_rusage must be a type, not str
0 True
`, "", 0)
}
