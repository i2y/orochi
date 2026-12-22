//go:build darwin || linux

package vm

import "testing"

// TestFallbackTracebackSource checks the source lines of the tracebacks that
// the interpreter writes when the traceback module cannot, which it reads
// with the module io: in the encoding of the file, through an io.open that
// the program has replaced, and none when io.open is lost. It checks the
// lines of the warnings that _warnings writes in the same way.
func TestFallbackTracebackSource(t *testing.T) {
	checkSameAsCPython(t, `
import io, os, sys, tempfile, traceback, warnings, _warnings
real_open = io.open
traceback._print_exception_bltin = None

def show(tag, exc):
    old, sys.stderr = sys.stderr, io.StringIO()
    try:
        sys.__excepthook__(type(exc), exc, exc.__traceback__)
        text = sys.stderr.getvalue()
    finally:
        sys.stderr = old
    print(tag, ascii(text.replace(dirname, 'DIR')))

def run(filename, code):
    try:
        exec(compile(code, filename, 'exec'), {})
    except ZeroDivisionError as e:
        e.__traceback__ = e.__traceback__.tb_next
        return e

with tempfile.TemporaryDirectory() as dirname:
    def write(name, data):
        path = os.path.join(dirname, name)
        with real_open(path, 'wb') as f:
            f.write(data)
        return path

    for name, data, code in [
            ('utf8.py', 'if 1:\n    1/0 # \xe9\u3042\n'.encode(), '\n1/0'),
            ('bom.py', b'\xef\xbb\xbf1/0 # \xc3\xa9\n', '1/0'),
            ('latin.py', b'# coding: latin-1\n1/0 # \xe9\n', '\n1/0'),
            ('cp1252.py', b'# coding: cp1252\n1/0 # \x80\n', '\n1/0'),
            ('euc.py', b'# coding: euc_jp\n1/0 # \xa4\xa2\n', '\n1/0'),
            ('utf7.py', b'# coding: utf-7\n1/0 # +MEI-\n', '\n1/0'),
            ('unknown.py', b'# coding: nothing\n1/0\n', '\n1/0'),
            ('bad.py', b'1/0\n# \xff\n', '1/0'),
            ('badline.py', b'\n1/0 # \xff\n', '\n1/0'),
            ('cr.py', b'pass\r1/0 # cr\rpass\r\n', '\n1/0'),
            ('short.py', b'pass\n', '\n\n1/0'),
            ('empty.py', b'', '1/0'),
            ('noeol.py', b'\x0c\t 1/0', '1/0')]:
        path = write(name, data)
        show(name, run(path, code))
        sys.path.insert(0, dirname)
        show(name + ' in sys.path', run('/nowhere/' + name, code))
        sys.path.remove(dirname)
    show('directory', run(dirname, '1/0'))
    show('missing', run(os.path.join(dirname, 'missing.py'), '1/0'))
    show('angle', run('<x>', '1/0'))
    path = write('plain.py', b'1/0 # plain\n')
    other = write('other.py', b'1/0 # other\n')

    def warn(tag):
        old, sys.stderr = sys.stderr, io.StringIO()
        saved = sys.modules.pop('warnings')
        sys.modules['warnings'] = None
        try:
            _warnings.warn_explicit(tag, UserWarning, path, 1)
            text = sys.stderr.getvalue()
        finally:
            sys.modules['warnings'] = saved
            sys.stderr = old
        print(ascii(text.replace(dirname, 'DIR')))

    exc = run(path, '1/0')
    show('plain', exc)
    warn('w1')
    calls = []
    def fake(name, mode):
        calls.append((name.replace(dirname, 'DIR'), mode))
        return real_open(other, mode)
    io.open = fake
    show('replaced', exc)
    warn('w2')
    print(calls)
    io.open = lambda name, mode: io.BytesIO(b'1/0 # memory\n')
    show('no descriptor', exc)
    def refuse(name, mode):
        raise OSError('refused')
    io.open = refuse
    show('refused', exc)
    io.open = lambda name, mode: None
    show('None', exc)
    del io.open
    show('lost', exc)
    warn('w3')
    io.open = real_open
    wrapper = io.TextIOWrapper
    del io.TextIOWrapper
    show('no TextIOWrapper', exc)
    io.TextIOWrapper = wrapper
    show('again', exc)
`)
}
