//go:build darwin || linux

package vm

// Differential tests of textio.go: _TextIOBase and TextIOWrapper (the
// IncrementalNewlineDecoder's are in stringio_test.go). Each program runs
// with orochi and with CPython 3.15, which must print the same.
//
// TextIOWrapper needs codecs, and orochi cannot import the encodings
// package yet, so the programs bring their own: textioPrelude defines test
// codecs in Python (over str(bytes, encoding, errors) and str.encode,
// whose UTF-8, Latin-1, ASCII and UTF-16 paths need no codec registry) and
// registers their search function with _codecs.register. Their codec
// infos carry the names of CPython's codecs ('utf-8', 'iso8859-1',
// 'ascii', 'utf-16', 'utf-16-le'), so that TextIOWrapper takes its
// specialized encoders for them as it does for the real codecs; test-slow
// has no such name, so write() calls its encoder's encode(). orochi has
// no _codecs module yet: for orochi the program runs as ioRunProgram
// runs it, with a _codecs module next to _io in sys.modules whose
// register() is PyCodec_Register (textioRunProgram).
//
// The buffers are LogIO objects, BytesIO subclasses that log the calls
// TextIOWrapper makes, which tshow() prints after each result with the
// context chain of an exception. CPython closes an unreachable wrapper or
// buffer (finalization) and orochi does not, so every one of them is
// kept (K) until finish() closes them at the end of the program.
//
// Left out: encoding=None and 'locale' (the locale's encoding, for which
// the tests' codecs cannot stand in), files (open() and FileIO,
// iomodule_test.go's), and the finalization of a wrapper, which orochi
// does not do (close() with _finalizing set is tested).

import (
	"bytes"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
)

// textioPrelude follows ioPrelude in the programs of this file.
const textioPrelude = `
import _codecs

log = []
keep = []

def takelog():
    r = log[:]
    del log[:]
    return r

def K(o):
    keep.append(o)
    return o

def chain(e):
    r = type(e).__name__ + ': ' + mask(ascii(str(e)))
    c = e.__context__
    while c is not None:
        r += ' <- ' + type(c).__name__ + ': ' + mask(ascii(str(c)))
        c = c.__context__
    return r

def tshow(label, f):
    takelog()
    try:
        r = mask(ascii(f()))
    except Exception as e:
        r = chain(e)
    print(mask(label), '->', r)
    l = takelog()
    if l:
        print('    log', mask(ascii(l)))

def lines(t):
    r = []
    for line in t:
        r.append(line)
        if len(r) > 50:
            break
    return r

def finish():
    for o in reversed(keep):
        try:
            o.close()
        except Exception as e:
            print('finish:', type(o).__name__, chain(e))
    del keep[:]

class MyStr(str):
    pass

class Index:
    def __init__(self, i):
        self.i = i
    def __index__(self):
        return self.i

class BadBool:
    def __bool__(self):
        raise ZeroDivisionError('bad bool')

class Utf8Decoder:
    # An incomplete sequence at the end of the input waits for the next
    # call, with the state of codecs.BufferedIncrementalDecoder.
    encoding = 'utf-8'
    def __init__(self, errors='strict'):
        self.errors = errors
        self.buffer = b''
    def decode(self, input, final=False):
        data = self.buffer + bytes(input)
        cut = len(data)
        if not final:
            i = len(data) - 1
            while i >= 0 and i > len(data) - 4 and data[i] & 0xC0 == 0x80:
                i -= 1
            if i >= 0:
                b = data[i]
                need = 2 if 0xC0 <= b < 0xE0 else 3 if 0xE0 <= b < 0xF0 else 4 if 0xF0 <= b < 0xF8 else 1
                if len(data) - i < need:
                    cut = i
        self.buffer = data[cut:]
        return str(data[:cut], self.encoding, self.errors)
    def getstate(self):
        return (self.buffer, 0)
    def setstate(self, state):
        self.buffer = state[0]
    def reset(self):
        self.buffer = b''

class Latin1Decoder(Utf8Decoder):
    encoding = 'latin-1'
    def decode(self, input, final=False):
        return str(bytes(input), self.encoding, self.errors)

class AsciiDecoder(Latin1Decoder):
    encoding = 'ascii'

class Utf16Decoder:
    # Little-endian UTF-16 after a BOM; the flags of the state are 2 until
    # the BOM's place has been read, as those of the utf-16 codec.
    bom = True
    def __init__(self, errors='strict'):
        self.errors = errors
        self.reset()
    def decode(self, input, final=False):
        data = self.buffer + bytes(input)
        if self.flags:
            if len(data) < 2 and not final:
                self.buffer = data
                return ''
            if data[:2] == b'\xff\xfe':
                data = data[2:]
            self.flags = 0
        n = len(data) - len(data) % 2
        if final:
            n = len(data)
        elif n >= 2 and 0xD8 <= data[n - 1] < 0xDC:
            n -= 2
        self.buffer = data[n:]
        return str(b'\xff\xfe' + data[:n], 'utf-16', self.errors)
    def getstate(self):
        return (self.buffer, self.flags)
    def setstate(self, state):
        self.buffer, self.flags = state
    def reset(self):
        self.buffer = b''
        self.flags = 2 if self.bom else 0

class Utf16LEDecoder(Utf16Decoder):
    bom = False

class BytesDecoder(Utf8Decoder):
    def decode(self, input, final=False):
        return bytes(input)

class Encoder:
    encoding = 'utf-8'
    def __init__(self, errors='strict'):
        self.errors = errors
    def encode(self, input, final=False):
        return input.encode(self.encoding, self.errors)
    def reset(self):
        log.append('encoder.reset')
    def setstate(self, state):
        log.append(('encoder.setstate', state))
    def getstate(self):
        return 0

class Latin1Encoder(Encoder):
    encoding = 'latin-1'

class AsciiEncoder(Encoder):
    encoding = 'ascii'

class SlowEncoder(Encoder):
    def encode(self, input, final=False):
        log.append(('encode', input))
        return input.encode('utf-8', self.errors)

class StrEncoder(Encoder):
    def encode(self, input, final=False):
        return input

class TestCodecInfo(tuple):
    pass

def codec(name, encoder, decoder, text=True):
    ci = TestCodecInfo((None, None, None, None))
    if name is not None:
        ci.name = name
    ci.incrementalencoder = encoder
    ci.incrementaldecoder = decoder
    if text is not None:
        ci._is_text_encoding = text
    return ci

test_codecs = {
    'test_utf8': codec('utf-8', Encoder, Utf8Decoder),
    'test_latin1': codec('iso8859-1', Latin1Encoder, Latin1Decoder),
    'test_ascii': codec('ascii', AsciiEncoder, AsciiDecoder),
    'test_utf16': codec('utf-16', Encoder, Utf16Decoder),
    'test_utf16le': codec('utf-16-le', Encoder, Utf16LEDecoder),
    'test_slow': codec('test-slow', SlowEncoder, Utf8Decoder),
    'test_noname': codec(None, SlowEncoder, Utf8Decoder),
    'test_strenc': codec('test-strenc', StrEncoder, Utf8Decoder),
    'test_bytesdec': codec('test-bytesdec', Encoder, BytesDecoder),
    'test_bin': codec('test-bin', Encoder, Utf8Decoder, text=False),
    'test_untagged': codec('test-untagged', Encoder, Utf8Decoder, text=None),
    'test_tuple': (None, None, None, None),
    'test_list': [None, None, None, None],
}

# The registry passes the name lowercased, with its hyphens in CPython 3.15
# ('test-utf8') and with underscores for them in 3.14 ('test_utf8').
def test_search(name):
    return test_codecs.get(name.replace('-', '_'))

_codecs.register(test_search)

class LogIO(_io.BytesIO):
    def __init__(self, data=b'', seekable=True, readable=True, writable=True):
        _io.BytesIO.__init__(self, data)
        self.can_seek = seekable
        self.can_read = readable
        self.can_write = writable
    def seekable(self):
        log.append('seekable')
        return self.can_seek
    def readable(self):
        log.append('readable')
        return self.can_read
    def writable(self):
        log.append('writable')
        return self.can_write
    def tell(self):
        r = _io.BytesIO.tell(self)
        log.append(('tell', r))
        return r
    def seek(self, *args):
        r = _io.BytesIO.seek(self, *args)
        log.append(('seek',) + args + (r,))
        return r
    def read(self, *args):
        r = _io.BytesIO.read(self, *args)
        log.append(('read',) + args + (r,))
        return r
    def read1(self, *args):
        r = _io.BytesIO.read1(self, *args)
        log.append(('read1',) + args + (r,))
        return r
    def write(self, b):
        log.append(('write', bytes(b)))
        return _io.BytesIO.write(self, b)
    def flush(self):
        log.append('flush')
        return _io.BytesIO.flush(self)
    def truncate(self, *args):
        r = _io.BytesIO.truncate(self, *args)
        log.append(('truncate',) + args + (r,))
        return r
    def close(self):
        log.append('close')
        return _io.BytesIO.close(self)
    def _dealloc_warn(self, source):
        log.append(('_dealloc_warn', type(source).__name__))

class Fake:
    # A buffer whose read() and read1() return what reads holds, and
    # whose attributes the keywords set.
    closed = False
    def __init__(self, reads=(), **kw):
        self.reads = list(reads)
        self.__dict__.update(kw)
    def readable(self):
        return True
    def writable(self):
        return True
    def seekable(self):
        return False
    def read1(self, n=-1):
        log.append(('read1', n))
        return self.reads.pop(0) if self.reads else b''
    def read(self, n=-1):
        log.append(('read', n))
        return self.reads.pop(0) if self.reads else b''
    def write(self, b):
        log.append(('write', bytes(b)))
        return len(b)
    def flush(self):
        log.append('flush')
    def close(self):
        log.append('close')
        self.closed = True

def W(data=b'', encoding='test-utf8', **kw):
    b = K(LogIO(data))
    t = K(_io.TextIOWrapper(b, encoding, **kw))
    takelog()
    return t

def WU(data=b'', encoding='test-utf8', **kw):
    b = K(LogIO(data, seekable=False))
    t = K(_io.TextIOWrapper(b, encoding, **kw))
    takelog()
    return t

T = _io.TextIOWrapper
`

// textioCheckProgram runs ioPrelude, textioPrelude, src and finish() with
// orochi (textioRunProgram) and with CPython 3.15 and fails the test when
// their standard output, standard error or exit status differ.
func textioCheckProgram(t *testing.T, src string) {
	t.Helper()
	prog := ioPrelude + textioPrelude + src + "\nfinish()\n"
	wantOut, wantErr, wantStatus := runCPythonFull(t, prog)
	gotOut, gotErr, gotStatus := textioRunProgram(t, prog)
	if gotStatus != wantStatus {
		t.Errorf("exit status %d, want %d", gotStatus, wantStatus)
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// textioRunProgram runs src with orochi as ioRunProgram does, with a
// _codecs module (textioCodecsModule) next to _io in sys.modules.
func textioRunProgram(t *testing.T, src string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	var failure string
	exitcode := 0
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
			failure = fmt.Sprintf("start-up: %s: %s", status.Func, status.ErrMsg)
			return
		}
		for _, m := range []struct {
			name string
			init func(*ThreadState) Value
		}{{"_io", PyInit__io}, {"_codecs", textioCodecsModule}} {
			mod := m.init(ts)
			if mod.IsNULL() || _PyImport_SetModuleString(ts, m.name, mod) < 0 {
				failure = "module " + m.name + ": " + formatExceptionForPanic(ts)
				return
			}
		}
		if PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0 {
			exitcode = 1
		}
		if Py_FinalizeEx(ts) < 0 {
			exitcode = 120
		}
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String(), exitcode
}

// textioCodecsModule returns a module _codecs with the one function of
// Modules/_codecsmodule.c that the tests call, register(), which is
// PyCodec_Register as in _codecs_register_impl, until orochi has the
// module.
func textioCodecsModule(ts *ThreadState) Value {
	m := PyModule_New(ts, "_codecs")
	if m.IsNULL() {
		return NULL
	}
	if PyModule_AddFunctions(ts, m, []PyMethodDef{{
		MlName: "register",
		MlMeth: func(ts *ThreadState, module, search_function Value) Value {
			if PyCodec_Register(ts, search_function) != 0 {
				return NULL
			}
			return Py_None
		},
		MlFlags: METH_O,
	}}) < 0 {
		return NULL
	}
	return m
}

// textioK caches whether PyArg_ParseTuple has the 'K' format unit.
var textioK struct {
	once sync.Once
	ok   bool
}

// textioRequireK skips the test unless PyArg_ParseTuple has the 'K'
// format unit (getargs.go), which IncrementalNewlineDecoder's getstate()
// and setstate() use, and so TextIOWrapper's tell() and seek() with
// universal newlines; without it they raise SystemError.
func textioRequireK(t *testing.T) {
	t.Helper()
	textioK.once.Do(func() {
		out, _, _ := ioRunProgram(t, "import _io\nprint(_io.IncrementalNewlineDecoder(None, False).setstate((b'', 2)))\n")
		textioK.ok = out == "None\n"
	})
	if !textioK.ok {
		t.Skip("PyArg_ParseTuple has no 'K' format unit yet (getargs.go): IncrementalNewlineDecoder.setstate() raises SystemError")
	}
}

// TestTextIOBase compares _TextIOBase, whose methods raise
// UnsupportedOperation and whose properties are None.
func TestTextIOBase(t *testing.T) {
	ioCheckProgram(t, `
B = _io._TextIOBase
b = B()
show('read', b.read)
show('read 1', lambda: b.read(1))
show('read str', lambda: b.read('x'))
show('read 2 args', lambda: b.read(1, 2))
show('readline', b.readline)
show('readline 1', lambda: b.readline(1))
show('write', lambda: b.write('x'))
show('write no args', lambda: b.write())
show('write 2 args', lambda: b.write('x', 'y'))
show('detach', b.detach)
show('detach arg', lambda: b.detach(1))
show('detach kw', lambda: b.detach(x=1))
show('encoding', lambda: b.encoding)
show('newlines', lambda: b.newlines)
show('errors', lambda: b.errors)
show('readable', b.readable)
show('seek', lambda: b.seek(0))
show('closed', lambda: b.closed)
show('next', lambda: next(b))
show('doc', lambda: B.__doc__)
for name in ['detach', 'read', 'readline', 'write']:
    m = getattr(B, name)
    show(name, lambda: (m.__doc__, m.__text_signature__))
for name in ['encoding', 'newlines', 'errors']:
    show(name + ' doc', lambda: B.__dict__[name].__doc__)
show('names', lambda: sorted(B.__dict__))
show('mro', lambda: B.__mro__)
class Sub(B):
    pass
s = Sub()
show('subclass read', s.read)
show('subclass detach', s.detach)
show('subclass write', lambda: s.write('x'))
`)
}

// TestTextIOWrapperInit compares the constructor: its arguments, the
// codec lookup, the calls it makes to the buffer and the encoder, and
// initialization again.
func TestTextIOWrapperInit(t *testing.T) {
	textioCheckProgram(t, `
b = K(LogIO(b'abc'))
tshow('init', lambda: type(K(T(b, 'test-utf8'))).__name__)
t = keep[-1]
for name in ['encoding', 'errors', 'newlines', 'line_buffering', 'write_through', 'closed',
             'name', '_CHUNK_SIZE', '_finalizing']:
    tshow(name, lambda: getattr(t, name))
tshow('buffer', lambda: t.buffer is b)
tshow('repr', lambda: repr(t))
tshow('readable', t.readable)
tshow('writable', t.writable)
tshow('seekable', t.seekable)
tshow('read', t.read)
def make(*args, **kw):
    b = K(LogIO(b'x\r\ny'))
    t = K(T(b, *args, **kw))
    return (t.encoding, t.errors, t.line_buffering, t.write_through, takelog(), t.read(),
            t.newlines)
for args, kw in [(('test-utf8',), {}), (('test-utf8', None), {}), (('test-utf8', 'replace'), {}),
                 (('test-utf8', 'strict', None, True, True), {}),
                 ((), {'encoding': 'TEST-UTF8', 'errors': 'ignore', 'newline': '',
                       'line_buffering': 1, 'write_through': []}),
                 (('test utf8',), {}), (('test-latin1',), {}), (('test-ascii',), {}),
                 (('test-utf16',), {}), (('test-utf16le',), {}), (('test-slow',), {}),
                 (('test-noname',), {}), (('test-untagged',), {}), (('test-strenc',), {}),
                 (('test-utf8', 'nosuchhandler'), {}),
                 (('test-tuple',), {}), (('test-list',), {}), (('test-bin',), {}),
                 (('nope',), {}), ((1,), {}), (('a\x00b',), {}), ((b'test-utf8',), {}),
                 (('test-utf8', 1), {}), (('test-utf8', 'a\x00'), {}),
                 (('test-utf8', chr(0xd800)), {}), (('x' * 500,), {})]:
    tshow(repr(args) + ' ' + repr(kw), lambda: make(*args, **kw))
for nl in [None, '', '\n', '\r', '\r\n', 'x', '\n\r', 1, b'\n', '\n\x00', chr(0xd800)]:
    tshow('newline ' + repr(nl), lambda: make('test-utf8', newline=nl))
tshow('line_buffering bad bool', lambda: make('test-utf8', line_buffering=BadBool()))
tshow('write_through bad bool', lambda: make('test-utf8', write_through=BadBool()))
tshow('no args', lambda: T())
tshow('too many', lambda: T(b, 'test-utf8', None, None, False, False, 7))
tshow('bad kw', lambda: T(b, foo=1))
tshow('buffer twice', lambda: T(b, buffer=b))
for flags in [(False, True, True), (True, False, True), (True, True, False), (False, False, False)]:
    def f():
        b = K(LogIO(b'q', *flags))
        t = K(T(b, 'test-utf8'))
        return (takelog(), t.seekable(), t.readable(), t.writable())
    tshow('flags ' + repr(flags), f)
def at(pos, enc):
    b = K(LogIO(b'abcdef'))
    b.seek(pos)
    t = K(T(b, enc))
    return (takelog(), t.write('z'), t.flush(), b.getvalue())
tshow('at 0', lambda: at(0, 'test-utf8'))
tshow('at 3', lambda: at(3, 'test-utf8'))
tshow('utf16 at 0', lambda: at(0, 'test-utf16'))
tshow('utf16 at 2', lambda: at(2, 'test-utf16'))
t = W(b'first')
tshow('init again', lambda: (t.__init__(K(LogIO(b'second')), 'test-latin1', 'replace', '\r'),
                             t.encoding, t.errors, t.read(), t.newlines))
tshow('init again fails', lambda: t.__init__(K(LogIO()), 'nope'))
tshow('after failed init', t.read)
tshow('after failed init repr', lambda: repr(t))
class Sub(T):
    pass
tshow('subclass', lambda: repr(K(Sub(K(LogIO()), 'test-utf8'))))
`)
}

// TestTextIOWrapperUninitialized compares a TextIOWrapper that __init__
// did not initialize.
func TestTextIOWrapperUninitialized(t *testing.T) {
	textioCheckProgram(t, `
u = K(T.__new__(T))
for name in ['read', 'readline', 'detach', 'flush', 'close', 'fileno', 'seekable', 'readable',
             'writable', 'isatty', 'tell', 'truncate', '__next__', 'reconfigure', '__getstate__']:
    tshow(name, getattr(u, name))
tshow('write', lambda: u.write('x'))
tshow('seek', lambda: u.seek(0))
tshow('repr', lambda: repr(u))
for name in ['encoding', 'buffer', 'line_buffering', 'write_through', '_finalizing', 'name',
             'closed', 'newlines', 'errors', '_CHUNK_SIZE']:
    tshow(name, lambda: getattr(u, name))
tshow('set chunk', lambda: setattr(u, '_CHUNK_SIZE', 1))
`)
}

// TestTextIOWrapperWrite compares write(): newline translation, the
// pending bytes and their flush, line buffering and write-through, the
// specialized encoders and the encoder's encode(), and their errors.
func TestTextIOWrapperWrite(t *testing.T) {
	textioCheckProgram(t, `
t = W()
tshow('write', lambda: t.write('abc'))
tshow('write text', lambda: t.write('\xe9\U000020ac\U0001f600'))
tshow('flush', t.flush)
tshow('getvalue', lambda: t.buffer.getvalue())
tshow('write newlines', lambda: t.write('a\nb\rc\r\n'))
tshow('flush', t.flush)
tshow('getvalue', lambda: t.buffer.getvalue())
tshow('write bytes', lambda: t.write(b'x'))
tshow('write int', lambda: t.write(1))
tshow('write None', lambda: t.write(None))
tshow('write no args', lambda: t.write())
tshow('write 2 args', lambda: t.write('a', 'b'))
tshow('write subclass', lambda: t.write(MyStr('s\n')))
tshow('write empty', lambda: t.write(''))
tshow('flush', t.flush)
tshow('getvalue', lambda: t.buffer.getvalue())
for nl in [None, '', '\n', '\r', '\r\n']:
    t = W(newline=nl)
    tshow(repr(nl) + ' write', lambda: t.write('a\nb\rc\r\nd'))
    tshow('  flush', t.flush)
    tshow('  getvalue', lambda: t.buffer.getvalue())
    tshow('  write subclass', lambda: (t.write(MyStr('e\n')), t.flush(), t.buffer.getvalue()))
t = W()
t._CHUNK_SIZE = 4
tshow('chunk write', lambda: t.write('ab'))
tshow('chunk write more', lambda: t.write('cde'))
tshow('chunk write long', lambda: t.write('0123456789'))
tshow('chunk write text', lambda: t.write('\xe9\xe9\xe9'))
tshow('chunk write short', lambda: t.write('f'))
tshow('chunk flush', t.flush)
tshow('chunk getvalue', lambda: t.buffer.getvalue())
t = W(line_buffering=True)
tshow('lb write', lambda: t.write('ab'))
tshow('lb write lf', lambda: t.write('c\nd'))
tshow('lb write cr', lambda: t.write('e\rf'))
tshow('lb getvalue', lambda: t.buffer.getvalue())
t = W(write_through=True)
tshow('wt write', lambda: t.write('ab'))
tshow('wt write text', lambda: t.write('\xe9'))
t = W(newline='\r\n', line_buffering=True)
tshow('lb crlf', lambda: (t.write('x\ny'), t.buffer.getvalue()))
t = W(newline='\r', line_buffering=True, write_through=True)
tshow('lb cr', lambda: (t.write('x\ny'), t.buffer.getvalue()))
for enc in ['test-latin1', 'test-ascii', 'test-utf16', 'test-utf16le', 'test-slow', 'test-noname',
            'test-untagged']:
    t = W(encoding=enc)
    tshow(enc + ' write', lambda: t.write('ab\xe9'))
    tshow('  write ascii', lambda: t.write('cd'))
    tshow('  write long ascii', lambda: t.write('x' * 9000))
    tshow('  write wide', lambda: t.write('\U000020ac'))
    tshow('  flush', t.flush)
    tshow('  getvalue', lambda: t.buffer.getvalue()[:40])
for enc, errors in [('test-ascii', 'replace'), ('test-ascii', 'backslashreplace'),
                    ('test-ascii', 'xmlcharrefreplace'), ('test-ascii', 'ignore'),
                    ('test-ascii', 'nosuchhandler'), ('test-latin1', 'namereplace'),
                    ('test-utf8', 'surrogateescape'), ('test-utf8', 'surrogatepass'),
                    ('test-utf8', 'strict'), ('test-utf16', 'surrogatepass'),
                    ('test-slow', 'replace')]:
    t = W(encoding=enc, errors=errors)
    tshow(enc + ' ' + errors, lambda: (t.write('a\xe9\U000020ac' + chr(0xdce9)), t.flush(),
                                       t.buffer.getvalue()))
t = W(encoding='test-strenc')
tshow('encoder returns str', lambda: t.write('a'))
tshow('encoder returns str flush', t.flush)
t = K(T(K(LogIO(writable=False)), 'test-utf8'))
tshow('not writable', lambda: t.write('a'))
class FailWrite(LogIO):
    fail = None
    once = False
    def write(self, b):
        LogIO.write(self, b)
        if self.fail:
            e = self.fail
            if self.once:
                self.fail = None
            raise e
        return len(b)
f = K(FailWrite())
t = K(T(f, 'test-utf8', write_through=True))
f.fail = OSError('write failed')
tshow('write fails', lambda: t.write('abc'))
tshow('after failed write', lambda: (f.getvalue(), t.write('d')))
f.fail = InterruptedError(4, 'interrupted')
f.once = True
tshow('write interrupted once', lambda: t.write('e'))
f.fail = None
tshow('write recovered', lambda: (t.write('f'), f.getvalue()))
`)
}

// textioReadBody reads with read(), readline() and iteration over
// buffers that RW makes, of every chunk size, newline mode and decoder.
const textioReadBody = `
data = 'ab\xe9\U000020ac\U0001f600\ncd\r\nef\rgh'.encode('utf-8')
for size in [1, 2, 3, 5, 8192]:
    t = RW(data)
    t._CHUNK_SIZE = size
    tshow(str(size) + ' read 1', lambda: t.read(1))
    tshow('  read 3', lambda: t.read(3))
    tshow('  readline', t.readline)
    tshow('  readline 2', lambda: t.readline(2))
    tshow('  read', t.read)
    tshow('  read at end', t.read)
    tshow('  readline at end', t.readline)
    tshow('  newlines', lambda: t.newlines)
for nl in [None, '', '\n', '\r', '\r\n']:
    for size in [1, 3, 8192]:
        t = RW(b'a\nb\r\nc\rd\r\r\ne\r', newline=nl)
        t._CHUNK_SIZE = size
        tshow(repr(nl) + ' ' + str(size) + ' lines', lambda: lines(t))
        tshow('  newlines', lambda: t.newlines)
t = RW(data)
tshow('read None', lambda: t.read(None))
t = RW(data)
tshow('read 0', lambda: t.read(0))
tshow('read -5', lambda: t.read(-5))
t = RW(data)
tshow('read str', lambda: t.read('x'))
tshow('read float', lambda: t.read(1.5))
tshow('read index', lambda: t.read(Index(2)))
tshow('read kw', lambda: t.read(size=1))
tshow('readline None', lambda: t.readline(None))
tshow('readline str', lambda: t.readline('x'))
tshow('readline 0', lambda: t.readline(0))
tshow('readline -1', lambda: t.readline(-1))
tshow('readlines', lambda: RW(data).readlines())
tshow('readlines hint', lambda: RW(data).readlines(3))
for enc, raw in [('test-latin1', b'caf\xe9\n'), ('test-ascii', b'abc\n'),
                 ('test-utf16', b'\xff\xfea\x00\n\x00\x3d\xd8\x00\xde'),
                 ('test-utf16le', b'a\x00\n\x00b\x00')]:
    for size in [1, 2, 3, 8192]:
        t = RW(raw, enc)
        t._CHUNK_SIZE = size
        tshow(enc + ' ' + str(size), lambda: (t.read(1), t.readline(), t.read()))
for errors in ['strict', 'replace', 'ignore', 'surrogateescape', 'backslashreplace']:
    t = RW(b'a\xffb\xc3', errors=errors)
    tshow('decode ' + errors, t.read)
    t = RW(b'a\xffb\xc3', errors=errors)
    t._CHUNK_SIZE = 1
    tshow('decode by chunk ' + errors, lambda: (t.read(1), t.read(1), t.read()))
t = RW(b'abc', 'test-bytesdec')
tshow('decoder returns bytes', lambda: t.read(1))
t = RW(b'abc', 'test-bytesdec')
tshow('decoder returns bytes read all', t.read)
t = RW(b'a\nb', 'test-bytesdec', newline='\n')
tshow('decoder returns bytes no nl decoder', t.readline)
`

// TestTextIOWrapperRead compares reading over unseekable buffers, where
// TextIOWrapper keeps no snapshots for tell(), and the errors of bad
// buffers and of a subclass's readline().
func TestTextIOWrapperRead(t *testing.T) {
	textioCheckProgram(t, "RW = WU\n"+textioReadBody+`
t = K(T(K(LogIO(b'abc', readable=False)), 'test-utf8'))
tshow('not readable', t.read)
tshow('not readable readline', t.readline)
tshow('not readable next', lambda: next(t))
f = K(Fake([None]))
t = K(T(f, 'test-utf8'))
tshow('read returns None', t.read)
f.reads = ['abc']
tshow('read returns str', t.read)
f.reads = [None]
tshow('read1 returns None', lambda: t.read(1))
f.reads = ['abc']
tshow('read1 returns str', lambda: t.read(1))
f.reads = [b'x', 5]
tshow('read1 returns int later', lambda: (t.read(1), t.read(2)))
f.reads = [b'line\n', b'more']
tshow('readline over read1', t.readline)
class Plain:
    closed = False
    def __init__(self, reads):
        self.reads = list(reads)
    def readable(self):
        return True
    def writable(self):
        return False
    def seekable(self):
        return False
    def read(self, n=-1):
        log.append(('read', n))
        return self.reads.pop(0) if self.reads else b''
    def close(self):
        log.append('close')
        self.closed = True
p = K(Plain([b'ab', b'cd\n', b'e']))
t = K(T(p, 'test-utf8'))
tshow('no read1', lambda: (t.read(1), t.readline(), t.read()))
t = WU(b'a\nb\nc')
tshow('next', lambda: next(t))
tshow('tell after next', t.tell)
tshow('list', lambda: lines(t))
class BadLine(T):
    def readline(self, *a):
        return b'bytes'
t = K(BadLine(K(LogIO(b'x\ny')), 'test-utf8'))
tshow('readline returns bytes', lambda: next(t))
class EmptyLine(T):
    def readline(self, *a):
        return MyStr('')
t = K(EmptyLine(K(LogIO(b'x\ny')), 'test-utf8'))
tshow('readline returns empty', lambda: next(t))
`)
}

// TestTextIOWrapperReadSeekable compares reading over seekable buffers,
// where TextIOWrapper keeps a snapshot of the decoder's state with each
// chunk (with universal newlines the IncrementalNewlineDecoder's
// getstate(), which needs the 'K' format unit), and iteration, which
// disables tell().
func TestTextIOWrapperReadSeekable(t *testing.T) {
	textioRequireK(t)
	textioCheckProgram(t, "RW = W\n"+textioReadBody+`
t = W(b'a\nb\nc')
tshow('next', lambda: next(t))
tshow('tell after next', t.tell)
tshow('seek after next', lambda: t.seek(0))
tshow('next after seek', lambda: next(t))
tshow('list', lambda: lines(t))
tshow('tell after stop', t.tell)
tshow('readlines after seek', lambda: (t.seek(0), t.readlines())[1])
`)
}

// TestTextIOWrapperSeekTell compares tell() and seek() without universal
// newlines (no IncrementalNewlineDecoder): the cookies of every position
// for several chunk sizes and decoders, seeking back to each, and the
// errors.
func TestTextIOWrapperSeekTell(t *testing.T) {
	textioCheckProgram(t, `
def cookies(t):
    r = []
    for _ in range(100):
        c = t.tell()
        ch = t.read(1)
        r.append((c, ch))
        if not ch:
            break
    return r
for enc, text in [('test-utf8', 'ab\xe9\U000020ac\U0001f600\ncd\nef'),
                  ('test-utf16', 'ab\xe9\U0001f600\nc'),
                  ('test-latin1', 'ab\xe9\ncd')]:
    for size in [1, 2, 3, 4, 8192]:
        t = W(text.encode(enc[5:].replace('latin1', 'latin-1').replace('utf16', 'utf-16')),
              enc, newline='\n')
        t._CHUNK_SIZE = size
        cs = cookies(t)
        tshow(enc + ' ' + str(size) + ' cookies', lambda: cs)
        for c, ch in cs:
            tshow('  seek ' + str(c), lambda: (t.seek(c), t.read(2), t.tell()))
        tshow('  readline tell', lambda: (t.seek(0), t.readline(), t.tell(), t.readline(), t.tell()))
t = W(b'0123456789', newline='\n')
tshow('tell', t.tell)
tshow('seek 3', lambda: t.seek(3))
tshow('read', lambda: t.read(2))
tshow('seek 0 1', lambda: t.seek(0, 1))
tshow('seek 0 2', lambda: t.seek(0, 2))
tshow('tell at end', t.tell)
tshow('seek 1 1', lambda: t.seek(1, 1))
tshow('seek -1 1', lambda: t.seek(-1, 1))
tshow('seek 1 2', lambda: t.seek(1, 2))
tshow('seek 0 3', lambda: t.seek(0, 3))
tshow('seek 0 -1', lambda: t.seek(0, -1))
tshow('seek -1', lambda: t.seek(-1))
tshow('seek float', lambda: t.seek(1.5))
tshow('seek str', lambda: t.seek('1'))
tshow('seek None', lambda: t.seek(None))
tshow('seek index', lambda: t.seek(Index(4)))
tshow('seek big', lambda: t.seek(2**400))
tshow('seek whence big', lambda: t.seek(0, 2**40))
tshow('seek no args', lambda: t.seek())
tshow('seek 3 args', lambda: t.seek(0, 0, 0))
tshow('seek past end', lambda: (t.seek(20), t.read(), t.tell()))
tshow('seek chars beyond', lambda: t.seek(100 << 192))
tshow('after failed seek', lambda: (t.tell(), t.read(1)))
tshow('seek bytes to feed', lambda: (t.seek(2 | (3 << 128) | (2 << 192)), t.read(2), t.tell()))
tshow('seek need eof', lambda: (t.seek(8 | (1 << 256)), t.read(), t.tell()))
tshow('seek flags', lambda: (t.seek(1 | (5 << 64)), t.read(1), t.tell()))
t = W()
tshow('write tell', lambda: (t.write('ab\xe9'), t.tell()))
tshow('write seek', lambda: (t.seek(0), t.read(), t.tell()))
tshow('seek end write', lambda: (t.seek(0, 2), t.write('z'), t.tell(), t.flush(), t.buffer.getvalue()))
t = W(encoding='test-utf16')
tshow('utf16 write', lambda: (t.write('ab'), t.flush(), t.buffer.getvalue()))
tshow('utf16 seek 0 write', lambda: (t.seek(0), t.write('c'), t.flush(), t.buffer.getvalue()))
tshow('utf16 seek end write', lambda: (t.seek(0, 2), t.write('d'), t.flush(), t.buffer.getvalue()))
tshow('utf16 read', lambda: (t.seek(0), t.read(), t.tell()))
t = K(T(K(LogIO(b'abc', seekable=False)), 'test-utf8'))
tshow('unseekable tell', t.tell)
tshow('unseekable seek', lambda: t.seek(0))
tshow('unseekable read', lambda: (t.read(1), t.read()))
odd_state = [None]
class OddDecoder(Utf8Decoder):
    def getstate(self):
        log.append(('getstate', odd_state[0]))
        return odd_state[0]
    def setstate(self, state):
        log.append(('setstate', state))
test_codecs['test_odd'] = codec('utf-8', Encoder, OddDecoder)
for state in [[b'', 0], (b'',), ('s', 0), (b'', 'x'), (b'', 2**40), (b'', -3), (b'x', 0),
              (b'', 0, 0), 5]:
    t = W(b'abc', 'test-odd', newline='\n')
    tshow('decoder state ' + repr(state), lambda: (t.read(1), odd_state.__setitem__(0, state),
                                                   t.tell())[2])
`)
}

// TestTextIOWrapperSeekTellUniversal compares tell() and seek() with
// universal newlines, whose IncrementalNewlineDecoder keeps a pending CR
// in the cookies' flags.
func TestTextIOWrapperSeekTellUniversal(t *testing.T) {
	textioRequireK(t)
	textioCheckProgram(t, `
def cookies(t):
    r = []
    for _ in range(100):
        c = t.tell()
        ch = t.read(1)
        r.append((c, ch))
        if not ch:
            break
    return r
for nl in [None, '']:
    for size in [1, 2, 3, 8192]:
        t = W('a\r\nb\rc\n\xe9\r\r\n\U0001f600\r'.encode('utf-8'), newline=nl)
        t._CHUNK_SIZE = size
        cs = cookies(t)
        tshow(repr(nl) + ' ' + str(size) + ' cookies', lambda: cs)
        for c, ch in cs:
            tshow('  seek ' + str(c), lambda: (t.seek(c), t.read(2), t.tell()))
        tshow('  readline tell', lambda: (t.seek(0), t.readline(), t.tell(), t.readline(), t.tell()))
        tshow('  newlines', lambda: t.newlines)
t = W(b'\xff\xfea\x00\r\x00\n\x00b\x00', 'test-utf16')
t._CHUNK_SIZE = 3
cs = cookies(t)
tshow('utf16 cookies', lambda: cs)
for c, ch in cs:
    tshow('  seek ' + str(c), lambda: (t.seek(c), t.read(), t.tell()))
`)
}

// TestTextIOWrapperReconfigure compares reconfigure().
func TestTextIOWrapperReconfigure(t *testing.T) {
	textioCheckProgram(t, `
t = W(b'abc')
tshow('nothing', lambda: t.reconfigure())
tshow('errors', lambda: (t.reconfigure(errors='replace'), t.errors, t.encoding))
tshow('encoding', lambda: (t.reconfigure(encoding='test-latin1'), t.encoding, t.errors))
tshow('encoding errors', lambda: (t.reconfigure(encoding='test-utf8', errors='ignore'),
                                  t.encoding, t.errors))
tshow('line_buffering', lambda: (t.reconfigure(line_buffering=True), t.line_buffering))
tshow('write_through', lambda: (t.reconfigure(write_through=1), t.write_through))
tshow('None flags', lambda: (t.reconfigure(line_buffering=None, write_through=None),
                             t.line_buffering, t.write_through))
tshow('newline', lambda: (t.reconfigure(newline='\r\n'), t.write('x\n'), t.flush(),
                          t.buffer.getvalue()))
tshow('read', lambda: (t.seek(0), t.read(1)))
tshow('encoding after read', lambda: t.reconfigure(encoding='test-latin1'))
tshow('newline after read', lambda: t.reconfigure(newline='\n'))
tshow('errors after read', lambda: (t.reconfigure(errors='strict'), t.errors))
tshow('same newline after read', lambda: t.reconfigure(newline='\r\n'))
tshow('bad encoding', lambda: t.reconfigure(encoding=1))
tshow('bad errors', lambda: t.reconfigure(errors=1))
tshow('bad newline', lambda: t.reconfigure(newline=1))
tshow('bad newline value', lambda: W().reconfigure(newline='x'))
tshow('newline nul', lambda: W().reconfigure(newline='\n\x00'))
tshow('encoding nul', lambda: W().reconfigure(encoding='a\x00'))
tshow('errors nul', lambda: W().reconfigure(errors='a\x00'))
tshow('positional', lambda: t.reconfigure('test-utf8'))
tshow('bad kw', lambda: t.reconfigure(foo=1))
tshow('bad bool', lambda: t.reconfigure(line_buffering=BadBool()))
tshow('unknown encoding', lambda: W().reconfigure(encoding='nope'))
tshow('not text', lambda: W().reconfigure(encoding='test-bin'))
def f():
    w = W()
    w.reconfigure(errors='replace')
    w.reconfigure(encoding='test-latin1')
    return w.errors
tshow('encoding resets errors', f)
def f():
    w = W()
    w.write('\xe9')
    w.reconfigure(encoding='test-latin1')
    w.write('\xe9')
    w.flush()
    return w.buffer.getvalue()
tshow('encoding with pending', f)
def f():
    w = W(encoding='test-utf16')
    w.write('a')
    w.reconfigure(encoding='test-utf16')
    w.write('b')
    w.flush()
    return w.buffer.getvalue()
tshow('utf16 again', f)
def f():
    w = W(b'x\r\ny')
    w.reconfigure(newline='')
    return (w.read(), w.newlines)
tshow('newline before read', f)
def f():
    w = W(line_buffering=True)
    w.write('a')
    w.reconfigure(line_buffering=False)
    return w.buffer.getvalue()
tshow('flushes', f)
def f():
    w = W()
    w.close()
    return w.reconfigure()
tshow('closed', f)
def f():
    w = W()
    w.detach()
    return w.reconfigure()
tshow('detached', f)
tshow('doc', lambda: (T.reconfigure.__doc__, T.reconfigure.__text_signature__))
`)
}

// TestTextIOWrapperClose compares close(), detach(), flush() and the
// errors of a closed or detached wrapper, with errors of the buffer's
// flush() and close() chained as C chains them.
func TestTextIOWrapperClose(t *testing.T) {
	textioCheckProgram(t, `
t = W(b'data')
tshow('write', lambda: t.write('x'))
tshow('close', t.close)
tshow('closed', lambda: t.closed)
tshow('close again', t.close)
for name in ['flush', 'read', 'readline', 'tell', 'detach', 'fileno', 'readable', 'writable',
             'seekable', 'isatty', 'truncate']:
    tshow('closed ' + name, getattr(t, name))
tshow('closed write', lambda: t.write('x'))
tshow('closed seek', lambda: t.seek(0))
tshow('closed next', lambda: next(t))
tshow('closed repr', lambda: repr(t))
tshow('closed name', lambda: t.name)
tshow('closed reconfigure', lambda: t.reconfigure(errors='strict'))
t = W(b'abc')
tshow('pending write', lambda: t.write('x'))
b = keep[-2]
tshow('detach', lambda: t.detach() is b)
tshow('detached getvalue', b.getvalue)
for name in ['read', 'readline', 'flush', 'close', 'detach', 'fileno', 'tell', 'truncate',
             'readable', 'writable', 'seekable', 'isatty']:
    tshow('detached ' + name, getattr(t, name))
tshow('detached write', lambda: t.write('x'))
tshow('detached seek', lambda: t.seek(0))
tshow('detached next', lambda: next(t))
tshow('detached repr', lambda: repr(t))
for name in ['encoding', 'buffer', 'errors', 'newlines', 'closed', 'name', 'line_buffering',
             '_CHUNK_SIZE']:
    tshow('detached ' + name, lambda: getattr(t, name))
tshow('detach arg', lambda: W().detach(1))
class FailIO(LogIO):
    fail_flush = None
    fail_close = None
    def flush(self):
        LogIO.flush(self)
        if self.fail_flush:
            raise self.fail_flush
    def close(self):
        if self.fail_close:
            log.append('close')
            raise self.fail_close
        return LogIO.close(self)
f = K(FailIO())
t = K(T(f, 'test-utf8'))
f.fail_flush = OSError('flush failed')
tshow('flush fails', t.flush)
tshow('close flush fails', t.close)
tshow('closed', lambda: t.closed)
f2 = K(FailIO())
t2 = K(T(f2, 'test-utf8'))
f2.fail_close = KeyError('close failed')
tshow('close close fails', t2.close)
f2.fail_flush = OSError('flush failed')
tshow('close both fail', t2.close)
tshow('detach flush fails', t2.detach)
f2.fail_flush = None
f2.fail_close = None
t3 = W()
tshow('finalizing close', lambda: (setattr(t3, '_finalizing', True), t3.close()))
tshow('finalizing', lambda: t3._finalizing)
f3 = K(Fake())
t4 = K(T(f3, 'test-utf8'))
f3.closed = True
tshow('buffer closed', lambda: (t4.closed, t4.close()))
tshow('buffer closed write', lambda: t4.write('x'))
class BadClosed(Fake):
    @property
    def closed(self):
        raise KeyError('closed')
t5 = K(T(K(BadClosed()), 'test-utf8'))
tshow('closed raises', lambda: t5.closed)
tshow('closed raises close', t5.close)
tshow('closed raises write', lambda: t5.write('x'))
f.fail_flush = None
f.fail_close = None
`)
}

// TestTextIOWrapperBuffer compares what TextIOWrapper passes on to its
// buffer: fileno(), isatty(), truncate(), the name and the predicates,
// and the repr with the buffer's name and mode.
func TestTextIOWrapperBuffer(t *testing.T) {
	textioCheckProgram(t, `
f = K(Fake(name='nm', fileno=lambda: 7, isatty=lambda: 'yes', mode='rb'))
t = K(T(f, 'test-utf8'))
tshow('name', lambda: t.name)
tshow('fileno', t.fileno)
tshow('isatty', t.isatty)
tshow('seekable', t.seekable)
tshow('readable', t.readable)
tshow('writable', t.writable)
tshow('repr', lambda: repr(t))
t.mode = 'r'
tshow('repr own mode', lambda: repr(t))
f.name = 3
tshow('repr int name', lambda: repr(t))
del f.name
tshow('repr no name', lambda: repr(t))
tshow('no name', lambda: t.name)
t2 = W(b'abcdef')
tshow('truncate', t2.truncate)
tshow('truncate 2', lambda: t2.truncate(2))
tshow('truncate after write', lambda: (t2.write('xyz'), t2.truncate(1), t2.buffer.getvalue()))
tshow('truncate str', lambda: t2.truncate('x'))
tshow('fileno BytesIO', t2.fileno)
tshow('isatty BytesIO', t2.isatty)
class ReprIO(LogIO):
    @property
    def name(self):
        return repr(self.wrapper)
r = K(ReprIO())
rt = K(T(r, 'test-utf8'))
r.wrapper = rt
tshow('reentrant repr', lambda: repr(rt))
class VErrIO(LogIO):
    @property
    def name(self):
        raise ValueError('no name')
tshow('name ValueError', lambda: repr(K(T(K(VErrIO()), 'test-utf8'))))
class KErrIO(LogIO):
    @property
    def name(self):
        raise KeyError('no name')
tshow('name KeyError', lambda: repr(K(T(K(KErrIO()), 'test-utf8'))))
class ModeErr(LogIO):
    name = 'n'
    @property
    def mode(self):
        raise KeyError('no mode')
tshow('mode KeyError', lambda: repr(K(T(K(ModeErr()), 'test-utf8'))))
class Sub(T):
    pass
tshow('subclass repr', lambda: repr(K(Sub(K(LogIO()), 'test-latin1'))))
`)
}

// TestTextIOWrapperType compares the type: docstrings, text signatures,
// members and getsets, _CHUNK_SIZE, and pickling.
func TestTextIOWrapperType(t *testing.T) {
	textioCheckProgram(t, `
tshow('doc', lambda: T.__doc__)
tshow('text signature', lambda: T.__text_signature__)
for name in sorted(T.__dict__):
    if name in ('__module__', '__doc__', '__new__'):
        continue
    v = T.__dict__[name]
    tshow(name, lambda: (type(v).__name__, getattr(v, '__doc__', None),
                         getattr(v, '__text_signature__', None)))
tshow('mro', lambda: T.__mro__)
t = W()
tshow('chunk', lambda: t._CHUNK_SIZE)
for v in [0, -1, 'x', 1.5, 2**70, Index(3), True]:
    tshow('chunk ' + repr(v), lambda: (setattr(t, '_CHUNK_SIZE', v), t._CHUNK_SIZE))
tshow('chunk del', lambda: delattr(t, '_CHUNK_SIZE'))
for name in ['encoding', 'buffer', 'line_buffering', 'write_through', 'errors', 'newlines',
             'closed', 'name']:
    tshow('set ' + name, lambda: setattr(t, name, 'x'))
tshow('set _finalizing', lambda: (setattr(t, '_finalizing', True), t._finalizing))
tshow('set _finalizing int', lambda: setattr(t, '_finalizing', 1))
tshow('del _finalizing', lambda: delattr(t, '_finalizing'))
tshow('getstate', t.__getstate__)
tshow('dict', lambda: (setattr(t, 'x', 1), t.__dict__)[1])
tshow('iter', lambda: iter(t) is t)
tshow('enter', lambda: t.__enter__() is t)
`)
}

// TestTextInitInsideRead runs __init__ of a TextIOWrapper with a stream that
// cannot be read inside the read of its buffer.
func TestTextInitInsideRead(t *testing.T) {
	stdout, stderr, code := runOrochi(`
import io
class Raw(io.BytesIO):
    todo = None
    def _run(self):
        f, self.todo = self.todo, None
        if f:
            f()
    def read(self, *a):
        self._run()
        return super().read(*a)
    def read1(self, *a):
        self._run()
        return super().read1(*a)
class WriteOnly(io.BytesIO):
    def readable(self):
        return False
for name, args in ('read', ()), ('read', (3,)), ('readline', ()), ('__next__', ()):
    raw = Raw(b'abc\ndef')
    f = io.TextIOWrapper(raw, 'utf-8')
    raw.todo = lambda: f.__init__(WriteOnly(), 'utf-8')
    try:
        r = getattr(f, name)(*args)
    except Exception as e:
        r = type(e).__name__, str(e)
    print(name, r)
`)
	want := `read ('UnsupportedOperation', 'not readable')
read ('UnsupportedOperation', 'not readable')
readline ('UnsupportedOperation', 'not readable')
__next__ ('UnsupportedOperation', 'not readable')
`
	if stdout != want || code != 0 {
		t.Errorf("exit %d\ngot:\n%s\nwant:\n%s\nstderr:\n%s", code, stdout, want, stderr)
	}
}
