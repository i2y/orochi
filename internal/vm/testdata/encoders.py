# What the encoders and the decoders of _codecs make of strs of many sizes, by length and
# checksum, with each error handler, and with handlers that return much or go back.
import codecs, random, zlib

rnd = random.Random(5)
back = 0


def longer(e):
    return 'ab' * (e.end - e.start) * 20, e.end


def longer_bytes(e):
    return b'abcd' * (e.end - e.start) * 20, e.end


def goes_back(e):
    global back
    back += 1
    return ('<>', max(e.start - 300, 0)) if back < 4 else ('', e.end)


def one(e):
    return b'wxyz', e.start + 1


for f in longer, longer_bytes, goes_back, one: codecs.register_error(f.__name__, f)

CODECS = ['utf-7', 'utf-8', 'utf-16', 'utf-16-le', 'utf-16-be', 'utf-32', 'utf-32-le', 'utf-32-be', 'unicode_escape', 'raw_unicode_escape',
          'latin-1', 'ascii', 'cp1252', 'cp437', 'gbk', 'euc_jp', 'iso2022_jp', 'hz']
ERRORS = ['strict', 'ignore', 'replace', 'backslashreplace', 'xmlcharrefreplace', 'namereplace', 'surrogateescape', 'surrogatepass',
          'longer', 'longer_bytes', 'goes_back', 'one']
KINDS = {
    'ascii': 'abcdefg +-~\\\n\t\r\0\x7f',
    'plain': 'abc',
    'latin': 'abc\xe9\xff\x80+',
    'wide': 'a+\\\xe9\u3042\u4e00\u20ac',
    'broken': 'abc\u3042\ud800\udc80\udcff',
    'large': 'a\u3042\U0001f600\U00020000-',
    'broken and large': 'a\U0001f600\udc80\ud83d',
}


def sum_of(b):
    return f'{type(b).__name__} {len(b)} {zlib.crc32(b if isinstance(b, bytes) else b.encode("utf-8", "surrogatepass")):08x}'


def result(f, *args):
    global back
    back = 0
    try:
        r = f(*args)
    except Exception as e:
        return f'{type(e).__name__} {str(e)[:120]!a}'
    return sum_of(r) if isinstance(r, (bytes, str)) else f'{sum_of(r[0])} {r[1:]}'


for name, chars in KINDS.items():
    for size in 0, 1, 2, 30, 4095, 4096, 8191, 8192, 8193, 20000, 32767, 32768, 33000, 70000:
        s = ''.join(rnd.choices(chars, k=size))
        rare = ('x' * 50).join(rnd.choices(chars, k=size // 50))
        for codec in CODECS:
            for errors in ERRORS if size in (30, 8192, 33000) else ERRORS[:3]:
                print(name, size, codec, errors, result(s.encode, codec, errors), result(rare.encode, codec, errors))

# The decoders and encoders of _codecs, of each type of argument.
for size in 0, 1, 7, 33000:
    data = bytes(rnd.choices(b'abc \\n+-', k=size))
    for decode in ('escape_decode', 'utf_7_decode', 'utf_8_decode', 'utf_16_decode', 'utf_16_le_decode', 'utf_16_be_decode', 'utf_16_ex_decode', 'utf_32_decode',
                   'utf_32_le_decode', 'utf_32_be_decode', 'utf_32_ex_decode', 'unicode_escape_decode', 'raw_unicode_escape_decode', 'latin_1_decode',
                   'ascii_decode', 'charmap_decode', 'readbuffer_encode'):
        for arg in data, bytearray(data), memoryview(data), memoryview(data)[1:], data.decode('latin-1'):
            print(size, decode, type(arg).__name__, result(getattr(codecs, decode), arg, 'replace'))
    print(size, result(codecs.escape_encode, data), result(codecs.escape_encode, bytes(rnd.randbytes(size))))

# A str does not change with the bytearray that it was decoded from.
a = bytearray(b'x' * 40000)
s = codecs.latin_1_decode(a)[0], codecs.ascii_decode(a)[0], codecs.utf_8_decode(a)[0]
a[:] = b'y' * 40000
print([sum_of(x) for x in s])

# Errors with many characters, by the handlers alone.
for size in 1, 3000, 40000:
    s = ''.join(rnd.choices('\xe9\u3042\ud800\U0001f600', k=size))
    low = ''.join(rnd.choices('\udc80\udcff', k=size))
    for errors in 'backslashreplace', 'xmlcharrefreplace', 'namereplace', 'replace', 'surrogatepass', 'surrogateescape':
        f = codecs.lookup_error(errors)
        for e in (UnicodeEncodeError('ascii', s, 0, size, 'r'), UnicodeEncodeError('utf-8', low, 0, size, 'r'), UnicodeEncodeError('utf-16-le', low, size // 2, size, 'r'),
                  UnicodeDecodeError('ascii', b'\xff' * size, 0, size, 'r'), UnicodeTranslateError(s, 0, size, 'r')):
            print(size, errors, type(e).__name__, result(f, e))
