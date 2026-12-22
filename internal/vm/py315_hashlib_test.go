package vm

import "testing"

// The hash modules take the behavior of CPython 3.15.3: the deprecation of
// the string keyword, the keyword-less copy() of the SHA-3 and BLAKE2
// objects, the length of the SHAKE digests, the messages of the BLAKE2
// parameter checks, of scrypt and of the unsupported algorithms.

const hashlibProbe = `
import warnings
def t(label, f):
    try:
        r = f()
        print(label, "OK", repr(r)[:100])
    except BaseException as e:
        print(label, type(e).__name__, e)
`

// TestPy315HashConstructors runs every constructor with the types of data
// it takes and refuses, the keyword forms, and the copy and update paths.
func TestPy315HashConstructors(t *testing.T) {
	checkSameAsCPython(t, hashlibProbe+`
import _md5, _sha1, _sha2, _sha3, _blake2
ctors = [("md5", _md5.md5), ("sha1", _sha1.sha1), ("sha224", _sha2.sha224),
    ("sha256", _sha2.sha256), ("sha384", _sha2.sha384), ("sha512", _sha2.sha512),
    ("sha3_224", _sha3.sha3_224), ("sha3_256", _sha3.sha3_256),
    ("sha3_384", _sha3.sha3_384), ("sha3_512", _sha3.sha3_512),
    ("shake_128", _sha3.shake_128), ("shake_256", _sha3.shake_256),
    ("blake2b", _blake2.blake2b), ("blake2s", _blake2.blake2s)]
def hx(o):
    return o.hexdigest(5) if o.digest_size == 0 else o.hexdigest()
big = b"x" * 5000
for n, c in ctors:
    t(n + " bytes", lambda: hx(c(b"abc")))
    t(n + " bytearray", lambda: hx(c(bytearray(b"abc"))))
    t(n + " memoryview", lambda: hx(c(memoryview(b"abc"))))
    t(n + " str", lambda: c("abc"))
    t(n + " int", lambda: c(1))
    t(n + " empty", lambda: hx(c()))
    t(n + " data=", lambda: hx(c(data=b"abc")))
    t(n + " both", lambda: c(b"a", data=b"b"))
    t(n + " string and data", lambda: c(data=b"a", string=b"b"))
    t(n + " string and positional", lambda: c(b"a", string=b"b"))
    t(n + " usedforsecurity", lambda: hx(c(b"abc", usedforsecurity=False)))
    t(n + " bad keyword", lambda: c(b"a", foo=1))
    t(n + " large", lambda: hx(c(big)))
    o = c(b"abc")
    t(n + " attrs", lambda: (o.name, o.digest_size, o.block_size, type(o).__name__))
    t(n + " repr", lambda: repr(o).split(" object at")[0])
    cp = o.copy()
    cp.update(big)
    t(n + " update after copy", lambda: (hx(o), hx(cp)))
    t(n + " update str", lambda: o.update("x"))
    t(n + " update none", lambda: o.update())
    t(n + " copy args", lambda: o.copy(1))
    t(n + " copy keyword", lambda: o.copy(x=1))
    t(n + " copy type", lambda: type(cp) is type(o))
`)
}

// TestPy315HashStringKeywordWarning checks the DeprecationWarning of the
// string keyword of the constructors, which an error filter makes fatal.
func TestPy315HashStringKeywordWarning(t *testing.T) {
	checkSameAsCPython(t, hashlibProbe+`
import _md5, _sha1, _sha2, _sha3, _blake2, _hashlib
ctors = [_md5.md5, _sha1.sha1, _sha2.sha224, _sha2.sha256, _sha2.sha384,
    _sha2.sha512, _sha3.sha3_256, _sha3.shake_128, _blake2.blake2b,
    _blake2.blake2s, _hashlib.openssl_md5, _hashlib.openssl_sha256,
    _hashlib.openssl_sha3_256, _hashlib.openssl_shake_256]
for c in ctors:
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter("always")
        c(string=b"abc")
        print(c.__name__, [(x.category.__name__, str(x.message), x.lineno) for x in w])
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter("always")
        c(b"abc")
        c(data=b"abc")
        print(c.__name__, "no warning", len(w))
    with warnings.catch_warnings():
        warnings.simplefilter("error")
        t(c.__name__ + " error", lambda: c(string=b"abc"))
        t(c.__name__ + " error positional", lambda: c(b"abc").digest_size)
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter("always")
        t(c.__name__ + " mutually exclusive", lambda: c(data=b"a", string=b"b"))
        print(len(w))
with warnings.catch_warnings(record=True) as w:
    warnings.simplefilter("always")
    t("new", lambda: _hashlib.new("sha256", string=b"abc").name)
    print([(x.category.__name__, x.lineno) for x in w])
`)
}

// TestPy315ShakeLength checks the length of a SHAKE digest: a negative one
// is a ValueError, one of 1 << 29 or more an OverflowError.
func TestPy315ShakeLength(t *testing.T) {
	checkSameAsCPython(t, hashlibProbe+`
import _sha3, _hashlib
for n, o in [("_sha3.shake_128", _sha3.shake_128(b"abc")),
             ("_sha3.shake_256", _sha3.shake_256(b"abc")),
             ("openssl_shake_128", _hashlib.openssl_shake_128(b"abc")),
             ("openssl_shake_256", _hashlib.openssl_shake_256(b"abc"))]:
    lengths = [0, 1, 7, 33, 135, 136, 137, 100000, -1, -100, 1 << 63, 1 << 64,
               "a", None, 1.5, True, False]
    if n.startswith("_sha3"):
        lengths += [1 << 29, 1 << 31, 1 << 40, 1 << 62]
    for L in lengths:
        t(n + ".digest(%r)" % (L,), lambda: (len(o.digest(L)), o.digest(L)[:4]))
        t(n + ".hexdigest(%r)" % (L,), lambda: (len(o.hexdigest(L)), o.hexdigest(L)[:8]))
    t(n + " keyword", lambda: (o.digest(length=5), o.hexdigest(length=5)))
    t(n + " no length", lambda: o.digest())
    t(n + " wrong keyword", lambda: o.hexdigest(size=5))
    t(n + " twice", lambda: (o.hexdigest(10) == o.hexdigest(10)))
    t(n + " type", lambda: type(o.digest(0)) is bytes and o.hexdigest(0) == "")
`)
}

// TestPy315Blake2Params checks the messages of the parameter checks of the
// BLAKE2 constructors.
func TestPy315Blake2Params(t *testing.T) {
	checkSameAsCPython(t, hashlibProbe+`
import _blake2
for n in ["blake2b", "blake2s"]:
    c = getattr(_blake2, n)
    for kw in [dict(digest_size=0), dict(digest_size=-1), dict(digest_size=65),
        dict(digest_size=33), dict(digest_size=64), dict(digest_size=32),
        dict(key=b"k"*65), dict(key=b"k"*64), dict(key=b"k"*33), dict(key=b"k"*32),
        dict(salt=b"s"*17), dict(salt=b"s"*16), dict(salt=b"s"*9), dict(salt=b"s"*8),
        dict(person=b"p"*17), dict(person=b"p"*16), dict(person=b"p"*9), dict(person=b"p"*8),
        dict(fanout=-1), dict(fanout=256), dict(fanout=255), dict(fanout=0),
        dict(depth=0), dict(depth=256), dict(depth=255), dict(depth=-3),
        dict(node_depth=-1), dict(node_depth=256), dict(node_depth=255),
        dict(inner_size=-1), dict(inner_size=65), dict(inner_size=33),
        dict(inner_size=64), dict(inner_size=32),
        dict(leaf_size=1<<32), dict(leaf_size=(1<<32)-1), dict(leaf_size=1<<64),
        dict(leaf_size=-1), dict(node_offset=1<<48), dict(node_offset=(1<<48)-1),
        dict(node_offset=1<<64), dict(node_offset=-1), dict(last_node=True),
        dict(digest_size=0, key=b"k"*100), dict(key=b"k"*100, salt=b"s"*100),
        dict(salt=b"s"*100, person=b"p"*100, fanout=999),
        dict(fanout=999, depth=0, node_depth=-5), dict(depth=0, leaf_size=1<<40),
        dict(node_depth=999, inner_size=999), dict(key="k"), dict(salt="s"),
        dict(digest_size="a"), dict(digest_size=1.5), dict(bogus=1),
        dict(digest_size=1<<40)]:
        t("%s %r" % (n, kw), lambda: c(**kw).hexdigest()[:20])
    t(n + " all", lambda: c(b"abc", key=b"k", salt=b"s", person=b"p", fanout=2,
        depth=3, leaf_size=5, node_offset=7, node_depth=1, inner_size=4,
        last_node=True, digest_size=20).hexdigest())
    o = c(b"abc", digest_size=20, key=b"key", fanout=3)
    cp = o.copy()
    cp.update(b"d" * 3000)
    t(n + " copy", lambda: (type(cp) is type(o), cp.hexdigest(), o.hexdigest(),
        cp.name, cp.digest_size, cp.block_size))
    t(n + " copy args", lambda: o.copy(1))
    t(n + " copy keyword", lambda: o.copy(x=1))
`)
}

// TestPy315HashlibUnsupported checks the messages of the unsupported
// algorithms of _hashlib and of the XOFs given to HMAC.
func TestPy315HashlibUnsupported(t *testing.T) {
	checkSameAsCPython(t, hashlibProbe+`
import _hashlib, hashlib, hmac
# A XOF is refused by name of the digest, before any failed lookup.
for dm in ["shake_128", "shake_256", _hashlib.openssl_shake_128]:
    t("hmac_new %r" % (dm,), lambda: _hashlib.hmac_new(b"key", b"msg", dm))
    t("hmac_digest %r" % (dm,), lambda: _hashlib.hmac_digest(b"key", b"msg", dm))
    t("hmac.new %r" % (dm,), lambda: hmac.new(b"key", b"msg", dm))
t("hmac_new missing", lambda: _hashlib.hmac_new(b"key", b"msg"))
for name in ["bogus", "whirlpool", "", "SHA 256x"]:
    t("new %r" % name, lambda: _hashlib.new(name))
    t("hashlib.new %r" % name, lambda: hashlib.new(name))
    t("pbkdf2 %r" % name, lambda: _hashlib.pbkdf2_hmac(name, b"pw", b"salt", 1))
    t("hmac_new %r" % name, lambda: _hashlib.hmac_new(b"key", b"msg", name))
    t("hmac_digest %r" % name, lambda: _hashlib.hmac_digest(b"key", b"msg", name))
for dm in [None, 1, b"sha256", 2.5, object, len]:
    t("hmac_new %r" % (dm,), lambda: _hashlib.hmac_new(b"key", b"msg", dm))
    t("hmac_digest %r" % (dm,), lambda: _hashlib.hmac_digest(b"key", b"msg", dm))
t("is UnsupportedDigestmodError", lambda: issubclass(_hashlib.UnsupportedDigestmodError, ValueError))
`)
}

// TestPy315Scrypt checks the messages of the arguments of scrypt.
func TestPy315Scrypt(t *testing.T) {
	checkSameAsCPython(t, hashlibProbe+`
import _hashlib
for kw in [dict(n=16, r=8, p=1), dict(n=15, r=8, p=1), dict(n=1, r=8, p=1),
        dict(n=0, r=8, p=1), dict(n=16, r=8, p=0),
        dict(n=16, r=8, p=1, maxmem=-1), dict(n=16, r=8, p=1, maxmem=1),
        dict(n=16, r=8, p=1, maxmem=1 << 31), dict(n=16, r=8, p=1, maxmem=(1 << 31) - 1),
        dict(n=16, r=8, p=1, maxmem=1 << 40),
        dict(n=16, r=8, p=1, dklen=0), dict(n=16, r=8, p=1, dklen=-1),
        dict(n=16, r=8, p=1, dklen=1 << 31), dict(n=16, r=8, p=1, dklen=1 << 40),
        dict(n=16, r=8, p=1, dklen=10), dict(n=1 << 40, r=8, p=1), dict(r=8, p=1)]:
    t("scrypt %r" % (kw,), lambda: _hashlib.scrypt(b"pw", salt=b"salt", **kw).hex())
`)
}
