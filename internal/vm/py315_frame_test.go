package vm

import "testing"

// Differential tests of the CPython 3.15 behavior of frameobject.c and
// the frame-locals proxy, run against CPython 3.15 through
// checkSameAsCPython (internal/vm/programs_test.go).

// TestPy315FrameClear covers the frame.clear() messages of 3.15, which
// delegates generator frames to _PyGen_ClearFrame: the suspended message
// is "cannot clear an suspended frame".
func TestPy315FrameClear(t *testing.T) {
	checkSameAsCPython(t, `
import warnings

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

def gen():
    yield 1
    yield 2

# suspended generator frame clear
g = gen()
next(g)
show('clear-suspended', lambda: g.gi_frame.clear())

# created generator frame clear works
g2 = gen()
with warnings.catch_warnings(record=True) as ws:
    warnings.simplefilter('always')
    try:
        g2.gi_frame.clear()
        print('clear-created', 'ok', [str(w.message) for w in ws])
    except Exception as e:
        print('clear-created', type(e).__name__ + ':', e)

# executing frame clear
def selfclear():
    import sys
    sys._getframe().clear()
show('clear-executing', selfclear)

# coroutine frame clear warns about the unawaited coroutine
async def coro():
    pass
c = coro()
with warnings.catch_warnings(record=True) as ws:
    warnings.simplefilter('always')
    try:
        c.cr_frame.clear()
        print('clear-coro-created', 'ok', [str(w.message) for w in ws])
    except Exception as e:
        print('clear-coro-created', type(e).__name__ + ':', e)
`)
}

// TestPy315FrameAttrDeletion covers the attribute deletion of frames in
// 3.15: f_lineno cannot be deleted (with the fully spelled-out message),
// f_trace can.
func TestPy315FrameAttrDeletion(t *testing.T) {
	checkSameAsCPython(t, `
import sys

def probe_lineno_del():
    fr = sys._getframe()
    try:
        del fr.f_lineno
        return 'deleted'
    except Exception as e:
        return type(e).__name__ + ': ' + str(e)
print('del-f-lineno', probe_lineno_del())

def probe_trace_del():
    fr = sys._getframe()
    fr.f_trace = None
    try:
        del fr.f_trace
        return 'deleted'
    except Exception as e:
        return type(e).__name__ + ': ' + str(e)
print('del-f-trace', probe_trace_del())

def probe_trace_lines_del():
    fr = sys._getframe()
    try:
        del fr.f_trace_lines
        return 'deleted'
    except Exception as e:
        return type(e).__name__ + ': ' + str(e)
print('del-f-trace-lines', probe_trace_lines_del())

def probe_trace_opcodes_del():
    fr = sys._getframe()
    try:
        del fr.f_trace_opcodes
        return 'deleted'
    except Exception as e:
        return type(e).__name__ + ': ' + str(e)
print('del-f-trace-opcodes', probe_trace_opcodes_del())

# f_lineno assignment validation still works
def probe_lineno_set():
    fr = sys._getframe()
    try:
        fr.f_lineno = 1
        return 'set'
    except Exception as e:
        return type(e).__name__ + ': ' + str(e)
print('set-f-lineno', probe_lineno_set())
def probe_lineno_set_str():
    fr = sys._getframe()
    try:
        fr.f_lineno = 'x'
        return 'set'
    except Exception as e:
        return type(e).__name__ + ': ' + str(e)
print('set-f-lineno-str', probe_lineno_set_str())
`)
}

// TestPy315FrameLocalsProxyType covers the frame-locals proxy of 3.15:
// the type has a docstring and is exported from the _types module.
func TestPy315FrameLocalsProxyType(t *testing.T) {
	checkSameAsCPython(t, `
import sys
def f():
    return sys._getframe()
fr = f()
proxy = type(fr.f_locals)
print('proxy-type-name', proxy.__name__)
print('proxy-type-doc', proxy.__doc__)

import types
print('types-has-proxy', hasattr(types, 'FrameLocalsProxyType'))
if hasattr(types, 'FrameLocalsProxyType'):
    print('types-proxy-same', types.FrameLocalsProxyType is proxy)

# the proxy still behaves as a write-through view
def g():
    x = 1
    fr = sys._getframe()
    loc = fr.f_locals
    print('proxy-read', sorted(k for k in loc), loc['x'])
    loc['x'] = 2
    loc['y'] = 3
    return x, loc['y'], sorted(loc)
print('proxy-writethrough', g())
`)
}
