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
        if 'finditer' in name: continue # CPython 3.14 does not collect these
        if new is map and ' of a ' in name: continue # orochi keeps an mmap that refers to a view of itself
        refs = [cycle(new, hold) for i in range(20)]
        for i in range(3): gc.collect()
        # The last one can still be in a register.
        print(new.__name__, name, sum(r() is not None for r in refs) < 3)
def bytes(): return Bytes(b'abcdabcd')
def array_(): return Array('B', b'abcdabcd')
def map(): return Map(-1, 64)
for new in bytes, array_, map: run(new)
`)
}
