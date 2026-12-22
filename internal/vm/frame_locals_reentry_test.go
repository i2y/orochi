package vm

import "testing"

// TestFrameLocalsKeyEndsFrame checks an assignment through frame.f_locals
// whose key has an __eq__ that lets the function of the frame return: the
// value goes to the frame object, and not to a local variable of the function
// that runs next.
func TestFrameLocalsKeyEndsFrame(t *testing.T) {
	stdout, stderr, status := runOrochi(`
import sys, threading
class Key(str):
    __hash__ = str.__hash__
    def __eq__(self, other):
        r = str.__eq__(self, other)
        if r and hook: hook.pop()()
        return r
hook = []

def gen(x):
    yield 1
    yield 2
g = gen('old'); next(g)
proxy = g.gi_frame.f_locals
hook.append(lambda: list(g))
proxy[Key('x')] = 'new'
print(proxy['x'], dict(proxy))

go, inside, ended, finish = [threading.Event() for _ in range(4)]
frames, out = [], []
def first():
    x = 'local of first'
    frames.append(sys._getframe()); inside.set(); go.wait(30)
def second():
    y = 'local of second'
    ended.set(); finish.wait(30)
    return y
def run(): first(); out.append(second())
t = threading.Thread(target=run); t.start(); inside.wait(30)
proxy = frames[0].f_locals
hook.append(lambda: (go.set(), ended.wait(30)))
proxy[Key('x')] = 'new'
finish.set(); t.join()
print(out, proxy['x'])
`)
	const want = "new {'x': 'new'}\n['local of second'] new\n"
	if status != 0 || stderr != "" || stdout != want {
		t.Errorf("exit status %d, stderr:\n%sstdout differs:\n%s", status, stderr, lineDiff(stdout, want))
	}
}
