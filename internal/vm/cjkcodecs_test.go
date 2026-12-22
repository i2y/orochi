// Differential tests of the CJK codecs against CPython 3.15.3.

package vm

import "testing"

// cjkCodecNames is every encoding of the six modules, as the encodings
// package knows them.
const cjkCodecNames = `['big5','big5hkscs','cp932','cp949','cp950','euc_jis_2004','euc_jisx0213','euc_jp','euc_kr','gb18030','gb2312','gbk','hz','iso2022_jp','iso2022_jp_1','iso2022_jp_2','iso2022_jp_2004','iso2022_jp_3','iso2022_jp_ext','iso2022_kr','johab','shift_jis','shift_jis_2004','shift_jisx0213']`

// TestCJKExhaustiveEncodeDifferential encodes every Unicode code point
// with every codec under the ignore and replace error handlers and
// compares digests of the outputs.
func TestCJKExhaustiveEncodeDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import hashlib
CODECS = `+cjkCodecNames+`
s = ''.join(map(chr, range(0x110000)))
def dg(b):
    return hashlib.sha256(b).hexdigest()[:16]
for enc in CODECS:
    for err in ('ignore', 'replace'):
        try:
            b = s.encode(enc, err)
            print(enc, err, len(b), dg(b))
        except Exception as e:
            print(enc, err, 'EXC', type(e).__name__, str(e))
`)
}

// TestCJKExhaustiveDecodeDifferential decodes the concatenation of every
// byte pair (c1, c2) with every codec, and re-encodes the result.
func TestCJKExhaustiveDecodeDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import hashlib
CODECS = `+cjkCodecNames+`
blob = bytes(b for c1 in range(256) for c2 in range(256) for b in (c1, c2))
def dg(b):
    return hashlib.sha256(b).hexdigest()[:16]
for enc in CODECS:
    for err in ('ignore', 'replace'):
        try:
            s = blob.decode(enc, err)
            print(enc, err, len(s), dg(s.encode('utf-8')))
            b = s.encode(enc, 'replace')
            print(enc, err, 'reenc', len(b), dg(b))
        except Exception as e:
            print(enc, err, 'EXC', type(e).__name__, str(e))
`)
}

// TestCJKGB18030FourByteDifferential sweeps the four-byte GB18030 space.
func TestCJKGB18030FourByteDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import hashlib
def dg(b):
    return hashlib.sha256(b).hexdigest()[:16]
parts = []
for c1 in range(0x81, 0xff):
    for c2 in (0x30, 0x35, 0x39):
        for c3 in (0x81, 0x99, 0xfe):
            for c4 in (0x30, 0x31, 0x38, 0x39):
                parts.append(bytes((c1, c2, c3, c4)))
blob = b''.join(parts)
for err in ('ignore', 'replace'):
    s = blob.decode('gb18030', err)
    print('gb18030-4b', err, len(s), dg(s.encode('utf-8')))
# every non-BMP codepoint encodes and round-trips
s = ''.join(map(chr, range(0x10000, 0x110000)))
b = s.encode('gb18030')
print('gb18030-nonbmp', len(b), dg(b), dg(b.decode('gb18030').encode('utf-8')))
# every BMP codepoint round-trips through encode+decode
s2 = ''.join(map(chr, range(0x10000)))
b2 = s2.encode('gb18030', 'ignore')
print('gb18030-bmp', len(b2), dg(b2), dg(b2.decode('gb18030').encode('utf-8')))
`)
}

// TestCJKPerPairSampleDifferential decodes and encodes sampled byte pairs
// individually, so that every sequence is tested in isolation.
func TestCJKPerPairSampleDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import hashlib
CODECS = `+cjkCodecNames+`
h = hashlib.sha256()
n = 0
for enc in CODECS:
    for v in range(65536):
        if v % 37:
            continue
        c1, c2 = v >> 8, v & 0xff
        pair = bytes((c1, c2))
        try:
            s = pair.decode(enc)
            r = 'D' + s.encode('utf-8').hex()
            try:
                b = s.encode(enc)
                r += 'E' + b.hex()
            except Exception as e:
                r += 'e' + type(e).__name__
        except Exception as e:
            r = 'X' + type(e).__name__ + str(e)
        h.update(r.encode())
        n += 1
print('pairs', n, h.hexdigest()[:16])
`)
}

// TestCJKPerCharSampleDifferential encodes sampled code points
// individually and compares exact outputs and error messages.
func TestCJKPerCharSampleDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import hashlib
CODECS = `+cjkCodecNames+`
h = hashlib.sha256()
n = 0
for enc in CODECS:
    for cp in range(0, 0x110000, 101):
        if 0xd800 <= cp <= 0xdfff and cp % 202:
            continue
        c = chr(cp)
        try:
            b = c.encode(enc)
            r = 'E' + b.hex()
            try:
                s = b.decode(enc)
                r += 'D' + s.encode('utf-8').hex()
            except Exception as e:
                r += 'd' + type(e).__name__
        except Exception as e:
            r = 'X' + type(e).__name__ + str(e)
        h.update(r.encode())
        n += 1
print('chars', n, h.hexdigest()[:16])
`)
}

// TestCJKErrorsDifferential exercises malformed input under every error
// handler, comparing exact exception text.
func TestCJKErrorsDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import codecs
CODECS = `+cjkCodecNames+`
inputs = [
    b'\x81', b'\x81\x30', b'\xff', b'\x80',
    b'a\x81', b'\x81a', b'\xfe\xff', b'\x00',
    b'\x1b', b'\x1b$', b'\x1b$B', b'\x1b(B',
    b'\x8f', b'\x8e', b'\x8f\xa0', b'~', b'~{', b'~a',
    b'\x81\x30\x81', b'\x81\x30\x81\x30', b'\xed\xa0\x80',
]
def trydec(enc, b, err):
    try:
        return 'ok ' + repr(b.decode(enc, err))
    except Exception as e:
        return 'exc ' + type(e).__name__ + ': ' + str(e)
for enc in CODECS:
    for b in inputs:
        line = [enc, b.hex()]
        for err in ('strict', 'ignore', 'replace', 'backslashreplace', 'surrogateescape'):
            line.append(trydec(enc, b, err))
        print('|'.join(line))
`)
}

// TestCJKEncodeErrorsDifferential exercises unencodable input under every
// error handler, comparing exact exception text.
func TestCJKEncodeErrorsDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import codecs
CODECS = `+cjkCodecNames+`
inputs = [
    'é', '\\', '\U0001d11e', 'aéb',
    chr(0xd800), chr(0xdc00), 'a' + chr(0xd800) + 'b',
    chr(0x10ffff), '㐀é', chr(0xfffe), chr(0xffff),
    chr(0xca), chr(0xea), chr(0xca) + chr(0x304),
    chr(0xca) + chr(0x30c), chr(0xea) + chr(0x304),
    chr(0x9b1c), chr(0x9b1d), chr(0x20b9f),
]
def tryenc(enc, s, err):
    try:
        return 'ok ' + repr(s.encode(enc, err))
    except Exception as e:
        return 'exc ' + type(e).__name__ + ': ' + str(e)
for enc in CODECS:
    for s in inputs:
        line = [enc, s.encode('unicode_escape').decode('ascii')]
        for err in ('strict', 'ignore', 'replace', 'backslashreplace', 'xmlcharrefreplace', 'namereplace', 'surrogateescape'):
            line.append(tryenc(enc, s, err))
        print('|'.join(line))
`)
}

// TestCJKIncrementalDifferential feeds input to incremental decoders in
// every possible chunking of small inputs, and byte-at-a-time for larger
// ones.
func TestCJKIncrementalDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import codecs, hashlib
CODECS = `+cjkCodecNames+`
h = hashlib.sha256()
inputs = [
    b'\x1b$B$3$s$K$A$O\x1b(B',
    b'\x1b$B\\\\\x1b(B',
    b'abc\xd6\xd0\xce\xc4',
    b'\x88\x41\x88\x42',
    b'~{\\D6\\D0~}abc~~',
    b'\x81\x30\x81\x30\x82\x36\x81\x30',
    b'\x8e\xa6\x8f\xa1\xa1',
    b'\x1b$(Qxx\x1b(B',
    b'\x00a\x00b',
]
for enc in CODECS:
    for blob in inputs:
        # byte at a time
        dec = codecs.getincrementaldecoder(enc)()
        out = []
        err = ''
        try:
            for i in range(len(blob)):
                out.append(dec.decode(bytes((blob[i],))))
            out.append(dec.decode(b'', True))
        except Exception as e:
            err = 'EXC' + type(e).__name__ + str(e)
        h.update((enc + ''.join(out) + err).encode('utf-8', 'backslashreplace'))
        # whole input non-final then final empty
        dec = codecs.getincrementaldecoder(enc)()
        try:
            r = dec.decode(blob) + '|' + dec.decode(b'', True)
        except Exception as e:
            r = 'EXC' + type(e).__name__ + str(e)
        h.update((enc + r).encode('utf-8', 'backslashreplace'))
        # split at every position
        for cut in range(len(blob) + 1):
            dec = codecs.getincrementaldecoder(enc)()
            try:
                r = dec.decode(blob[:cut]) + '|' + dec.decode(blob[cut:], True)
            except Exception as e:
                r = 'EXC' + type(e).__name__ + str(e)
            h.update((enc + str(cut) + r).encode('utf-8', 'backslashreplace'))
print('incdec', h.hexdigest()[:16])
`)
}

// TestCJKIncrementalEncodeDifferential feeds strings to incremental
// encoders in chunks.
func TestCJKIncrementalEncodeDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import codecs, hashlib
CODECS = `+cjkCodecNames+`
h = hashlib.sha256()
inputs = [
    'abc中文',
    'か゚き゚abc',
    chr(0xca) + 'x' + chr(0xca) + chr(0x304),
    chr(0xea) + chr(0x304) + chr(0xea),
    '~~abc~',
    '\\U00020bb7\\U000203f9',
    'ééé',
]
for enc in CODECS:
    for s in inputs:
        # char at a time
        encoder = codecs.getincrementalencoder(enc)()
        out = []
        err = ''
        try:
            for ch in s:
                out.append(encoder.encode(ch))
            out.append(encoder.encode('', True))
        except Exception as e:
            err = 'EXC' + type(e).__name__ + str(e)
            try:
                out.append(encoder.encode('', True))
            except Exception as e2:
                err += '/' + type(e2).__name__ + str(e2)
        h.update((enc + repr(b''.join(out)) + err).encode())
        # pairs of chars, final flush
        encoder = codecs.getincrementalencoder(enc)()
        try:
            r = encoder.encode(s[:1]).hex() + '|' + encoder.encode(s[1:], True).hex()
        except Exception as e:
            r = 'EXC' + type(e).__name__ + str(e)
        h.update((enc + r).encode())
print('incenc', h.hexdigest()[:16])
`)
}

// TestCJKCodecStateDifferential exercises getstate/setstate of the
// incremental encoders and decoders.
func TestCJKCodecStateDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import codecs, hashlib
CODECS = `+cjkCodecNames+`
h = hashlib.sha256()
blob = b'\x1b$B$3$s\x81\x30\x88'
s = 'aか゚'
for enc in CODECS:
    dec = codecs.getincrementaldecoder(enc)()
    try:
        dec.decode(blob[:4])
    except UnicodeDecodeError as e:
        h.update((enc + str(e)).encode())
    st = dec.getstate()
    dec2 = codecs.getincrementaldecoder(enc)()
    dec2.setstate(st)
    try:
        r = repr((dec2.decode(blob[4:], True), st))
    except Exception as e:
        r = 'EXC' + type(e).__name__ + str(e)
    h.update((enc + r).encode())
    # encoder state
    encoder = codecs.getincrementalencoder(enc)()
    try:
        encoder.encode(s[:2])
        st = encoder.getstate()
        enc2 = codecs.getincrementalencoder(enc)()
        enc2.setstate(st)
        r = repr((enc2.encode(s[2:], True).hex(), st))
    except Exception as e:
        r = 'EXC' + type(e).__name__ + str(e)
    h.update((enc + r).encode())
    # bogus states
    dec = codecs.getincrementaldecoder(enc)()
    for bad in (None, 42, (b'',), (b'', 0, 1), (b'123456789', 0), ('', 0), (b'', -1), (b'', 2**100)):
        try:
            dec.setstate(bad)
            r = 'ok' + repr(dec.getstate())
        except Exception as e:
            r = 'EXC' + type(e).__name__ + str(e)
        h.update((enc + r).encode())
print('state', h.hexdigest()[:16])
`)
}

// TestCJKStreamDifferential exercises StreamReader and StreamWriter over
// BytesIO.
func TestCJKStreamDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import codecs, io, hashlib
CODECS = `+cjkCodecNames+`
h = hashlib.sha256()
blob = b'\x1b$B$3$s$K$A$O\x1b(Babc\ndef\xd6\xd0\n'
s = 'ab\\U0001d11eか'
for enc in CODECS:
    # writer then reader round trip
    bio = io.BytesIO()
    w = codecs.getwriter(enc)(bio)
    try:
        w.write(s)
        w.write('\\nsecond')
        w.writelines(['\\nline2', '\\nline3'])
        r = 'W' + bio.getvalue().hex()
    except Exception as e:
        r = 'WEXC' + type(e).__name__ + str(e)
    h.update((enc + r).encode())
    bio = io.BytesIO(blob)
    rd = codecs.getreader(enc)(bio)
    try:
        r = repr((rd.read(3), rd.read(), rd.read()))
    except Exception as e:
        r = 'REXC' + type(e).__name__ + str(e)
    h.update((enc + r).encode())
    bio = io.BytesIO(blob)
    rd = codecs.getreader(enc)(bio)
    try:
        r = repr(rd.readlines())
    except Exception as e:
        r = 'RLXC' + type(e).__name__ + str(e)
    h.update((enc + r).encode())
    bio = io.BytesIO(blob)
    rd = codecs.getreader(enc)(bio)
    try:
        r = repr((rd.readline(), rd.readline(2), rd.readline()))
    except Exception as e:
        r = 'RL1XC' + type(e).__name__ + str(e)
    h.update((enc + r).encode())
    # byte-at-a-time reads
    bio = io.BytesIO(blob)
    rd = codecs.getreader(enc)(bio)
    try:
        r = repr(rd.read(1)) + repr(rd.read(1)) + repr(rd.read(1))
    except Exception as e:
        r = 'R1XC' + type(e).__name__ + str(e)
    h.update((enc + r).encode())
print('stream', h.hexdigest()[:16])
`)
}

// TestCJKAPIDifferential exercises the module-level API surface:
// getcodec, attribute access, errors attribute, constructor arguments.
func TestCJKAPIDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import codecs, _multibytecodec
out = []
def rec(x):
    out.append(str(x))
# module types
for n in ('MultibyteCodec', 'MultibyteIncrementalEncoder', 'MultibyteIncrementalDecoder', 'MultibyteStreamReader', 'MultibyteStreamWriter'):
    rec(n + ':' + str(getattr(_multibytecodec, n, 'MISSING')))
# getcodec errors
import _codecs_jp, _codecs_cn, _codecs_kr, _codecs_tw, _codecs_hk, _codecs_iso2022
for mod in (_codecs_jp, _codecs_cn, _codecs_kr, _codecs_tw, _codecs_hk, _codecs_iso2022):
    for name in ('nosuchcodec', '', 'GBK'):
        try:
            mod.getcodec(name)
            rec(mod.__name__ + '/' + name + ': no error')
        except Exception as e:
            rec(mod.__name__ + '/' + name + ': ' + type(e).__name__ + ' ' + str(e))
    try:
        mod.getcodec(42)
    except Exception as e:
        rec(mod.__name__ + '/int: ' + type(e).__name__ + ' ' + str(e))
# codec object surface
c = _codecs_jp.getcodec('cp932')
rec('cp932 type: ' + str(type(c)))
rec('cp932 enc1: ' + repr(c.encode('a')))
rec('cp932 enc kw: ' + repr(c.encode('é', errors='replace')))
rec('cp932 enc nonstr: ' + repr(c.encode(42)))
rec('cp932 dec: ' + repr(c.decode(b'\x82\xa0')))
rec('cp932 decmem: ' + repr(c.decode(memoryview(b'\x82\xa0'))))
rec('cp932 decbytearray: ' + repr(c.decode(bytearray(b'\x82\xa0'))))
try:
    c.encode('a', 'strict', 'extra')
except Exception as e:
    rec('enc argc: ' + type(e).__name__)
try:
    c.encode()
except Exception as e:
    rec('enc argc0: ' + type(e).__name__)
try:
    c.decode('notbytes')
except Exception as e:
    rec('dec str: ' + type(e).__name__ + ' ' + str(e))
# errors attribute of incremental codecs
encoder = codecs.getincrementalencoder('cp932')('replace')
rec('enc errors: ' + encoder.errors)
encoder.errors = 'ignore'
rec('enc errors2: ' + encoder.errors)
try:
    encoder.errors = 42
except Exception as e:
    rec('enc err int: ' + type(e).__name__ + ' ' + str(e))
try:
    del encoder.errors
except Exception as e:
    rec('enc err del: ' + type(e).__name__ + ' ' + str(e))
rec('enc use custom: ' + repr(encoder.encode('é', True)))
# constructors
try:
    codecs.getincrementalencoder('cp932')(42)
except Exception as e:
    rec('ctor int: ' + type(e).__name__ + ' ' + str(e))
try:
    codecs.getincrementalencoder('cp932')('boguserrorhandler').encode('é', True)
except Exception as e:
    rec('bogus err: ' + type(e).__name__ + ' ' + str(e))
print('\\n'.join(out))
`)
}

// TestCJKCustomErrorHandlerDifferential registers error handlers and uses
// them with the multibyte codecs, including handlers that return bytes or
// invalid values.
func TestCJKCustomErrorHandlerDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import codecs
out = []
def rec(x):
    out.append(str(x))

def enc_h(exc):
    rec('enc_h ' + str(exc.start) + ' ' + str(exc.end) + ' ' + exc.reason)
    return ('<REPL>', exc.end)
def enc_h_bytes(exc):
    return (b'<B>', exc.end)
def enc_h_bad(exc):
    return 42
def enc_h_badpos(exc):
    return ('', 99999)
def dec_h(exc):
    rec('dec_h ' + str(exc.start) + ' ' + str(exc.end) + ' ' + exc.reason)
    return ('<D>', exc.end)

codecs.register_error('enc_h', enc_h)
codecs.register_error('enc_h_bytes', enc_h_bytes)
codecs.register_error('enc_h_bad', enc_h_bad)
codecs.register_error('enc_h_badpos', enc_h_badpos)
codecs.register_error('dec_h', dec_h)

for enc in ('cp932', 'gbk', 'iso2022_jp', 'big5hkscs'):
    for errname in ('enc_h', 'enc_h_bytes', 'enc_h_bad', 'enc_h_badpos'):
        try:
            r = repr('aébé'.encode(enc, errname))
        except Exception as e:
            r = 'EXC ' + type(e).__name__ + ' ' + str(e)
        rec(enc + '/' + errname + ': ' + r)
    for errname in ('dec_h', 'enc_h_bad', 'enc_h_badpos'):
        try:
            r = repr(b'a\x81@b\x81'.decode(enc, errname))
        except Exception as e:
            r = 'EXC ' + type(e).__name__ + ' ' + str(e)
        rec(enc + '/d/' + errname + ': ' + r)
    # incremental with custom handler name in constructor
    try:
        encoder = codecs.getincrementalencoder(enc)('enc_h')
        r = repr(encoder.encode('xéy', True))
    except Exception as e:
        r = 'EXC ' + type(e).__name__ + ' ' + str(e)
    rec(enc + '/inc: ' + r)
print('\n'.join(out))
`)
}

// TestCJKStreamResetDifferential exercises reset of stream readers and
// writers mid-stream.
func TestCJKStreamResetDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import codecs, io
out = []
for enc in ('iso2022_jp', 'hz', 'cp932', 'big5hkscs'):
    bio = io.BytesIO()
    w = codecs.getwriter(enc)(bio)
    try:
        w.write('ab')
        w.reset()
        w.write('cd')
        out.append(enc + ' W ' + bio.getvalue().hex())
    except Exception as e:
        out.append(enc + ' WEXC ' + type(e).__name__ + ' ' + str(e))
    data = 'a日本bc'.encode(enc)
    bio = io.BytesIO(data)
    rd = codecs.getreader(enc)(bio)
    try:
        r1 = rd.read(2)
        rd.reset()
        bio.seek(0)
        r2 = rd.read()
        out.append(enc + ' R ' + repr((r1, r2)))
    except Exception as e:
        out.append(enc + ' REXC ' + type(e).__name__ + ' ' + str(e))
    # incremental encoder reset
    encoder = codecs.getincrementalencoder(enc)()
    try:
        x = encoder.encode('日本')
        encoder.reset()
        y = encoder.encode('x', True)
        out.append(enc + ' I ' + (x+y).hex())
    except Exception as e:
        out.append(enc + ' IEXC ' + type(e).__name__ + ' ' + str(e))
print('\n'.join(out))
`)
}

// TestCJKSetstateArgumentErrors checks the argument errors of setstate of
// the incremental encoders and decoders, which are clinic's
// (_PyArg_BadArgument) for an argument of the wrong type, and those of
// PyArg_ParseTuple for a tuple of the wrong shape.
func TestCJKSetstateArgumentErrors(t *testing.T) {
	checkSameAsCPython(t, `
import codecs
for name in ('gb2312', 'iso2022_jp'):
    enc = codecs.getincrementalencoder(name)()
    dec = codecs.getincrementaldecoder(name)()
    for f, arg in ((enc.setstate, 'x'), (enc.setstate, None), (dec.setstate, 1),
                   (dec.setstate, None), (dec.setstate, (1,)), (dec.setstate, (b'', 'x'))):
        try:
            f(arg)
            print(name, 'ok')
        except Exception as e:
            print(name, type(e).__name__, e)
`)
}

// The codes of JIS X 0213 in all four codecs, and a decoder whose errors attribute changes during the call.
func TestMultibyteCodecJISX0213AndErrors(t *testing.T) {
	checkSameAsCPython(t, `import codecs, io
print(ascii(b'\x1b$(P};\x1b(B'.decode('iso2022_jp_3')))
for name in 'iso2022_jp_3', 'iso2022_jp_2004', 'euc_jisx0213', 'shift_jisx0213':
    for a in range(0x21, 0x7f):
        codes = [bytes((a, b)) for b in range(0x21, 0x7f)]
        if name.startswith('iso2022'):
            escapes = (b'$(O', b'$(P') if name.endswith('3') else (b'$(Q', b'$(P')
            texts = [b'\x1b' + e + c + b'\x1b(B' for e in escapes for c in codes]
        else: texts = [bytes(x | 0x80 for x in c) for c in codes]
        print(name, a, ascii(''.join(t.decode(name, 'replace') for t in texts)))
# An error handler that changes the errors attribute of the decoder that calls it.
def handler(e):
    target[0].errors = 'ignore'
    return '<', e.start + 1
codecs.register_error('test.changes', handler)
target = [codecs.lookup('gb2312').incrementaldecoder('test.changes')]
print(target[0].decode(b'\xff\xff\xffa', True), target[0].errors)
target = [codecs.lookup('gb2312').streamreader(io.BytesIO(b'\xff\xff\xffa\xff'), 'test.changes')]
print(target[0].read(), target[0].errors)
target = [codecs.lookup('gb2312').incrementalencoder('test.changes')]
print(target[0].encode('\u0100\u0102\u0103a', True), target[0].errors)
`)
}
