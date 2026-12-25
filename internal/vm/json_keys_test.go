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
