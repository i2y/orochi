package vm

import "testing"

// TestPickleDictSizesSameAsCPython reads dicts of every size around those at
// which a table grows, with str keys, with other keys among them, with a key
// twice, and in batches; the size of each dict shows how large its table is.
func TestPickleDictSizesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle, sys

class S(str): pass

def show(x): return len(x), sys.getsizeof(x), list(x.items())[:2], list(x.items())[-2:]

for n in [*range(1, 13), 20, 21, 22, 23, 41, 42, 43, 44, 84, 85, 86, 87, 170, 171, 172, 342, 999, 1000, 1001, 1002, 2001]:
    strs = {'k%d' % i: i for i in range(n)}
    kinds = [strs]
    for at in (0, n // 2, n - 1):
        for other in (7, 1.5, None, ('k1',), S('k1x')):
            items = list(strs.items()); items[at] = (other, 'other')
            kinds.append(dict(items))
    for d in kinds:
        for proto in (0, 1, 2, 5):
            if proto != 5 and d is not strs: continue
            x = pickle.loads(pickle.dumps(d, proto))
            assert x == d
            a = show(x); x['new'] = 1
            print(n, proto, a, sys.getsizeof(x))

def text(s): return b'\x8c' + bytes([len(s)]) + s
for n in (2, 5, 6, 11, 42, 43, 85, 86, 90):
    pairs = [text(b'k%d' % i) + b'K' + bytes([i]) for i in range(n)]
    for twice in (0, n // 2, n - 1):
        x = pickle.loads(b'\x80\x04}(' + b''.join(pairs) + pairs[twice][:-1] + b'Nu.')
        print(n, twice, show(x))
    # A second batch for the same dict, and a dict that holds itself.
    print(show(pickle.loads(b'\x80\x04}(' + b''.join(pairs) + b'u(' + b''.join(pairs[::-1]) + b'u.')))
    x = pickle.loads(b'\x80\x04}\x94(' + b''.join(pairs) + text(b'me') + b'h\x00u.')
    print(len(x), sys.getsizeof(x), x['me'] is x)
for bad in (b'\x80\x04}(' + text(b'a') + b'u.', b'\x80\x04}(' + text(b'a') + b'N]Nu.', b'\x80\x04}(' + text(b'a') + b'Nuu.', b'\x80\x04N(' + text(b'a') + b'Nu.', b'\x80\x04}(u.'):
    try: print(pickle.loads(bad))
    except Exception as e: print(type(e).__name__, e)
`)
}
