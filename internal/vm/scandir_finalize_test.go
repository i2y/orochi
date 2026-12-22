//go:build darwin || linux

package vm

import "testing"

// TestScandirIteratorFinalizer compares the finalizer of the iterator of
// os.scandir: the ResourceWarning of an iterator dropped while it is open,
// and __del__.
func TestScandirIteratorFinalizer(t *testing.T) {
	checkSameAsCPython(t, `
import gc, os, re, sys, tempfile, warnings
def caught(f):
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter('always')
        f()
        gc.collect()
    print([(x.category.__name__, re.sub('0x[0-9a-f]+', '0x', str(x.message))) for x in w])
with tempfile.TemporaryDirectory() as d:
    for name in 'abc':
        open(os.path.join(d, name), 'w').close()
    def drop():
        it = os.scandir(d)
        next(it)
    def finish():
        list(os.scandir(d))
    def close():
        it = os.scandir(d)
        next(it)
        it.close()
    def leave():
        with os.scandir(d) as it:
            next(it)
    def fd():
        n = os.open(d, os.O_RDONLY)
        it = os.scandir(n)
        next(it)
        del it
        gc.collect()
        print(len(os.listdir(n)))
        os.close(n)
    def delete():
        it = os.scandir(d)
        print(it.__del__())
        print(list(it), it.__del__())
    for f in (drop, finish, close, leave, fd, delete):
        print(f.__name__)
        caught(f)
    # The descriptors of the dropped iterators are closed.
    n = os.open(d, os.O_RDONLY)
    os.close(n)
    with warnings.catch_warnings():
        warnings.simplefilter('ignore')
        for i in range(50):
            drop()
        gc.collect()
    m = os.open(d, os.O_RDONLY)
    os.close(m)
    print(m == n)
print(type(os.scandir('/')).__dict__['__del__'].__doc__)
`)
}
