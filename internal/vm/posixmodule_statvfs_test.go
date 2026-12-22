//go:build darwin || linux

package vm

import "testing"

// TestPosixStatvfs compares statvfs and fstatvfs with CPython's: all items
// but the counts of free blocks and files, which change.
func TestPosixStatvfs(t *testing.T) {
	checkPosixProgram(t, posixDocs+`
import stat
posix.chdir(D)
docs('statvfs', 'fstatvfs')
def vfs(f, *args, **kw):
    r = f(*args, **kw)
    fixed = [r.f_bsize, r.f_frsize, r.f_blocks, r.f_flag, r.f_namemax, r.f_fsid]
    ok = [0 <= r.f_bavail <= r.f_bfree <= r.f_blocks, 0 <= r.f_favail <= r.f_ffree <= r.f_files]
    return type(r).__name__, type(r).__module__, len(r), fixed, ok, [type(i).__name__ for i in r]
fd = posix.open('f', posix.O_RDWR | posix.O_CREAT)
posix.symlink('f', 'l')
posix.symlink('none', 'dangling')
for p in ('.', '/', 'f', 'l', D, D.encode(), '/dev', '/dev/null', fd):
    show('statvfs %r' % (p if p != fd and p != D and p != D.encode() else type(p)), vfs, posix.statvfs, p)
show('statvfs keyword', vfs, posix.statvfs, path='.')
show('fstatvfs', vfs, posix.fstatvfs, fd)
show('same', lambda: vfs(posix.statvfs, 'f') == vfs(posix.fstatvfs, fd))
show('fsid', lambda: len({posix.statvfs('.').f_fsid, posix.fstatvfs(fd).f_fsid}))
class P:
    def __fspath__(self):
        return '.'
show('statvfs pathlike', vfs, posix.statvfs, P())
show('statvfs missing', posix.statvfs, 'nope')
show('statvfs missing bytes', posix.statvfs, b'nope')
show('statvfs dangling', posix.statvfs, 'dangling')
show('statvfs empty', posix.statvfs, '')
show('statvfs under a file', posix.statvfs, 'f/x')
show('statvfs -1', posix.statvfs, -1)
show('statvfs bad fd', posix.statvfs, 9999)
show('statvfs big fd', posix.statvfs, 2**40)
show('statvfs nul', posix.statvfs, 'a\0b')
show('statvfs None', posix.statvfs, None)
show('statvfs float', posix.statvfs, 1.5)
show('statvfs none', posix.statvfs)
show('statvfs two', posix.statvfs, '.', '.')
show('fstatvfs bad fd', posix.fstatvfs, 9999)
show('fstatvfs -1', posix.fstatvfs, -1)
show('fstatvfs str', posix.fstatvfs, '.')
show('fstatvfs none', posix.fstatvfs)
show('fstatvfs keyword', lambda: posix.fstatvfs(fd=fd))
show('supports fd', lambda: 'HAVE_FSTATVFS' in posix._have_functions)
`, nil)
}

// TestPosixPathconf compares pathconf, fpathconf, confstr and their tables
// with CPython's.
func TestPosixPathconf(t *testing.T) {
	checkPosixProgram(t, posixDocs+`
posix.chdir(D)
docs('pathconf', 'fpathconf', 'confstr', 'sysconf')
fd = posix.open('f', posix.O_RDWR | posix.O_CREAT)
dfd = posix.open('.', posix.O_RDONLY)
r, w = posix.pipe()
posix.symlink('f', 'l')
posix.symlink('none', 'dangling')
show('pathconf_names', lambda: posix.pathconf_names)
show('confstr_names', lambda: posix.confstr_names)
show('sysconf_names', lambda: posix.sysconf_names)
for name in posix.pathconf_names:
    for p in ('.', 'f', 'l', '/dev/null', '/', 'nope', 'dangling', 'f/x', ''):
        show('pathconf %r %s' % (p, name), posix.pathconf, p, name)
    show('pathconf fd ' + name, posix.pathconf, fd, name)
    show('fpathconf file ' + name, posix.fpathconf, fd, name)
    show('fpathconf dir ' + name, posix.fpathconf, dfd, name)
    show('fpathconf pipe ' + name, posix.fpathconf, r, name)
    show('fpathconf bad ' + name, posix.fpathconf, 9999, name)
    show('fpathconf number ' + name, posix.fpathconf, fd, posix.pathconf_names[name])
for n in list(range(-2, 40)) + [100, 1000, 2**31 - 1, -2**31]:
    show('pathconf number %d' % n, posix.pathconf, 'f', n)
    show('fpathconf number %d' % n, posix.fpathconf, fd, n)
show('pathconf keyword', lambda: posix.pathconf(path='.', name='PC_NAME_MAX') == posix.pathconf(b'.', 'PC_NAME_MAX'))
show('pathconf unknown', posix.pathconf, '.', 'PC_NOPE')
show('pathconf unknown missing', posix.pathconf, 'nope', 'PC_NOPE')
show('pathconf missing number', posix.pathconf, 'nope', 1000)
show('pathconf sysconf name', posix.pathconf, '.', 'SC_OPEN_MAX')
show('pathconf float', posix.pathconf, '.', 1.5)
show('pathconf None', posix.pathconf, '.', None)
show('pathconf bytes', posix.pathconf, '.', b'PC_NAME_MAX')
show('pathconf big', posix.pathconf, '.', 2**40)
show('pathconf path None', posix.pathconf, None, 'PC_NAME_MAX')
show('pathconf path -1', posix.pathconf, -1, 'PC_NAME_MAX')
show('pathconf nul', posix.pathconf, 'a\0b', 'PC_NAME_MAX')
show('pathconf one', posix.pathconf, '.')
show('pathconf three', posix.pathconf, '.', 1, 2)
class F:
    def fileno(self):
        return fd
class Ix:
    def __index__(self):
        return posix.pathconf_names['PC_NAME_MAX']
show('fpathconf fileno', posix.fpathconf, F(), 'PC_NAME_MAX')
show('fpathconf index', posix.fpathconf, fd, Ix())
show('fpathconf str', posix.fpathconf, 'f', 'PC_NAME_MAX')
show('fpathconf -1', posix.fpathconf, -1, 'PC_NAME_MAX')
show('fpathconf one', posix.fpathconf, fd)
show('fpathconf keyword', lambda: posix.fpathconf(fd, name=1))
for name in posix.confstr_names:
    show('confstr ' + name, posix.confstr, name)
    show('confstr number ' + name, posix.confstr, posix.confstr_names[name])
for n in list(range(-2, 40)) + [1000, 2000, 2**31 - 1]:
    show('confstr number %d' % n, posix.confstr, n)
show('confstr unknown', posix.confstr, 'CS_NOPE')
show('confstr float', posix.confstr, 1.5)
show('confstr None', posix.confstr, None)
show('confstr big', posix.confstr, 2**40)
show('confstr none', posix.confstr)
class D2(dict):
    def __missing__(self, key):
        return 1
saved = posix.pathconf_names
posix.pathconf_names = D2()
show('replaced table', lambda: posix.pathconf('.', 'anything') == posix.pathconf('.', 1))
posix.pathconf_names = 5
show('table int', posix.pathconf, '.', 'PC_NAME_MAX')
del posix.pathconf_names
show('no table', posix.pathconf, '.', 'PC_NAME_MAX')
posix.pathconf_names = saved
show('supports fd', lambda: 'HAVE_FPATHCONF' in posix._have_functions)
`, nil)
}

// TestPosixSysconfAll compares sysconf with CPython's for each name, and
// on darwin for each number near them, but not the values that change with
// time and the limits of open files, which Go raises in its process.
func TestPosixSysconfAll(t *testing.T) {
	checkPosixProgram(t, `
other = {'SC_AVPHYS_PAGES', 'SC_OPEN_MAX', 'SC_STREAM_MAX'}
numbers = {posix.sysconf_names.get(n) for n in other}
for name in posix.sysconf_names:
    if name not in other:
        show(name, posix.sysconf, name)
if sys.platform == 'darwin':
    for n in range(-2, 260):
        if n not in numbers:
            show('sysconf %d' % n, posix.sysconf, n)
`, nil)
}
