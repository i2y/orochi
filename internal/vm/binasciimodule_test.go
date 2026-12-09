package vm

// Tests of binasciimodule.go: Python programs that use the binascii module
// run with orochi and with CPython 3.14 (checkStructProgram of
// structmodule_test.go), whose outputs must be the same.

import "testing"

// binasciiPrelude is structPrelude (show, mask, Index, hx and unhx) with
// the import of binascii and BadBool, whose __bool__ raises
// ZeroDivisionError.
const binasciiPrelude = structPrelude + `import binascii

class BadBool:
    def __bool__(self):
        raise ZeroDivisionError("bool")
`

// TestBinasciiModule compares the module, its functions (docstrings and
// text signatures) and the exceptions Error and Incomplete.
func TestBinasciiModule(t *testing.T) {
	checkStructProgram(t, binasciiPrelude+`print(sorted(n for n in dir(binascii) if not n.startswith('__')))
print(binascii.__name__, repr(binascii.__doc__))
for name in sorted(n for n in dir(binascii) if not n.startswith('_') and n not in ('Error', 'Incomplete')):
    f = getattr(binascii, name)
    print(name, type(f).__name__, f.__module__, f.__self__ is binascii, f.__qualname__)
    print(' ', repr(f.__doc__))
    print(' ', repr(f.__text_signature__))
for E in (binascii.Error, binascii.Incomplete):
    print(E, E.__name__, E.__qualname__, E.__module__, E.__mro__, repr(E.__doc__))
    print(sorted(vars(E)))
print(issubclass(binascii.Error, ValueError), issubclass(binascii.Incomplete, ValueError))
try:
    binascii.a2b_hex('0')
except ValueError as e:
    print('caught', type(e), e.args)
show('Error()', lambda: binascii.Error('x', 1))
show('Incomplete()', lambda: binascii.Incomplete('y'))
show('raise Incomplete', lambda: (_ for _ in ()).throw(binascii.Incomplete('z')))
`)
}

// TestBinasciiUu covers b2a_uu and a2b_uu: round trips of every length up
// to 45 and past it, backtick, short lines, illegal characters and trailing
// garbage, str arguments and the errors of the argument parsing.
func TestBinasciiUu(t *testing.T) {
	checkStructProgram(t, binasciiPrelude+`data = bytes(range(256)) * 2
for n in list(range(0, 47)) + [60, 100]:
    for backtick in (False, True):
        try:
            enc = binascii.b2a_uu(data[n:2 * n], backtick=backtick)
        except Exception as e:
            print('b2a_uu', n, backtick, '->', type(e).__name__ + ':', e)
            continue
        dec = binascii.a2b_uu(enc)
        print('b2a_uu', n, backtick, enc, dec == data[n:2 * n])
for line in [b'', b' ', b'!', b'\x60', b'!!', b'"!!', b'#86)C', b'#86)C\n', b'#86)C\r\n', b'#86)C   ',
             b'#86)C\x60\x60\x60', b'#86)C  \n\r', b'#86)C  x', b'#86)C\x00', b'#86)', b'#8', b'#', b'$86)C',
             b'#86)C\x7f', b'#8\x1f)C', b'#86)a', b'#86)\x60', b'M' + b' ' * 60, b'M' + b'\x60' * 60,
             b'\xff', b'\x80abc', b'\x1f', b'@', b'_' + b'!' * 90, b'!\n', b'!\r', b'"\n\n\n',
             b'#86)C\t', b'#86)C\x0b', b'#86)C\x60 \x60', b'%86)C', b'#86)C!']:
    show(('a2b_uu', line), lambda: binascii.a2b_uu(line))
for arg in ['#86)C', '', 'M', '#86)\xe9', '€', 1, None, [b'#'], 3.5]:
    show(('a2b_uu', arg), lambda: binascii.a2b_uu(arg))
for arg in ['abc', 1, None, [1]]:
    show(('b2a_uu', arg), lambda: binascii.b2a_uu(arg))
show('a2b_uu()', lambda: binascii.a2b_uu())
show('a2b_uu(a, b)', lambda: binascii.a2b_uu(b'', b''))
show('a2b_uu(kw)', lambda: binascii.a2b_uu(data=b''))
show('b2a_uu()', lambda: binascii.b2a_uu())
show('b2a_uu(a, b)', lambda: binascii.b2a_uu(b'', True))
show('b2a_uu(kw data)', lambda: binascii.b2a_uu(data=b''))
show('b2a_uu(kw bad)', lambda: binascii.b2a_uu(b'', back=True))
show('b2a_uu(backtick=1)', lambda: binascii.b2a_uu(b'\x00\x00\x00', backtick=1))
show('b2a_uu(backtick=[])', lambda: binascii.b2a_uu(b'\x00\x00\x00', backtick=[]))
show('b2a_uu(backtick=Bool)', lambda: binascii.b2a_uu(b'\x00', backtick=Index(1)))
show('b2a_uu(backtick=bad)', lambda: binascii.b2a_uu(b'\x00', backtick=BadBool()))
show('b2a_uu(both)', lambda: binascii.b2a_uu(b'', backtick=False, data=b''))
`)
}

// TestBinasciiBase64 covers b2a_base64 (newline) and a2b_base64 in the
// default and the strict mode: padding, excess and discontinuous padding,
// data after padding, characters outside the alphabet, invalid lengths,
// newlines and str arguments.
func TestBinasciiBase64(t *testing.T) {
	checkStructProgram(t, binasciiPrelude+`data = bytes(range(256))
for n in list(range(0, 20)) + [57, 58, 100, 256]:
    for newline in (True, False):
        enc = binascii.b2a_base64(data[:n], newline=newline)
        dec = binascii.a2b_base64(enc)
        print('b2a_base64', n, newline, enc[:40], len(enc), dec == data[:n])
show('b2a_base64 newline=0', lambda: binascii.b2a_base64(b'ab', newline=0))
show('b2a_base64 newline=None', lambda: binascii.b2a_base64(b'ab', newline=None))
show('b2a_base64 newline=bad', lambda: binascii.b2a_base64(b'ab', newline=BadBool()))
show('b2a_base64 newline pos', lambda: binascii.b2a_base64(b'ab', False))
show('b2a_base64 kw data', lambda: binascii.b2a_base64(data=b'ab'))
show('b2a_base64 str', lambda: binascii.b2a_base64('ab'))
show('b2a_base64 int', lambda: binascii.b2a_base64(5))
show('b2a_base64()', lambda: binascii.b2a_base64())
CASES = [b'', b'YQ==', b'YWI=', b'YWJj', b'YQ', b'YWI', b'Y', b'YWJjZ', b'=', b'==', b'===', b'====',
         b'=YQ==', b'Y=Q==', b'YQ=', b'YQ===', b'YQ====', b'YQ==YQ==', b'YQ==Yg', b'YQ==\n', b'YQ==\nYg==',
         b'YWJj\n', b'YW Jj', b'YW\nJj', b'YW\r\nJj', b' YWJj ', b'YW!Jj', b'YW\x00Jj', b'YW\xffJj',
         b'YQ=\n=', b'YQ= =', b'YWI==', b'YWI=a', b'YWI=a=', b'YWJj=', b'YWJj==', b'YWJjZA=', b'YWJjZA=x',
         b'YWJjZA==x', b'YWJjZA==\n', b'YQ=a', b'Y=', b'Y==', b'Y===', b'A', b'AB', b'ABC', b'ABCD',
         b'ABCDE', b'ABCDEF', b'ABCDEFG', b'ABCDE=', b'ABCDE==', b'ABCDEFGH=', b'*', b'-_', b'+/', b'+/==',
         b'AA==AA==', b'AA=A', b'AA=AA', b'AAA=A', b'AAA==', b'AA==A', b'AAAAA', b'AAAAA=', b'AAAAAA==',
         b'\nYQ==', b'=\nYQ==', b'\n=YQ==', b'YQ\n==', b'YQ=\n']
for c in CASES:
    show(('a2b_base64', c), lambda: binascii.a2b_base64(c))
    show(('a2b_base64 strict', c), lambda: binascii.a2b_base64(c, strict_mode=True))
for arg in ['YWJj', 'YW\nJj', '', 'YW\xe9', '€', 5, None, [b'Y']]:
    show(('a2b_base64', arg), lambda: binascii.a2b_base64(arg))
show('a2b_base64 strict=1', lambda: binascii.a2b_base64(b'Y!Q==', strict_mode=1))
show('a2b_base64 strict=[]', lambda: binascii.a2b_base64(b'Y!Q==', strict_mode=[]))
show('a2b_base64 strict=bad', lambda: binascii.a2b_base64(b'YQ==', strict_mode=BadBool()))
show('a2b_base64 strict pos', lambda: binascii.a2b_base64(b'YQ==', True))
show('a2b_base64 kw data', lambda: binascii.a2b_base64(data=b'YQ=='))
show('a2b_base64 kw bad', lambda: binascii.a2b_base64(b'YQ==', strict=True))
show('a2b_base64()', lambda: binascii.a2b_base64())
show('a2b_base64 bad arg first', lambda: binascii.a2b_base64(5, strict_mode=BadBool()))
big = bytes(range(256)) * 40
enc = binascii.b2a_base64(big)
print(len(enc), binascii.a2b_base64(enc) == big, binascii.a2b_base64(enc[:-1], strict_mode=True) == big)
enc2 = binascii.b2a_base64(big, newline=False)
print(len(enc2), binascii.crc32(enc2))
`)
}

// TestBinasciiQp covers b2a_qp and a2b_qp with quotetabs, istext and
// header: line lengths, CRLF line ends, dots and white space at the ends of
// lines, soft line breaks and bad escapes.
func TestBinasciiQp(t *testing.T) {
	checkStructProgram(t, binasciiPrelude+`TEXTS = [b'', b'abc', b'a=b', b'a_b c', b'.', b'.\n', b'a\n.\nb', b'.a', b'x.\n', b'.\r\n', b'.\x00',
         b'tab\tend\t', b'space end ', b'space \nnext', b'tab\t\nnext', b'crlf\r\nline\r\n',
         b'mixed\r\nline\nend', b'lone\rcr', b'cr at end\r', b'nl only\n\n\n', b'\x00\x01\x7f\x80\xff',
         b'caf\xc3\xa9', b'x' * 75, b'x' * 76, b'x' * 77, b'x' * 150, b'x' * 75 + b'\n', b'x' * 76 + b'\n',
         b'x' * 74 + b'=', b'x' * 73 + b'==', b'x' * 74 + b' ', b'x' * 75 + b' \n', b'x' * 200 + b'\r\n' + b'y' * 100,
         b'=' * 40, b'_' * 10, b' ' * 10, b'\t' * 5, b'a \t\r\n', b'line1\nline2 \n line3\t\n',
         (b'abc ' * 30) + b'\r\n' + (b'def\t' * 30), b'\r\n', b'\n\r', b' \r\n', b'\t\r\nx', b'.\r\nx']
for t in TEXTS:
    for kw in ({}, {'quotetabs': True}, {'istext': False}, {'header': True},
               {'quotetabs': True, 'istext': False, 'header': True}):
        try:
            enc = binascii.b2a_qp(t, **kw)
        except Exception as e:
            print('b2a_qp', t[:30], kw, '->', type(e).__name__ + ':', e)
            continue
        dec = binascii.a2b_qp(enc, header=kw.get('header', False))
        print('b2a_qp', t[:30], len(t), sorted(kw.items()), enc, dec == t)
QP = [b'', b'abc', b'a=3Db', b'a=3db', b'a=3', b'a=', b'=', b'==', b'===41', b'=4', b'=41', b'=4g', b'=g4',
      b'=\n', b'a=\nb', b'a=\r\nb', b'a=\rb', b'a=\r', b'a=  \nb', b'a= \t\r\nb', b'=\r\r\r\nx', b'a_b',
      b'=FF=fe=Fe', b'=ZZ', b'==41', b'x=\n=\ny', b'=0A=0D', b'_=5F_', b'a\x00b', b'\xff=41',
      b'soft=\r\n', b'end=']
for q in QP:
    show(('a2b_qp', q), lambda: binascii.a2b_qp(q))
    show(('a2b_qp header', q), lambda: binascii.a2b_qp(q, header=True))
for arg in ['a=3Db', 'a_b', '\xe9', 5, None]:
    show(('a2b_qp', arg), lambda: binascii.a2b_qp(arg))
show('a2b_qp kw', lambda: binascii.a2b_qp(data=b'a_b', header=1))
show('a2b_qp pos header', lambda: binascii.a2b_qp(b'a_b', 1))
show('a2b_qp header=bad', lambda: binascii.a2b_qp(b'a_b', header=BadBool()))
show('a2b_qp too many', lambda: binascii.a2b_qp(b'a_b', 1, 2))
show('a2b_qp()', lambda: binascii.a2b_qp())
show('a2b_qp dup', lambda: binascii.a2b_qp(b'', data=b''))
show('a2b_qp bad kw', lambda: binascii.a2b_qp(b'', head=1))
show('b2a_qp str', lambda: binascii.b2a_qp('abc'))
show('b2a_qp int', lambda: binascii.b2a_qp(1))
show('b2a_qp pos', lambda: binascii.b2a_qp(b'a b\t\n', 1, 0, 1))
show('b2a_qp kw', lambda: binascii.b2a_qp(data=b'a b\t\n', header=1, istext=0))
show('b2a_qp only istext', lambda: binascii.b2a_qp(b'a\nb', istext=False))
show('b2a_qp only header', lambda: binascii.b2a_qp(b'a b', header=True))
show('b2a_qp quotetabs bad', lambda: binascii.b2a_qp(b'a', quotetabs=BadBool()))
show('b2a_qp istext bad', lambda: binascii.b2a_qp(b'a', istext=BadBool()))
show('b2a_qp header bad', lambda: binascii.b2a_qp(b'a', header=BadBool()))
show('b2a_qp too many', lambda: binascii.b2a_qp(b'a', 1, 1, 1, 1))
show('b2a_qp()', lambda: binascii.b2a_qp())
`)
}

// TestBinasciiHex covers b2a_hex, hexlify, a2b_hex and unhexlify: the sep
// and bytes_per_sep arguments (with their errors), odd lengths, digits that
// are not hexadecimal and str arguments.
func TestBinasciiHex(t *testing.T) {
	checkStructProgram(t, binasciiPrelude+`DATA = [b'', b'\x00', b'\xb9\x01\xef', bytes(range(16)), b'\xff' * 7, bytes(range(256))]
for d in DATA:
    print('b2a_hex', binascii.b2a_hex(d)[:80], binascii.hexlify(d)[:80])
SEPS = [':', b'_', ' ', b'\x00', '\x7f', b'\x80', b'\xff', 'é', '€', '', 'ab', b'', b'ab', 5, None, [':']]
for sep in SEPS:
    for bps in (1, 2, -2, 3, -3, 0, 100, -100):
        show(('b2a_hex', sep, bps), lambda: binascii.b2a_hex(b'\xb9\x01\xef\x00\x10', sep, bps))
for bps in (2**31 - 1, -2**31, 2**31, -2**31 - 1, 2**64, Index(2), Index(-1), Index(2**40), 1.0, '1', None, True):
    show(('b2a_hex bps', bps), lambda: binascii.b2a_hex(b'\x01\x02\x03\x04\x05', ':', bps))
show('b2a_hex kw', lambda: binascii.b2a_hex(data=b'\x01\x02', sep='-'))
show('b2a_hex kw bps', lambda: binascii.b2a_hex(b'\x01\x02\x03', bytes_per_sep=2))
show('b2a_hex kw bps only', lambda: binascii.hexlify(b'\x01\x02\x03', bytes_per_sep=2, sep=b'|'))
show('b2a_hex sep none', lambda: binascii.b2a_hex(b'\x01\x02\x03', None, 2))
show('b2a_hex str', lambda: binascii.b2a_hex('abc'))
show('b2a_hex int', lambda: binascii.b2a_hex(5))
show('b2a_hex()', lambda: binascii.b2a_hex())
show('b2a_hex too many', lambda: binascii.b2a_hex(b'', ':', 1, 2))
show('b2a_hex dup', lambda: binascii.b2a_hex(b'', data=b''))
show('b2a_hex bad kw', lambda: binascii.hexlify(b'', sepp=':'))
show('hexlify()', lambda: binascii.hexlify())
HEX = [b'', b'00', b'b901ef', b'B901EF', b'b901eF', b'0', b'abc', b'0g', b'g0', b'0 ', b' 0', b'0x', b'\xff\xff',
       b'0102030405060708090a0b0c0d0e0f', b'zz', b'1\x00', b'::']
for h in HEX:
    show(('a2b_hex', h), lambda: binascii.a2b_hex(h))
    show(('unhexlify', h), lambda: binascii.unhexlify(h))
for arg in ['b901ef', 'B9', 'é0', '€€', 'x', 5, None, [b'00']]:
    show(('a2b_hex', arg), lambda: binascii.a2b_hex(arg))
    show(('unhexlify', arg), lambda: binascii.unhexlify(arg))
show('a2b_hex()', lambda: binascii.a2b_hex())
show('a2b_hex kw', lambda: binascii.a2b_hex(hexstr=b'00'))
show('unhexlify(a, b)', lambda: binascii.unhexlify(b'00', b'11'))
for d in DATA:
    print('round trip', binascii.unhexlify(binascii.hexlify(d)) == d, binascii.a2b_hex(binascii.b2a_hex(d, ':', 3).replace(b':', b'')) == d)
`)
}

// TestBinasciiCrc compares crc32 and crc_hqx: their values (over and under
// the 5 KiB past which crc32 releases the GIL), incremental use, initial
// values out of range and the errors of the argument parsing.
func TestBinasciiCrc(t *testing.T) {
	checkStructProgram(t, binasciiPrelude+`DATA = [b'', b'a', b'abc', b'The quick brown fox jumps over the lazy dog', bytes(range(256)),
        b'x' * 5120, b'x' * 5121, bytes(range(256)) * 100]
for d in DATA:
    print('crc32', len(d), binascii.crc32(d), binascii.crc32(d, 0), binascii.crc32(d, 1), binascii.crc32(d, 0xffffffff))
    print('crc_hqx', len(d), binascii.crc_hqx(d, 0), binascii.crc_hqx(d, 1), binascii.crc_hqx(d, 0xffff), binascii.crc_hqx(d, 0x1d0f))
c = 0
h = 0
for d in DATA:
    c = binascii.crc32(d, c)
    h = binascii.crc_hqx(d, h)
print('incremental', c, h, binascii.crc32(b''.join(DATA)), binascii.crc_hqx(b''.join(DATA), 0))
for crc in (-1, -2, 2**32, 2**32 + 5, 2**64 + 7, -2**100, 2**100 + 3, Index(5), Index(-1), True, 0x12345678, 0x10000):
    show(('crc32', crc), lambda: binascii.crc32(b'abc', crc))
    show(('crc_hqx', crc), lambda: binascii.crc_hqx(b'abc', crc))
for crc in (1.0, '1', None, Index('x'), Index(ValueError('v')), [1]):
    show(('crc32', crc), lambda: binascii.crc32(b'abc', crc))
    show(('crc_hqx', crc), lambda: binascii.crc_hqx(b'abc', crc))
for arg in ('abc', 5, None, [1]):
    show(('crc32 data', arg), lambda: binascii.crc32(arg))
    show(('crc_hqx data', arg), lambda: binascii.crc_hqx(arg, 0))
show('crc32()', lambda: binascii.crc32())
show('crc32(a, b, c)', lambda: binascii.crc32(b'', 0, 0))
show('crc32 kw', lambda: binascii.crc32(b'', crc=0))
show('crc32 kw data', lambda: binascii.crc32(data=b''))
show('crc_hqx()', lambda: binascii.crc_hqx())
show('crc_hqx(a)', lambda: binascii.crc_hqx(b''))
show('crc_hqx(a, b, c)', lambda: binascii.crc_hqx(b'', 0, 0))
show('crc_hqx kw', lambda: binascii.crc_hqx(b'', crc=0))
show('crc32 bad data first', lambda: binascii.crc32('x', 'y'))
show('crc_hqx bad data first', lambda: binascii.crc_hqx('x', 'y'))
`)
}

// TestBinasciiBytearray covers bytearray and memoryview arguments. It skips
// while orochi has no bytearray.
func TestBinasciiBytearray(t *testing.T) {
	if !structHasBytearray() {
		t.Skip("orochi has no bytearray yet (Objects/bytearrayobject.c is not in the tree)")
	}
	checkStructProgram(t, binasciiPrelude+`for make in (bytearray, memoryview):
    name = make.__name__
    show(('a2b_uu', name), lambda: binascii.a2b_uu(make(b'#86)C')))
    show(('b2a_uu', name), lambda: binascii.b2a_uu(make(b'abc')))
    show(('a2b_base64', name), lambda: binascii.a2b_base64(make(b'YWJj')))
    show(('b2a_base64', name), lambda: binascii.b2a_base64(make(b'abc')))
    show(('a2b_qp', name), lambda: binascii.a2b_qp(make(b'a=3Db_c'), header=True))
    show(('b2a_qp', name), lambda: binascii.b2a_qp(make(b'a=b c\t\n')))
    show(('a2b_hex', name), lambda: binascii.a2b_hex(make(b'b901ef')))
    show(('unhexlify', name), lambda: binascii.unhexlify(make(b'b901ef')))
    show(('b2a_hex', name), lambda: binascii.b2a_hex(make(b'\xb9\x01\xef'), make(b':')))
    show(('hexlify', name), lambda: binascii.hexlify(make(b'\xb9\x01\xef'), '-', 2))
    show(('crc32', name), lambda: binascii.crc32(make(b'abc')))
    show(('crc_hqx', name), lambda: binascii.crc_hqx(make(b'abc'), 0))
m = memoryview(b'abcdef')[::2]
show('a2b_hex strided', lambda: binascii.a2b_hex(m))
show('a2b_base64 strided', lambda: binascii.a2b_base64(m))
show('b2a_hex strided', lambda: binascii.b2a_hex(m))
show('crc32 strided', lambda: binascii.crc32(m))
show('b2a_hex sep bytearray', lambda: binascii.b2a_hex(b'\x01\x02', bytearray(b':')))
show('b2a_hex sep memoryview', lambda: binascii.b2a_hex(b'\x01\x02', memoryview(b':')))
`)
}
