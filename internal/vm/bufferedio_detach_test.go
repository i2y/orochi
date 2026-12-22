package vm

import "testing"

// TestBufferedDetachInsideOperation: detach() inside a read of its own thread
// raises RuntimeError and leaves the reader as it is. A flush() that detaches
// does not crash close().
func TestBufferedDetachInsideOperation(t *testing.T) {
	checkSameAsCPython(t, `
import io
class Raw(io.BytesIO):
    todo = None
    def readinto(self, b):
        f, self.todo = self.todo, None
        if f:
            f()
        return super().readinto(b)
def show(name, f, *args):
    try:
        r = f(*args)
    except Exception as e:
        r = type(e).__name__
    print(name, r)
for name, args in ('read', (3,)), ('read1', (3,)), ('peek', ()), ('readline', ()):
    raw = Raw(b'01\n3456789' * 4)
    f = io.BufferedReader(raw, 8)
    raw.todo = f.detach
    show(name, getattr(f, name), *args)
    show('again', f.read)
raw = Raw(b'0123456789' * 4)
f = io.BufferedReader(raw, 8)
raw.todo = f.detach
show('needs raw again', f.read, 30)
class Flush(io.BufferedReader):
    def flush(self):
        if self.on:
            self.on = False
            self.detach()
f = Flush(io.BytesIO(b'abc'))
f.on = True
show('close', f.close)
f.on = False
`)
}
