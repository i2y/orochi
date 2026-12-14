package vm

import "testing"

// TestDecodeSameAsCPython checks bytes.decode, bytearray.decode,
// memoryview.decode through str() and the codecs, against CPython: the
// default and the named encodings, the error handlers, the empty input, the
// bytes-like objects that PyUnicode_FromEncodedObject reads through the
// buffer interface, and the errors for what is not one.
func TestDecodeSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import array, codecs

samples = [b"", b"a", b"hello world", b"h\xc3\xa9llo", b"\xe2\x82\xac uro", b"\xf0\x9f\x98\x80", b"\xff\xfe", b"ab\x80cd", b"x" * 100]
for s in samples:
    for enc in (None, "utf-8", "UTF8", "utf_8", "ascii", "latin-1", "iso8859-1", "utf-16", "utf-32", "cp1252", "idna", "rot13"):
        for errors in (None, "strict", "replace", "ignore", "backslashreplace", "surrogateescape"):
            try:
                if enc is None and errors is None:
                    r = s.decode()
                elif errors is None:
                    r = s.decode(enc)
                elif enc is None:
                    r = s.decode(errors=errors)
                else:
                    r = s.decode(enc, errors)
                print(repr(s)[:20], enc, errors, repr(r)[:40])
            except Exception as e:
                print(repr(s)[:20], enc, errors, type(e).__name__, str(e)[:80])

# bytes-like objects through str(obj, encoding) and bytes.decode of subclasses
class B(bytes): pass
class BA(bytearray): pass
for o in (b"abc", B(b"abc"), bytearray(b"abc"), BA(b"abc"), memoryview(b"abc"), memoryview(bytearray(b"h\xc3\xa9")),
          array.array("B", b"xyz"), bytearray(), b"", memoryview(b""), B(b"")):
    for enc in ("utf-8", "ascii"):
        try:
            print(type(o).__name__, enc, repr(str(o, enc)))
        except Exception as e:
            print(type(o).__name__, enc, type(e).__name__, e)

# what is not bytes-like
for o in ("abc", 1, None, [1], (1,), array.array("i", [65, 66]), memoryview(array.array("i", [65, 66])), object()):
    for args in ((), ("utf-8",)):
        try:
            r = str(o, *args)
            print(type(o).__name__, args, repr(r) if args else type(r).__name__)
        except Exception as e:
            print(type(o).__name__, args, type(e).__name__, e)

# the arguments
for f in (lambda: b"a".decode(1), lambda: b"a".decode("utf-8", 1), lambda: b"a".decode("nope"), lambda: b"a".decode("utf-8", "nope"),
          lambda: b"\xff".decode("utf-8", "nope"), lambda: b"a".decode(encoding="utf-8", errors="strict"),
          lambda: b"a".decode("utf\x00-8"), lambda: b"".decode("nope"), lambda: b"".decode("utf-8", "nope"),
          lambda: str(b"abc", "utf-8", "strict"), lambda: str(b"abc", errors="strict"), lambda: str(b"abc")):
    try:
        print(repr(f()))
    except Exception as e:
        print(type(e).__name__, e)

# the result is a str of the right kind
for s in (b"abc", b"\xc3\xa9", b"\xe2\x82\xac", b"\xf0\x9f\x98\x80"):
    r = s.decode()
    print(type(r).__name__, len(r), r.isascii(), max(map(ord, r)))
`)
}
