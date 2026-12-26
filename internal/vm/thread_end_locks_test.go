package vm

import (
	"testing"
	"unsafe"
)

// TestDaemonThreadLeavesCompressor ends a program while a daemon thread is in a call of a
// compression or decompression object, which works without the GIL. The thread ends when
// the call wants the GIL back, and a finalizer uses the object after that. The thread has
// left its lock free, and the object, which has lost what the call had done, says so
// instead of going on with a hole in its data. CPython waits for the lock for ever.
//
// The thread calls the object from C code only, once it has begun, so it gives up the GIL
// nowhere but in the calls, and the input has no end. So when the main thread ends, which
// needs the GIL, the thread is in a call.
func TestDaemonThreadLeavesCompressor(t *testing.T) {
	const cut = "RuntimeError a thread has ended in the middle of a call of this object\n"
	for _, c := range []struct{ name, src, want string }{
		{"zlib compress", "import zlib\nx = zlib.compressobj()\ncalls = map(x.compress, repeat(text))\nend = x.flush, x.copy, lambda: x.compress(b'a')", cut + cut + cut},
		{"zlib flush", "import zlib\nx = zlib.compressobj()\ncalls = map(x.flush, repeat(zlib.Z_SYNC_FLUSH))\nend = x.flush,", cut},
		{"zlib decompress", `
import zlib
c = zlib.compressobj()
c.flush(zlib.Z_FULL_FLUSH)
part = c.compress(text) + c.flush(zlib.Z_FULL_FLUSH)
x = zlib.decompressobj(-15)
calls = map(x.decompress, repeat(part))
end = x.flush, x.copy, lambda: x.decompress(part), lambda: x.unused_data`, cut + cut + cut + "bytes\n"},
		{"zlib _ZlibDecompressor", `
import zlib
c = zlib.compressobj()
c.flush(zlib.Z_FULL_FLUSH)
part = c.compress(text) + c.flush(zlib.Z_FULL_FLUSH)
x = zlib._ZlibDecompressor(-15)
calls = map(x.decompress, repeat(part))
end = lambda: x.decompress(part), lambda: x.unused_data`, cut + "bytes\n"},
		{"bz2 compress", "import bz2\nx = bz2.BZ2Compressor()\ncalls = map(x.compress, repeat(text))\nend = x.flush, lambda: x.compress(b'a')", cut + cut},
		{"lzma compress", "import lzma\nx = lzma.LZMACompressor(preset=0)\ncalls = map(x.compress, repeat(text))\nend = x.flush, lambda: x.compress(b'a')", cut + cut},
		{"lzma decompress", `
import lzma
part = b'\1' + (9999).to_bytes(2, 'big') + text[:10000] # a chunk that is not compressed
x = lzma.LZMADecompressor(lzma.FORMAT_RAW, filters=[{'id': lzma.FILTER_LZMA2, 'dict_size': 1 << 16}])
calls = map(x.decompress, repeat(part))
end = lambda: x.decompress(part),`, cut},
		{"zstd compress", "from compression import zstd\nx = zstd.ZstdCompressor()\ncalls = map(x.compress, repeat(text))\nend = x.flush, lambda: x.compress(b'a'), lambda: x.set_pledged_input_size(5)", cut + cut + cut},
		{"zstd decompress", `
from compression import zstd
part = (10000 << 3).to_bytes(3, 'little') + text[:10000] # a block that is not compressed
x = zstd.ZstdDecompressor()
x.decompress(b'\x28\xb5\x2f\xfd\0\x58') # the header of a frame
calls = map(x.decompress, repeat(part))
end = lambda: x.decompress(part), lambda: x.unused_data`, cut + "bytes\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			checkChild(t, `
import collections, threading, time
from itertools import repeat
text = b'the quick brown fox jumps over the lazy dog, ' * 400
`+c.src+`
class Last:
    def __del__(self):
        for f in end:
            try:
                print(type(f()).__name__)
            except Exception as e:
                print(type(e).__name__, e)
last = Last()
done = collections.deque(maxlen=3)
def f():
    done.extend(calls)
threading.Thread(target=f, daemon=True).start()
while len(done) < 2:
    time.sleep(0)
print('main ends')
`, "main ends\n"+c.want, "", 0)
		})
	}
}

// TestShuttingDownWaiterPassesMutexOn: a thread that has got a mutex of C code while it
// waited, and ends instead of taking the GIL back, gives it to the next thread. A lock of
// the program stays locked.
func TestShuttingDownWaiterPassesMutexOn(t *testing.T) {
	ts := newTestThreadState(t)
	PyEval_SaveThread(ts)
	for _, c := range []struct {
		name  string
		flags _PyLockFlags
		want  bool
	}{
		{"mutex", _PY_LOCK_DETACH, true},
		{"lock of the program", _PY_LOCK_DETACH | _PY_LOCK_PYTHONLOCK, false},
	} {
		m := new(PyMutex)
		_PyMutex_LockTimed(nil, m, -1, _Py_LOCK_DONT_DETACH)
		thread := PyThreadState_New(ts.interp)
		ended := make(chan struct{})
		went := false
		go func() {
			defer close(ended)
			PyEval_AcquireThread(thread)
			_PyMutex_LockTimed(thread, m, -1, c.flags)
			went = true
		}()
		waitParked(t, m)
		waitFair(m)
		_PyThreadState_SetShuttingDown(thread) // the finalization
		PyMutex_Unlock(m)
		<-ended
		if went {
			t.Errorf("%s: the thread went on without the GIL", c.name)
		}
		if got := _PyMutex_LockTimed(nil, m, 0, _Py_LOCK_DONT_DETACH) == PY_LOCK_ACQUIRED; got != c.want {
			t.Errorf("%s: free %v, want %v", c.name, got, c.want)
		}
	}
}

// waitFair lets the thread that waits for m wait so long that the next unlock hands m to
// it: the time after which it does lies in the past.
func waitFair(m *PyMutex) {
	addr := unsafe.Pointer(&m._bits)
	bucket := &buckets[uintptr(addr)%NUM_BUCKETS]
	bucket.mutex.Lock()
	defer bucket.mutex.Unlock()
	for node := bucket.root.next; node != &bucket.root; node = node.next {
		if wait := llist_data[wait_entry](node, unsafe.Offsetof(wait_entry{}.node)); wait.addr == addr {
			wait.park_arg.(*mutex_entry).time_to_be_fair = 0
		}
	}
}
