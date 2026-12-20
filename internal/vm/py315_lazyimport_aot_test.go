package vm_test

// The AOT variant of the lazy inline-cache tests of
// py315_lazyimport_test.go; see TestPy315LazyCacheLoadGlobal there.

import "testing"

func TestPy315LazyCacheAOTLoadGlobal(t *testing.T) {
	// The recursion of the compiled fib reads the global fib through the
	// AOT inline cache. Rebinding it to a lazy object must invalidate the
	// cache: the compiled run reifies like the interpreted one, and the
	// resolved module is not callable.
	aotCompare(t, `
import os, sys, tempfile
d = tempfile.mkdtemp()
with open(os.path.join(d, 'lazmod_a.py'), 'w') as fp:
    fp.write('x = 42\n')
sys.path.insert(0, d)
real = aotmod.fib
print('warm:', real(10))
lazy import lazmod_a
aotmod.fib = globals()['lazmod_a']
try:
    real(3)
except TypeError as e:
    print('1:', type(e).__name__, str(e)[:40])
finally:
    aotmod.fib = real
print('2:', real(5))
`)
}
