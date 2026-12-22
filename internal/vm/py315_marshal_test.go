package vm

import (
	"testing"
)

// Tests of marshal version 6 of CPython 3.15, compared with the CPython 3.15
// reference through checkSameAsCPython.

// TestPy315MarshalVersion6Frozendict checks marshal version 6: exact
// frozendicts are written with TYPE_FROZENDICT, rejected in older versions,
// and their object references round-trip.
func TestPy315MarshalVersion6Frozendict(t *testing.T) {
	checkSameAsCPython(t, `import marshal

def call(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

print('version', marshal.version)
empty = frozendict()
fd = frozendict({'a': 1, 'b': (2, 3)})
shared = frozendict({'x': 'shared'})
for version in (5, 6):
    for name, make in [('empty', lambda: frozendict()), ('fd', lambda: frozendict({'a': 1}))]:
        call((version, name, 'hex'), lambda make=make, version=version: marshal.dumps(make(), version).hex())
    for name, value in [('empty', empty), ('fd', fd), ('shared-pair', [shared, shared])]:
        def roundtrip(value=value, version=version):
            try:
                back = marshal.loads(marshal.dumps(value, version))
            except Exception as e:
                return type(e).__name__ + ':' + str(e)
            if isinstance(back, list):
                return (type(back[0]).__name__, back[0] == shared, back[0] is back[1])
            return (type(back).__name__, back == value, type(back) is frozendict)
        print((version, name, 'roundtrip'), roundtrip())
`)
}

// TestPy315MarshalSetOrderAndMutation checks that set ordering never
// compares two elements, and that mutation of the set while one of its
// elements is marshalled raises CPython's RuntimeError.
func TestPy315MarshalSetOrderAndMutation(t *testing.T) {
	checkSameAsCPython(t, `import marshal, sys

n1 = complex(float('nan'), 0)
n2 = complex(float('nan'), 0)
try:
    print('nanset', marshal.dumps({n1, n2}).hex())
except Exception as e:
    print('nanset', type(e).__name__ + ':', e)

for op in ('add', 'remove'):
    def run(op=op):
        s = {1, 2}
        done = []
        def hook(event, args):
            if event == 'marshal.dumps' and type(args[0]) is int and not done:
                done.append(True)
                if op == 'add':
                    s.add(99)
                else:
                    for x in list(s):
                        if x is not args[0] and x != args[0]:
                            s.remove(x)
        sys.addaudithook(hook)
        try:
            return 'ok ' + marshal.dumps(s).hex()
        except Exception as e:
            return type(e).__name__ + ':' + str(e)
    print(op, run())
`)
}

// TestPy315MarshalBytesSingletonsAndRecursiveFrozenDict checks the
// one-byte bytes singletons of reads, and the recursion protection of
// frozendict references.
func TestPy315MarshalBytesSingletonsAndRecursiveFrozenDict(t *testing.T) {
	checkSameAsCPython(t, `import marshal

for x in (b'a', b'\x00', b'', b'ab'):
    a = marshal.loads(marshal.dumps(x))
    b = marshal.loads(marshal.dumps(x))
    print('bytes', repr(x), a is x, a is b, len(a))

lst = []
fd = frozendict({'x': lst})
lst.append(fd)
try:
    marshal.dumps(fd)
except Exception as e:
    print('recursive', type(e).__name__ + ':', e)
else:
    print('recursive', 'ok')
`)
}
