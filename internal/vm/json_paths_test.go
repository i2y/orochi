package vm

import "testing"

// TestJSONPaths compares json with CPython where the module has paths of its
// own: keys of all kinds and numbers, strings around eight characters, the
// kinds of the output, and calls of the C types with other arguments.
func TestJSONPaths(t *testing.T) {
	checkSameAsCPython(t, `
import json, sys, _json
from json import encoder, decoder, scanner

def attempt(f, *a, **k):
    try:
        r = f(*a, **k)
        print(ascii(r), type(r).__name__)
    except (ValueError, TypeError, OverflowError, StopIteration, RecursionError) as e:
        print(type(e).__name__, ascii(str(e)), ascii(getattr(e, 'value', None)))

# One str for equal keys, in objects of one document only.
for n in 1, 7, 8, 9, 20:
    keys = [f'key {i}' for i in range(n)] + ['', 'a', 'é', '\xff\xfe', 'Ā', '€uro', '\U0001f600', 'q"q', 'back\\slash', 'new\nline', 'a']
    for ensure in True, False:
        for doc in {k: i for i, k in enumerate(keys)}, {k: k for k in keys}:
            text = json.dumps([doc, doc, {'in': doc}], ensure_ascii=ensure)
            a, b, c = json.loads(text)
            assert a == b == c['in'] == doc, (a, doc)
            assert list(a) == list(b) == list(doc)
            assert all(x is y for x, y in zip(a, b)) and all(x is y for x, y in zip(a, c['in']))
            assert all(hash(x) == hash(y) and x.isascii() == y.isascii() for x, y in zip(a, doc))
            assert sys.getsizeof(a) == sys.getsizeof(b)
a, b = json.loads('[{"k\\u0065y": 1, "caf\\u00e9": 2}, {"key": 1, "caf\\u00e9": 3}]')
print([x is y for x, y in zip(a, b)], a, b)
print(json.loads('{"a": 1, "b": 2, "a": 3}'), json.loads('{"a": 1, "a": 3}', object_pairs_hook=list))
print(json.loads('[{"x": 1}, {"x": 2}]', object_hook=lambda d: [*d.items()]))

# Strings around the steps of eight, with something at each place.
for n in range(0, 26):
    for c in '', '"', '\\', '\n', '\x1f', ' ', '\x7f', '\x80', 'é', 'Ā', '\U0001f600':
        for at in {0, n // 2, max(n - 1, 0), n}:
            s = 'x' * at + c + 'y' * (n - at)
            for ensure in True, False:
                t = json.dumps(s, ensure_ascii=ensure)
                u = json.dumps({s: [s, s]}, ensure_ascii=ensure)
                assert json.loads(t) == s and json.loads(u) == {s: [s, s]}, (s, t, u)
                assert u == '{' + t + ': [' + t + ', ' + t + ']}', (s, u)
                assert u.isascii() == t.isascii()
for text in ('"abc', '"abcdefgh', '"abcdefghijklmnop', '"abcdefghijklmnopqrstuvw', '"abcdefghijklmno\n"', '"abcdefghijklmnopq\\', '"abcdefghijklmnopq\\u12',
             '{"abcdefghijklmnop', '{"abcdefghijklmnopqrs\t": 1}', '{"a', '{"', '{', '{"a"', '{"a":', '{"a":1', '{"a":1,', '{"a":1,}', '{"a" 1}', '{a: 1}', '{"é', '[{"a": 1}, {"a"', '', ' ', '"', '{"abc\\', '{"abc\\x": 1}'):
    attempt(json.loads, text)
    attempt(decoder.JSONDecoder(strict=False).decode, text)

# The kinds of the output and its growth.
for parts in ['a', 'é', 'Ā', '\U0001f600'], ['\U0001f600', 'a'], ['a' * 200, 'é' * 200, '€' * 200, 'b' * 200], ['é', 'e'], [1, 2.5, None, True, 'z' * 63, 'z' * 64, 'z' * 65]:
    for ensure in True, False:
        for sep in None, (',', ':'), ('é', '€'), ('', ''):
            s = json.dumps([parts, {str(p): p for p in parts}], ensure_ascii=ensure, separators=sep)
            print(len(s), sys.getsizeof(s), ascii(s[:70]), hash(s) == hash(''.join(list(s))))
class S(str):
    def __str__(self): return 'no'
class I(int):
    def __repr__(self): return 'no'
print(json.dumps({S('k'): S('v'), I(3): I(4), 'n' + S('m'): 1.0}), json.dumps({S('é'): S('€')}, ensure_ascii=False))
print(json.dumps({1: 1, 1.5: 2, None: 3, True: 4}), json.dumps({(1,): 1, 'a': 2}, skipkeys=True), json.dumps({'b': 1, 'a': 2}, sort_keys=True, indent=1))
x = {}; x['x'] = [x]
attempt(json.dumps, x)
attempt(json.dumps, {'a': [1, {2}]})
attempt(json.dumps, float('nan'), allow_nan=False)
attempt(json.dumps, [float('inf')], allow_nan=False)

# The C types with other arguments.
sc = scanner.c_make_scanner(decoder.JSONDecoder())
text = ' {"a": [1, "b"]} 12 '
attempt(sc, text, 1); attempt(sc, string=text, idx=17); attempt(sc, text, idx=1); attempt(sc, text, True); attempt(sc, text, 100)
attempt(sc, text, -1); attempt(sc, text, 2**40); attempt(sc, text, 2**80); attempt(sc, text, 1.0); attempt(sc, 5, 1); attempt(sc, b'1', 0); attempt(sc, text); attempt(sc, text, 1, 2)
attempt(sc, S(text), 1)
def make(*a, **k):
    e = encoder.c_make_encoder(*a, **k)
    return e([1, 'é', {'b': 1.5, 'a': None}], 0), e(('x',), _current_indent_level=0), e.sort_keys, e.skipkeys
enc = _json.encode_basestring_ascii
attempt(make, {}, None, enc, None, ': ', ', ', False, False, True)
attempt(make, None, None, _json.encode_basestring, None, ': ', ', ', True, True, True)
attempt(make, None, None, enc, ' ', ':', ',', 1, 'yes', [])
attempt(make, None, None, lambda s: '<' + s + '>', None, S(':'), ',', False, False, True)
attempt(make, None, None, enc, None, None, ',', False, False, True)
attempt(make, None, None, enc, None, ':', b',', False, False, True)
attempt(make, [], None, enc, None, ':', ',', False, False, True)
attempt(make, None, None, enc, None, ':', ',', False, False)
attempt(make, markers=None, default=None, encoder=enc, indent=None, key_separator=':', item_separator=',', sort_keys=False, skipkeys=False, allow_nan=True)
e = encoder.c_make_encoder(None, None, enc, None, ':', ',', False, False, True)
attempt(e, 1, 0); attempt(e, 1, 2**80); attempt(e, 1, 'a'); attempt(e, 1); attempt(e, [], True)
`)
}
