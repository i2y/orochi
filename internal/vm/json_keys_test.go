package vm

import "testing"

// TestJSONObjectsSameAsCPython reads objects whose keys come again in the same
// order, in another one, with some left out, twice in one object, with
// escapes, and in numbers around the sizes at which the table of a dict grows;
// the size of each dict shows how large its table is.
func TestJSONObjectsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import json, random, sys

R = random.Random(20261225)

def show(x):
    if type(x) is dict:
        return '{%d %s}' % (sys.getsizeof(x), ' '.join(ascii(k) + ':' + show(v) for k, v in x.items()))
    if type(x) is list: return '[' + ' '.join(map(show, x)) + ']'
    return ascii(x)

def attempt(s, **kw):
    try: return show(json.loads(s, **kw))
    except ValueError as e: return type(e).__name__ + ': ' + str(e)

KEYS = ['', 'a', 'b', 'ab', 'abc', 'abd', 'a b', 'name', 'names', 'name\\"', '\\u0061', 'x\\ny', 'k' * 23, 'k' * 24, 'k' * 25, 'k' * 300]

def obj(depth, keys):
    pairs = []
    for k in keys:
        if R.random() < .1: continue
        r = R.randrange(8)
        if r == 0 and depth: v = obj(depth - 1, R.choice([keys, KEYS]))
        elif r == 1 and depth: v = '[' + ', '.join(obj(depth - 1, keys) for _ in range(R.randrange(4))) + ']'
        elif r == 2: v = '"' + R.choice(KEYS) + '"'
        else: v = str(R.randrange(1000))
        pairs.append('"%s": %s' % (k, v))
        if R.random() < .02: pairs.append(pairs[0])
    return '{' + ', '.join(pairs) + '}'

for n in range(300):
    keys = R.sample(KEYS, R.randrange(len(KEYS)))
    s = '[' + ','.join(obj(2, R.sample(keys, len(keys)) if n % 3 == 0 else keys) for _ in range(R.randrange(1, 5))) + ']'
    if n % 5 == 0: s = s[:-1] + ',"\u20ac"]'
    elif n % 5 == 1: s = s[:-1] + ',"\xe9"]'
    elif n % 5 == 2: s = s[:-1] + ',"\U0001f600"]'
    print(n, attempt(s))
    i = R.randrange(len(s))
    print(n, attempt(s[:i])[:300])
    print(n, attempt(s[:i] + R.choice(['"', '}', ',', ':', '\x01', '\\', 'x']) + s[i + 1:])[:300])

# The sizes at which a table grows, with one key twice, and a nested object in each.
for n in [*range(13), 20, 21, 22, 23, 41, 42, 43, 44, 84, 85, 86, 87, 169, 170, 171, 172, 255, 256, 342, 1000]:
    for twice in (None, 0, n // 2, n - 1):
        items = ['"k%d": {"k0": %d, "k1": [{}]}' % (i, i) if i % 7 == 0 else '"k%d": %d' % (i, i) for i in range(n)]
        if twice is not None and n: items.insert(R.randrange(n), '"k%d": "again"' % twice)
        x = json.loads('{' + ','.join(items) + '}')
        print(n, twice, len(x), sys.getsizeof(x), hash(show(x)) == hash(show(dict(x))), list(x)[:3], list(x.values())[-3:])
        x['new'] = 1; print(sys.getsizeof(x))

# Hooks see each object complete, the innermost first; one reads another document.
s = json.dumps([{'a': {'b': 1, 'c': {'b': 2}}, 'd': [{'b': 3}, {'b': 4}]}] * 2)
json.loads(s, object_hook=lambda d: print(show(d)))
json.loads(s, object_hook=lambda d: print(show(json.loads(s))) or d)
print(json.loads(s, object_pairs_hook=lambda p: p))
def fail(d):
    if 'd' in d: raise KeyError('hook')
    return d
for _ in range(3):
    try: json.loads(s, object_hook=fail)
    except KeyError as e: print(repr(e))
    print(show(json.loads(s)))

# Control characters in keys and strings where they are allowed.
d = json.JSONDecoder(strict=False)
print(d.decode('[{"a\x01b": "\x02", "c": 1}, {"a\x01b": "x", "c": 2}]'))
for t in ('[{"a": 1}, {"a', '[{"a": 1}, {"a"', '[{"ab": 1}, {"a": 1}, {"abc": 2}, {"ab": 3}]', '[{"ab": 1}, {"ab\x01": 1}]', '[{"ab": 1}, {"ab\\": 1}]'):
    print(attempt(t))
`)
}

// The encoder sorts the keys of a dict itself when all of them are strs, and else
// makes C's list of the items: the output, the order of the calls and the errors
// are the same in both cases.
func TestJSONSortKeys(t *testing.T) {
	checkSameAsCPython(t, `
import collections, json, random, types, zlib
R = random.Random(7)
def show(o, **kw):
    try:
        r = json.dumps(o, sort_keys=True, **kw)
        print(ascii(r) if len(r) < 400 else (len(r), zlib.crc32(r.encode())))
    except BaseException as e:
        print(type(e).__name__, ascii(str(e)), getattr(e, '__notes__', None))

for n in list(range(20)) + [31, 32, 33, 100, 1000, 4095, 4096, 4097, 9000]:
    keys = ['k%d' % i for i in range(n)]
    for order in (keys, keys[::-1], sorted(keys), R.sample(keys, n)):
        d = {k: i for i, k in enumerate(order)}
        show(d)
        assert list(json.loads(json.dumps(d, sort_keys=True))) == sorted(keys)
        assert list(d) == order

odd = ['', 'a', 'ab', 'a\0', 'a\0b', 'A', 'é', 'z', 'ÿ', 'Ā', '\ud800', '\uffff', '\U00010000', 'a\U0001f600', 'aé', 'aĀ', '"', '\\', '\n', ' ']
for _ in range(20):
    R.shuffle(odd)
    for kw in {}, dict(ensure_ascii=False), dict(indent=1), dict(separators=(',', ':')), dict(indent='\t', separators=(' ,', ' : ')):
        show(dict.fromkeys(odd[:R.randrange(21)], [{'b': 1, 'a': {}}, ()]), **kw)

class S(str):
    def __lt__(self, other):
        print('lt', str(self), str(other))
        return str.__gt__(self, other)
class D(dict):
    def items(self):
        print('items')
        return [('y', 1), ('x', 2), ('x', 1)]
class Bad(dict):
    def items(self):
        return [1, 2]
class Plain(dict):
    pass
for o in ({S('a'): 1, 'c': 2, 'b': 3}, {'a': 1, S('c'): 2, 'b': 3}, D(q=1), D(), Bad(q=1), Plain(b=1, a=2), collections.OrderedDict(b=1, a=2),
          collections.defaultdict(int, b=1, a=2), collections.Counter('hello'), {'a': 1, 1: 2}, {1: 2, 'a': 1}, {2: 1, 1: 2, True: 3, 1.5: 4},
          {None: 1}, {None: 1, 'a': 2}, {(1, 2): 1}, {'b': 1, (1, 2): 1}, {'b': {'d': 1, 'c': set()}, 'a': 1}, {'b': object, 'a': 1}, {'b': 1, 'a': float('nan')},
          types.MappingProxyType({'b': 1, 'a': 2}), frozendict(b=1, a=2), vars(types.SimpleNamespace(z=1, y=2, x=3))):
    show(o)
    show(o, skipkeys=True, indent=2)
    show(o, default=lambda x: ['default', type(x).__name__], allow_nan=False)

had = {'k%d' % i: i for i in range(10)}
for k in list(had)[::2]:
    del had[k]
had[1] = 1
del had[1]
show(had)

loop = {'b': 1, 'a': 2}
loop['c'] = [loop]
show(loop)

class X:
    pass
def changing(act):
    d = {'d': 4, 'x': X(), 'a': 1, 'z': 26, 'y': X()}
    def default(x):
        print('default', sorted(d))
        act(d)
        return None
    show(d, default=default)
    print(sorted(d))
changing(lambda d: d.clear())
changing(lambda d: d.update(z=0, zz=1))
changing(lambda d: d.pop('z', None))
changing(lambda d: d.update({5: 5}))
def fails(d):
    raise KeyError('no')
changing(fails)
for chunk in json.JSONEncoder(sort_keys=True).iterencode({'b': [1, {'d': 1, 'c': 2}], 'a': 1}):
    print(chunk)
`)
}
