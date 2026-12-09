package vm

// Tests of sha3module.go: Python programs that use _sha3 run with orochi
// and with CPython 3.14, whose outputs must be the same (checkHashlibProgram
// of hashlib_test.go). hashlib_test.go tests what the SHA-3 and SHAKE types
// share with the other hashes.

import "testing"

// TestSHA3Attributes compares the attributes of the SHA-3 and SHAKE
// objects, the module's constants and the types' constructors.
func TestSHA3Attributes(t *testing.T) {
	checkHashlibProgram(t, hashlibPrelude+`
print(_sha3.implementation, _sha3._GIL_MINSIZE)
for name, f in CONSTRUCTORS[6:10] + SHAKES:
    h = f(b'abc')
    print(name, h.name, h.digest_size, h.block_size, h._capacity_bits, h._rate_bits, h._suffix)
    print(name, type(h) is f, type(h).__new__ is f.__new__, mask(repr(h)))
    show(name + '.__new__(type, data)', lambda: hexd(f.__new__(f, b'abc')))
    show(name + '.__new__(type, data=, usedforsecurity=)', lambda: hexd(f.__new__(f, data=b'abc', usedforsecurity=False)))
    show(name + '.__new__(int)', lambda: f.__new__(int))
    show(name + '.__new__()', lambda: f.__new__())
    show(name + ' setattr _rate_bits', lambda: setattr(h, '_rate_bits', 1))
`)
}

// TestSHA3Shake compares the outputs of the SHAKE objects for many lengths
// and their errors, and checks that digest leaves the state as it is.
func TestSHA3Shake(t *testing.T) {
	checkHashlibProgram(t, hashlibPrelude+`
for name, f in SHAKES:
    for n in (0, 1, 135, 136, 137, 167, 168, 169, 5000):
        h = f(DATA[:n])
        for length in (0, 1, 2, 31, 32, 33, 64, 135, 136, 137, 167, 168, 169, 336, 1000):
            d = h.digest(length)
            assert len(d) == length
            assert h.hexdigest(length) == d.hex()
            assert h.digest(length=length) == d
            assert h.hexdigest(length=length) == d.hex()
            print(name, n, length, d.hex())
        long = h.digest(100000)
        print(name, n, 'long', long[-32:].hex(), long[:1000] == h.digest(1000))
    h = f(b'abc')
    a = h.digest(10)
    h.digest(500)
    print(name, 'unchanged', h.digest(10) == a, h.digest(5) == a[:5])
    h.update(b'def')
    print(name, 'update after digest', h.digest(20) == f(b'abcdef').digest(20))
    c = h.copy()
    h.update(b'g')
    print(name, 'copy', c.digest(20) == f(b'abcdef').digest(20), h.digest(20) == f(b'abcdefg').digest(20))
    show(name + '.digest(-1)', lambda: h.digest(-1))
    show(name + '.hexdigest(-1)', lambda: h.hexdigest(-1))
    show(name + '.digest(1 << 29)', lambda: h.digest(1 << 29))
    show(name + '.hexdigest(1 << 29)', lambda: h.hexdigest(1 << 29))
    show(name + '.digest(2 ** 64)', lambda: h.digest(2 ** 64))
    show(name + '.digest(2 ** 64 - 1)', lambda: h.digest(2 ** 64 - 1))
    show(name + ".digest('a')", lambda: h.digest('a'))
    show(name + '.digest(1.5)', lambda: h.digest(1.5))
    show(name + '.digest(None)', lambda: h.digest(None))
    show(name + '.digest(True)', lambda: h.digest(True))
    show(name + '.digest()', lambda: h.digest())
    show(name + '.hexdigest()', lambda: h.hexdigest())
    show(name + '.digest(1, 2)', lambda: h.digest(1, 2))
    show(name + '.digest(lenght=1)', lambda: h.digest(lenght=1))
    show(name + '.digest(1, length=1)', lambda: h.digest(1, length=1))
    show(name + '.digest(length=1, x=2)', lambda: h.digest(length=1, x=2))
`)
}
