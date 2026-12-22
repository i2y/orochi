package vm

import "testing"

// TestDictDisplay compares dict displays with CPython: the size of their
// tables, equal keys, keys that are no exact strs, and errors.
func TestDictDisplay(t *testing.T) {
	checkSameAsCPython(t, `
import sys

class S(str):
    def __eq__(self, other):
        print('eq', repr(str(other)))
        return str(self) == str(other)
    __hash__ = str.__hash__

x = 1
for n in list(range(0, 24)) + [40, 85, 86, 170, 171, 400]:
    keys = [f'key{i}' for i in range(n)]
    for source in '{' + ', '.join(f'{k!r}: {i}' for i, k in enumerate(keys)) + '}', '{' + ', '.join(f'{k!r}: x' for k in keys) + '}', '{' + ', '.join(f'{i}: x' for i in range(n)) + '}':
        d = eval(source)
        print(n, len(d), sys.getsizeof(d), list(d) == keys, list(d)[-3:], d.get('key3'), 'no' in d)
        d['more'] = 2
        print(sys.getsizeof(d), len(d), list(d)[-2:])
        del d['more']
        print(sys.getsizeof(d), len(d), d == eval(source))

a, b = 'a', ''.join(['a', ''])
print({a: 1, 'b': 2, b: 3, 'c': 4, 'b': 5, 'a': x})
print({'a': 1, 'b': 2, S('a'): 3})
print({S('a'): 1, 'b': 2, 'a': 3})
print({'a': 1, 2: 2, 'c': 3, 2.0: 4, None: x, True: 5, 1: 6})
one = '\ud800'
print({one: 1, 'é': 2, '\U0001f600': 3, '': 4})

def key(k):
    print('key', k)
    return k

def value(v):
    print('value', v)
    return v

print({key('a'): value(1), key('b'): value(2), key('a'): value(3)})
for source in "{'a': 1, []: 2, 'c': key(3)}", "{'a': 1, 'b': {}, ('a', []): 3}", "{'a': key(1), 'b': 1 / 0, 'c': key(2)}":
    try:
        eval(source)
    except Exception as e:
        print(type(e).__name__, e)

d = {'a': 1, 'b': 2, 'c': 3, 'd': 4, 'e': 5, 'f': 6}
c = d.copy()
c['g'] = 7
del d['a']
print(d, c, sys.getsizeof(c))
for i in range(300):
    d[f'x{i}'] = i
e = dict(d)
e['x5'] = 'new'
print(len(d), d['x5'], e['x5'], d['x299'], sys.getsizeof(e))
`)
}
