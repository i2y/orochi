// Differential tests of posix, fcntl, select, mmap, resource and socket of CPython 3.15: every program runs with orochi
// and with the CPython 3.15 reference; standard output, standard error and
// exit status must match.

package vm

import "testing"

// TestPy315PosixUtimeUrandom checks the 3.15 error messages of os.utime
// and os.urandom: "a tuple of two numbers" (was "two ints"), the pytime
// conversion error of the elements, and the clinic rejection of a
// negative size of urandom.
func TestPy315PosixUtimeUrandom(t *testing.T) {
	checkSameAsCPython(t, `
import posix
def show(label, f, *args, **kw):
    try:
        print(label, repr(f(*args, **kw)))
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, str(e))
import tempfile, os
fd, p = tempfile.mkstemp()
os.close(fd)
for times in [1, 'x', (1, 2, 3), (), (1, 'x'), ('x', 1), (1.5, 2.5), (1, 2)]:
    show('times %r' % (times,), posix.utime, p, times)
for ns in [1, 'x', (1,), (1, 2, 3), (1, 'x'), (1700000000123456789, 1600000000987654321)]:
    show('ns %r' % (ns,), posix.utime, p, None, ns)
os.unlink(p)
for size in [-1, -2**70, 0, 1, 5]:
    show('urandom %r' % size, lambda s=size: len(posix.urandom(s)))
show('urandom x', posix.urandom, 'x')
show('urandom 2**63', posix.urandom, 2**63)
`)
}

// TestPy315PosixPathSplitroot checks that posix._path_splitroot_ex is
// METH_O in 3.15: keyword arguments are rejected.
func TestPy315PosixPathSplitroot(t *testing.T) {
	checkSameAsCPython(t, `
import posix
def show(label, f, *args, **kw):
    try:
        print(label, repr(f(*args, **kw)))
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, str(e))
show('plain', posix._path_splitroot_ex, '/a/b')
show('empty', posix._path_splitroot_ex, '')
show('kw', posix._path_splitroot_ex, path='x')
show('kw p', posix._path_splitroot_ex, p='x')
show('none', posix._path_splitroot_ex, None)
show('two', posix._path_splitroot_ex, 'a', 'b')
show('bytes', posix._path_splitroot_ex, b'/a/b')
print(posix._path_splitroot_ex.__doc__.splitlines()[0])
print(posix._path_splitroot_ex.__text_signature__)
`)
}

// TestPy315PosixConstants checks the constants 3.15 adds: NODEV on
// darwin and linux, the STATX_* and AT_STATX_* of linux, AT_NO_AUTOMOUNT
// and RWF_DONTCACHE/RWF_ATOMIC of linux.
func TestPy315PosixConstants(t *testing.T) {
	checkSameAsCPython(t, `
import posix, sys
for n in ('NODEV', 'AT_NO_AUTOMOUNT', 'RWF_DONTCACHE', 'RWF_ATOMIC',
          'STATX_TYPE', 'STATX_MODE', 'STATX_NLINK', 'STATX_UID', 'STATX_GID',
          'STATX_ATIME', 'STATX_MTIME', 'STATX_CTIME', 'STATX_INO', 'STATX_SIZE',
          'STATX_BLOCKS', 'STATX_BASIC_STATS', 'STATX_BTIME', 'STATX_MNT_ID',
          'STATX_DIOALIGN', 'STATX_MNT_ID_UNIQUE', 'STATX_SUBVOL',
          'STATX_WRITE_ATOMIC', 'STATX_DIO_READ_ALIGN',
          'AT_STATX_SYNC_AS_STAT', 'AT_STATX_FORCE_SYNC', 'AT_STATX_DONT_SYNC',
          'STATX_ALL'):
    print(n, getattr(posix, n, 'ABSENT'))
print('_clearenv', hasattr(posix, '_clearenv'))
print('statx', hasattr(posix, 'statx'), 'statx_result', hasattr(posix, 'statx_result'))
`)
}

// TestPy315PosixStatx exercises os.statx where it exists (linux): the
// members and getsets of the result, its repr, and the errors of the
// flag combinations.
func TestPy315PosixStatx(t *testing.T) {
	checkSameAsCPython(t, `
import posix, sys
if not hasattr(posix, 'statx'):
    print('no statx')
else:
    def show(label, f, *args, **kw):
        try:
            print(label, repr(f(*args, **kw)))
        except BaseException as e:
            print(label, 'EXC', type(e).__name__, str(e).replace(p, 'FILE'))
    import tempfile, os
    fd, p = tempfile.mkstemp()
    os.write(fd, b'hello')
    os.close(fd)
    r = posix.statx(p, posix.STATX_BASIC_STATS)
    print(type(r), type(r).__module__, type(r).__name__)
    print(r.stx_mask, r.stx_blksize, hex(r.stx_attributes), hex(r.stx_attributes_mask))
    print(r.stx_mode, r.stx_nlink, r.stx_uid, r.stx_gid)
    print(r.stx_size, r.stx_blocks, type(r.stx_ino).__name__)
    print(r.stx_dev_major, r.stx_dev_minor, r.stx_dev)
    print(r.stx_rdev_major, r.stx_rdev_minor, r.stx_rdev)
    print(type(r.stx_atime).__name__, type(r.stx_atime_ns).__name__)
    print(type(r.stx_mtime).__name__, type(r.stx_mtime_ns).__name__)
    print(type(r.stx_ctime).__name__, type(r.stx_ctime_ns).__name__)
    print(r.stx_btime, r.stx_btime_ns)
    print(repr(r)[:80])
    for mask in [posix.STATX_TYPE, posix.STATX_MODE, 0]:
        r2 = posix.statx(p, mask)
        print('mask', mask, r2.stx_mode is None, r2.stx_nlink is None,
              r2.stx_atime is None, r2.stx_size is None, r2.stx_mnt_id is None,
              r2.stx_dio_mem_align is None)
    # the names that come from the headers of the kernel
    print([n for n in dir(posix.statx_result) if n.startswith('stx_')])
    r3 = posix.statx(p, posix.STATX_BASIC_STATS, follow_symlinks=False)
    print('nofollow', r3.stx_size)
    fd2 = os.open(p, os.O_RDONLY)
    r4 = posix.statx(fd2, posix.STATX_BASIC_STATS)
    print('fd', r4.stx_size)
    os.close(fd2)
    show('symlink flag', posix.statx, p, posix.STATX_BASIC_STATS, flags=0x100)  # AT_SYMLINK_NOFOLLOW
    show('empty path flag', posix.statx, p, posix.STATX_BASIC_STATS, flags=0x1000)  # AT_EMPTY_PATH
    show('fd with follow', posix.statx, fd2, posix.STATX_BASIC_STATS, follow_symlinks=False)
    show('fd with dirfd', posix.statx, fd2, posix.STATX_BASIC_STATS, dir_fd=1)
    show('missing', posix.statx, p + '/nonexistent', posix.STATX_BASIC_STATS)
    show('big mask', lambda: posix.statx(p, 2**32 + posix.STATX_BASIC_STATS).stx_mask)
    show('huge mask', lambda: posix.statx(p, 2**64).stx_mask)
    show('neg mask', lambda: posix.statx(p, -1).stx_mask)
    os.unlink(p)
`)
}

// TestPy315FcntlBuffers checks the 3.15 removal of the 1024-byte limit
// of an immutable buffer argument of fcntl and ioctl, and the
// DeprecationWarning of an integer argument or request that does not fit
// the C integer.
func TestPy315FcntlBuffers(t *testing.T) {
	checkSameAsCPython(t, `
import fcntl, os, warnings
r, w = os.pipe()
os.write(w, b'x')
def show(label, f, *args):
    with warnings.catch_warnings(record=True) as rec:
        warnings.simplefilter('always')
        try:
            out = repr(f(*args))
            if len(out) > 40:
                out = out[:40] + '...'
        except BaseException as e:
            out = 'EXC ' + type(e).__name__ + ' ' + str(e)
    print(label, out, '| warnings:', [(type(x.message).__name__, str(x.message)) for x in rec])
show('setfd int', fcntl.fcntl, r, fcntl.F_SETFD, 1)
show('setfd big32', fcntl.fcntl, r, fcntl.F_SETFD, 2**32+1)
show('setfd big64', fcntl.fcntl, r, fcntl.F_SETFD, 2**64)
show('setfd neg', fcntl.fcntl, r, fcntl.F_SETFD, -1)
show('setfd str', fcntl.fcntl, r, fcntl.F_SETFD, 'x')
show('ioctl arg2 big', fcntl.ioctl, r, 2**64+5, 0)
show('ioctl arg2 2**63', fcntl.ioctl, r, 2**63, 0)
show('ioctl arg2 str', fcntl.ioctl, r, 'x', 0)
show('ioctl arg2 neg', fcntl.ioctl, r, -1, 0)
for n in (1024, 1025, 4096):
    show('fcntl imm buf %d' % n, fcntl.fcntl, r, fcntl.F_GETFD, bytes(n))
    show('ioctl imm buf %d' % n, fcntl.ioctl, r, 0, bytes(n))
    show('ioctl mut buf %d' % n, fcntl.ioctl, r, 0, bytearray(n))
    show('ioctl mut flag buf %d' % n, fcntl.ioctl, r, 0, bytearray(n), 1)
show('fcntl nargs 1', fcntl.fcntl, r)
show('fcntl nargs 4', fcntl.fcntl, r, 1, 2, 3)
show('ioctl nargs 1', fcntl.ioctl, r)
show('ioctl nargs 5', fcntl.ioctl, r, 1, 2, 3, 4)
show('flock nargs 1', fcntl.flock, r)
show('flock nargs 3', fcntl.flock, r, 1, 2)
show('lockf nargs 1', fcntl.lockf, r)
show('lockf nargs 6', fcntl.lockf, r, 1, 2, 3, 4, 5)
print(fcntl.fcntl.__doc__.splitlines()[0])
print(fcntl.ioctl.__doc__.splitlines()[0])
print(fcntl.fcntl.__text_signature__)
print(fcntl.ioctl.__text_signature__)
os.close(r); os.close(w)
`)
}

// TestPy315SelectTimeout checks the 3.15 TypeError of a timeout that is
// not a real number, and that __float__ objects are accepted.
func TestPy315SelectTimeout(t *testing.T) {
	checkSameAsCPython(t, `
import select, os
def show(label, f, *args):
    try:
        print(label, repr(f(*args)))
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, str(e))
class F:
    def __float__(self): return 0.0
class I:
    def __index__(self): return 0
# a pipe with a byte in it is always ready, so even a None or negative
# timeout returns at once
r, w = os.pipe()
os.write(w, b'x')
for label, timeout in [('str', 'x'), ('complex', 1+2j), ('float-index', F()), ('index', I()), ('zero', 0), ('ms', 0.001), ('none', None), ('neg', -1)]:
    show('select ' + label, lambda t=timeout: len(select.select([r], [], [], t)[0]))
p = select.poll()
p.register(r)
for label, timeout in [('str', 'x'), ('float-index', F()), ('index', I()), ('zero', 0), ('one', 1), ('none', None), ('neg', -1), ('frac', 1.5)]:
    show('poll ' + label, lambda t=timeout: len(p.poll(t)))
os.close(r); os.close(w)
`)
}

// TestPy315MmapFlush checks flush's 3.15 signature: size defaults to -1
// and the keyword-only flags argument is new, with the MS_* constants.
func TestPy315MmapFlush(t *testing.T) {
	checkSameAsCPython(t, `
import mmap, os, tempfile
def show(label, f, *args, **kw):
    try:
        print(label, repr(f(*args, **kw)))
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, str(e))
fd, p = tempfile.mkstemp()
os.write(fd, b'x' * 4096)
m = mmap.mmap(fd, 4096)
show('flush', m.flush)
show('flush offset', m.flush, 0)
show('flush offset size', m.flush, 0, 100)
show('flush size -1', m.flush, 0, -1)
show('flush 3 pos', m.flush, 0, 100, 0)
show('flush kw flags', m.flush, 0, 100, flags=0)
show('flush kw flags sync', m.flush, flags=mmap.MS_SYNC)
show('flush kw size', m.flush, 0, size=100)
show('flush bad offset', m.flush, -1)
show('flush bad size', m.flush, 0, 5000)
show('flush str flags', m.flush, flags='x')
print('MS_SYNC', mmap.MS_SYNC, 'MS_ASYNC', mmap.MS_ASYNC, 'MS_INVALIDATE', mmap.MS_INVALIDATE)
print(mmap.mmap.flush.__doc__.splitlines()[0])
print(mmap.mmap.flush.__text_signature__)
m.close()
os.close(fd)
os.unlink(p)
`)
}

// TestPy315MmapSetName checks set_name: on linux it annotates anonymous
// mappings; elsewhere it is not implemented. And size() of an anonymous
// map is the map's length in 3.15 even when it tracks the descriptor.
func TestPy315MmapSetName(t *testing.T) {
	checkSameAsCPython(t, `
import mmap
def show(label, f, *args):
    try:
        print(label, repr(f(*args)))
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, str(e))
m = mmap.mmap(-1, 100)
show('set_name plain', m.set_name, 'x')
show('set_name long', m.set_name, 'x' * 67)
show('set_name longer', m.set_name, 'x' * 100)
show('set_name nul', m.set_name, 'a\\x00b')
show('set_name int', m.set_name, 1)
show('set_name empty', m.set_name, '')
show('size anon', m.size)
m.close()
print(mmap.mmap.set_name.__doc__.splitlines()[0])
`)
}

// TestPy315MmapAssSubscript checks that converting the index and the
// value of mmap item assignment runs before the bounds check, so their
// hooks run even for an index out of range.
func TestPy315MmapAssSubscript(t *testing.T) {
	checkSameAsCPython(t, `
import mmap
m = mmap.mmap(-1, 10)
class Idx:
    def __index__(self):
        print('index hook')
        return 5
class Val:
    def __index__(self):
        print('value hook')
        return 42
def show(label, f):
    try:
        print(label, repr(f()))
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, str(e))
def assign(idx, val):
    m[idx] = val
    return 'ok'
show('hook in range', lambda: assign(Idx(), Val()))
class IdxBig:
    def __index__(self):
        print('index big hook')
        return 100
show('hook out of range', lambda: assign(IdxBig(), Val()))
show('plain out of range', lambda: assign(100, 42))
class IdxNeg:
    def __index__(self):
        print('index neg hook')
        return -1
show('neg index', lambda: assign(IdxNeg(), Val()))
class ValBig:
    def __index__(self):
        print('value big hook')
        return 300
show('value too big', lambda: assign(0, ValBig()))
show('value str', lambda: assign(0, 'x'))
show('del', lambda: m.__delitem__(0))
m.close()
`)
}

// TestPy315ResourceLimits checks the unsigned rlim conversion of 3.15,
// the DeprecationWarning of a negative limit that masks to
// RLIM_INFINITY, and the new RLIM_SAVED_CUR/RLIM_SAVED_MAX.
func TestPy315ResourceLimits(t *testing.T) {
	checkSameAsCPython(t, `
import resource, warnings
print('RLIM_INFINITY', resource.RLIM_INFINITY)
print('RLIM_SAVED_CUR', getattr(resource, 'RLIM_SAVED_CUR', 'ABSENT'))
print('RLIM_SAVED_MAX', getattr(resource, 'RLIM_SAVED_MAX', 'ABSENT'))
print('getrlimit type', [type(x).__name__ for x in resource.getrlimit(resource.RLIMIT_NOFILE)])
print('getrlimit', resource.getrlimit(resource.RLIMIT_CORE))
def show(label, value):
    with warnings.catch_warnings(record=True) as rec:
        warnings.simplefilter('always')
        try:
            cur = resource.getrlimit(resource.RLIMIT_NOFILE)
            resource.setrlimit(resource.RLIMIT_NOFILE, (value, cur[1]))
            out = 'ok ' + repr(resource.getrlimit(resource.RLIMIT_NOFILE)[0])
            resource.setrlimit(resource.RLIMIT_NOFILE, cur)
        except BaseException as e:
            out = 'EXC ' + type(e).__name__ + ' ' + str(e)
    print(label, out, '| warnings:', [(type(x.message).__name__, str(x.message)) for x in rec])
for v in [-1, -2, -2**63, -2**64, 0, 2**64-1, 2**64, 'x']:
    show('setrlimit %r' % v, v)
`)
}

// TestPy315SocketSetsockopt checks the 3.15 rewrite of setsockopt: a
// None value requires four arguments and passes NULL with the given
// length, any other value with four arguments is rejected, and the
// fallback error names the type.
func TestPy315SocketSetsockopt(t *testing.T) {
	checkSameAsCPython(t, `
import socket
def show(label, f, *args):
    try:
        print(label, repr(f(*args)))
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, str(e))
s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
show('setsockopt int', s.setsockopt, socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
show('setsockopt none 3arg', s.setsockopt, socket.SOL_SOCKET, socket.SO_REUSEADDR, None)
show('setsockopt none 4arg', s.setsockopt, socket.SOL_SOCKET, socket.SO_REUSEADDR, None, 4)
show('setsockopt int 4arg', s.setsockopt, socket.SOL_SOCKET, socket.SO_REUSEADDR, 1, 4)
show('setsockopt buf 4arg', s.setsockopt, socket.SOL_SOCKET, socket.SO_REUSEADDR, b'x', 4)
show('setsockopt buf', s.setsockopt, socket.SOL_SOCKET, socket.SO_REUSEADDR, b'x')
show('setsockopt str', s.setsockopt, socket.SOL_SOCKET, socket.SO_REUSEADDR, 'x')
show('setsockopt float', s.setsockopt, socket.SOL_SOCKET, socket.SO_REUSEADDR, 1.5)
show('setsockopt list', s.setsockopt, socket.SOL_SOCKET, socket.SO_REUSEADDR, [])
show('setsockopt nargs2', s.setsockopt, socket.SOL_SOCKET, socket.SO_REUSEADDR)
show('setsockopt nargs5', s.setsockopt, 1, 2, 3, 4, 5)
show('setsockopt neg', s.setsockopt, socket.SOL_SOCKET, socket.SO_REUSEADDR, -1)
s.close()
`)

	checkSameAsCPython(t, `
import socket
print(socket.socket.setsockopt.__doc__.splitlines()[0])
print(socket.socket.setsockopt.__doc__.splitlines()[1][:60])
print(socket.socket.send.__doc__.splitlines()[0])
print(socket.socket.send.__text_signature__)
print(socket.socket.sendall.__doc__.splitlines()[0])
print(socket.socket.sendall.__text_signature__)
print(socket.socket.sendmsg.__doc__.splitlines()[0])
print(socket.socket.sendmsg.__text_signature__)
print(socket.socket.recv.__doc__.splitlines()[0])
print(socket.socket.recvmsg.__doc__.splitlines()[0])
print(socket.socket.recvmsg.__text_signature__)
print(socket.socket.recvmsg_into.__doc__.splitlines()[0])
print(socket.socket.recvmsg_into.__text_signature__)
print(socket.setdefaulttimeout.__doc__.splitlines()[2][:80])
`)
}

// TestPy315SocketConstants checks the constants 3.15 adds:
// SO_PASSRIGHTS, IPV6_HDRINCL, and the linux CAN_ISOTP block.
func TestPy315SocketConstants(t *testing.T) {
	checkSameAsCPython(t, `
import socket
names = ('SO_PASSRIGHTS', 'IPV6_HDRINCL', 'TCP_KEEPCNT', 'SO_REUSEADDR',
         'SOL_CAN_ISOTP', 'CAN_ISOTP_OPTS', 'CAN_ISOTP_RECV_FC',
         'CAN_ISOTP_TX_STMIN', 'CAN_ISOTP_RX_STMIN', 'CAN_ISOTP_LL_OPTS',
         'CAN_ISOTP_LISTEN_MODE', 'CAN_ISOTP_EXTEND_ADDR', 'CAN_ISOTP_TX_PADDING',
         'CAN_ISOTP_RX_PADDING', 'CAN_ISOTP_CHK_PAD_LEN', 'CAN_ISOTP_CHK_PAD_DATA',
         'CAN_ISOTP_HALF_DUPLEX', 'CAN_ISOTP_FORCE_TXSTMIN', 'CAN_ISOTP_FORCE_RXSTMIN',
         'CAN_ISOTP_RX_EXT_ADDR', 'CAN_ISOTP_WAIT_TX_DONE', 'CAN_ISOTP_SF_BROADCAST',
         'CAN_ISOTP_CF_BROADCAST', 'CAN_ISOTP_FC_BROADCAST', 'CAN_ISOTP_FORCE_NTIMEOUT',
         'CAN_ISOTP_DEFAULT_FLAGS', 'CAN_ISOTP_DEFAULT_EXT_ADDRESS',
         'CAN_ISOTP_DEFAULT_PAD_CONTENT', 'CAN_ISOTP_DEFAULT_FRAME_TXTIME',
         'CAN_ISOTP_DEFAULT_RECV_BS', 'CAN_ISOTP_DEFAULT_RECV_WFTMAX',
         'CAN_ISOTP_DEFAULT_LL_MTU', 'CAN_ISOTP_DEFAULT_LL_TX_DL',
         'CAN_ISOTP_DEFAULT_LL_TX_FLAGS', 'CAN_ISOTP_DEFAULT_LL_OPTIONS')
for n in names:
    print(n, getattr(socket, n, 'ABSENT'))
`)
}

// TestPy315SocketGetaddrinfo checks the 3.15 rejection of null
// characters in the host and port of getaddrinfo, and the iterable
// conversion errors of sendmsg and recvmsg_into.
func TestPy315SocketGetaddrinfo(t *testing.T) {
	checkSameAsCPython(t, `
import socket
def show(label, f, *args):
    try:
        print(label, repr(f(*args)))
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, str(e))
show('host nul', socket.getaddrinfo, 'a\x00b', 80)
show('host nul none port', socket.getaddrinfo, 'a\x00b', None)
show('port nul', socket.getaddrinfo, 'localhost', '8\x00')
show('host none port nul', socket.getaddrinfo, None, '8\x00')
show('host ok', lambda: type(socket.getaddrinfo('localhost', None, proto=socket.IPPROTO_TCP)[0][0]).__name__)
show('host unicode nul', socket.getaddrinfo, '\u1234\x00', 80)
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
show('sendmsg gen', s.sendmsg, (x for x in [b'x']))
show('sendmsg str buf', s.sendmsg, ['abc'])
show('sendmsg int buf', s.sendmsg, [1])
show('sendmsg mixed', s.sendmsg, [b'a', bytearray(b'b'), memoryview(b'c')])
show('sendmsg notiter', s.sendmsg, 1)
show('sendmsg none', s.sendmsg, None)
show('sendmsg dict', s.sendmsg, {1: 2})
show('sendmsg anc str', s.sendmsg, [b'x'], 'abc')
show('sendmsg anc int', s.sendmsg, [b'x'], 1)
show('sendmsg anc inner', s.sendmsg, [b'x'], [(socket.SOL_SOCKET, socket.SO_REUSEADDR, 'x')])
show('sendmsg anc 2tuple', s.sendmsg, [b'x'], [(1, 2)])
show('sendmsg anc 4tuple', s.sendmsg, [b'x'], [(1, 2, 3, 4)])
show('sendmsg nargs', s.sendmsg)
s.setblocking(False)  # Linux waits for a datagram even where there is no buffer
show('recvmsg int', s.recvmsg_into, 1)
show('recvmsg none', s.recvmsg_into, None)
show('recvmsg empty', s.recvmsg_into, [])
show('recvmsg str', s.recvmsg_into, 'x')
show('recvmsg robuf', s.recvmsg_into, [b'x'])
s.close()
# with data ready a valid recvmsg_into returns at once
import socket as _s2
a, b = _s2.socketpair()
a.send(b'xy')
show('recvmsg valid', lambda: b.recvmsg_into((x for x in [bytearray(4)]))[0])
a.close(); b.close()
`)
}

// TestPy315SocketSendErrors checks the argument errors of the socket
// methods 3.15 converts to the clinic: wrong counts of send, sendall and
// sendmsg are "expected at least/most", and keywords are rejected with
// the qualified name.
func TestPy315SocketSendErrors(t *testing.T) {
	checkSameAsCPython(t, `
import socket
def show(label, f, *args, **kw):
    try:
        print(label, repr(f(*args, **kw)))
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, str(e))
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
show('send 0args', s.send)
show('send 3args', s.send, b'x', 0, 1)
show('send str', s.send, 'x')
show('send kw', s.send, b'x', flags=0)
show('send kw2', s.send, data=b'x')
show('sendall 0args', s.sendall)
show('sendall 3args', s.sendall, b'x', 0, 1)
show('sendall kw', s.sendall, b'x', flags=0)
show('sendmsg 0args', s.sendmsg)
show('sendmsg 5args', s.sendmsg, [b'x'], [], 0, None, 1)
show('sendmsg kw', s.sendmsg, [b'x'], flags=0)
show('recv 3args', s.recv, 1, 0, 1)
show('recv kw', s.recv, 1, flags=0)
show('recvmsg 4args', s.recvmsg, 1, 0, 0, 1)
s.close()
`)
}

// TestPy315PosixNegativeFd checks that a negative int given as a path is
// a file descriptor in 3.15 (path_t.is_fd), so that every function that
// accepts one fails with EBADF, as test_negative_fd_ebadf of CPython 3.15
// expects, and that fd and follow_symlinks together are rejected for any
// descriptor.
func TestPy315PosixNegativeFd(t *testing.T) {
	checkSameAsCPython(t, `
import os, sys, errno, tempfile
def show(label, f, *args, **kw):
    try:
        print(label, repr(f(*args, **kw)))
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, getattr(e, 'errno', None), str(e))
for fd in (-1, -5):
    tests = [(os.stat, fd)]
    if hasattr(os, 'statx'):
        tests.append((os.statx, fd, 0))
    if os.chdir in os.supports_fd:
        tests.append((os.chdir, fd))
    if os.chmod in os.supports_fd:
        tests.append((os.chmod, fd, 0o777))
    if hasattr(os, 'chown') and os.chown in os.supports_fd:
        tests.append((os.chown, fd, 0, 0))
    if os.listdir in os.supports_fd:
        tests.append((os.listdir, fd))
    if os.utime in os.supports_fd:
        tests.append((os.utime, fd, (0, 0)))
    if hasattr(os, 'truncate') and os.truncate in os.supports_fd:
        tests.append((os.truncate, fd, 0))
    if os.scandir in os.supports_fd:
        tests.append((os.scandir, fd))
    for func, *args in tests:
        show('%s %r' % (func.__name__, args), func, *args)
    show('stat nofollow', os.stat, fd, follow_symlinks=False)
    show('chown nofollow', os.chown, fd, 0, 0, follow_symlinks=False)
    show('utime nofollow', os.utime, fd, (0, 0), follow_symlinks=False)
d = tempfile.mkdtemp()
dfd = os.open(d, os.O_RDONLY)
show('stat dir_fd', os.stat, -1, dir_fd=dfd)
show('stat fd nofollow', os.stat, dfd, follow_symlinks=False)
show('stat fd', lambda: os.stat(dfd).st_nlink >= 2)
os.close(dfd)
os.rmdir(d)
`)
}

// TestPy315PosixDocs checks the docstrings that 3.15 corrects: access,
// getppid, _inputhook and _is_inputhook_installed, and the trackfd of the
// mmap documentation, and the layout of mmap.mmap, whose weak reference
// slot is at offset 64 now that trackfd moved to the end of the struct.
func TestPy315PosixDocs(t *testing.T) {
	checkSameAsCPython(t, `
import posix, mmap
for f in (posix.access, posix.getppid, posix._inputhook, posix._is_inputhook_installed):
    print(f.__name__, repr(f.__doc__), f.__text_signature__)
print(repr(mmap.mmap.__doc__))
print(mmap.mmap.__basicsize__, mmap.mmap.__weakrefoffset__, mmap.mmap.__itemsize__)
`)
}

// An iterator of os.scandir is shared by threads: each entry goes to one of them, and close() in one thread while another reads ends the iteration there (read_mutex and closed of ScandirIterator).
func TestPy315ScandirThreads(t *testing.T) {
	checkSameAsCPython(t, `import os, sys, tempfile, threading
interval = sys.getswitchinterval()
sys.setswitchinterval(1e-6)
try:
    with tempfile.TemporaryDirectory() as d:
        names = {f'file-{i:04}' for i in range(600)}
        for name in names:
            os.close(os.open(os.path.join(d, name), os.O_CREAT | os.O_WRONLY))
        dirfd = os.open(d, os.O_RDONLY)
        for arg in (d, os.fsencode(d), dirfd):
            for close_after in (None, 0, 5, 100):
                bad = []
                for repeat in range(8):
                    it = os.scandir(arg)
                    got = [[] for _ in range(6)]
                    start = threading.Barrier(6)
                    def read(mine):
                        start.wait()
                        try:
                            for entry in it:
                                mine.append(os.fsdecode(entry.name))
                                if len(mine) == close_after:
                                    it.close()
                        except BaseException as e:
                            bad.append((type(e).__name__, str(e)))
                    threads = [threading.Thread(target=read, args=(g,)) for g in got]
                    for th in threads: th.start()
                    if close_after == 0:
                        it.close()
                    for th in threads: th.join()
                    seen = [n for g in got for n in g]
                    if len(seen) != len(set(seen)) or not set(seen) <= names:
                        bad.append('names')
                    if close_after is None and set(seen) != names:
                        bad.append('missing')
                    bad.extend(list(it))
                    it.close()
                print(type(arg).__name__, close_after, bad[:3])
        os.close(dirfd)
finally:
    sys.setswitchinterval(interval)
`)
}

// The times of os.stat_result at the limits of the nanoseconds of a 64-bit integer, before and after 1970.
func TestPy315StatTimes(t *testing.T) {
	checkSameAsCPython(t, `import os, tempfile
with tempfile.TemporaryDirectory() as d:
    p = os.path.join(d, 'f')
    open(p, 'w').close()
    for sec in (0, 1, -1, -2, 2**31 - 1, 2**31, 2**32, 2**33, -2**31 - 1, 9223372034, 9223372035, 9223372036, 9223372037, 2**34 - 1, -9223372035, -9223372036, -9223372037, -2**40):
        for nsec in (0, 1, 999999999, 123456789, 500000000):
            ns = sec * 10**9 + nsec
            try: os.utime(p, ns=(ns, ns + 1))
            except (OSError, OverflowError) as e: print(sec, nsec, type(e).__name__, e); continue
            st = os.stat(p)
            print(sec, nsec, st[7], st[8], st.st_atime.hex(), st.st_mtime.hex(), st.st_atime_ns, st.st_mtime_ns, type(st.st_mtime_ns).__name__)
`)
}
