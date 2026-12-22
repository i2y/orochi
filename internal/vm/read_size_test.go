//go:build darwin || linux

package vm

import (
	"os"
	"testing"
	"unsafe"
)

// TestReadSize checks the memory that a read of a large size takes.
func TestReadSize(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const mb = 1 << 20
	check := func(size, want int) {
		t.Helper()
		if got := read_size(int(f.Fd()), size); got != want {
			t.Errorf("read_size(%d) = %d, want %d", size, got, want)
		}
	}
	check(100, 100)
	check(1<<40, mb)
	if err := f.Truncate(5 * mb); err != nil {
		t.Fatal(err)
	}
	check(1<<40, 5*mb)
	check(3*mb, 3*mb)
	if _, err := f.Seek(2*mb, 0); err != nil {
		t.Fatal(err)
	}
	check(1<<40, 3*mb)
	if _, err := f.Seek(9*mb, 0); err != nil {
		t.Fatal(err)
	}
	check(1<<40, mb)
	if got := read_size(-1, 1<<40); got != 1<<40 {
		t.Errorf("read_size of a descriptor that is not open = %d", got)
	}

	b := make([]byte, 4096)
	for _, n := range []int{0, 1, 2, 100, 3000, 3583} {
		if v := asBytes(bytesFromPart(b, n)).obSval; len(v) != n || n > 0 && unsafe.StringData(v) == &b[0] {
			t.Errorf("bytesFromPart(b, %d) keeps b", n)
		}
	}
	if v := asBytes(bytesFromPart(b, 4000)).obSval; len(v) != 4000 || unsafe.StringData(v) != &b[0] {
		t.Error("bytesFromPart(b, 4000) copies b")
	}
}

// TestReadLargeSizes reads files, pipes and raw streams of Python code with
// sizes far beyond what they hold.
func TestReadLargeSizes(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
import io, os, tempfile, random
d = tempfile.mkdtemp()
p = os.path.join(d, 'f')
data = random.Random(5).randbytes(1 << 16) * 40 + b'end'
with open(p, 'wb') as f: f.write(data)
N = 1 << 21, (1 << 21) + 5, 1 << 31, 1 << 33
def same(f, *a):
    r = f(*a)
    return r == data, len(r)
for n in N:
    with open(p, 'rb') as f: t(same, f.read, n); t(same, f.read, n); t(f.tell)
    with open(p, 'rb') as f: f.read(5); print(f.read(n) == data[5:], f.tell())
    with open(p, 'rb', 1000) as f: f.seek(1 << 20); print(f.read(n) == data[1 << 20:n + (1 << 20)])
    with open(p, 'rb', 1 << 20) as f: print(f.read(n) == data[:n])
    with open(p, 'rb', 0) as f: r = f.read(n); print(r == data[:n], f.read(n) == data[n:])
    with open(p, 'rb') as f: r = f.read1(n); print(r == data[:n], f.read(n) == data[n:])
    with open(p, 'r+b') as f: f.write(b'x'); print(f.read(n) == data[1:n + 1]); f.seek(0); f.write(data[:1])
    fd = os.open(p, os.O_RDONLY); print(os.read(fd, n) == data[:n], os.read(fd, n) == data[n:], len(os.read(fd, n))); os.close(fd)
    r, w = os.pipe(); os.write(w, b'abc'); t(os.read, r, n); os.write(w, b'abcd'); os.close(w)
    with open(r, 'rb') as f: t(f.read, n); t(f.read, n)
class Raw(io.RawIOBase):
    def __init__(self, parts): self.parts = parts
    def readable(self): return True
    def readinto(self, b):
        print(len(b))
        if not self.parts: return 0
        x = self.parts.pop(0)
        if x is None: return None
        b[:len(x)] = x
        return len(x)
for parts in [b'abc', b'de'], [b'abc', None, b'x'], [None], []:
    t(io.BufferedReader(Raw(list(parts))).read, 1 << 22)
    t(io.BufferedReader(Raw(list(parts))).read1, 1 << 22)
class Grow(io.FileIO):
    def readinto(self, b):
        print(len(b))
        return super().readinto(b)
with io.BufferedReader(Grow(p)) as f: t(same, f.read, 1 << 22)
os.remove(p)
os.rmdir(d)
`)
}
