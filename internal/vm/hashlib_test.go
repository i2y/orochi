package vm

// Tests of the built-in hash modules (md5module.go, sha1module.go,
// sha2module.go, sha3module.go, blake2module.go, with hashlib.go and
// blake2_hacl.go): Python programs that use _md5, _sha1, _sha2, _sha3 and
// _blake2 run with orochi and with CPython 3.14, whose outputs must be the
// same. The programs import the built-in modules themselves: CPython's
// hashlib would use _hashlib (OpenSSL), which orochi does not have.
// sha3module_test.go and blake2module_test.go test what is particular to
// SHAKE and BLAKE2.

import (
	"bytes"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
)

// hashlibStartupImports reports whether the start-up installs the import
// system, so that a program run by runOrochi imports what the programs of
// these tests import.
var hashlibStartupImports = sync.OnceValue(func() bool {
	_, _, status := runOrochi("import _md5, _sha1, _sha2, _sha3, _blake2, _thread\n")
	return status == 0
})

// checkHashlibProgram runs src, which imports the hash modules, with
// orochi and with CPython 3.14 and fails the test when their standard
// output or error differ. (A copy of checkCollectionsProgram of
// collectionsmodule_test.go, with other modules.)
//
// orochi: the start-up does not install the import system yet (see the
// top of pylifecycle.go), so an import statement finds only the modules in
// sys.modules. Until it does, the orochi run starts an interpreter as the
// start-up does, puts the modules that the programs import in sys.modules
// itself (the built-in modules _md5, _sha1, _sha2, _sha3, _blake2 and
// _thread), and runs src as the -c command runs it; once the start-up
// imports them, the test is checkSameAsCPython's.
func checkHashlibProgram(t *testing.T, src string) {
	t.Helper()
	if hashlibStartupImports() {
		checkSameAsCPython(t, src)
		return
	}
	wantOut, wantErr, _ := runCPythonFull(t, src)
	gotOut, gotErr := runHashlibProgram(t, src)
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// runHashlibProgram runs src in the __main__ module of a new interpreter
// whose sys.modules has the hash modules and _thread (see
// checkHashlibProgram), and returns what it wrote to the standard output
// and error. A panic of the interpreter fails the test.
func runHashlibProgram(t *testing.T, src string) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	var failure string
	func() {
		defer func() {
			if r := recover(); r != nil {
				failure = fmt.Sprintf("panic: %v\n%s", r, debug.Stack())
			}
		}()
		var config PyConfig
		PyConfig_InitIsolatedConfig(&config)
		config.Stdin = strings.NewReader("")
		config.Stdout = &stdout
		config.Stderr = &stderr
		config.WriteBytecode = 0
		ts, status := Py_InitializeFromConfig(&config)
		if _PyStatus_EXCEPTION(status) {
			failure = fmt.Sprintf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, stderr.String())
			return
		}
		for _, m := range []struct {
			name string
			init func(*ThreadState) Value
		}{
			{"_md5", PyInit__md5},
			{"_sha1", PyInit__sha1},
			{"_sha2", PyInit__sha2},
			{"_sha3", PyInit__sha3},
			{"_blake2", PyInit__blake2},
			{"_thread", PyInit__thread},
		} {
			mod := m.init(ts)
			if mod.IsNULL() || _PyImport_SetModuleString(ts, m.name, mod) < 0 {
				failure = fmt.Sprintf("module %s: %s", m.name, formatExceptionForPanic(ts))
				return
			}
		}
		PyRun_SimpleStringFlags(ts, []byte(src), nil)
		Py_FinalizeEx(ts)
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// hashlibPrelude imports the modules and defines show(label, f), which
// prints repr(f()), or the type and message of the exception f raises,
// with the addresses in reprs masked (" at 0x?"); CONSTRUCTORS, the name
// and constructor of each hash with a digest of fixed length; DATA, bytes
// of every value; and SIZES, lengths around the block sizes of the hashes
// (64, 72, 104, 128, 136, 144, 168) and HASHLIB_GIL_MINSIZE (2048).
const hashlibPrelude = `import _md5, _sha1, _sha2, _sha3, _blake2

def mask(s):
    out = []
    i = 0
    while True:
        j = s.find(' at 0x', i)
        if j < 0:
            out.append(s[i:])
            return ''.join(out)
        k = j + 6
        while k < len(s) and s[k] in '0123456789abcdef':
            k += 1
        out.append(s[i:j] + ' at 0x?')
        i = k

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', mask(str(e)))
    else:
        print(label, '->', mask(repr(r)))

CONSTRUCTORS = [
    ('md5', _md5.md5), ('sha1', _sha1.sha1),
    ('sha224', _sha2.sha224), ('sha256', _sha2.sha256),
    ('sha384', _sha2.sha384), ('sha512', _sha2.sha512),
    ('sha3_224', _sha3.sha3_224), ('sha3_256', _sha3.sha3_256),
    ('sha3_384', _sha3.sha3_384), ('sha3_512', _sha3.sha3_512),
    ('blake2b', _blake2.blake2b), ('blake2s', _blake2.blake2s),
]
SHAKES = [('shake_128', _sha3.shake_128), ('shake_256', _sha3.shake_256)]

DATA = bytes(range(256)) * 520
SIZES = (0, 1, 3, 55, 56, 63, 64, 65, 71, 72, 73, 103, 104, 105, 111, 112,
         119, 120, 127, 128, 129, 135, 136, 137, 143, 144, 145, 167, 168, 169,
         255, 256, 257, 1000, 2047, 2048, 2049, 4096, 10000, 133120)

def hexd(h):
    # The digest, also through digest(), or for a SHAKE of 50 bytes.
    if h.name.startswith('shake'):
        d = h.digest(50)
        assert d.hex() == h.hexdigest(50)
        return d.hex()
    d = h.digest()
    assert d.hex() == h.hexdigest()
    return h.hexdigest()

ALL = CONSTRUCTORS + SHAKES
`

// TestHashlibModules compares the modules, their constants, their types
// and the attributes, docstrings and text signatures of the types and their
// methods.
func TestHashlibModules(t *testing.T) {
	checkHashlibProgram(t, hashlibPrelude+`
for m in (_md5, _sha1, _sha2, _sha3, _blake2):
    # orochi: the modules are built in, without the __file__ of CPython's
    # shared libraries.
    print(m.__name__, repr(m.__doc__), [n for n in dir(m) if n != '__file__'])
    print({n: getattr(m, n) for n in dir(m) if n.isupper() or n in ('_GIL_MINSIZE', 'implementation')})
TYPES = [_md5.MD5Type, _sha1.SHA1Type, _sha2.SHA224Type, _sha2.SHA256Type,
         _sha2.SHA384Type, _sha2.SHA512Type, _sha3.sha3_224, _sha3.sha3_256,
         _sha3.sha3_384, _sha3.sha3_512, _sha3.shake_128, _sha3.shake_256,
         _blake2.blake2b, _blake2.blake2s]
for tp in TYPES:
    print(tp, tp.__name__, tp.__qualname__, tp.__module__, tp.__mro__)
    print(repr(tp.__doc__), repr(getattr(tp, '__text_signature__', '?')))
    print(tp.__basicsize__, tp.__itemsize__, tp.__weakrefoffset__, tp.__dictoffset__)
    # orochi: the types are static types (see md5module.go and the other
    # module files): their flags lack Py_TPFLAGS_HEAPTYPE (1 << 9) and have
    # _Py_TPFLAGS_STATIC_BUILTIN (1 << 1), and their dicts lack the
    # __module__ of CPython's heap types.
    print(hex(tp.__flags__ & ~(1 << 9 | 1 << 1)), tp.__flags__ & (1 << 10) != 0, tp.__hash__ is object.__hash__)
    print(sorted(k for k in tp.__dict__ if k != '__module__'))
    for name in sorted(tp.__dict__):
        if name.startswith('__') or name.isupper():
            continue
        m = tp.__dict__[name]
        print(' ', name, type(m).__name__, repr(getattr(m, '__doc__', '?')), repr(getattr(m, '__text_signature__', '?')))
for tp in (_blake2.blake2b, _blake2.blake2s):
    print(tp.SALT_SIZE, tp.PERSON_SIZE, tp.MAX_KEY_SIZE, tp.MAX_DIGEST_SIZE)
for name, f in [('md5', _md5.md5), ('sha1', _sha1.sha1), ('sha224', _sha2.sha224),
                ('sha256', _sha2.sha256), ('sha384', _sha2.sha384), ('sha512', _sha2.sha512)]:
    print(name, repr(f.__doc__), repr(f.__text_signature__), f.__module__, f.__qualname__)
for tp in TYPES[:6]:
    show(tp.__name__ + '()', lambda: tp())
for tp in TYPES:
    show('subclass ' + tp.__name__, lambda: type('X', (tp,), {}))
`)
}

// TestHashlibDigests compares the digests of the hashes for data of many
// lengths, given to the constructor or to update in one piece, in pieces of
// many sizes and byte by byte, and their names, sizes and reprs.
func TestHashlibDigests(t *testing.T) {
	checkHashlibProgram(t, hashlibPrelude+`
for name, f in ALL:
    h = f()
    print(name, h.name, h.digest_size, h.block_size, mask(repr(h)), type(h).__name__)
    for n in SIZES:
        data = DATA[:n]
        one = hexd(f(data))
        h = f()
        h.update(data)
        assert hexd(h) == one, (name, n)
        h = f(data=data)
        assert hexd(h) == one, (name, n)
        h = f(string=data)
        assert hexd(h) == one, (name, n)
        for step in (1, 7, 64, 100, 128, 1000, 3000):
            if n > 3000 and step < 64:
                continue
            h = f()
            for i in range(0, n, step):
                h.update(data[i:i + step])
            assert hexd(h) == one, (name, n, step)
        print(name, n, one)
    # update with empty data, and digests taken in between, change nothing.
    h = f(b'abc')
    d1 = hexd(h)
    h.update(b'')
    assert hexd(h) == d1
    h.update(b'def')
    print(name, 'abcdef', hexd(h), hexd(f(b'abcdef')) == hexd(h))
    show(name + ' update -> None', lambda: f().update(b'x'))
    print(name, 'memoryview', hexd(f(memoryview(b'abc'))) == hexd(f(b'abc')))
    h = f()
    h.update(memoryview(DATA)[5:3000])
    print(name, 'memoryview slice', hexd(h) == hexd(f(DATA[5:3000])))
`)
}

// TestHashlibArguments compares the handling of the arguments of the
// constructors and of update: data, string and usedforsecurity, the errors
// for str, non-buffers and extra arguments, and the methods' argument
// errors.
func TestHashlibArguments(t *testing.T) {
	checkHashlibProgram(t, hashlibPrelude+`
for name, f in ALL:
    show(name + "(b'abc')", lambda: hexd(f(b'abc')))
    show(name + "(data=b'abc')", lambda: hexd(f(data=b'abc')))
    show(name + "(string=b'abc')", lambda: hexd(f(string=b'abc')))
    show(name + "(b'abc', string=b'x')", lambda: f(b'abc', string=b'x'))
    show(name + "(data=b'abc', string=b'x')", lambda: f(data=b'abc', string=b'x'))
    show(name + "(b'abc', usedforsecurity=False)", lambda: hexd(f(b'abc', usedforsecurity=False)))
    show(name + "(usedforsecurity=0)", lambda: hexd(f(usedforsecurity=0)))
    show(name + "(usedforsecurity=[])", lambda: hexd(f(usedforsecurity=[])))
    show(name + "(None)", lambda: f(None))
    show(name + "(data=None)", lambda: f(data=None))
    show(name + "(string=None)", lambda: f(string=None))
    show(name + "('abc')", lambda: f('abc'))
    show(name + "(string='abc')", lambda: f(string='abc'))
    show(name + "(1)", lambda: f(1))
    show(name + "([1])", lambda: f([1]))
    show(name + "(b'', b'')", lambda: f(b'', b''))
    show(name + "(b'', False)", lambda: f(b'', False))
    show(name + "(foo=1)", lambda: f(foo=1))
    show(name + "(data=b'', foo=1)", lambda: f(data=b'', foo=1))
    show(name + "(memoryview[::2])", lambda: f(memoryview(b'abcdef')[::2]))
    # A memoryview of two dimensions, or of another format, gives its
    # bytes to a request for a simple buffer.
    show(name + "(memoryview 2-D)", lambda: hexd(f(memoryview(DATA[:24]).cast('B', shape=[4, 6]))) == hexd(f(DATA[:24])))
    show(name + "(memoryview 'I')", lambda: hexd(f(memoryview(DATA[:24]).cast('I'))) == hexd(f(DATA[:24])))
    h = f()
    show(name + ".update('abc')", lambda: h.update('abc'))
    show(name + ".update(1)", lambda: h.update(1))
    show(name + ".update(None)", lambda: h.update(None))
    show(name + ".update()", lambda: h.update())
    show(name + ".update(b'', b'')", lambda: h.update(b'', b''))
    show(name + ".update(data=b'')", lambda: h.update(data=b''))
    show(name + ".update(memoryview[::2])", lambda: h.update(memoryview(b'abcdef')[::2]))
    g = f()
    show(name + ".update(memoryview 2-D)", lambda: g.update(memoryview(DATA[:24]).cast('B', shape=[4, 6])))
    print(name, 'update 2-D', hexd(g) == hexd(f(DATA[:24])))
    show(name + ".copy(1)", lambda: h.copy(1))
    show(name + ".copy(a=1)", lambda: h.copy(a=1))
    if not name.startswith('shake'):
        show(name + ".digest(1)", lambda: h.digest(1))
        show(name + ".hexdigest(1)", lambda: h.hexdigest(1))
    show(name + '.name = 1', lambda: setattr(h, 'name', 'x'))
    show(name + '.digest_size = 1', lambda: setattr(h, 'digest_size', 1))
    print(name, 'unchanged', hexd(h) == hexd(f()))
`)
}

// TestHashlibCopy compares copies taken at many points of a computation,
// which go on independently of their original.
func TestHashlibCopy(t *testing.T) {
	checkHashlibProgram(t, hashlibPrelude+`
for name, f in ALL:
    for n in (0, 1, 63, 64, 65, 127, 128, 129, 135, 136, 137, 3000, 5000):
        h = f(DATA[:n])
        c = h.copy()
        print(name, n, type(c) is type(h), c is not h, c.name == h.name, c.digest_size == h.digest_size, hexd(c) == hexd(h))
        h.update(b'more')
        c.update(DATA[:n])
        c2 = c.copy()
        c2.update(b'x' * 300)
        h.update(DATA[:3000])
        c.update(b'tail')
        print(name, n, hexd(h), hexd(c), hexd(c2))
        assert hexd(h) == hexd(f(DATA[:n] + b'more' + DATA[:3000]))
        assert hexd(c) == hexd(f(DATA[:n] * 2 + b'tail'))
        assert hexd(c2) == hexd(f(DATA[:n] * 2 + b'x' * 300))
    print(name, 'copy of copy', hexd(f(b'q').copy().copy()) == hexd(f(b'q')))
`)
}

// TestHashlibThreads compares hashes that threads update with data of more
// than HASHLIB_GIL_MINSIZE bytes, which the modules hash with the GIL
// released and the object's mutex held, together with hashes of small
// updates.
func TestHashlibThreads(t *testing.T) {
	checkHashlibProgram(t, hashlibPrelude+`
import _thread

def run_threads(n, target):
    # Runs target(i) in n threads and waits for them.
    locks = []
    for i in range(n):
        lock = _thread.allocate_lock()
        lock.acquire()
        locks.append(lock)
    def worker(i):
        try:
            target(i)
        finally:
            locks[i].release()
    for i in range(n):
        _thread.start_new_thread(worker, (i,))
    for lock in locks:
        lock.acquire()

CHUNK = DATA[:3000]
for name, f in ALL:
    shared = f()
    def target(i):
        for _ in range(20):
            shared.update(CHUNK)
    run_threads(4, target)
    # Every update hashes the same chunk, so the order does not matter.
    print(name, hexd(shared) == hexd(f(CHUNK * 80)))
    results = {}
    def target2(i):
        h = f()
        for j in range(30):
            h.update(DATA[j:j + 2500 + i])
            h.update(b'small')
        results[i] = hexd(h)
    run_threads(3, target2)
    print(name, [results[i] for i in range(3)])
    big = f(DATA)
    small = f(DATA[:10])
    big.update(DATA)
    print(name, hexd(big), hexd(small), hexd(big.copy()) == hexd(big))
`)
}
