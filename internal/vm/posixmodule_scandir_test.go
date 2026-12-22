//go:build darwin || linux

package vm

import "testing"

// TestPosixScandirShared checks that threads that share a scandir iterator
// get each entry once, and that one of them may close it while others read
// it, as in CPython.
func TestPosixScandirShared(t *testing.T) {
	checkSameAsCPython(t, `
import os, tempfile, threading
def run(funcs):
    barrier = threading.Barrier(len(funcs))
    errors = []
    def body(f):
        barrier.wait()
        try:
            f()
        except BaseException as e:
            errors.append(repr(e))
    threads = [threading.Thread(target=body, args=(f,)) for f in funcs]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    return errors
with tempfile.TemporaryDirectory() as d:
    names = [f'f{i}' for i in range(400)]
    for n in names:
        open(os.path.join(d, n), 'w').close()
    for i in range(10):
        got = []
        it = os.scandir(d)
        errors = run([lambda: got.extend([e.name for e in it])] * 8)
        print(i, sorted(got) == sorted(names), len(got), errors, list(it))
    for i in range(10):
        it = os.scandir(d)
        count = []
        errors = run([lambda: count.append(sum(1 for e in it))] * 4 + [it.close] * 3)
        print(i, sum(count) <= len(names), errors, list(it), it.close())
    # A descriptor of the directory: its position is back at the start.
    fd = os.open(d, os.O_RDONLY)
    for i in range(3):
        with os.scandir(fd) as it:
            next(it)
        with os.scandir(fd) as it:
            print(len(list(it)))
    os.close(fd)
`)
}
