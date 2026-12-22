package vm

import "testing"

// TestInterpModulesReplaced checks that _interpqueues and _interpreters
// raise SystemError when sys.modules has something else in the place of
// the modules that register their types. CPython crashes.
func TestInterpModulesReplaced(t *testing.T) {
	t.Parallel()
	checkChild(t, `
import sys, types
import _interpqueues as Q, _interpreters as I
def attempt(f, *args):
    try:
        return f(*args)
    except SystemError as e:
        return f'SystemError: {e}'
for bad in types.ModuleType('x'), 5:
    sys.modules['concurrent.interpreters._queues'] = bad
    q = Q.create(1, 2)
    print(attempt(Q.get, q))
    Q.put(q, 1)
    print(attempt(Q.put, q, 2))
    Q.destroy(q)
del sys.modules['concurrent.interpreters._queues']
from concurrent import interpreters
outer, inner = interpreters.create_queue(), interpreters.create_queue()
for name, value in ('_interpqueues', inner), ('_interpreters', memoryview(b'abc')):
    real = sys.modules[name]
    for bad in types.ModuleType('x'), 5:
        outer.put(value)
        sys.modules[name] = bad
        print(attempt(Q.get, outer.id))
        sys.modules[name] = real
outer.put(inner)
print(outer.get() == inner)
`, `SystemError: the exceptions of the queues are not registered
SystemError: the exceptions of the queues are not registered
SystemError: the exceptions of the queues are not registered
SystemError: the exceptions of the queues are not registered
SystemError: sys.modules['_interpqueues'] is not the _interpqueues module
SystemError: sys.modules['_interpqueues'] is not the _interpqueues module
SystemError: sys.modules['_interpreters'] is not the _interpreters module
SystemError: sys.modules['_interpreters'] is not the _interpreters module
True
`, "", 0)
}
