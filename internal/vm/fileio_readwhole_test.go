package vm

import "testing"

// TestReadWholeFile: reading a file to its end gives the bytes of the file, for
// sizes around those of the buffers, from any position, and os.read gives those
// that there are.
func TestReadWholeFile(t *testing.T) {
	checkSameAsCPython(t, `
import os, tempfile
with tempfile.TemporaryDirectory() as d:
    p = os.path.join(d, "f")
    for size in (0, 1, 2, 7, 8, 9, 100, 8191, 8192, 8193, 65535, 65536, 65537, 200000):
        data = bytes(i * 7 % 251 for i in range(size))
        with open(p, "wb") as f:
            f.write(data)
        with open(p, "rb", buffering=0) as f:
            a = f.read()
            b = f.read()
        with open(p, "rb") as f:
            c = f.read()
        with open(p, "rb", buffering=0) as f:
            f.seek(size // 2)
            e = f.readall()
        fd = os.open(p, os.O_RDONLY)
        g = os.read(fd, size + 1)
        h = os.read(fd, 10)
        os.lseek(fd, 0, 0)
        i = os.read(fd, size * 3 + 5)
        os.close(fd)
        print(size, a == data, b, c == data, e == data[size // 2:], g == data, h, i == data,
              hash(a) == hash(data), len(a), len(g))
    # A file that grows after it was opened.
    with open(p, "wb") as f:
        f.write(b"x" * 1000)
    with open(p, "rb", buffering=0) as f:
        with open(p, "ab") as more:
            more.write(b"y" * 100000)
        r = f.read()
        print(len(r), r[:2], r[-2:], r.count(b"y"))
`)
}
