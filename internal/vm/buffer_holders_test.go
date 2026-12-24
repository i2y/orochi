package vm

import "testing"

// TestHolderInCycle drops exporters that refer to an object that holds their
// buffer: both are collected.
func TestHolderInCycle(t *testing.T) {
	checkSameAsCPython(t, `
import array, gc, mmap, pickle, re, struct, weakref
class Bytes(bytearray): pass
class Array(array.array): pass
class Map(mmap.mmap): pass
class Method:
    def __init__(self): self.data = bytearray(b'abcdabcd')
    def __buffer__(self, flags): return memoryview(self.data)
def cycle(new, hold):
    b = new()
    b.holder = hold(b)
    return weakref.ref(b)
holders = {
    'PickleBuffer': pickle.PickleBuffer,
    'PickleBuffer of a view': lambda b: pickle.PickleBuffer(memoryview(b)),
    'PickleBuffer of a slice': lambda b: pickle.PickleBuffer(memoryview(b)[2:]),
    'finditer': lambda b: re.finditer(b'a', b),
    'finditer of a view': lambda b: re.finditer(b'a', memoryview(b)),
    'iter_unpack': lambda b: struct.iter_unpack('2s', b),
}
def run(new):
    for name, hold in holders.items():
        if new is map and ' of a ' in name: continue # orochi keeps an mmap that refers to a view of itself
        refs = [cycle(new, hold) for i in range(20)]
        for i in range(3): gc.collect()
        # The last one can still be in a register.
        print(new.__name__, name, sum(r() is not None for r in refs) < 3)
def bytes(): return Bytes(b'abcdabcd')
def array_(): return Array('B', b'abcdabcd')
def map(): return Map(-1, 64)
for new in bytes, array_, map, Method: run(new)
def close(hold):
    class Hands:
        def __init__(self, data): self.data = data
        def __buffer__(self, flags): return memoryview(self.data)
    m = mmap.mmap(-1, 64)
    h = hold(Hands(m))
    try: m.close()
    except BufferError as e: print(e)
    del h
    m.close()
    print(m.closed)
for hold in holders.values(): close(hold)
`)
}

// TestResizeDuringViewIteration resizes an exporter in a loop over a view of
// it, which only the iterator refers to.
func TestResizeDuringViewIteration(t *testing.T) {
	checkSameAsCPython(t, `
import array
class Sub(bytearray):
    def __buffer__(self, flags): return super().__buffer__(flags)
def loop(b):
    try:
        for x in memoryview(b): b.append(x)
    except BufferError as e: print(e)
    b.append(99)
    print(b)
def kept(b):
    it = iter(memoryview(b))
    try: b.pop()
    except BufferError as e: print(e)
    print(next(it), list(it))
    b.pop()
    print(b)
for new in bytearray, Sub, lambda x: array.array('B', x):
    loop(new(b'abcd')); kept(new(b'abcd'))
`)
}

// TestReleaseMethodSetLater gives the class of an exporter a
// __release_buffer__ while an object holds its buffer. The collection and the
// resize that find that object dropped cannot run Python code themselves.
func TestReleaseMethodSetLater(t *testing.T) {
	inChild(t, func() {
		checkSameAsCPython(t, `
import array, gc, mmap, pickle, re, struct, sys, time
sys.unraisablehook = lambda u: print('unraisable', type(u.exc_value).__name__)
holders = {
    'PickleBuffer': pickle.PickleBuffer,
    'finditer': lambda b: re.finditer(b'a', b),
    'iter_unpack': lambda b: struct.iter_unpack('2s', b),
    'memoryview': memoryview,
}
def drop(new, hold, release):
    class Sub(new[0]): pass
    b = Sub(*new[1:])
    h = hold(b)
    Sub.__release_buffer__ = release
    return b
def collect():
    # until the finalizer of the holder has run
    end = time.monotonic() + 60
    while not log and time.monotonic() < end:
        gc.collect()
        time.sleep(0.001)
log = []
def release(self, view): log.append(view.nbytes)
def clears(self, view):
    log.append(view.nbytes)
    self.clear()
for new in (bytearray, b'aaaa'), (array.array, 'B', b'aaaa'), (mmap.mmap, -1, 64):
    for name, hold in holders.items():
        # A view of another exporter than an mmap is found by its next resize.
        if name == 'memoryview' and new[0] is not mmap.mmap: continue
        b = drop(new, hold, release)
        collect()
        print(new[0].__name__, name, log)
        log.clear()
        if new[0] is mmap.mmap:
            b.close()
            print(b.closed)
for name, hold in holders.items():
    if name == 'memoryview': continue
    for i in range(3):
        b = drop((bytearray, b'abcd' * 10), hold, clears)
        for k in range(100):
            try: b[1:3] = b''
            except BufferError: collect()
            else: break
        print(name, log, len(b))
        log.clear()
`)
	})
}
