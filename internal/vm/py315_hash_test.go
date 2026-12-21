// Differential tests of the hash modules, sqlite3, lzma and bz2 of CPython 3.15: every program runs with orochi
// and with the CPython 3.15 reference; standard output, standard error and
// exit status must match.

package vm

import "testing"

// TestPy315Sha3Errors checks the 3.15 error messages of the sha3 and
// shake objects: copy takes no arguments at all (the method name alone,
// without the type), and a negative length of digest and hexdigest of a
// shake is "length cannot be negative".
func TestPy315Sha3Errors(t *testing.T) {
	checkSameAsCPython(t, `
import _sha3
h = _sha3.sha3_256(b'x')
try: h.copy(1)
except BaseException as e: print('copy:', type(e).__name__, e)
try: h.digest(1)
except BaseException as e: print('digest:', type(e).__name__, e)
try: h.hexdigest(1)
except BaseException as e: print('hexdigest:', type(e).__name__, e)
s = _sha3.shake_128(b'x')
try: s.digest(-1)
except BaseException as e: print('shake digest:', type(e).__name__, e)
try: s.hexdigest(-100)
except BaseException as e: print('shake hexdigest:', type(e).__name__, e)
print('done')
`)
}

// TestPy315Blake2Validation checks the order in which the blake2
// constructors of 3.15 reject their arguments, and the copy method of
// the hash objects.
func TestPy315Blake2Validation(t *testing.T) {
	checkSameAsCPython(t, `
import _blake2
try: _blake2.blake2b(b'x', digest_size=0)
except BaseException as e: print('ds0:', type(e).__name__, e)
try: _blake2.blake2b(b'x', digest_size=65)
except BaseException as e: print('ds65:', type(e).__name__, e)
try: _blake2.blake2s(b'x', digest_size=-1)
except BaseException as e: print('ds-1:', type(e).__name__, e)
try: _blake2.blake2b(b'x', key=b'x' * 65)
except BaseException as e: print('key65:', type(e).__name__, e)
try: _blake2.blake2b(b'x', salt=b'x' * 17)
except BaseException as e: print('salt17:', type(e).__name__, e)
try: _blake2.blake2b(b'x', person=b'x' * 17)
except BaseException as e: print('person17:', type(e).__name__, e)
try: _blake2.blake2s(b'x', salt=b'x' * 9)
except BaseException as e: print('s-salt9:', type(e).__name__, e)
try: _blake2.blake2s(b'x', person=b'x' * 9)
except BaseException as e: print('s-person9:', type(e).__name__, e)
try: _blake2.blake2b(b'x', fanout=256)
except BaseException as e: print('fanout:', type(e).__name__, e)
try: _blake2.blake2b(b'x', depth=256)
except BaseException as e: print('depth:', type(e).__name__, e)
try: _blake2.blake2b(b'x', leaf_size=2**32)
except BaseException as e: print('leaf:', type(e).__name__, e)
try: _blake2.blake2b(b'x', node_offset=2**64)
except BaseException as e: print('nodeoff:', type(e).__name__, e)
try: _blake2.blake2b(b'x', node_depth=256)
except BaseException as e: print('nodedepth:', type(e).__name__, e)
try: _blake2.blake2b(b'x', inner_size=65)
except BaseException as e: print('inner:', type(e).__name__, e)
try: _blake2.blake2b(b'x', last_node=1)
except BaseException as e: print('lastnode:', type(e).__name__, e)
h = _blake2.blake2b(b'x')
try: h.copy(1)
except BaseException as e: print('copy:', type(e).__name__, e)
try: _blake2.blake2b(b'x', usedforsecurity=1)
except BaseException as e: print('ufs:', type(e).__name__, e)
print('done')
`)
}

// TestPy315HashopensslErrors checks the error messages of the openssl
// hash objects of 3.15: copy and digest take no arguments, and the
// construction errors of the openssl named constructors.
func TestPy315HashopensslErrors(t *testing.T) {
	checkSameAsCPython(t, `
import _hashlib
h = _hashlib.openssl_sha256(b'x')
try: h.copy(1)
except BaseException as e: print('copy:', type(e).__name__, e)
try: h.digest(1)
except BaseException as e: print('digest:', type(e).__name__, e)
try: h.hexdigest(1)
except BaseException as e: print('hexdigest:', type(e).__name__, e)
print('done')
`)
}

// TestPy315HashStringDeprecation checks the deprecation of the 'string'
// keyword parameter of the hash constructors of 3.15.
func TestPy315HashStringDeprecation(t *testing.T) {
	checkSameAsCPython(t, `
import warnings
warnings.simplefilter('error')
import _md5, _sha1, _sha2, _sha3, _blake2, _hashlib
for label, make in [
    ('md5', lambda: _md5.md5(string=b'x')),
    ('sha1', lambda: _sha1.sha1(string=b'x')),
    ('sha256', lambda: _sha2.sha256(string=b'x')),
    ('sha3', lambda: _sha3.sha3_256(string=b'x')),
    ('blake2b', lambda: _blake2.blake2b(string=b'x')),
    ('openssl', lambda: _hashlib.openssl_sha256(string=b'x')),
    ('new', lambda: _hashlib.new('sha256', string=b'x')),
]:
    try:
        make()
        print(label, 'no warning')
    except DeprecationWarning as e:
        print(label, 'deprecated')
print('done')
`)
}

// TestPy315ScryptPbkdf2Errors checks the 3.15 messages of the scrypt and
// pbkdf2_hmac parameter validation.
func TestPy315ScryptPbkdf2(t *testing.T) {
	checkSameAsCPython(t, `
import _hashlib
try: _hashlib.scrypt(b'x', salt=b'y', n=0, r=1, p=1)
except BaseException as e: print('n0:', type(e).__name__, e)
try: _hashlib.scrypt(b'x', salt=b'y', n=2, r=1, p=1)
except BaseException as e: print('n2:', type(e).__name__, e)
try: _hashlib.scrypt(b'x', salt=b'y', n=1024, r=0, p=1)
except BaseException as e: print('r0:', type(e).__name__, e)
try: _hashlib.scrypt(b'x', salt=b'y', n=1024, r=1, p=0)
except BaseException as e: print('p0:', type(e).__name__, e)
try: _hashlib.pbkdf2_hmac('sha256', b'x', b'y', 0)
except BaseException as e: print('iter0:', type(e).__name__, e)
try: _hashlib.pbkdf2_hmac('sha256', b'x', b'y', 1, -1)
except BaseException as e: print('dklen-1:', type(e).__name__, e)
print('done')
`)
}

// --- item 4: sqlite3 ---

// TestPy315SqliteArraysize checks the arraysize setter of the 3.15
// cursor: conversion into a local first, no deletion, and the negative
// and overflow errors.
func TestPy315SqliteArraysize(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3
cur = sqlite3.connect(':memory:').cursor()
try: del cur.arraysize
except BaseException as e: print('del:', type(e).__name__, e)
cur.arraysize = 7
try: cur.arraysize = 'x'
except BaseException as e: print('str:', type(e).__name__, e)
print('still:', cur.arraysize)
try: cur.arraysize = -1
except BaseException as e: print('neg:', type(e).__name__, e)
print('still:', cur.arraysize)
try: cur.arraysize = 2**32
except BaseException as e: print('big:', type(e).__name__, e)
print('done')
`)
}

// TestPy315SqliteRowFactory checks that the row_factory of a cursor of
// 3.15 cannot be deleted any more.
func TestPy315SqliteRowFactory(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3
cur = sqlite3.connect(':memory:').cursor()
try: del cur.row_factory
except BaseException as e: print('del:', type(e).__name__, e)
cur.row_factory = None
print('set none ok')
print('done')
`)
}

// TestPy315SqliteConnectKwonly checks that connect's timeout and the
// rest are keyword-only in 3.15.
func TestPy315SqliteConnectKwonly(t *testing.T) {
	checkSameAsCPython(t, `
import sqlite3
try:
    sqlite3.connect(':memory:', 5.0, 0, None, False, False, None, 0, True)
    print('positional accepted')
except BaseException as e:
    print('pos:', type(e).__name__, e)
print(sqlite3.connect.__text_signature__)
print('done')
`)
}

// --- item 5: gc ---

// TestPy315LzmaBz2UnusedData checks the unused_data of the decompressors
// of 3.15: empty bytes before the stream ends, not an AttributeError, and
// the data after the end once it does.
func TestPy315LzmaBz2UnusedData(t *testing.T) {
	checkSameAsCPython(t, `
import lzma, bz2
d = lzma.LZMADecompressor()
print('lzma pre-eof:', repr(d.unused_data))
b = bz2.BZ2Decompressor()
print('bz2 pre-eof:', repr(b.unused_data))
data = lzma.compress(b'x') + b'trail'
d2 = lzma.LZMADecompressor()
d2.decompress(data)
print('lzma post-eof:', repr(d2.unused_data), d2.eof)
data = bz2.compress(b'x') + b'trail'
b2 = bz2.BZ2Decompressor()
b2.decompress(data)
print('bz2 post-eof:', repr(b2.unused_data), b2.eof)
`)
}

// TestPy315LzmaBz2Attributes checks the attributes of the compressors and
// decompressors of 3.15: unused_data is a read-only getset (the empty bytes
// singleton before the end of the stream), and the sizes of the objects
// follow the layout with a mutex in place of a lock pointer.
func TestPy315LzmaBz2Attributes(t *testing.T) {
	checkSameAsCPython(t, `
import lzma, bz2, sys
for cls in (lzma.LZMADecompressor, bz2.BZ2Decompressor):
    d = cls()
    print(cls.__name__, type(vars(cls)['unused_data']).__name__, vars(cls)['unused_data'].__doc__)
    print(d.unused_data is b'', d.eof, d.needs_input)
    for name in ('unused_data', 'eof', 'needs_input'):
        try:
            setattr(d, name, b'x')
        except BaseException as e:
            print(name, type(e).__name__, e)
        try:
            delattr(d, name)
        except BaseException as e:
            print(name, type(e).__name__, e)
    print(sys.getsizeof(d))
    try:
        d.decompress(b'')
    except BaseException as e:
        print(type(e).__name__, e)
    print(d.unused_data is b'')
for cls in (lzma.LZMACompressor, bz2.BZ2Compressor):
    print(cls.__name__, sys.getsizeof(cls()), cls.__basicsize__)
for cls in (lzma.LZMADecompressor, bz2.BZ2Decompressor):
    print(cls.__name__, cls.__basicsize__)
d = bz2.BZ2Decompressor()
data = bz2.compress(b'x' * 10) + b'trail'
print(d.decompress(data, 3), d.eof, d.unused_data, d.needs_input)
print(d.decompress(b'', 100), d.eof, d.unused_data, d.needs_input)
try:
    d.decompress(b'')
except BaseException as e:
    print(type(e).__name__, e)
`)
}
