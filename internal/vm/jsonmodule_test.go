// Tests of jsonmodule.go: programs that use _json, run by orochi and by
// CPython 3.15, whose output must be the same. They are the cases of
// Lib/test/test_json that exercise the C paths (test_scanstring,
// test_decode, test_fail, test_unicode, test_pass1, test_float,
// test_indent, test_separators, test_default, test_dump, test_recursion,
// test_speedups and test_encode_basestring_ascii), with more for the
// arguments, the errors and their positions, the hooks, the markers, every
// character width and big documents. The programs call _json directly or
// through small stand-ins for json.decoder.JSONDecoder and
// json.encoder.JSONEncoder (Decoder, Encoder, loads and dumps in
// jsonPrelude), which do with _json what Lib/json does.
//
// _json raises json.decoder.JSONDecodeError, which it imports.

package vm

import (
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

// jsonPrelude starts each program of the tests: the helpers of the
// programs (see the header).
const jsonPrelude = `import sys
import _json
import json.decoder
from json.decoder import JSONDecodeError

NaN = float('nan')
PosInf = float('inf')
NegInf = float('-inf')
_CONSTANTS = {
    '-Infinity': NegInf,
    'Infinity': PosInf,
    'NaN': NaN,
}


def _ws(s, i):
    # json.decoder's WHITESPACE.match(s, i).end()
    while i < len(s) and s[i] in ' \t\n\r':
        i += 1
    return i


class Decoder:
    # json.decoder.JSONDecoder, the context of _json.make_scanner.
    def __init__(self, *, object_hook=None, parse_float=None,
            parse_int=None, parse_constant=None, strict=True,
            object_pairs_hook=None, array_hook=None):
        self.object_hook = object_hook
        self.parse_float = parse_float or float
        self.parse_int = parse_int or int
        self.parse_constant = parse_constant or _CONSTANTS.__getitem__
        self.strict = strict
        self.object_pairs_hook = object_pairs_hook
        self.array_hook = array_hook
        self.memo = {}
        self.scan_once = _json.make_scanner(self)

    def decode(self, s):
        obj, end = self.raw_decode(s, idx=_ws(s, 0))
        end = _ws(s, end)
        if end != len(s):
            raise JSONDecodeError("Extra data", s, end)
        return obj

    def raw_decode(self, s, idx=0):
        try:
            obj, end = self.scan_once(s, idx)
        except StopIteration as err:
            raise JSONDecodeError("Expecting value", s, err.value) from None
        return obj, end


def loads(s, **kw):
    # json.loads of a str
    if s.startswith('\ufeff'):
        raise JSONDecodeError("Unexpected UTF-8 BOM (decode using utf-8-sig)",
                              s, 0)
    return Decoder(**kw).decode(s)


class Encoder:
    # json.encoder.JSONEncoder over _json.make_encoder.
    item_separator = ', '
    key_separator = ': '
    def __init__(self, *, skipkeys=False, ensure_ascii=True,
            check_circular=True, allow_nan=True, sort_keys=False,
            indent=None, separators=None, default=None):
        self.skipkeys = skipkeys
        self.ensure_ascii = ensure_ascii
        self.check_circular = check_circular
        self.allow_nan = allow_nan
        self.sort_keys = sort_keys
        self.indent = indent
        if separators is not None:
            self.item_separator, self.key_separator = separators
        elif indent is not None:
            self.item_separator = ','
        if default is not None:
            self.default = default

    def default(self, o):
        raise TypeError(f'Object of type {o.__class__.__name__} '
                        f'is not JSON serializable')

    def encode(self, o):
        if isinstance(o, str):
            if self.ensure_ascii:
                return _json.encode_basestring_ascii(o)
            else:
                return _json.encode_basestring(o)
        chunks = self.iterencode(o)
        if not isinstance(chunks, (list, tuple)):
            chunks = list(chunks)
        return ''.join(chunks)

    def iterencode(self, o):
        if self.check_circular:
            markers = {}
        else:
            markers = None
        if self.ensure_ascii:
            _encoder = _json.encode_basestring_ascii
        else:
            _encoder = _json.encode_basestring
        if self.indent is None or isinstance(self.indent, str):
            indent = self.indent
        else:
            indent = ' ' * self.indent
        _iterencode = _json.make_encoder(
            markers, self.default, _encoder, indent,
            self.key_separator, self.item_separator, self.sort_keys,
            self.skipkeys, self.allow_nan)
        return _iterencode(o, 0)


def dumps(obj, *, cls=None, **kw):
    return (cls or Encoder)(**kw).encode(obj)


def mask(s):
    # s with the addresses in reprs (" at 0x...") masked.
    i = s.find(' at 0x')
    while i >= 0:
        j = i + 6
        while j < len(s) and s[j] in '0123456789abcdef':
            j += 1
        s = s[:i] + ' at 0x?' + s[j:]
        i = s.find(' at 0x', i + 1)
    return s


def describe(e):
    # The type, message and attributes of the exception e.
    r = [type(e).__name__, mask(str(e))]
    if isinstance(e, JSONDecodeError):
        r.append((e.msg, e.pos, e.lineno, e.colno))
    if isinstance(e, StopIteration):
        r.append(('value', e.value))
    if hasattr(e, '__notes__'):
        r.append(('notes', e.__notes__))
    return ascii(r)


def show(f, *args, **kw):
    # Prints what f(*args, **kw) returns or raises.
    try:
        r = f(*args, **kw)
    except Exception as e:
        print('  raises', describe(e))
    else:
        print('  ', ascii(r))
`

// checkJsonProgram runs jsonPrelude followed by src with orochi and with
// CPython 3.15 (checkSameAsCPython).
func checkJsonProgram(t *testing.T, src string) {
	t.Helper()
	checkSameAsCPython(t, jsonPrelude+src)
}

// TestJsonModule checks the module, its functions and its types: names,
// docstrings, members (read-only), the attributes make_scanner reads from
// its context and their order, and the errors of their arguments.
func TestJsonModule(t *testing.T) {
	checkJsonProgram(t, `print(_json.__name__, ascii(_json.__doc__))
print(sorted(n for n in dir(_json) if not n.startswith('__')))
for f in (_json.scanstring, _json.encode_basestring_ascii, _json.encode_basestring):
    print(f.__name__, f.__module__, type(f).__name__, f.__text_signature__)
    print(ascii(f.__doc__))
S, E = _json.make_scanner, _json.make_encoder
for T in (S, E):
    print(T, T.__name__, T.__qualname__, T.__module__, ascii(T.__doc__),
          T.__text_signature__, T.__basicsize__, T.__itemsize__,
          T.__dictoffset__, T.__weakrefoffset__, T.__base__)
for name in ('strict', 'object_hook', 'object_pairs_hook', 'array_hook',
             'parse_float', 'parse_int', 'parse_constant'):
    d = S.__dict__[name]
    print(' ', name, type(d).__name__, ascii(d.__doc__), d.__qualname__)
for name in ('markers', 'default', 'encoder', 'indent', 'key_separator',
             'item_separator', 'sort_keys', 'skipkeys'):
    d = E.__dict__[name]
    print(' ', name, type(d).__name__, ascii(d.__doc__), d.__qualname__)
print(type(S.__dict__['__call__']).__name__, type(S.__dict__['__new__']).__name__)
for base in (S, E):
    try:
        class X(base):
            pass
    except TypeError as e:
        print(' ', describe(e))

d = Decoder(strict=0, parse_int=float)
s = d.scan_once
print(type(s).__name__, s.strict, s.object_hook, s.object_pairs_hook,
      s.parse_float, s.parse_int, s.parse_constant == _CONSTANTS.__getitem__)
for name in ('strict', 'parse_int', 'foo'):
    for op in ('set', 'del'):
        try:
            if op == 'set':
                setattr(s, name, 1)
            else:
                delattr(s, name)
        except AttributeError as e:
            print(' ', op, name, describe(e))

markers = {}
e = _json.make_encoder(markers, repr, _json.encode_basestring, '\t',
                       ':', ',', 1, [], 'x')
print(type(e).__name__, e.markers is markers, e.default is repr,
      e.encoder is _json.encode_basestring, ascii(e.indent),
      e.key_separator, e.item_separator, e.sort_keys, e.skipkeys)
for name in ('sort_keys', 'markers', 'allow_nan'):
    try:
        setattr(e, name, 1)
    except AttributeError as x:
        print(' ', name, describe(x))
e = _json.make_encoder(markers=None, default=None, encoder=None, indent=None,
                       key_separator='', item_separator='', sort_keys=0,
                       skipkeys=0, allow_nan=0)
print(e.markers, e.default, e.encoder, e.indent, ascii(e.key_separator),
      ascii(e.item_separator), e.sort_keys, e.skipkeys)

class Ctx:
    def __getattr__(self, name):
        print('  getattr', name)
        if name == 'strict':
            return []
        return name
s = _json.make_scanner(Ctx())
print(s.strict, s.object_hook, s.object_pairs_hook, s.array_hook,
      s.parse_float, s.parse_int, s.parse_constant)
s = _json.make_scanner(context=Ctx())
show(_json.make_scanner)
show(_json.make_scanner, 1)
show(_json.make_scanner, Ctx(), Ctx())
show(_json.make_scanner, ctx=Ctx())

class BadBool:
    def __bool__(self):
        1/0

class C:
    strict = BadBool()
show(_json.make_scanner, C())
for name in ('object_hook', 'object_pairs_hook', 'array_hook', 'parse_float',
             'parse_int', 'parse_constant'):
    class C:
        strict = True
    for n in ('object_hook', 'object_pairs_hook', 'array_hook', 'parse_float',
              'parse_int', 'parse_constant'):
        if n == name:
            break
        setattr(C, n, None)
    show(_json.make_scanner, C())
show(_json.make_scanner, 'string')

try:
    import weakref
except ImportError:
    pass
`)
}

// TestJsonScanstring checks scanstring: test_scanstring's cases, every
// escape of the first 256 characters, the surrogate pairs, the control
// characters with strict and without, the errors and their positions,
// the arguments, every character width and big strings.
func TestJsonScanstring(t *testing.T) {
	checkJsonProgram(t, `scanstring = _json.scanstring

# Lib/test/test_json/test_scanstring.py: test_scanstring
for args in [
    ('"z\U0001d120x"', 1, True),
    ('"\\u007b"', 1, True),
    ('"A JSON payload should be an object or array, not a string."', 1, True),
    ('["Unclosed array"', 2, True),
    ('["extra comma",]', 2, True),
    ('["double extra comma",,]', 2, True),
    ('["Comma after the close"],', 2, True),
    ('["Extra close"]]', 2, True),
    ('{"Extra comma": true,}', 2, True),
    ('{"Extra value after close": true} "misplaced quoted value"', 2, True),
    ('{"Illegal expression": 1 + 2}', 2, True),
    ('{"Illegal invocation": alert()}', 2, True),
    ('{"Numbers cannot have leading zeroes": 013}', 2, True),
    ('{"Numbers cannot be hex": 0x14}', 2, True),
    ('[[[[[[[[[[[[[[[[[[[["Too deep"]]]]]]]]]]]]]]]]]]]]', 21, True),
    ('{"Missing colon" null}', 2, True),
    ('{"Double colon":: null}', 2, True),
    ('{"Comma instead of colon", null}', 2, True),
    ('["Colon instead of comma": false]', 2, True),
    ('["Bad value", truth]', 2, True),
]:
    show(scanstring, *args)

# test_surrogates
for given in [
    '"z\\ud834\\u0079x"',
    '"z\\ud834\\udd20x"',
    '"z\\ud834\\ud834\\udd20x"',
    '"z\\ud834x"',
    '"z\\ud834\udd20x12345"',
    '"z\\udd20x"',
    '"z\ud834\udd20x"',
    '"z\ud834\\udd20x"',
    '"z\ud834x"',
    '"\\ud834\\udd20"',
    '"\\ud834\\udd20',
    '"\\ud834\\udd2',
    '"\\ud834\\u"',
    '"\\ud834\\"',
    '"\\ud834\\n"',
    '"\\ud834\\u0041"',
    '"\\udbff\\udfff"',
    '"\\ud800\\udc00"',
    '"\\ud834\\ud834"',
    '"\\ud834\\ud834\\udd20\\udd20"',
    '"\\uDBFF\\uDFFFz"',
]:
    show(scanstring, given, 1, True)

# test_bad_escapes
for s in [
    '"\\"',
    '"\\x"',
    '"\\u"',
    '"\\u0"',
    '"\\u01"',
    '"\\u012"',
    '"\\uz012"',
    '"\\u0z12"',
    '"\\u01z2"',
    '"\\u012z"',
    '"\\u0x12"',
    '"\\u0X12"',
    '"\\u{0}"'.format("\uff10" * 4),
    '"\\u 123"',
    '"\\u-123"',
    '"\\u+123"',
    '"\\u1_23"',
    '"\\ud834\\"',
    '"\\ud834\\u"',
    '"\\ud834\\ud"',
    '"\\ud834\\udd"',
    '"\\ud834\\udd2"',
    '"\\ud834\\uzdd2"',
    '"\\ud834\\udzd2"',
    '"\\ud834\\uddz2"',
    '"\\ud834\\udd2z"',
    '"\\ud834\\u0x20"',
    '"\\ud834\\u0X20"',
    '"\\ud834\\u{0}"'.format("\uff10" * 4),
    '"\\ud834\\u 123"',
    '"\\ud834\\u-123"',
    '"\\ud834\\u+123"',
    '"\\ud834\\u1_23"',
    '"\\u1234',
    '"\\u1234"',
    '"\\',
    '"abc\\',
    '"abc',
    '"',
    'x"\\uFFFF"',
]:
    show(scanstring, s, 1, True)

# test_overflow, and the arguments
show(scanstring, "xxx", sys.maxsize + 1)
show(scanstring, "xxx", -sys.maxsize - 2)
show(scanstring, '"xxx"', -1)
show(scanstring, '"xxx"', 6)
show(scanstring, '"xxx"', 5)
show(scanstring, '"xxx"', 4)
show(scanstring, '"xxx"', 0)
show(scanstring, '"xxx"', 1.0)
show(scanstring, '"xxx"')
show(scanstring)
show(scanstring, '"xxx"', 1, True, 4)
show(scanstring, b'"xxx"', 1)
show(scanstring, ['"xxx"'], 1)
show(scanstring, '"xxx"', 1, strict=False)
show(scanstring, '"x\tx"', 1, [])
show(scanstring, '"x\tx"', 1, [0])
show(scanstring, '"x\tx"', 1, 0.0)

class BadBool:
    def __bool__(self):
        1/0
show(scanstring, '"x"', 1, BadBool())

class Index:
    def __index__(self):
        return 1
show(scanstring, '"x"', Index())

# Every control character, strict and not.
for i in range(0x21):
    c = chr(i)
    show(scanstring, '"a%sb"' % c, 1, True)
    show(scanstring, '"a%sb"' % c, 1, False)
show(scanstring, '"\x7f\x80\x9f"', 1)

# Every escape of the first 256 characters, strict and not.
for i in range(0x100):
    c = chr(i)
    for strict in (True, False):
        try:
            r = scanstring('"\\%s"' % c, 1, strict)
        except JSONDecodeError as e:
            print(i, strict, e.msg, e.pos)
        else:
            print(i, strict, ascii(r))

# Every character width: the fast path (no escape) and the writer.
for s in ['abc', 'caf\xe9', '\xff\xfe', '\u20ac uro', '\U0001f600 face',
          '\ud800', '\udfff\ud800', 'mixed \xe9\u20ac\U0001f600',
          '']:
    for doc in ['"%s"' % s, '"%s\\n"' % s, '"\\t%s"' % s, '"%s\\u20ac%s"' % (s, s),
                '"%s\\ud83d\\ude00"' % s, 'xx"%s" tail' % s, '"%s' % s,
                '"%s\x01"' % s]:
        show(scanstring, doc, doc.index('"') + 1)
        show(scanstring, doc, doc.index('"') + 1, False)

# The result of the fast path.
s = '"abc"'
r = scanstring(s, 1)[0]
print(type(r).__name__, r == 'abc')
class S(str):
    pass
show(scanstring, S('"ab\\ncd"'), 1)
r = scanstring(S('"abcd" '), 1)
print(type(r[0]).__name__, ascii(r))

# Big strings.
big = 'x' * 100000
r = scanstring('"' + big + '"', 1)
print(len(r[0]), r[1])
big = 'a\\n\\u00e9\\u20ac\\ud83d\\ude00' * 20000
r = scanstring('"' + big + '"', 1)
print(len(r[0]), r[1], ascii(r[0][:20]), ascii(r[0][-20:]))
big = '\U0001f600\u20ac\xe9 ' * 30000
r = scanstring('"' + big + '\\""', 1)
print(len(r[0]), r[1], r[0] == big + '"')
`)
}

// TestJsonDecode checks test_decode's cases: parse_float, parse_int,
// parse_constant, object_hook, object_pairs_hook, the memo of the keys,
// the errors, and the limit of the digits of an int.
func TestJsonDecode(t *testing.T) {
	checkJsonProgram(t, `# Lib/test/test_json/test_decode.py
class Decimalish:
    def __init__(self, s):
        self.s = s
    def __repr__(self):
        return 'Decimalish(%r)' % self.s
show(loads, '1.1', parse_float=Decimalish)
show(loads, '[1.1, 2, -0.5e3, 7E+2, 1e-2]', parse_float=Decimalish)
show(loads, '1', parse_int=float)
show(loads, '[1, -2, 0, -0, 12345678901234567890]', parse_int=str)
for num in ["1\uff10", "0.\uff10", "0e\uff10", "\uff11", "-\uff11"]:
    show(loads, num)
for constant, expected in [("Infinity", "INFINITY"), ("-Infinity", "-INFINITY"),
                           ("NaN", "NAN")]:
    show(loads, constant, parse_constant=str.upper)
show(loads, '[NaN, Infinity, -Infinity]')
for constant in ["nan", "NAN", "naN", "infinity", "INFINITY", "inFiniTy",
                 "Infinit", "-Infinit", "Na", "-", "-I", "nul", "tru", "fals",
                 "null", "true", "false", "nulll", "-0", "-01", "01", "1.", "1.e5",
                 "1e", "1e+", "1E-", "1e5", "-1.5E-05x", ".5", "+1", "1ee", "--1"]:
    show(loads, constant)
show(loads, '{}')
show(loads, '[]')
show(loads, '""')
s = '{"xkd":1, "kcw":2, "art":3, "hxm":4, "qrt":5, "pad":6, "hoy":7}'
show(loads, s)
show(loads, s, object_pairs_hook=lambda x: x)
class OD(dict):
    def __init__(self, pairs):
        print('  OD', ascii(pairs))
        dict.__init__(self, pairs)
show(loads, s, object_pairs_hook=OD)
show(loads, s, object_pairs_hook=OD, object_hook=lambda x: None)
show(loads, '{}', object_pairs_hook=OD)
show(loads, '{"empty": {}}', object_pairs_hook=OD)
show(loads, '{"a": {"b": [{"c": 1}]}}', object_hook=lambda d: ('hooked', sorted(d.items())))
show(loads, '{"a": {}}', object_hook=lambda d: 1/0)
show(loads, '{"a": {}}', object_pairs_hook=lambda d: 1/0)
show(loads, '1.5', parse_float=lambda s: 1/0)
show(loads, '15', parse_int=lambda s: 1/0)
show(loads, 'NaN', parse_constant=lambda s: 1/0)
show(loads, '{   "key"    :    "value"    ,  "k":"v"    }')
show(loads, ' \t\n\r[ \t\n\r1 \t\n\r, \t\n\r{ \t\n\r"a" \t\n\r: \t\n\r2 \t\n\r} \t\n\r] \t\n\r')

# check_keys_reuse
s = '[{"a_key": 1, "b_\xe9": 2}, {"a_key": 3, "b_\xe9": 4}]'
rval = loads(s)
(a, b), (c, d) = sorted(rval[0]), sorted(rval[1])
print(a is c, b is d)
decoder = Decoder()
rval = decoder.decode(s)
(a, b), (c, d) = sorted(rval[0]), sorted(rval[1])
print(a is c, b is d, decoder.memo)
rval = decoder.decode('[{"k": 1}, {"k": 2}, {"k": {"k": 3}}]')
ks = [list(rval[0])[0], list(rval[1])[0], list(rval[2])[0], list(rval[2]['k'])[0]]
print(all(k is ks[0] for k in ks))
r1 = decoder.decode('{"k": 1}')
r2 = decoder.decode('{"k": 1}')
print(list(r1)[0] == list(r2)[0])
rval = loads('[{"x": 1}]', object_pairs_hook=lambda p: p)
print(ascii(rval))

show(loads, '[1, 2, 3]5')
show(loads, '["abc\\y"]')
bom_json = "\ufeff[1,2,3]"  # "[1,2,3]".encode('utf-8-sig').decode('utf-8')
show(loads, bom_json)
bom = "\ufeff"  # ''.encode('utf-8-sig').decode('utf-8')
show(loads, f'"{bom}"')
d = Decoder()
show(d.raw_decode, 'a'*42, -50000)
show(d.raw_decode, '[1] [2]', 0)
show(d.raw_decode, '[1] [2]', 3)
show(d.raw_decode, '[1] [2]', 4)
show(d.raw_decode, '[1] [2]', 7)
show(d.raw_decode, '[1] [2]', 8)

# test_limit_int
show(lambda: len(str(loads('1' * 4300))))
show(loads, '1' * 4301)
show(loads, '-' + '1' * 4301)
show(loads, '[' + '1' * 4301 + ']')
sys.set_int_max_str_digits(5000)
show(lambda: len(str(loads('1' * 5000))))
show(loads, '1' * 5001)
sys.set_int_max_str_digits(0)
show(lambda: len(str(loads('7' * 20000))))
sys.set_int_max_str_digits(4300)
show(lambda: loads('1' * 5000, parse_int=len))
show(lambda: loads('1.' + '1' * 5000))
show(lambda: loads('1e400'))
show(lambda: loads('[23456789012E666, -23456789012E666, 1e-400, -0.0, 0.0]'))
`)
}

// TestJsonPass1 decodes and encodes test_pass1's document.
func TestJsonPass1(t *testing.T) {
	checkJsonProgram(t, `# Lib/test/test_json/test_pass1.py
JSON = r'''
[
    "JSON Test Pattern pass1",
    {"object with 1 member":["array with 1 element"]},
    {},
    [],
    -42,
    true,
    false,
    null,
    {
        "integer": 1234567890,
        "real": -9876.543210,
        "e": 0.123456789e-12,
        "E": 1.234567890E+34,
        "":  23456789012E66,
        "zero": 0,
        "one": 1,
        "space": " ",
        "quote": "\"",
        "backslash": "\\",
        "controls": "\b\f\n\r\t",
        "slash": "/ & \/",
        "alpha": "abcdefghijklmnopqrstuvwyz",
        "ALPHA": "ABCDEFGHIJKLMNOPQRSTUVWYZ",
        "digit": "0123456789",
        "0123456789": "digit",
        "special": "`+"`"+`1~!@#$%^&*()_+-={':[,]}|;.</>?",
        "hex": "\u0123\u4567\u89AB\uCDEF\uabcd\uef4A",
        "true": true,
        "false": false,
        "null": null,
        "array":[  ],
        "object":{  },
        "address": "50 St. James Street",
        "url": "http://www.JSON.org/",
        "comment": "// /* <!-- --",
        "# -- --> */": " ",
        " s p a c e d " :[1,2 , 3

,

4 , 5        ,          6           ,7        ],"compact":[1,2,3,4,5,6,7],
        "jsontext": "{\"object with 1 member\":[\"array with 1 element\"]}",
        "quotes": "&#34; \u0022 %22 0x22 034 &#x22;",
        "\/\\\"\uCAFE\uBABE\uAB98\uFCDE\ubcda\uef4A\b\f\n\r\t`+"`"+`1~!@#$%^&*()_+-=[]{}|;:',./<>?"
: "A key can be any string"
    },
    0.5 ,98.6
,
99.44
,

1066,
1e1,
0.1e1,
1e-1,
1e00,2e+00,2e-00
,"rosebud"]
'''
res = loads(JSON)
print(ascii(res))
out = dumps(res)
print(ascii(out))
print(res == loads(out))
for kw in [dict(indent=2), dict(sort_keys=True, indent='\t'), dict(ensure_ascii=False),
           dict(separators=(',', ':'))]:
    print(ascii(dumps(res, **kw)))
`)
}

// TestJsonFail checks the errors of test_fail's documents: their
// messages and positions, with strict and without.
func TestJsonFail(t *testing.T) {
	checkJsonProgram(t, `# Lib/test/test_json/test_fail.py
JSONDOCS = [
    '"A JSON payload should be an object or array, not a string."',
    '["Unclosed array"',
    '{unquoted_key: "keys must be quoted"}',
    '["extra comma",]',
    '["double extra comma",,]',
    '[   , "<-- missing value"]',
    '["Comma after the close"],',
    '["Extra close"]]',
    '{"Extra comma": true,}',
    '{"Extra value after close": true} "misplaced quoted value"',
    '{"Illegal expression": 1 + 2}',
    '{"Illegal invocation": alert()}',
    '{"Numbers cannot have leading zeroes": 013}',
    '{"Numbers cannot be hex": 0x14}',
    '["Illegal backslash escape: \\x15"]',
    '[\\naked]',
    '["Illegal backslash escape: \\017"]',
    '[[[[[[[[[[[[[[[[[[[["Too deep"]]]]]]]]]]]]]]]]]]]]',
    '{"Missing colon" null}',
    '{"Double colon":: null}',
    '{"Comma instead of colon", null}',
    '["Colon instead of comma": false]',
    '["Bad value", truth]',
    "['single quote']",
    '["\ttab\tcharacter\tin\tstring\t"]',
    '["tab\\   character\\   in\\  string\\  "]',
    '["line\nbreak"]',
    '["line\\\nbreak"]',
    '[0e]',
    '[0e+]',
    '[0e+-1]',
    '{"Comma instead if closing brace": true,',
    '["mismatch"}',
    '["A\u001FZ control characters in string"]',
]
for idx, doc in enumerate(JSONDOCS):
    print(idx + 1)
    show(loads, doc)
    show(loads, doc, strict=False)

# test_truncated_input, test_unexpected_data, test_extra_data, test_linecol
for data in ['', '[', '[42', '[42,', '["', '["spam', '["spam"', '["spam",',
             '{', '{"', '{"spam', '{"spam"', '{"spam":', '{"spam":42',
             '{"spam":42,', '"', '"spam',
             '[,', '{"spam":[}', '[42:', '[42 "spam"', '[42,]', '{"spam":[42}',
             '["]', '["spam":', '["spam",]', '{:', '{,', '{42', '[{]',
             '{"spam",', '{"spam"}', '[{"spam"]', '{"spam":}', '[{"spam":]',
             '{"spam":42 "ham"', '[{"spam":42]', '{"spam":42,}',
             '{"spam":42 , }', '[123  , ]',
             '[]]', '{}}', '[],[]', '{},{}', '42,"spam"', '"spam",42',
             '!', ' !', '\n!', '\n  \n\n     !',
             '[1,\n2,\n\n3,\n]', '{"a":\n\n1,\n"b"\n:\n}',
             '[\u20ac]', '["\u20ac", \U0001f600]', '{"\U0001f600": 1,}']:
    show(loads, data)
`)
}

// TestJsonUnicodeDecode checks the decoding of test_unicode: the
// escapes, every \\uXXXX escape of the BMP, the surrogates and documents
// of every character width.
func TestJsonUnicodeDecode(t *testing.T) {
	checkJsonProgram(t, `# Lib/test/test_json/test_unicode.py, the decoding
show(loads, '"\\b\\t\\n\\f\\r"')
s = ''.join(map(chr, range(32)))
for c in s:
    show(loads, f'"{c}"')
show(loads, f'"{s}"', strict=False)
show(loads, '"\x7f"')
show(loads, '"\\"\\\\\\/"')
for c in sorted(set(map(chr, range(0x100))) - set('"\\/bfnrt')):
    show(loads, f'"\\{c}"')
    show(loads, f'"\\{c}"', strict=False)
u = 'z\U0001d120x'
show(loads, f'"{u}"')
show(loads, '"z\\ud834\\udd20x"')
bad = []
for i in range(0, 0xd7ff):
    u = chr(i)
    s = f'"\\u{i:04x}"'
    if loads(s) != u:
        bad.append(i)
    s = f'"\\u{i:04X}"'
    if loads(s) != u:
        bad.append(i)
print(bad)
for i in list(range(0xd7f0, 0xe010)) + list(range(0xfff0, 0x10000)):
    print(i, ascii(loads(f'"\\u{i:04x}"')), ascii(loads(f'"x\\u{i:04x}\\udc00"')))
show(loads, '"\uD83D"')
show(loads, '"\\uD83D"')
show(loads, '"\udc0d"')
show(loads, '"\\udc0d"')
print(type(loads('""')), type(loads('"a"')), type(loads('["a"]')[0]))
# Every character width in documents.
for doc in ['["caf\xe9", {"\xe9": "\xff"}]', '["\u20ac", {"\u20ac": 1.5e3}]',
            '["\U0001f600", {"\U0001f600": [null, true]}]',
            '["\xe9\u20ac\U0001f600\\u00e9\\u20ac\\ud83d\\ude00"]',
            '\u3000[1]', '[1\u3000]', '{"a"\xa0:1}', '[1,\xa02]', '[1,\U0001f600]',
            '{"\U0001f600" 1}', '{"a":1\U0001f600}', '{"a":1,\U0001f600}',
            '[\U0001f600', '["\U0001f600', '[1\U0001f600',
            '[-\U0001f600]', '[1.\U0001f600]', '[1e\U0001f600]', '[0\U0001f600]',
            '[1.5e\u20ac]', '[N\xe9]', '[nul\xe9]', '[-Infinit\xe9]']:
    show(loads, doc)
    show(loads, doc, parse_int=lambda s: ('int', s), parse_float=lambda s: ('float', s))
`)
}

// TestJsonScanner calls a scanner directly: the StopIteration of each
// place where there is no term, the arguments, the memo of each call,
// and the hooks with the strs they get.
func TestJsonScanner(t *testing.T) {
	checkJsonProgram(t, `scan_once = Decoder().scan_once
for s, idx in [('', 0), ('x', 0), ('[1]', 3), ('[1]', 4), ('[1]', 1), ('[1]', 2),
               ('  1', 0), ('  1', 2), ('-', 0), ('-x', 0), ('-1', 0), ('1', -1),
               ('[1]', -1), ('"a"', 0), ('"a"', 1), ('{"a":1}', 0), ('{"a":1}', 1),
               ('{"a":1}', 5), ('nullx', 0), ('null', 1), ('n', 0), ('nu', 0),
               ('true', 0), ('false', 0), ('NaN', 0), ('Infinity', 0),
               ('-Infinity', 0), ('-Infinity', 1), ('Infinityy', 0), ('NaNa', 0),
               ('[1,2,3]', 0), ('1.5e3,', 0), ('0x', 0), ('00', 0), ('-0.0e-0', 0),
               ('1E5', 0), ('1e', 0), ('1.e', 0), ('1.5e', 0), ('1.5e+', 0),
               ('1.5E-x', 0), ('12.', 0), ('12.x', 0), ('0.5', 0), ('-.5', 0)]:
    show(scan_once, s, idx)
show(scan_once, string='[1]', idx=0)
show(scan_once, '[1]', idx=0)
show(scan_once, '[1]')
show(scan_once)
show(scan_once, '[1]', 0, 1)
show(scan_once, b'[1]', 0)
show(scan_once, '[1]', 0.0)
show(scan_once, '[1]', sys.maxsize)
show(scan_once, '[1]', sys.maxsize + 1)
show(scan_once, '[1]', -sys.maxsize - 1)
show(scan_once, '[1]', foo=1)
class S(str):
    pass
show(scan_once, S('[1, "a"]'), 0)
show(scan_once, '{"a": {"b": "c"}}', 0)

# The memo is new for each call.
r1 = scan_once('{"key": 1}', 0)[0]
r2 = scan_once('{"key": 1}', 0)[0]
print(list(r1)[0] is list(r2)[0])
r = scan_once('[{"key": 1}, {"key": 2}]', 0)[0]
print(list(r[0])[0] is list(r[1])[0])

# The hooks, called with the arguments C gives them.
calls = []
def hook(name):
    def f(*args):
        calls.append((name, args))
        return (name,) + args
    return f
d = Decoder(object_hook=hook('object_hook'), parse_float=hook('parse_float'),
            parse_int=hook('parse_int'), parse_constant=hook('parse_constant'))
show(d.scan_once, '{"a": [1, 2.5, -3e2, NaN, -Infinity, {"b": {}}], "c": 0}', 0)
for c in calls:
    print('  ', ascii(c), [type(a).__name__ for a in c[1]])
for x in ['1', '1.5', 'NaN', 'Infinity', '-Infinity']:
    for s in ['[%s]' % x, '[\xe9, %s]' % x, '[%s, "\u20ac"]' % x,
              '["\U0001f600", %s]' % x]:
        calls.clear()
        try:
            d.scan_once(s, 0)
        except Exception as e:
            print('  ', describe(e))
        print('  ', ascii(calls))
calls.clear()
d = Decoder(object_pairs_hook=hook('pairs'), object_hook=hook('object_hook'))
show(d.scan_once, '{"a": {"b": 1}, "c": {}}', 0)
print('  ', ascii(calls))

class Strict:
    def __init__(self, v):
        self.v = v
    def __bool__(self):
        print('  __bool__')
        return self.v
for v in (True, False):
    class Ctx:
        strict = Strict(v)
        object_hook = object_pairs_hook = None
        array_hook = None
        parse_float = float
        parse_int = int
        parse_constant = str
    sc = _json.make_scanner(Ctx())
    print(sc.strict)
    show(sc, '"a\tb"', 0)
    show(sc, '{"a\tb": "c\nd"}', 0)

# Ints and floats that are subclasses or not the types.
class F(float):
    pass
class I(int):
    pass
class Ctx:
    strict = True
    object_hook = object_pairs_hook = None
    array_hook = None
    parse_float = F
    parse_int = I
    parse_constant = float
r = _json.make_scanner(Ctx())('[1, 1.5, NaN]', 0)
print([type(x).__name__ for x in r[0]], r)

# Strs of the constants.
r = Decoder(parse_constant=lambda s: s).scan_once('[NaN, Infinity, -Infinity, NaN]', 0)[0]
print(r, r[0] is r[3], type(r[0]).__name__)
`)
}

// TestJsonRecursion checks test_recursion's cases: documents and
// objects nested too deep, and the circular references.
func TestJsonRecursion(t *testing.T) {
	checkJsonProgram(t, `WHERES = (' while decoding a JSON object from a unicode string',
          ' while decoding a JSON array from a unicode string',
          ' while encoding a JSON object',
          ' while getting the repr of an object')
def show_recursion(f, *args, **kw):
    # Prints the RecursionError of f(*args, **kw): its type and the
    # call it names. The depth, the start of the message and so the number
    # of notes differ: CPython 3.14 measures the C stack ("Stack overflow
    # (used N kB)"), orochi counts the calls ("maximum recursion depth
    # exceeded"). The repr of a key in the note of a dict item raises the
    # last RecursionError of a deep dict.
    try:
        f(*args, **kw)
    except RecursionError as e:
        print('  RecursionError', [w for w in WHERES if str(e).endswith(w)],
              getattr(e, '__notes__', [])[:2])
    else:
        print('  no error')

# Lib/test/test_json/test_recursion.py: test_highly_nested_objects_decoding
very_deep = 500_000
show_recursion(loads, '{"a":' * very_deep + '1' + '}' * very_deep)
show_recursion(loads, '{"a":' * very_deep + '[1]' + '}' * very_deep)
show_recursion(loads, '[' * very_deep + '1' + ']' * very_deep)
print(loads('[' * 100 + '1' + ']' * 100) == eval('[' * 100 + '1' + ']' * 100))
print(loads('{"a":' * 100 + '1' + '}' * 100) == eval('{"a":' * 100 + '1' + '}' * 100))

# test_highly_nested_objects_encoding
l, d = [], {}
for x in range(500_000):
    l, d = [l], {'k': d}
show_recursion(dumps, l)
show_recursion(dumps, d)
show_recursion(dumps, l, check_circular=False)
# The strings of the indentations of n levels take n*n/2 bytes, which are 7 GB
# at the end of the stack of CPython's main thread.
import threading
threading.stack_size(512 * 1024)
th = threading.Thread(target=show_recursion, args=(dumps, d), kwargs={'indent': 1})
th.start()
th.join()

# test_endless_recursion: the error comes from the encoder or from the
# call of default, so only its type is compared.
class EndlessJSONEncoder(Encoder):
    def default(self, o):
        """If check_circular is False, this will keep adding another list."""
        return [o]
try:
    EndlessJSONEncoder(check_circular=False).encode(5j)
except RecursionError:
    print('RecursionError')

# test_listrecursion, test_dictrecursion, test_defaultrecursion
x = []
x.append(x)
show(dumps, x)
x = []
y = [x]
x.append(y)
show(dumps, x)
y = []
x = [y, y]
show(dumps, x)
x = {}
x["test"] = x
show(dumps, x)
x = {}
y = {"a": x, "b": x}
show(dumps, x)
show(dumps, y)

class JSONTestObject:
    pass
class RecursiveJSONEncoder(Encoder):
    recurse = False
    def default(self, o):
        if o is JSONTestObject:
            if self.recurse:
                return [JSONTestObject]
            else:
                return 'JSONTestObject'
        return Encoder.default(o)
enc = RecursiveJSONEncoder()
show(enc.encode, JSONTestObject)
enc.recurse = True
show(enc.encode, JSONTestObject)
t = (1,)
show(dumps, [t, t, (t, [t])])
x = []
show(dumps, (x, [x, {'a': x}]))
d = {}
show(dumps, {'a': d, 'b': [d, {'c': d}]})
`)
}

// TestJsonEncode checks the encoder: test_speedups' errors of
// make_encoder and of a bad encoder, the indent levels, gh-142831's
// mutations, test_dump, test_default and test_fail's notes.
func TestJsonEncode(t *testing.T) {
	checkJsonProgram(t, `c_make_encoder = _json.make_encoder

class BadBool:
    def __bool__(self):
        1/0

# Lib/test/test_json/test_speedups.py: TestEncode
show(c_make_encoder, (True, False),
     b"\xCD\x7D\x3D\x4E\x12\x4C\xF9\x79\xD7\x52\xBA\x82\xF2\x27\x4A\x7D\xA0\xCA\x75",
     None)
def bad_encoder1(*args):
    return None
enc = c_make_encoder(None, lambda obj: str(obj), bad_encoder1, None, ': ', ', ',
                     False, False, False)
show(enc, 'spam', 4)
show(enc, {'spam': 42}, 4)
def bad_encoder2(*args):
    1/0
enc = c_make_encoder(None, lambda obj: str(obj), bad_encoder2, None, ': ', ', ',
                     False, False, False)
show(enc, 'spam', 4)
show(enc, ['spam'], 4)
show(c_make_encoder, 1, None, None, None, ': ', ', ', False, False, False)
show(c_make_encoder, [], None, None, None, ': ', ', ', False, False, False)
class D(dict):
    pass
show(lambda: c_make_encoder(D(), None, None, None, ': ', ', ', False, False, False).markers)
for name in ('skipkeys', 'ensure_ascii', 'check_circular', 'allow_nan', 'sort_keys'):
    show(lambda: Encoder(**{name: BadBool()}).encode({'a': 1}))
for i in range(6, 9):
    args = [None, None, None, None, ': ', ', ', False, False, False]
    args[i] = BadBool()
    show(c_make_encoder, *args)
show(lambda: Encoder(sort_keys=True).encode({'a': 1, 1: 'a'}))
enc = c_make_encoder(markers=None, default=str, encoder=_json.encode_basestring,
                     indent='\t', key_separator=': ', item_separator=', ',
                     sort_keys=False, skipkeys=False, allow_nan=False)
for level in (0, -3, 3, 1, -1, 100):
    show(enc, ['spam', {'ham': 'eggs'}], level)
show(enc, ['spam', {'ham': 'eggs'}], 3.0)
show(enc, ['spam', {'ham': 'eggs'}])
show(enc, obj=[1], _current_indent_level=2)
show(enc, [1], 0, 0)
show(enc, [1], level=0)
show(enc, [1], sys.maxsize + 1)
show(enc, [], 5)
show(enc, {}, 5)
show(enc, 1, 5)

# gh-142831
items = None
class BadDict(dict):
    def items(self):
        global items
        items = [("boom", object())]
        return items
cleared = False
def encode_str(obj):
    global items, cleared
    if items is not None:
        items.clear()
        items = None
        cleared = True
    return '"x"'
encoder = c_make_encoder(None, lambda o: "null", encode_str, None, ": ", ", ",
                         False, False, True)
show(encoder, BadDict(real=1), 0)
print(cleared)
call_count = 0
lst = [object() for _ in range(10)]
def default(obj):
    global call_count
    call_count += 1
    if call_count == 3:
        lst.clear()
    return None
encoder = c_make_encoder(None, default, _json.encode_basestring, None,
                         ": ", ", ", False, False, True)
show(encoder, lst, 0)
print(call_count)

# Lib/test/test_json/test_dump.py
show(dumps, {})
v = {b'invalid_key': False, 'valid_key': True}
show(dumps, v)
show(dumps, v, skipkeys=True)
show(dumps, {b'invalid_key': False}, skipkeys=True, indent=4)
show(dumps, v, skipkeys=True, indent=4)
show(dumps, {(1, 2): 1, 'b': [1], object: 2}, skipkeys=True, indent=1, sort_keys=False)
show(dumps, {True: False, False: True}, sort_keys=True)
show(dumps, {2: 3.0, 4.0: 5, False: 1, 6: True}, sort_keys=True)
a = [object()] * 10
def crasher(obj):
    del a[-1]
show(dumps, a, default=crasher)
class D(dict):
    def keys(self):
        return L
class X:
    def __hash__(self):
        del L[0]
        return 1337
    def __lt__(self, o):
        return 0
L = [X() for i in range(1122)]
d = D()
d[1337] = "true.dat"
show(dumps, d, sort_keys=True)
l = [1] * 300000
encoded = dumps(l)
print(len(encoded), encoded[:10], encoded[-10:], encoded[1:-2] == "1, " * 299999)

# Lib/test/test_json/test_default.py
show(dumps, type, default=repr)
show(dumps, repr(type))
class Module:
    pass
mod = Module()
def default(obj):
    if obj is NotImplemented:
        raise ValueError
    if obj is ...:
        return NotImplemented
    if obj is type:
        return mod
    return [...]
show(dumps, type, default=default)
class OD(dict):
    def items(self):
        return sorted(dict.items(self), key=lambda kv: kv[1])
od = OD(a=4, b=2, c=3, d=1)
show(dumps, od)
show(dumps, od, sort_keys=True)
class BadItems(dict):
    def items(self):
        return self.ret
for ret in ([1], [(1,)], [(1, 2, 3)], [[1, 2]], 5, iter([('a', 1)]), (('a', 1),), None):
    b = BadItems(x=1)
    b.ret = ret
    show(dumps, b)
class RaisingItems(dict):
    def items(self):
        raise KeyError('items')
show(dumps, RaisingItems(x=1))
show(dumps, RaisingItems())

# Lib/test/test_json/test_fail.py: test_non_string_keys_dict, test_not_serializable
show(dumps, {'a': 1, (1, 2): 2})
show(dumps, sys)
show(dumps, [1, [2, 3, sys]])
show(dumps, (1, (2, 3, sys)))
show(dumps, {'a': {'b': sys}})
show(dumps, {'a': {'b': [{1: (sys,)}]}})
show(dumps, {1.5: {None: [{True: (sys,)}]}})
class K(str):
    def __repr__(self):
        return 'K!'
show(dumps, {K('a'): sys})
class Sub(list):
    pass
show(dumps, Sub([1, sys]))
class TSub(tuple):
    pass
show(dumps, TSub((1, sys)))
class DSub(dict):
    pass
show(dumps, DSub(a=sys))
`)
}

// TestJsonEncodeValues checks the encoding of floats, ints and their
// subclasses (test_float), allow_nan, the indent (test_indent), the
// separators (test_separators) and strs (test_unicode).
func TestJsonEncodeValues(t *testing.T) {
	checkJsonProgram(t, `import math

# Lib/test/test_json/test_float.py
for num in [1617161771.7650001, math.pi, math.pi**100, math.pi**-100, 3.1,
            0.1, 1e22, 1e-7, 5e-324, 1.7976931348623157e308, -0.0, 0.0, 123.0,
            1e16, 1.5e-5]:
    s = dumps(num)
    print(s, dumps([num]), float(s) == num, loads(s) == num, dumps({num: num}))
for num in [1, 1<<32, 1<<64, -1, 0, -(1<<100), True, False]:
    print(dumps(num), dumps([num]), dumps({num: num}))
show(loads, '[23456789012E666]')
show(loads, '[-23456789012E666]')
for val in (float('inf'), float('-inf'), float('nan')):
    out = dumps([val])
    print(out, ascii(loads(out)), dumps({val: val}))
    show(dumps, [val], allow_nan=False)
    show(dumps, {val: 1}, allow_nan=False)
    show(dumps, {'a': val}, allow_nan=False)
class F(float):
    def __repr__(self):
        return 'F!'
    __str__ = __repr__
show(dumps, [F(1.5), F(float('inf'))])
show(dumps, {F(1.5): F(2.5)})
show(dumps, [F(float('nan'))], allow_nan=False)
show(dumps, F(1.5))
class I(int):
    def __repr__(self):
        return 'I!'
    __str__ = __repr__
show(dumps, [I(5), {I(6): I(7)}])
show(dumps, I(5))
show(dumps, [True, False, None, {True: 1, False: 2, None: 3}])
show(dumps, [10**4299, -10**4299])
show(lambda: len(dumps([10**4300])))
show(lambda: len(dumps({10**4300: 1})))
show(lambda: len(dumps([I(10**4300)])))
class BigI(int):
    pass
show(lambda: len(dumps([BigI(10**4300)])))
sys.set_int_max_str_digits(0)
show(lambda: len(dumps([10**5000, {10**5000: 1}])))
sys.set_int_max_str_digits(4300)

# Lib/test/test_json/test_indent.py
h = [['blorpie'], ['whoops'], [], 'd-shtaeou', 'd-nthiouh', 'i-vhbjkhnth',
     {'nifty': 87}, {'field': 'yes', 'morefield': False} ]
d1 = dumps(h)
d2 = dumps(h, indent=2, sort_keys=True, separators=(',', ': '))
d3 = dumps(h, indent='\t', sort_keys=True, separators=(',', ': '))
d4 = dumps(h, indent=2, sort_keys=True)
d5 = dumps(h, indent='\t', sort_keys=True)
for d in (d1, d2, d3, d4, d5):
    print(ascii(d), loads(d) == h)
print(d4 == d2, d5 == d3)
show(dumps, {3: 1}, indent=0)
show(dumps, {3: 1}, indent=None)
show(dumps, [[], {}, [[]], [{}], {'a': []}], indent=3)
show(dumps, [1, [2, [3, [4, [5]]]], {'a': {'b': {'c': {}}}}], indent='--')
show(dumps, [1, [2, [3]]], indent='\u20ac')
show(dumps, [1, [2, [3]]], indent='\U0001f600', separators=('\xe9', '\u20ac'))
show(dumps, {'a': [1, {'b': 2}]}, indent=2, skipkeys=True)
show(dumps, {(1,): 1, 'a': [1, {(2,): 2}], 'b': {(3,): 3}}, indent=2, skipkeys=True)
def show_internal_error(f, *args):
    # PyErr_BadInternalCall's SystemError, whose message starts with the
    # file and the line of the C code that raised it in CPython.
    try:
        f(*args)
    except SystemError as e:
        print('  SystemError', str(e).endswith('bad argument to internal function'))
enc = _json.make_encoder(None, str, _json.encode_basestring, [1], ':', ',', False, False, True)
show(enc, 1, 0)
show(enc, [], 0)
show(enc, [1], 0)
show(enc, {'a': 1}, 0)
show_internal_error(enc, [1], 1)
show_internal_error(enc, [1], -1)
enc = _json.make_encoder(None, str, _json.encode_basestring, 5, ':', ',', False, False, True)
show(enc, [1], 0)
show(enc, [1], 2)
enc = _json.make_encoder(None, str, _json.encode_basestring, b'  ', ':', ',', False, False, True)
show(enc, [1], 0)
show_internal_error(enc, [1], 2)

# Lib/test/test_json/test_separators.py
d2 = dumps(h, indent=2, sort_keys=True, separators=(' ,', ' : '))
print(ascii(d2), loads(d2) == h)
for seps in ((b', ', ': '), (', ', b': '), (b', ', b': ')):
    show(dumps, {1: 2, 3: 4}, separators=seps)
class Sep(str):
    pass
show(dumps, {1: [2, 3], 3: 4}, separators=(Sep('; '), Sep('= ')))
show(dumps, {1: [2, 3], 3: 4}, separators=('', ''), indent='')
show(dumps, {1: [2, 3], 3: 4}, separators=('\u20ac', '\U0001f600'))

# Lib/test/test_json/test_unicode.py, the encoding
u = '\N{GREEK SMALL LETTER ALPHA}\N{GREEK CAPITAL LETTER OMEGA}'
show(dumps, u)
show(dumps, [u])
show(dumps, u, ensure_ascii=False)
show(dumps, [u], ensure_ascii=False)
show(dumps, u + "\n", ensure_ascii=False)
u = '\b\t\n\f\r\x00\x1f\x7f'
show(dumps, u)
show(dumps, u, ensure_ascii=False)
show(dumps, [u], ensure_ascii=False)
show(dumps, '\U0001d120')
show(dumps, '\U0001d120', ensure_ascii=False)
for u in ['\uD83D', '\uDC0D']:
    show(dumps, u)
    show(dumps, u, ensure_ascii=False)
    show(dumps, [u], ensure_ascii=False)
show(dumps, b"hi")
show(dumps, [b"hi"])
show(dumps, {'\u20ac': '\U0001f600', '\xe9': 'caf\xe9'}, ensure_ascii=False)
show(dumps, {'\u20ac': '\U0001f600', '\xe9': 'caf\xe9'}, ensure_ascii=True)
show(dumps, {'b': 1, 'a': 2, '\xe9': 3, '\u20ac': 4, '\U0001f600': 5, 'A': 6}, sort_keys=True)
`)
}

// TestJsonScannerOfLibraryDecoder makes scanners of the standard library's
// JSONDecoder and of a subclass, whose array_hook is None, and of an object
// without the attribute.
func TestJsonScannerOfLibraryDecoder(t *testing.T) {
	checkSameAsCPython(t, `
import json, json.decoder, _json
s = _json.make_scanner(json.decoder.JSONDecoder())
print(type(s).__name__, s.array_hook, s.object_hook, s.object_pairs_hook, s.strict)
class Sub(json.decoder.JSONDecoder):
    pass
print(_json.make_scanner(Sub(strict=False)).array_hook)
print(json.loads('[1, [2, {"a": [3, null]}], []]'))
print(json.loads('{"b": [1]}', object_pairs_hook=list))
class D:
    strict = True
    object_hook = object_pairs_hook = parse_float = parse_int = parse_constant = None
try:
    _json.make_scanner(D())
except AttributeError as e:
    print(type(e).__name__, e)
`)
}

// TestJsonEncodeMarkers checks the markers of circular references while
// default runs and after errors, a dict subclass as the markers, lists
// and tuples that are iterated (PySequence_Fast), and str subclasses as
// keys, values and separators.
func TestJsonEncodeMarkers(t *testing.T) {
	checkJsonProgram(t, `def make(markers, default, **kw):
    return _json.make_encoder(markers, default, _json.encode_basestring_ascii,
                              kw.get('indent'), ':', ',', False, False, True)

def census(markers):
    # The markers: whether each key is the id of its value, and the types.
    return sorted((k == id(v), type(v).__name__) for k, v in markers.items())

# During a call of default the markers hold the containers being encoded
# and the object given to default; after an encoding they are empty.
seen = []
def default(o):
    seen.append(census(markers))
    return type(o).__name__
markers = {}
enc = make(markers, default)
obj = [1, {'a': (2, [object()])}, object(), [], {}]
show(enc, obj, 0)
print(seen, markers)

# When the encoding fails the markers of the objects being encoded stay.
def failing(o):
    raise ValueError('default failed')
markers = {}
enc = make(markers, failing)
show(enc, [[1, {'a': object()}]], 0)
print(census(markers))
markers = {}
enc = make(markers, default)
show(enc, [[1, {'a': float('nan')}], b'x'], 0)
print(census(markers))
enc = _json.make_encoder(markers, default, _json.encode_basestring_ascii, None, ':', ',', False, False, False)
markers.clear()
show(enc, [[1, {'a': float('nan')}]], 0)
print(census(markers))

# A dict subclass as the markers: PyDict_Contains, PyDict_SetItem and
# PyDict_DelItem do not call its methods.
class M(dict):
    def __contains__(self, k):
        print('  M.__contains__')
        return False
    def __setitem__(self, k, v):
        print('  M.__setitem__')
    def __delitem__(self, k):
        print('  M.__delitem__')
    def __getitem__(self, k):
        print('  M.__getitem__')
markers = M()
seen.clear()
enc = make(markers, default)
show(enc, obj, 0)
print(seen, len(markers))
x = []
x.append(x)
show(enc, x, 0)
print(census(markers))

# default clears the markers: PyDict_DelItem raises KeyError.
def clearing(o):
    markers.clear()
    return None
markers = {}
enc = make(markers, clearing)
o = object()
try:
    enc(o, 0)
except KeyError as e:
    print('KeyError', e.args == (id(o),), getattr(e, '__notes__', None))
lst = [object()]
try:
    enc(lst, 0)
except KeyError as e:
    print('KeyError', e.args == (id(lst[0]),), getattr(e, '__notes__', None))
lst = [[], [1]]
markers.clear()
def clearing2(o):
    markers.clear()
    return 1
enc = make(markers, clearing2)
try:
    enc([[object(), 2]], 0)
except KeyError as e:
    print('KeyError', type(e.args[0]).__name__, getattr(e, '__notes__', None))

# default returns the object it got: a circular reference.
markers = {}
enc = make(markers, lambda o: o)
show(enc, [object()], 0)
print(census(markers))

# Lists and tuples go through PySequence_Fast: a subclass is iterated.
class L(list):
    def __iter__(self):
        print('  L.__iter__')
        return iter([1, 'two', [3]])
    def __len__(self):
        print('  L.__len__')
        return 99
show(dumps, L([9]))
show(dumps, {'k': L()}, indent=1)
class T(tuple):
    def __iter__(self):
        return iter((4, 5))
show(dumps, T((9, 9, 9)))
class Empty(list):
    def __iter__(self):
        return iter(())
show(dumps, [Empty([1]), 0], indent=2)
for exc in (TypeError, ValueError, StopIteration):
    class Bad(list):
        def __iter__(self):
            raise exc('bad __iter__')
    show(dumps, [0, Bad([1])])
class NotIterator(list):
    def __iter__(self):
        return 42
show(dumps, [NotIterator([1])])
class BadNext:
    def __iter__(self):
        return self
    def __next__(self):
        raise TypeError('bad __next__')
class BadNextList(list):
    def __iter__(self):
        return BadNext()
show(dumps, [BadNextList([1])])
class SelfList(list):
    def __iter__(self):
        return iter([1, self])
show(dumps, SelfList())

# strs and str subclasses: neither __str__ nor __repr__ is called.
class S(str):
    def __str__(self):
        return 'S.__str__'
    def __repr__(self):
        return 'S.__repr__'
show(dumps, {S('key'): [S('value'), S('')]}, sort_keys=True)
show(dumps, {S('b'): 1, 'a': 2, S('c'): 3}, sort_keys=True, indent=0)
enc = _json.make_encoder(None, None, lambda s: S('"%s"' % s), None, ':', ',', False, False, True)
r = enc({'k': ['v']}, 0)
print(ascii(r), [type(x).__name__ for x in r])

# The separators are written with PyUnicodeWriter_WriteStr, which calls
# the __str__ of a str subclass; with an indent the item separator is a
# concatenation, an exact str.
class Sep(str):
    def __str__(self):
        return '<%s>' % str.__str__(self)
show(dumps, {'a': [1, 2], 'b': {}, 'c': []}, separators=(Sep(','), Sep(':')))
show(dumps, {'a': [1, 2], 'b': {}}, separators=(Sep(','), Sep(':')), indent=1)
show(dumps, {'a': [1, 2]}, separators=(Sep(','), ':'), indent=Sep(' '))
class BadSep(str):
    def __str__(self):
        raise ValueError('BadSep.__str__')
show(dumps, {'a': [1, 2]}, separators=(BadSep(','), ':'))
show(dumps, {'a': 1, 'b': 2}, separators=(BadSep(','), ':'))
show(dumps, {'a': 1}, separators=(',', BadSep(':')))
show(dumps, {'a': [[1, 2]]}, separators=(BadSep(','), ':'), indent=1)
class IntStr(str):
    def __str__(self):
        return 42
show(dumps, [1, 2], separators=(IntStr(','), ':'))
show(dumps, {'a': 1}, separators=(',', IntStr(':')))
`)
}

// TestJsonEncodeBasestring checks encode_basestring_ascii and
// encode_basestring (test_encode_basestring_ascii) on strs of every
// width, and which encoders make_encoder calls.
func TestJsonEncodeBasestring(t *testing.T) {
	checkJsonProgram(t, `# Lib/test/test_json/test_encode_basestring_ascii.py
CASES = [
    ('/\\"\ucafe\ubabe\uab98\ufcde\ubcda\uef4a\x08\x0c\n\r\t`+"`"+`1~!@#$%^&*()_+-=[]{}|;:\',./<>?', '"/\\\\\\"\\ucafe\\ubabe\\uab98\\ufcde\\ubcda\\uef4a\\b\\f\\n\\r\\t`+"`"+`1~!@#$%^&*()_+-=[]{}|;:\',./<>?"'),
    ('\u0123\u4567\u89ab\ucdef\uabcd\uef4a', '"\\u0123\\u4567\\u89ab\\ucdef\\uabcd\\uef4a"'),
    ('controls', '"controls"'),
    ('\x08\x0c\n\r\t', '"\\b\\f\\n\\r\\t"'),
    ('\x00\x1f\x7f', '"\\u0000\\u001f\\u007f"'),
    ('{"object with 1 member":["array with 1 element"]}', '"{\\"object with 1 member\\":[\\"array with 1 element\\"]}"'),
    (' s p a c e d ', '" s p a c e d "'),
    ('\U0001d120', '"\\ud834\\udd20"'),
    ('\u03b1\u03a9', '"\\u03b1\\u03a9"'),
    ("`+"`"+`1~!@#$%^&*()_+-={':[,]}|;.</>?", '"`+"`"+`1~!@#$%^&*()_+-={\':[,]}|;.</>?"'),
]
for input_string, expect in CASES:
    result = _json.encode_basestring_ascii(input_string)
    print(ascii(result), result == expect, ascii(_json.encode_basestring(input_string)))
print(_json.encode_basestring_ascii.__name__)

# Every character of the first 0x800 and some of the others, in strs of
# every width.
for f in (_json.encode_basestring_ascii, _json.encode_basestring):
    print(ascii(f(''.join(map(chr, range(0x100))))))
    print(ascii(f(''.join(map(chr, range(0x100, 0x800))))))
    print(ascii(f(''.join(map(chr, range(0xd700, 0xe100, 7))))))
    print(ascii(f(''.join(map(chr, range(0xfff0, 0x10000))))))
    print(ascii(f(''.join(map(chr, range(0x10000, 0x110000, 4099))))))
    print(ascii(f('\U0010ffff\U00010000\x00\u20ac')))
    print(ascii(f('')), ascii(f('a')), ascii(f('\xe9')), ascii(f('\u20ac')),
          ascii(f('\U0001f600')), ascii(f('"')), ascii(f('\\')))
    for c in range(0x80):
        r = f(chr(c))
        if r != '"%s"' % chr(c):
            print(c, ascii(r))
    class S(str):
        pass
    r = f(S('a\nb'))
    print(type(r).__name__, ascii(r))
    r = f('abc')
    print(type(r).__name__, ascii(r))
    for bad in (b'abc', 1, None, ['a']):
        show(f, bad)
    show(f)
    show(f, 'a', 'b')
    show(f, string='a')
    big = '\U0001f600\u20ac\xe9\n"\\x' * 50000
    r = f(big)
    print(len(r), ascii(r[:40]), ascii(r[-40:]))

# The encoder's strs: a fast encode for the two functions of _json, a call
# of the encoder for anything else.
calls = []
def wrapped(s):
    calls.append(s)
    return _json.encode_basestring_ascii(s)
class Callable:
    def __call__(self, s):
        calls.append(('Callable', s))
        return '"!"'
for encoder in (_json.encode_basestring_ascii, _json.encode_basestring,
                wrapped, Callable(), str.upper, repr, ascii):
    calls.clear()
    enc = _json.make_encoder(None, None, encoder, None, ':', ',', False, False, True)
    show(enc, ['\u20ac', {'k\xe9': 'v'}, 'x'], 0)
    print('  ', ascii(calls), enc.encoder is encoder)
class E(str):
    pass
enc = _json.make_encoder(None, None, lambda s: E(s * 2), None, ':', ',', False, False, True)
show(enc, ['ab', {'c': 'd'}], 0)
enc = _json.make_encoder(None, None, lambda s: b'x', None, ':', ',', False, False, True)
show(enc, {'c': 'd'}, 0)
show(enc, ['c'], 0)
`)
}

// TestJsonBig decodes and encodes big documents.
func TestJsonBig(t *testing.T) {
	checkJsonProgram(t, `# Big documents, of every character width.
nums = list(range(-100000, 100000, 3)) + [i / 7 for i in range(30000)]
s = dumps(nums)
print(len(s), s[:40], s[-40:])
r = loads(s)
print(r == nums, len(r))
d = {'k%d\xe9' % i: ['\u20ac' * (i % 5), i, {'\U0001f600': i % 2 == 0}] for i in range(20000)}
for ensure_ascii in (True, False):
    for indent in (None, 2):
        s = dumps(d, ensure_ascii=ensure_ascii, indent=indent, sort_keys=indent is not None)
        print(len(s), ascii(s[:60]), ascii(s[-60:]))
        print(loads(s) == d)
deep = [[[[[i, str(i), [i] * 3, {'a': [i, {'b': i}]}]]]] for i in range(5000)]
s = dumps(deep)
print(len(s), loads(s) == deep)
s = '[' + ', '.join('"%s"' % ('x\\n\\u00e9\\u20ac\\ud83d\\ude00' * (i % 7)) for i in range(20000)) + ']'
r = loads(s)
print(len(r), ascii(r[6]), sum(map(len, r)))
s = ' ' * 100000 + '[' + ' \n' * 50000 + '1' + '\t' * 50000 + ']' + '\r' * 100000
print(loads(s))
s = '{' + ', '.join('"k%d": %d' % (i % 1000, i) for i in range(100000)) + '}'
r = loads(s)
print(len(r), r['k999'], list(r)[:3])
r = loads(s, object_pairs_hook=lambda p: p)
print(len(r), r[-1])
`)
}

// TestJsonDecodeErrorImport checks the import of
// json.decoder.JSONDecodeError by raise_errmsg: when it fails, and when
// JSONDecodeError is not an exception class.
func TestJsonDecodeErrorImport(t *testing.T) {
	checkJsonProgram(t, `# raise_errmsg imports json.decoder.JSONDecodeError each time it raises.
def errors():
    show(_json.scanstring, '"abc', 1)
    show(Decoder().scan_once, '[1,]', 0)
    show(Decoder().scan_once, '{"a" 1}', 0)

errors()
saved = sys.modules['json.decoder']

# The import fails.
sys.modules['json.decoder'] = None
errors()
del sys.modules['json.decoder']
errors()
sys.modules['json.decoder'] = type(sys)('json.decoder')
errors()

# JSONDecodeError is not what it should be.
class NotAnException:
    def __init__(self, *args):
        print('  NotAnException', ascii(args))
class Raising(Exception):
    def __init__(self, *args):
        raise KeyError(args)
class Other(ValueError):
    def __new__(cls, *args):
        return KeyError(*args)
class Instance(ValueError):
    pass
def function(*args):
    print('  function', ascii(args))
    return ValueError(*args)
def instance(*args):
    return Instance(*args)
for v in (NotAnException, Raising, Other, function, 42, Instance,
          type(sys)('mod'), lambda *a: 1/0):
    m = type(sys)('json.decoder')
    m.JSONDecodeError = v
    sys.modules['json.decoder'] = m
    show(_json.scanstring, '"abc', 1)
m.JSONDecodeError = Instance
r = None
try:
    _json.scanstring('"\\x"', 1)
except Instance as e:
    r = e
print(type(r).__name__, r.args)
m.JSONDecodeError = instance
show(_json.scanstring, '"\\x"', 1)

# The exception being handled is the __context__ of JSONDecodeError.
sys.modules['json.decoder'] = saved
try:
    raise KeyError('ctx')
except KeyError:
    try:
        _json.scanstring('"abc', 1)
    except JSONDecodeError as e:
        print(type(e.__context__).__name__, e.__context__, e.__cause__, e.__suppress_context__)
try:
    Decoder().decode('')
except JSONDecodeError as e:
    print(type(e.__context__).__name__, e.__cause__, e.__suppress_context__)
`)
}

// TestJsonWithoutLibJson checks raise_errmsg where json.decoder was not
// imported yet and where it cannot be imported: it raises the error of the
// import, as C does when PyImport_ImportModuleAttr fails.
func TestJsonWithoutLibJson(t *testing.T) {
	for _, before := range []string{"", "sys.modules['json'] = None\n", "sys.modules['json.decoder'] = None\n", "sys.path[:] = sys.meta_path[2:] = []\n"} {
		checkSameAsCPython(t, "import sys, _json\nprint('json' in sys.modules)\n"+before+`
try:
    _json.scanstring('"abc', 1)
except Exception as e:
    print(type(e).__module__, type(e).__name__, e)
print(sys.modules.get('json.decoder') is not None)
`)
	}
}

// TestJsonEncodeMarkersSeen checks what the code of a program finds in the markers
// where the encoder calls it: the containers being encoded, in their order, also
// those deeper than jsonActive has room for, and after an error.
func TestJsonEncodeMarkersSeen(t *testing.T) {
	checkJsonProgram(t, `markers = {}
seen = []
def census():
    assert all(k == id(v) for k, v in markers.items())
    return [type(v).__name__ for v in markers.values()]
def go(o, default=None, seps=(':', ','), sort=False, nan=True, encoder=_json.encode_basestring_ascii):
    global markers
    markers = {}
    seen.clear()
    enc = _json.make_encoder(markers, default, encoder, None, *seps, sort, False, nan)
    try:
        r = enc(o, 0)
    except Exception as e:
        r = type(e).__name__, None if isinstance(e, KeyError) else str(e), getattr(e, '__notes__', None)
    print(r, seen, census())
def note(name):
    seen.append((name, census()))

class List(list):
    def __iter__(self): note('iter'); return iter([1, []])
class Float(float):
    def __repr__(self): note('repr'); return 'F'
class Key(str):
    def __repr__(self): note('key'); return 'K'
    def __lt__(self, other): note('lt'); return str.__lt__(self, other)
class Sep(str):
    def __str__(self): note('sep'); return '<%s>' % str.__str__(self)
class Dict(dict):
    def items(self): note('items'); return [('q', [1])]
go([{'a': (List([9]),)}, [2]])
go([{'a': Float('nan')}], nan=False)
go([[Float('inf')]], nan=False)
go({'a': {Float('nan'): 1}}, nan=False)
go([{Key('a'): object()}], lambda o: 1 / 0)
go([{Key('a'): {1}}])
ring = {}
ring[Key('a')] = ring
go([ring])
go([[Key('b'), {Key('b'): 1, Key('a'): [2]}]], sort=True)
go([Dict(a=1), Dict(b=2)])
go([{'a': [1, 2], 'b': 3}], seps=(Sep(':'), Sep(',')))
go([{'k%d' % i: i for i in range(30)}], seps=(Sep(':'), Sep(',')))
go([{'a': ['b']}, 'c'], encoder=lambda s: note('encoder') or repr(s))

# Deeper than 16 containers.
for depth in (15, 16, 17, 18, 40):
    o = object()
    for i in range(depth):
        o = [o] if i % 2 else {'k': o}
    go(o, lambda o: note('default') or 1)
    go([o, o], lambda o: note('default') or [[]])
    ring = inner = []
    for i in range(depth):
        inner = [inner] if i % 2 else (inner, 1)
    ring.append(inner)
    go(ring)
    go(inner)
    same = [1]
    for i in range(depth):
        same = [same, same] if i < 5 else [same]
    go(same)

# default clears the markers, and returns a container that is being encoded.
n = 0
def clearing(o):
    global n
    n += 1
    markers.clear()
    return c if n < 3 else 0
c = [object()]
go([c], clearing)
print(n)
def adding(o):
    markers.update({id(x): x for x in (extra, c)})
    return 1
extra = [3]
go([object(), extra], adding)
def removing(o):
    del markers[id(c)]
    return [c] if len(seen) < 3 and not note('removing') else 1
go(c, removing)

# default calls the encoder that runs.
def nested(o):
    note('nested')
    return enc([[1], {'a': 2.5}], 0)[0] if o is not c[0] else enc(c, 0)
enc = _json.make_encoder({}, nested, _json.encode_basestring_ascii, None, ':', ',', False, False, True)
markers = enc.markers
seen.clear()
show(enc, [[object()], {'b': object()}], 0)
show(enc, [c], 0)
print(seen, census())
`)
}

// TestJsonEncodeNotASCII checks strs with the characters that a JSON string has to
// escape at each place, in strs of every width and of lengths around eight bytes.
func TestJsonEncodeNotASCII(t *testing.T) {
	checkJsonProgram(t, `import hashlib
h = hashlib.sha256()
marks = ['', '"', '\\', '\x1f', '\x00', '\n', '\x7f', '\x80', ' ', '!', '#', '[', ']', '\u0122', '\u225c', '\u2200', '\u1f00', '\U00012222', '\U0010005c', '\ud800']
for fill in 'a', '\xe9', '\u65e5', '\u4e2d', '\U0001f600':
    for n in range(0, 20):
        for mark in marks:
            for i in range(n + 1):
                s = fill * i + mark + fill * (n - i)
                for x in s, [s, 'z'], {s: s}, {'a' * 30: 1, s: 2}, ['\u65e5', s], ['\xe9', {s: 1.5}]:
                    for ascii_only in True, False:
                        r = dumps(x, ensure_ascii=ascii_only)
                        h.update(r.encode('utf-8', 'surrogatepass'))
                        assert len(s) < 3 or loads(r) == x
    print(ascii(fill), h.hexdigest())
print(ascii(dumps(marks)), ascii(dumps(marks, ensure_ascii=False)))
# Characters of two bytes that are ASCII, also in the separators.
for sep in ',', '\u4e2d', '\xe9', '', 'abc', '\U0001f600':
    for ksep in ':', '\u4e2d', '\xe9', '', 'abc', '\U0001f600':
        print(ascii(dumps([{'a' * 30: 1, 'b': [2, 3], '\u4e2d': 4, 'c': {}}] * 2, separators=(sep, ksep))))
`)
}

// TestJsonNumbers checks numbers on both sides of the bounds of the fast paths of
// the encoder and the scanner.
func TestJsonNumbers(t *testing.T) {
	checkJsonProgram(t, `import math
for x in (0.0, -0.0, 1.0, -1.5, 0.1, 1e-4, 1e16, 1e15, 9007199254740992.0, 9007199254740993.0, 123456789012345.67,
          5e-324, 1.7976931348623157e308, 1e22, 1e23, 0.30000000000000004, 2.5e-05):
    print(dumps([x, -x, math.nextafter(x, math.inf), math.nextafter(x, -math.inf)]))
print(dumps([0, -1, 2**62, -2**62, 2**63 - 1, -2**63, 2**63, 2**64, 10**30, True, False]))
print(dumps(['\u65e5', 1.5, 12, -0.25], ensure_ascii=False).encode('utf-8'))
texts = '''0 -0 0.0 -0.0 0.5 -0.5 00 01 01.5 -01.5 . .5 1. -1. - -. 1.5.5 1.e5 1.5e 1.5e+ 1.5e3 1.5E-3 1.5x 1..5 0.1e1
9007199254740992.0 9007199254740993.0 900719925474099.2 900719925474099.3 9.007199254740992 9.007199254740993
0.000000000000000001 0.0000000000000000001 0.00000000000000000000000000001 123456789.123456789 1234567890.123456789
0.9007199254740991 0.12345678901234567 0.123456789012345678 1.0000000000000000000000001 100000000000000000.5
1844674407370955161.7 184467440737095516.17 99999999999999999.9 999999999999999999.9 18446744073709551615.5 18446744073709551616.5 1.5\uff11 1\u0665'''.split()
for s in texts:
    for u in s, '[%s]' % s, '[%s,1]' % s, '{"a":%s}' % s, '["\u65e5",%s]' % s, '["\U0001f600",%s ]' % s:
        show(loads, u)
    show(loads, '[%s]' % s, parse_float=str)
    show(loads, '[%s]' % s, parse_int=str)
    show(Decoder().raw_decode, 'x%s' % s, 1)
`)
}

// TestJsonShortFloats compares the direct ways of a float to and from its text with
// repr and float(), at the powers of 2 and 10 and their neighbours and at random.
func TestJsonShortFloats(t *testing.T) {
	ts := newTestThreadState(t)
	var writer *PyUnicodeWriter
	check := func(x float64) {
		if a := math.Abs(x); !(a >= 1e-4 && a < 1e16) {
			return
		}
		want := asStr(float_repr(ts, MakeFloat(x))).data
		writer = PyUnicodeWriter_Create(ts, 0)
		if jsonWriteFloat(ts, writer, x) != 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		if got := asStr(PyUnicodeWriter_Finish(ts, writer)).data; got != want {
			t.Errorf("jsonWriteFloat of %x: %s, want %s", x, got, want)
		}
		if got, end := jsonShortFloat(want, 0); end != 0 && (end != len(want) || got != x) {
			t.Errorf("jsonShortFloat(%q) = %x, %d, want %x", want, got, end, x)
		}
	}
	around := func(x float64) {
		up, down := x, x
		for range 50 {
			check(up)
			check(-down)
			up, down = math.Nextafter(up, math.Inf(1)), math.Nextafter(down, 0)
		}
	}
	for e := -14; e <= 54; e++ {
		around(math.Ldexp(1, e))
	}
	for e := -4; e <= 16; e++ {
		around(math.Pow10(e))
	}
	random := rand.New(rand.NewPCG(1, 2))
	for range jsonShortFloatRuns {
		check(math.Ldexp(1+random.Float64(), random.IntN(68)-14))
		// A text with at most 18 digits.
		digits, fraction := 2+random.IntN(17), 0
		n := random.Int64N(int64(math.Pow10(digits)))
		fraction = 1 + random.IntN(digits-1)
		p := int64(math.Pow10(fraction))
		s := fmt.Sprintf("%d.%0*d", n/p, fraction, n%p)
		want := PyOS_string_to_double(ts, s, nil, nil)
		if got, end := jsonShortFloat(s+",", 0); end == 0 && n <= 1<<53 || end != 0 && (end != len(s) || got != want) {
			t.Errorf("jsonShortFloat(%q) = %x, %d, want %x", s, got, end, want)
		}
	}
}

// jsonShortFloatRuns is how many random floats TestJsonShortFloats takes.
var jsonShortFloatRuns = 100000
