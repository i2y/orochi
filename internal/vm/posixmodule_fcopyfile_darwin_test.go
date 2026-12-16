package vm

import "testing"

// TestFcopyfile compares posix._fcopyfile, and shutil's use of it, with
// CPython's on macOS.
func TestFcopyfile(t *testing.T) {
	checkPosixProgram(t, `
import shutil, hashlib
print(shutil._HAS_FCOPYFILE, posix._COPYFILE_DATA)
print(hasattr(posix, '_fcopyfile'), posix._fcopyfile.__doc__)
data = bytes(range(256)) * 16384 + b'tail'
src = D + '/src'
empty = D + '/empty'
with open(src, 'wb') as f:
    f.write(data)
open(empty, 'wb').close()
for name, fn in (('copyfile', shutil.copyfile), ('copy', shutil.copy), ('copy2', shutil.copy2)):
    for label, s in (('big', src), ('empty', empty)):
        dst = D + '/dst_' + name + '_' + label
        r = fn(s, dst)
        with open(dst, 'rb') as f:
            got = f.read()
        with open(s, 'rb') as f:
            want = f.read()
        print(name, label, r == dst, got == want, len(got), hashlib.md5(got).hexdigest())
# direct calls
fi = posix.open(src, posix.O_RDONLY)
fo = posix.open(D + '/direct', posix.O_WRONLY | posix.O_CREAT | posix.O_TRUNC, 0o644)
print(posix._fcopyfile(fi, fo, posix._COPYFILE_DATA))
posix.close(fo)
print(open(D + '/direct', 'rb').read() == data)
show('badfd', posix._fcopyfile, 9999, fi, posix._COPYFILE_DATA)
fo = posix.open(D + '/direct2', posix.O_WRONLY | posix.O_CREAT | posix.O_TRUNC, 0o644)
show('badfd2', posix._fcopyfile, fi, 9999, posix._COPYFILE_DATA)
show('negfd', posix._fcopyfile, -1, fo, posix._COPYFILE_DATA)
dfd = posix.open(D, posix.O_RDONLY)
show('dirsrc', posix._fcopyfile, dfd, fo, posix._COPYFILE_DATA)
show('dirdst', posix._fcopyfile, fi, dfd, posix._COPYFILE_DATA)
show('badflags', posix._fcopyfile, fi, fo, 1 << 20)
posix.close(fo)
show('closed', posix._fcopyfile, fi, fo, posix._COPYFILE_DATA)
show('str', posix._fcopyfile, 'a', fi, 8)
show('float', posix._fcopyfile, fi, 1.5, 8)
show('none', posix._fcopyfile, fi, fi, None)
show('big', posix._fcopyfile, 1 << 40, fi, 8)
show('few', posix._fcopyfile, fi, fi)
show('many', posix._fcopyfile, fi, fi, 8, 0)
show('kw', posix._fcopyfile, fi, fi, flags=8)
show('none0', posix._fcopyfile)
`, nil)
}
