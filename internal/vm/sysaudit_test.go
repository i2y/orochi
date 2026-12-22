package vm

import "testing"

// TestSysAuditCompileEvent compares the audit events of compile(), eval()
// and exec() of a source, a syntax tree and a code object.
func TestSysAuditCompileEvent(t *testing.T) {
	checkSameAsCPython(t, `
import ast, sys, symtable
log = []
def hook(event, args):
    if on and event in ('compile', 'exec'):
        log.append((event, [type(a).__name__ if isinstance(a, (type(show.__code__), ast.AST)) else a for a in args]))
def show(name, f):
    global on
    log.clear()
    on = True
    try:
        f()
    except Exception as e:
        on = False
        print(name, type(e).__name__, e)
    on = False
    print(name, log)
on = False
sys.addaudithook(hook)
tree = ast.parse('1', mode='eval')
code = compile('1', 'c', 'eval')
show('eval', lambda: eval('1'))
show('eval bytes', lambda: eval(b' 2'))
show('eval code', lambda: eval(code))
show('exec', lambda: exec('pass'))
show('exec non-ascii', lambda: exec('x = "\u3042"', {}))
show('exec bytearray', lambda: exec(bytearray(b'pass\n')))
show('compile', lambda: compile('1', 'f\u3042', 'eval'))
show('compile bytes name', lambda: compile('1', b'name', 'single'))
show('compile tree', lambda: compile(tree, 'f', 'eval'))
show('compile to tree', lambda: compile('1', 'f', 'eval', ast.PyCF_ONLY_AST))
show('parse', lambda: ast.parse('a = 1'))
show('error', lambda: compile('a b', 'f', 'exec'))
show('null', lambda: compile('a\0b', 'f', 'exec'))
show('bad mode', lambda: compile('a', 'f', 'other'))
show('symtable', lambda: symtable.symtable('a', 'f', 'exec'))

def refuse(event, args):
    if refusing and event == 'compile':
        raise RuntimeError('refused', args)
refusing = False
sys.addaudithook(refuse)
for f in (lambda: eval('1'), lambda: exec('1'), lambda: compile('1', 'f', 'eval'), lambda: ast.parse('1'),
          lambda: symtable.symtable('1', 'f', 'exec'), lambda: eval(code)):
    refusing = True
    try:
        r = f()
        refusing = False
        print(r)
    except RuntimeError as e:
        refusing = False
        print(e)
`)
}

// TestSysAuditHookTracing compares which audit hooks a trace function and a
// profile function see: those with a true __cantrace__.
func TestSysAuditHookTracing(t *testing.T) {
	checkSameAsCPython(t, `
import sys
seen = []
def tracer(frame, event, arg):
    # Not the weakref callbacks of the import system, which run when a
    # collection finds their locks.
    if frame.f_globals is not globals():
        return tracer
    name = frame.f_code.co_name
    if name != 'getter':
        seen.append((event, name))
    return tracer
def profiler(frame, event, arg):
    if frame.f_globals is globals() and not event.startswith('c_'):
        seen.append((event, frame.f_code.co_name))
class Hook:
    __cantrace__ = True
    def __call__(self, event, args):
        inner(event)
def inner(event):
    if event == 'boom':
        raise RuntimeError(event)
def plain(event, args):
    inner(event)
def yes(event, args):
    pass
yes.__cantrace__ = True
def no(event, args):
    pass
no.__cantrace__ = 0
class BadBool:
    def __bool__(self):
        raise ValueError('no truth')
class Bad:
    on = False
    @property
    def __cantrace__(self):
        return BadBool() if self.on else False
    def __call__(self, event, args):
        pass
bad = Bad()
hook = Hook()
def arm(event, args):
    # The trace function raises audit events itself (frame.f_code).
    if event == 'break':
        bad.on = True
for h in (plain, yes, no, hook, arm, bad):
    sys.addaudithook(h)
def run(setter, function, event):
    seen.clear()
    setter(function)
    try:
        sys.audit(event, 1)
    except Exception as e:
        bad.on = False
        setter(None)
        print(type(e).__name__, e)
    setter(None)
    print(event, seen)
for value in (True, False, 1, 0):
    Hook.__cantrace__ = value
    run(sys.settrace, tracer, 'event')
    run(sys.setprofile, profiler, 'event')
Hook.__cantrace__ = True
run(sys.settrace, tracer, 'boom')
run(sys.settrace, tracer, 'break')
# Tracing goes on after a hook that raised.
def f():
    pass
seen.clear()
sys.settrace(tracer)
f()
sys.settrace(None)
print(seen)
`)
}

// TestSysAuditSourceLine compares the audit event of reading the line of the
// source that a SyntaxError shows from the file that the caller names, and
// what a hook that refuses it hides.
func TestSysAuditSourceLine(t *testing.T) {
	checkSameAsCPython(t, `
import os, sys, tempfile
events, refuse = [], False
def hook(event, args):
    if on and event in ('compile', 'open'):
        events.append((event, args))
        if refuse and event == 'open':
            raise PermissionError('refused')
on = False
sys.addaudithook(hook)
with tempfile.TemporaryDirectory() as d:
    d = os.path.realpath(d)
    name = os.path.join(d, 'text')
    with open(name, 'wb') as f:
        f.write(b'first line\nsecond \xc3\xa9\n')
    os.mkdir(os.path.join(d, 'dir'))
    latin = os.path.join(d, 'latin')
    with open(latin, 'wb') as f:
        f.write(b'# coding: latin-1\nsecond \xe9')
    for refuse in False, True:
        for path in name, latin, name + 'x', os.path.join(d, 'dir'), '/dev/null', 'a\0b', '<string>':
            for source in 'a b', '\n(', '\n\n\n)':
                events.clear()
                on = True
                try:
                    compile(source, path, 'exec')
                except (SyntaxError, ValueError) as e:
                    on = False
                    print(type(e).__name__, repr(str(e).replace(d, 'D')), ascii(getattr(e, 'text', None)))
                on = False
                print([(name, [a.replace(d, 'D') if isinstance(a, str) else a for a in args]) for name, args in events])
`)
}

// TestSysAuditTracebackLine compares the audit events of reading the source
// lines of a traceback that the interpreter shows without the module
// traceback, with the search in sys.path, and what a hook that refuses them
// hides.
func TestSysAuditTracebackLine(t *testing.T) {
	checkSameAsCPython(t, `
import os, sys, tempfile
events, refuse, on = [], False, False
def hook(event, args):
    if on and event == 'open':
        events.append(args)
        if refuse:
            raise PermissionError('refused')
sys.addaudithook(hook)
with tempfile.TemporaryDirectory() as d:
    d = os.path.realpath(d)
    os.mkdir(os.path.join(d, 'lib'))
    with open(os.path.join(d, 'lib', 'found'), 'w') as f:
        f.write('1 / 0  # found by sys.path\n')
    with open(os.path.join(d, 'name'), 'w') as f:
        f.write('1 / 0  # named\n')
    sys.path[:] = [os.path.join(d, 'none'), os.path.join(d, 'lib')]
    sys.modules['traceback'] = None
    class Stderr:
        def write(self, s):
            print(s.replace(d, 'D'), end='')
        def flush(self):
            pass
    for refuse in False, True:
        for path in 'name', 'found', 'gone':
            code = compile('1 / 0', os.path.join(d, path), 'exec')
            events.clear()
            try:
                exec(code)
            except ZeroDivisionError as e:
                e = e.with_traceback(e.__traceback__.tb_next)
                stderr, sys.stderr = sys.stderr, Stderr()
                on = True
                sys.__excepthook__(type(e), e, e.__traceback__)
                on = False
                sys.stderr = stderr
            print([tuple(a.replace(d, 'D') if isinstance(a, str) else a for a in args) for args in events])
`)
}
