//go:build darwin || linux

package vm

// Differential tests of stringio.go and of the IncrementalNewlineDecoder
// of textio.go: each program runs with orochi and with CPython 3.15
// (ioCheckProgram), which must print the same. stringioPrelude adds
// ashow(label, f), show() with ascii() in place of repr(), for text that
// is not ASCII.
//
// CPython finalizes an unreachable StringIO (closes it) and orochi does
// not, which the programs never observe: closing a StringIO only frees
// its buffer.
//
// Left out: a write far past the end (s.seek(2**40); s.write('x')), which
// orochi fails with MemoryError past its allocation bound
// (allocTooLarge) where CPython allocates terabytes lazily; pickling
// (pickle is not importable without the import system), which the tests
// do through __getstate__ and __setstate__.

import "testing"

// stringioPrelude follows ioPrelude in the programs of this file.
const stringioPrelude = `
import sys

def ashow(label, f):
    try:
        r = mask(ascii(f()))
    except Exception as e:
        r = type(e).__name__ + ': ' + mask(ascii(str(e)))
    print(label, '->', r)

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

S = _io.StringIO
D = _io.IncrementalNewlineDecoder
`

// checkStringIOProgram runs stringioPrelude followed by src as
// ioCheckProgram does.
func checkStringIOProgram(t *testing.T, src string) {
	t.Helper()
	ioCheckProgram(t, stringioPrelude+src)
}

// TestStringIOBasics compares writes, reads, positions and the methods
// StringIO inherits from _TextIOBase and _IOBase.
func TestStringIOBasics(t *testing.T) {
	checkStringIOProgram(t, `
s = S()
show('new getvalue', s.getvalue)
show('write', lambda: s.write('hello\nworld'))
show('tell', s.tell)
show('getvalue', s.getvalue)
show('read at end', s.read)
show('seek 0', lambda: s.seek(0))
show('read 3', lambda: s.read(3))
show('read None', lambda: s.read(None))
show('seek 2', lambda: s.seek(2))
show('readline', s.readline)
show('readline', s.readline)
show('readline at end', s.readline)
show('seek 0', lambda: s.seek(0))
show('read -1', lambda: s.read(-1))
show('read index', lambda: (s.seek(0), s.read(Index(4)))[1])
show('readline 0', lambda: (s.seek(0), s.readline(0))[1])
show('readline 3', lambda: s.readline(3))
show('readline 100', lambda: s.readline(100))
show('readline -5', lambda: s.readline(-5))
show('readline None', lambda: s.readline(None))
show('readable', s.readable)
show('writable', s.writable)
show('seekable', s.seekable)
show('line_buffering', lambda: s.line_buffering)
show('newlines', lambda: s.newlines)
show('closed', lambda: s.closed)
show('isatty', s.isatty)
show('fileno', s.fileno)
show('flush', s.flush)
show('encoding', lambda: s.encoding)
show('errors', lambda: s.errors)
show('detach', s.detach)
show('readlines', lambda: (s.seek(0), s.readlines())[1])
show('writelines', lambda: s.writelines(['a', 'b\n']))
show('getvalue', s.getvalue)
show('write empty', lambda: s.write(''))
show('write str subclass', lambda: s.write(MyStr('sub')))
show('getvalue', s.getvalue)
show('repr', lambda: repr(s)[:23])
show('attribute', lambda: (setattr(s, 'x', 1), s.x, s.__dict__)[1:])
`)
}

// TestStringIOText compares text of every kind (ASCII, Latin-1, the BMP,
// beyond it) and NUL characters, which the line search must not take for
// its end.
func TestStringIOText(t *testing.T) {
	checkStringIOProgram(t, `
for text in ['abc', 'caf\xe9\nna\xefve\n', '\u20ac1\n\u20ac2\r\n\u20ac3', '\U0001f600\n\U0001f601\r\nx',
             'a\x00b\nc\x00', '\x00\n\x00', 'mixed \xe9\u20ac\U0001f600\n\n']:
    for nl in [None, '', '\n', '\r', '\r\n']:
        s = S(text, nl)
        ashow(ascii(text) + ' ' + ascii(nl) + ' getvalue', s.getvalue)
        ashow('  lines', lambda: list(s))
        ashow('  newlines', lambda: s.newlines)
        s.seek(0)
        ashow('  readline 2', lambda: s.readline(2))
        ashow('  read 3', lambda: s.read(3))
        ashow('  tell', s.tell)
        s.seek(1)
        ashow('  write', lambda: s.write('\U0001f600\r\n\xe9'))
        ashow('  getvalue', s.getvalue)
s = S()
s.write('a')
s.write('\u20ac')
s.write('\U0001f600')
s.write('b')
ashow('accumulated kinds', s.getvalue)
s.seek(1)
ashow('read', s.read)
`)
}

// TestStringIOInit compares the constructor's arguments, newline
// values (C reads newline up to its first NUL), initialization again and
// an object that __init__ never initialized.
func TestStringIOInit(t *testing.T) {
	checkStringIOProgram(t, `
for args, kw in [((), {}), (('abc',), {}), ((None,), {}), (('a\r\nb',), {'newline': None}),
                 (('a\r\nb',), {'newline': ''}), (('a\nb',), {'newline': '\r'}),
                 (('a\nb',), {'newline': '\r\n'}), ((), {'initial_value': 'kw'}),
                 ((), {'newline': None}), (('x',), {'newline': '\n'}),
                 (('a\nb\rc',), {'newline': '\n\x00x'}), (('a\nb\rc',), {'newline': '\x00'}),
                 (('a\r\nb',), {'newline': '\r\x00\n'}),
                 ((MyStr('sub\n'),), {}), (('',), {'newline': '\r'})]:
    def f():
        s = S(*args, **kw)
        return s.getvalue(), s.newlines, s.tell(), list((s.seek(0), s)[1])
    show(repr(args) + ' ' + repr(kw), f)
show('int value', lambda: S(1))
show('bytes value', lambda: S(b'x'))
show('int newline', lambda: S('a', 1))
show('bad newline', lambda: S('a', 'x'))
show('bad newline \\n\\n', lambda: S('a', '\n\n'))
show('bad newline \\r\\r', lambda: S('a', '\r\r'))
show('newline checked first', lambda: S(1, 'x'))
show('surrogate newline', lambda: S('a', '\ud800'))
show('too many', lambda: S('a', '\n', 3))
show('bad kw', lambda: S(foo=1))
show('both ways', lambda: S('a', initial_value='b'))
s = S('abc')
show('init again', lambda: (s.__init__('xy'), s.getvalue(), s.tell())[1:])
show('init empty', lambda: (s.__init__(), s.getvalue())[1])
show('init after write', lambda: (s.write('zz'), s.__init__('q', None), s.getvalue(), s.newlines)[2:])
show('failed init keeps', lambda: (s.__init__(1), s.getvalue()))
show('getvalue', s.getvalue)
show('failed newline keeps', lambda: s.__init__('a', 'x'))
show('getvalue', s.getvalue)
u = S.__new__(S)
for name in ['getvalue', 'tell', 'read', 'readline', 'truncate', 'readable', 'writable',
             'seekable', '__getstate__']:
    show('uninitialized ' + name, getattr(u, name))
show('uninitialized seek', lambda: u.seek(0))
show('uninitialized write', lambda: u.write('x'))
show('uninitialized write int', lambda: u.write(1))
show('uninitialized closed', lambda: u.closed)
show('uninitialized newlines', lambda: u.newlines)
show('uninitialized line_buffering', lambda: u.line_buffering)
show('uninitialized next', lambda: next(u))
show('uninitialized close', u.close)
show('uninitialized read after close', u.read)
show('uninitialized setstate', lambda: (u.__setstate__(('st', None, 1, None)), u.read())[1])
`)
}

// TestStringIONewlines compares the translation of newlines when writing
// and the line endings of reading for each newline value.
func TestStringIONewlines(t *testing.T) {
	checkStringIOProgram(t, `
for nl in [None, '', '\n', '\r', '\r\n']:
    s = S(newline=nl)
    show(repr(nl) + ' write', lambda: s.write('a\nb\r\nc\rd\n'))
    show('  getvalue', s.getvalue)
    show('  newlines', lambda: s.newlines)
    s.seek(0)
    show('  lines', lambda: list(s))
    s.seek(0)
    show('  readline 1', lambda: s.readline(1))
    show('  readline 2', lambda: s.readline(2))
    show('  readline', s.readline)
    show('  write cr', lambda: s.write('x\r'))
    show('  write lf', lambda: s.write('\ny'))
    show('  getvalue', s.getvalue)
    show('  newlines', lambda: s.newlines)
    s2 = S('p\r\nq\rr\ns', nl)
    show('  initial', s2.getvalue)
    show('  initial lines', lambda: list(s2))
    show('  initial newlines', lambda: s2.newlines)
s = S(newline=None)
for chunk in ['a', '\r', '\n', 'b\r', '\r\n', '']:
    s.write(chunk)
    show('chunk ' + repr(chunk), lambda: (s.getvalue(), s.newlines))
s = S('one\r\ntwo\r\nthree', newline='\r\n')
show('crlf readline limit at cr', lambda: s.readline(4))
show('crlf readline rest', s.readline)
show('crlf readline', s.readline)
show('crlf readline', s.readline)
s = S('ab\rcd\r', newline='\r')
show('cr lines', lambda: list(s))
`)
}

// TestStringIOStates compares the two states of the buffer: accumulating
// writes at the end, and realized after a seek, with overseeks padded
// with NULs, truncation and the fast path of read() from the start.
func TestStringIOStates(t *testing.T) {
	checkStringIOProgram(t, `
s = S()
s.write('abc')
s.write('def')
show('tell', s.tell)
show('getvalue', s.getvalue)
s.write('g')
show('read at end', s.read)
s.seek(0)
show('read all', s.read)
show('tell', s.tell)
s.seek(1)
show('read 2', lambda: s.read(2))
show('write in the middle', lambda: s.write('XY'))
show('getvalue', s.getvalue)
s.seek(10)
show('write past the end', lambda: s.write('Z'))
show('getvalue', s.getvalue)
s.seek(20)
show('read past the end', s.read)
show('readline past the end', s.readline)
show('next past the end', lambda: next(s))
show('tell', s.tell)
show('truncate 5', lambda: s.truncate(5))
show('getvalue', s.getvalue)
show('tell', s.tell)
show('truncate None', lambda: s.truncate(None))
show('truncate', s.truncate)
show('getvalue', s.getvalue)
show('truncate index', lambda: s.truncate(Index(2)))
show('getvalue', s.getvalue)
show('truncate -1', lambda: s.truncate(-1))
show('truncate str', lambda: s.truncate('x'))
show('truncate float', lambda: s.truncate(1.5))
show('truncate big', lambda: s.truncate(2**64))
show('truncate 2 args', lambda: s.truncate(1, 2))
show('truncate 0', lambda: s.truncate(0))
show('getvalue', s.getvalue)
show('write after truncate', lambda: s.write('w'))
show('getvalue', s.getvalue)
a = S()
a.write('abc')
a.seek(1)
show('accumulating write in the middle', lambda: (a.write('X'), a.getvalue(), a.tell())[1:])
b = S()
b.write('abcdef')
show('accumulating truncate', lambda: (b.truncate(3), b.getvalue(), b.tell())[1:])
c = S()
c.write('ab')
c.seek(5)
show('accumulating overseek', lambda: (c.write('c'), c.getvalue(), c.tell())[1:])
d = S()
d.write('xyz')
d.seek(0)
show('accumulating read 1', lambda: (d.read(1), d.getvalue())[0:])
e = S()
e.write('line1\nline2\n')
e.seek(0)
show('accumulating readline', lambda: (e.readline(), e.getvalue()))
f = S()
f.write('q')
show('accumulating seek end', lambda: (f.seek(0, 2), f.write('r'), f.getvalue())[1:])
g = S()
show('empty read', g.read)
show('empty readline', g.readline)
show('empty lines', lambda: list(g))
show('empty truncate', lambda: g.truncate(0))
show('empty seek end', lambda: g.seek(0, 2))
h = S('initial')
show('realized write at end', lambda: (h.seek(0, 2), h.write('+'), h.getvalue())[1:])
show('position too large', lambda: (h.seek(sys.maxsize), h.write('ab'))[1])
show('getvalue', h.getvalue)
show('buffer too large', lambda: (h.seek(2**62), h.write('a'))[1])
show('getvalue', h.getvalue)
show('tell', h.tell)
`)
}

// TestStringIOArguments compares the errors of the methods' arguments.
func TestStringIOArguments(t *testing.T) {
	checkStringIOProgram(t, `
s = S('abc')
show('seek -1', lambda: s.seek(-1))
show('seek 1, 1', lambda: s.seek(1, 1))
show('seek 1, 2', lambda: s.seek(1, 2))
show('seek 0, 1', lambda: s.seek(0, 1))
show('seek 0, 2', lambda: s.seek(0, 2))
show('seek 0, 3', lambda: s.seek(0, 3))
show('seek -1, 1', lambda: s.seek(-1, 1))
show('seek -1, 3', lambda: s.seek(-1, 3))
show('seek 0, -1', lambda: s.seek(0, -1))
show('seek big', lambda: s.seek(2**63))
show('seek float', lambda: s.seek(1.5))
show('seek str', lambda: s.seek('1'))
show('seek None', lambda: s.seek(None))
show('seek no args', lambda: s.seek())
show('seek 3 args', lambda: s.seek(1, 2, 3))
show('seek whence big', lambda: s.seek(0, 2**40))
show('seek whence float', lambda: s.seek(0, 1.0))
show('seek index', lambda: s.seek(Index(2)))
show('seek kw', lambda: s.seek(pos=0))
show('read float', lambda: s.read(1.5))
show('read big', lambda: s.read(2**70))
show('read 2 args', lambda: s.read(1, 2))
show('read kw', lambda: s.read(size=1))
show('readline float', lambda: s.readline(1.5))
show('readline 2 args', lambda: s.readline(1, 2))
show('write int', lambda: s.write(1))
show('write bytes', lambda: s.write(b'x'))
show('write no args', lambda: s.write())
show('write 2 args', lambda: s.write('a', 'b'))
show('getvalue arg', lambda: s.getvalue(1))
show('close arg', lambda: s.close(1))
show('setstate no args', lambda: s.__setstate__())
`)
}

// TestStringIOClosed compares a closed StringIO, which __init__ opens
// again.
func TestStringIOClosed(t *testing.T) {
	checkStringIOProgram(t, `
s = S('abc')
s.close()
for name in ['getvalue', 'read', 'readline', 'tell', 'truncate', 'readable', 'writable',
             'seekable', '__getstate__', 'isatty', 'flush', 'readlines', 'fileno']:
    show(name, getattr(s, name))
show('seek', lambda: s.seek(0))
show('write', lambda: s.write('x'))
show('write int', lambda: s.write(1))
show('closed', lambda: s.closed)
show('newlines', lambda: s.newlines)
show('line_buffering', lambda: s.line_buffering)
show('next', lambda: next(s))
show('iter', lambda: iter(s))
show('close again', s.close)
show('setstate', lambda: s.__setstate__(('a', None, 0, None)))
show('init again', lambda: s.__init__('re\nopened'))
show('getvalue', s.getvalue)
show('closed', lambda: s.closed)
show('lines', lambda: list(s))
with S('ctx') as w:
    show('with', w.read)
show('after with', lambda: w.closed)
`)
}

// TestStringIOIteration compares iteration, and the iteration of
// subclasses, which goes through their readline().
func TestStringIOIteration(t *testing.T) {
	checkStringIOProgram(t, `
s = S('a\nb\nc')
show('next', lambda: next(s))
show('list', lambda: list(s))
show('next at end', lambda: next(s))
show('iter is self', lambda: iter(s) is s)
class T(S):
    def readline(self, *a):
        return 42
show('readline int', lambda: next(T('x\ny')))
class U(S):
    def readline(self, *a):
        return MyStr('')
show('readline empty subclass', lambda: next(U('x')))
class V(S):
    def readline(self, *a):
        r = S.readline(self, *a)
        return r.upper()
show('readline subclass', lambda: list(V('p\nq')))
class W(S):
    def readline(self, *a):
        raise KeyError('w')
show('readline raises', lambda: next(W('x')))
show('subclass repr', lambda: type(V()).__mro__[1:])
`)
}

// TestStringIOState compares __getstate__ and __setstate__, which pickle
// uses.
func TestStringIOState(t *testing.T) {
	checkStringIOProgram(t, `
s = S('ab\ncd', newline='\r\n')
s.seek(2)
show('getstate', s.__getstate__)
s.x = 1
show('getstate with dict', s.__getstate__)
show('dict is copied', lambda: s.__getstate__()[3] is s.__dict__)
t = S.__new__(S)
show('setstate', lambda: t.__setstate__(s.__getstate__()))
show('getvalue', t.getvalue)
show('tell', t.tell)
show('dict', lambda: t.__dict__)
show('newlines', lambda: t.newlines)
show('read', t.read)
show('not tuple', lambda: t.__setstate__([1, 2, 3, 4]))
show('short', lambda: t.__setstate__(('a', None, 0)))
show('bad value', lambda: t.__setstate__((1, None, 0, None)))
show('bad newline', lambda: t.__setstate__(('a', 'x', 0, None)))
show('bad position type', lambda: t.__setstate__(('a', None, 1.0, None)))
show('index position', lambda: t.__setstate__(('a', None, Index(1), None)))
show('bool position', lambda: (t.__setstate__(('abc', None, True, None)), t.tell())[1])
show('negative position', lambda: t.__setstate__(('a', None, -1, None)))
show('big position', lambda: t.__setstate__(('a', None, 2**63, None)))
show('bad dict', lambda: t.__setstate__(('a', None, 0, [])))
show('dict update', lambda: (t.__setstate__(('a', None, 0, {'y': 2})), t.__dict__)[1])
show('longer tuple', lambda: (t.__setstate__(('abc\n', '\r', 2, None, 'extra')), t.getvalue(), t.tell(), t.read())[1:])
show('None value', lambda: (t.__setstate__((None, None, 0, None)), t.getvalue())[1])
u = S('x\ny', newline='\r\n')
state = u.__getstate__()
show('state', lambda: state)
w = S.__new__(S)
show('untranslated', lambda: (w.__setstate__(state), w.getvalue(), list((w.seek(0), w)[1]))[1:])
v = S.__new__(S)
d = {'k': 'v'}
v.__setstate__(('q', None, 0, d))
show('dict is the given one', lambda: v.__dict__ is d)
class Sub(S):
    pass
show('subclass message', lambda: Sub().__setstate__(1))
show('universal state', lambda: S('a\r\nb', None).__getstate__())
show('setstate universal', lambda: (w.__setstate__(('a\r\nb', None, 0, None)), w.getvalue(), w.newlines)[1:])
show('overseek state', lambda: (w.__setstate__(('ab', None, 5, None)), w.read(), w.write('c'), w.getvalue())[1:])
`)
}

// TestStringIOType compares the type: its docstrings, text signatures
// and getters.
func TestStringIOType(t *testing.T) {
	checkStringIOProgram(t, `
show('doc', lambda: S.__doc__)
for name in ['getvalue', 'tell', 'read', 'readline', 'truncate', 'seek', 'write', 'close',
             'readable', 'writable', 'seekable', '__getstate__', '__setstate__']:
    m = getattr(S, name)
    show(name, lambda: (m.__doc__, m.__text_signature__))
for name in ['closed', 'newlines', 'line_buffering']:
    show(name, lambda: (type(S.__dict__[name]).__name__, S.__dict__[name].__doc__))
show('names', lambda: sorted(S.__dict__))
show('mro', lambda: S.__mro__)
show('sizes', lambda: (S.__basicsize__, S.__dictoffset__, S.__weakrefoffset__))
show('init text signature', lambda: S.__init__.__text_signature__)
`)
}

// TestIncrementalNewlineDecoder compares decode() without a decoder:
// newlines split across calls, the newlines seen, and translation;
// setstate() is TestIncrementalNewlineDecoderState's.
func TestIncrementalNewlineDecoder(t *testing.T) {
	checkStringIOProgram(t, `
for translate in [True, False]:
    d = D(None, translate)
    for chunk in ['abc', 'a\r', '\nb', '\r', '', 'c\r\n', '\rd', '\r\r\n\n', '\x00\r']:
        show(repr(translate) + ' ' + repr(chunk), lambda: (d.decode(chunk), d.newlines, d.getstate()))
    show('  final', lambda: (d.decode('', final=True), d.getstate()))
    show('  reset', lambda: (d.reset(), d.newlines, d.getstate()))
    show('  pending final', lambda: (d.decode('y\r'), d.decode('', True)))
for text in ['\r', '\n', '\r\n', '\r\n\r', '\r\n\n', '\n\r\n', '\r\n\r\n\n\r', 'none',
             'caf\xe9\r\n', '\u20ac\r\u20ac\n', '\U0001f600\r\n\U0001f600\r', '\u0d0a\n', '\u0d0a',
             '\u0a0d\n', '\U00010d0d\n', 'a\tb\x0bc\n\x00']:
    for translate in [True, False]:
        d = D(None, translate)
        ashow(ascii(text) + ' ' + repr(translate), lambda: (d.decode(text), d.newlines))
        d = D(None, translate)
        ashow('  final', lambda: (d.decode(text, True), d.newlines))
d = D(None, False)
d.decode('\r\n\r\n')
show('all seen', lambda: (d.decode('\n\r\n\rx'), d.newlines))
d = D(None, True)
show('str subclass', lambda: type(d.decode(MyStr('ab'))).__name__)
show('str subclass with cr', lambda: type(d.decode(MyStr('ab\r'))).__name__)
show('str subclass after cr', lambda: type(d.decode(MyStr('cd'))).__name__)
show('bytes input', lambda: d.decode(b'x'))
show('int input', lambda: d.decode(1))
show('decode kw', lambda: d.decode(input='x', final=True))
show('decode missing', lambda: d.decode())
show('decode too many', lambda: d.decode('a', True, 3))
show('decode bad bool', lambda: d.decode('x', BadBool()))
show('decode bad kw', lambda: d.decode('x', fnal=True))
`)
}

// stringioDecoderPrelude defines Dec, a decoder that logs the calls the
// IncrementalNewlineDecoder over it makes (its decode() is Latin-1's,
// written without bytes.decode, which orochi's bytes may lack), and
// Bad, whose methods fail.
const stringioDecoderPrelude = `
class Dec:
    def __init__(self):
        self.log = []
        self.state = (b'', 0)
    def decode(self, input, final=False):
        self.log.append(('decode', input, final))
        return ''.join(map(chr, input))
    def getstate(self):
        self.log.append('getstate')
        return self.state
    def setstate(self, st):
        self.log.append(('setstate', st))
        return 'setstate result'
    def reset(self):
        self.log.append('reset')
        return 'reset result'
class Bad:
    def decode(self, input, final=False):
        return b'bytes'
    def getstate(self):
        raise KeyError('state')
    def setstate(self, st):
        raise KeyError('setstate')
    def reset(self):
        raise KeyError('reset')
`

// TestIncrementalNewlineDecoderWrapped compares the decoder over another
// decoder: the calls it makes, the errors of bad decoders, of an object
// that __init__ did not initialize and of the constructor's arguments,
// and the type. getstate() and setstate() of a working decoder are
// TestIncrementalNewlineDecoderState's.
func TestIncrementalNewlineDecoderWrapped(t *testing.T) {
	checkStringIOProgram(t, stringioDecoderPrelude+`
dec = Dec()
d = D(dec, translate=True)
show('decode', lambda: d.decode(b'x\r'))
show('decode', lambda: d.decode(b'\n', True))
show('decode', lambda: d.decode(b'a\r\nb\rc'))
show('reset', d.reset)
show('newlines', lambda: d.newlines)
show('log', lambda: dec.log)
b = D(Bad(), False)
show('bad decode', lambda: b.decode(b'x'))
show('bad getstate', b.getstate)
show('bad getstate not tuple', lambda: (setattr(dec, 'state', [b'', 0]), d.getstate())[1])
show('bad reset', b.reset)
show('no decode', lambda: D(object(), True).decode(b'x'))
show('setstate not tuple', lambda: d.setstate([b'', 0]))
show('setstate int', lambda: d.setstate(5))
u = D.__new__(D)
show('uninitialized decode', lambda: u.decode('x'))
show('uninitialized getstate', u.getstate)
show('uninitialized setstate', lambda: u.setstate((b'', 0)))
show('uninitialized reset', u.reset)
show('uninitialized newlines', lambda: u.newlines)
show('no args', lambda: D())
show('one arg', lambda: D(None))
show('kw', lambda: D(decoder=None, translate=1, errors='x').decode('a\r\n'))
show('too many', lambda: D(None, True, 'strict', 4))
show('bad bool', lambda: D(None, BadBool()))
show('init again', lambda: (d.__init__(None, False), d.decode('a\r\n'), d.newlines)[1:])
show('doc', lambda: D.__doc__)
for name in ['decode', 'getstate', 'setstate', 'reset']:
    m = getattr(D, name)
    show(name, lambda: (m.__doc__, m.__text_signature__))
show('newlines doc', lambda: D.__dict__['newlines'].__doc__)
show('mro', lambda: D.__mro__)
show('sizes', lambda: (D.__basicsize__, D.__dictoffset__, D.__weakrefoffset__))
`)
}

// TestIncrementalNewlineDecoderState compares getstate() and setstate(),
// which pack the pending CR into the flags of the state (parsed with the
// 'K' format unit of PyArg_ParseTuple, which masks the flags to 64 bits).
func TestIncrementalNewlineDecoderState(t *testing.T) {
	checkStringIOProgram(t, stringioDecoderPrelude+`
for translate in [True, False]:
    d = D(None, translate)
    show(repr(translate) + ' setstate', lambda: (d.setstate((b'', 1)), d.decode('x'), d.getstate()))
    show('  setstate cr', lambda: (d.setstate((b'', 3)), d.getstate(), d.decode('\n'), d.newlines))
    show('  setstate ignored buffer', lambda: (d.setstate((b'ignored', 0)), d.getstate()))
dec = Dec()
d = D(dec, translate=True)
show('decode', lambda: d.decode(b'x\r'))
show('getstate', d.getstate)
dec.state = (b'ab', 3)
show('getstate', d.getstate)
show('setstate', lambda: d.setstate((b'q', 5)))
show('decode', lambda: d.decode(b'\n', True))
show('reset', d.reset)
show('log', lambda: dec.log)
for st in [[b'', 0], (b'',), (b'', 'x'), (b'', 1.0), (b'', -1), (b'', 2**64 + 5), ('s', 1),
           (b'', Index(4)), (b'', True), (b'', 0, 0)]:
    dec.state = st
    show('getstate ' + mask(repr(st)), d.getstate)
for st in [[b'', 0], (b'',), (b'', 'x'), (b'', 1.0), (b'', -1), (b'', 2**64 + 5), ('s', 1),
           (b'', Index(4)), (b'', 0, 0), 5]:
    show('setstate ' + mask(repr(st)), lambda: (d.setstate(st), dec.log[-1]))
show('newlines', lambda: d.newlines)
b = D(Bad(), False)
show('bad setstate', lambda: b.setstate((b'', 0)))
`)
}

// TestStringIOMixed runs random sequences of the methods on a StringIO, so that
// each is called in each state of the contents (the writer, a str, the buffer),
// with texts of each kind and each newline.
func TestStringIOMixed(t *testing.T) {
	checkStringIOProgram(t, `
seed = 12345
def rnd(n):
    global seed
    seed = (seed * 1103515245 + 12345) % 2147483648
    return (seed >> 8) % n
texts = ['', 'a', '\n', 'hello\n', 'a\r\nb\rc\n', 'x' * 30 + '\n' + 'y' * 40, '\xe9t\xe9\n', '\u3042\n\u3044',
         '\U0001f600\r\n', MyStr('sub\nclass'), '\0\n\r']
newlines = ['\n', None, '', '\r', '\r\n']
def step(s):
    k = rnd(12)
    if k < 3: return 'w', s.write(texts[rnd(len(texts))])
    if k == 3: return 'r', s.read(rnd(8))
    if k == 4: return 'ra', s.read()
    if k == 5: return 'rl', s.readline()
    if k == 6: return 'rl', s.readline(rnd(6))
    if k == 7: return 'n', next(s, None)
    if k == 8: return 'g', s.getvalue()
    if k == 9: return 's', s.seek(rnd(60))
    if k == 10: return 's0', s.seek(0, rnd(3))
    if rnd(3): return 'l', list(s)
    return 't', s.truncate(rnd(50))
for i in range(600):
    nl = newlines[i % 5]
    out = []
    try:
        s = S(texts[rnd(len(texts))], nl) if rnd(3) else S(newline=nl)
        for _ in range(14):
            r = step(s)
            out.append(r)
            assert all(type(x) in (str, int, type(None), list) for x in r)
            if rnd(6) == 0:
                z = S(); z.__setstate__(s.__getstate__()); s = z
        out += [s.tell(), s.getvalue(), s.newlines]
    except Exception as e:
        out.append(repr(e))
    print(i, ascii(out))
v = MyStr('text of a subclass, more than a few characters')
s = S(v); print(type(s.getvalue()), s.getvalue() is v, type(s.read()), type(S(v).readline()))
v = 'a text of the exact type, more than a few characters'
s = S(v); print(s.getvalue() is v, s.getvalue() is s.getvalue(), s.read() is v, S(v).readline() is v, sys.getsizeof(s) == sys.getsizeof(S()))
s = S(); s.write('abc' * 9); a = s.getvalue(); s.write('d'); print(a, s.getvalue(), a, s.getvalue() == a + 'd')
s = S('one\ntwo\n'); s.close(); ashow('closed', s.read)
`)
}
