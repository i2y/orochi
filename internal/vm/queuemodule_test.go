// Differential tests of the _queue module against CPython 3.15.3.

package vm

import "testing"

// TestSimpleQueueDifferential exercises the single-threaded behavior of
// SimpleQueue: the argument parsing, the exceptions, the ring buffer.
func TestSimpleQueueDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import _queue
q = _queue.SimpleQueue()
q.put(item=5)
print('put item kw ok', q.get())
q.put(6, block=True, timeout=None)
print('put full kw', q.get())
q.put(7, True, None)
print(q.get(block=False))
print(q.qsize(), q.empty())
try:
    q.get(timeout=-1)
except Exception as e:
    print('neg', type(e).__name__, str(e))
try:
    q.get(block=False, timeout='x')
except Exception as e:
    print('falseblocktimeout', type(e).__name__, str(e))
print('noraise', end=' ')
try:
    q.get(False, 'notanumber')
    print('no exception!')
except _queue.Empty:
    print('empty raised (timeout ignored)')
try:
    q.get(timeout='x')
except Exception as e:
    print('strtimeout', type(e).__name__, str(e))
try:
    q.get(True, -0.5)
except Exception as e:
    print('negfloat', type(e).__name__, str(e))
import queue
print('empty exc', _queue.Empty.__name__, _queue.Empty.__module__, queue.Empty is _queue.Empty)
print('subcls', end=' ')
class Sub(_queue.SimpleQueue): pass
s = Sub()
s.put(1)
print(s.get())
print('classgetitem', _queue.SimpleQueue[int])
import weakref
r = weakref.ref(q)
print('weakref ok', r() is q)
try:
    q.put()
except TypeError as e:
    print('put0', str(e))
try:
    q.get(1, 2, 3)
except TypeError as e:
    print('get3', str(e))
try:
    q.put(1, bogus=2)
except TypeError as e:
    print('putkw', str(e))
print('get timeout small', end=' ')
import time
t0 = time.monotonic()
try:
    q.get(timeout=0.05)
except _queue.Empty:
    print('empty after', round(time.monotonic()-t0, 2) >= 0.04)
print(repr(type(q)), q.__class__.__module__)
# ring buffer growth and shrinkage
q3 = _queue.SimpleQueue()
for i in range(100):
    q3.put(i)
print('size100', q3.qsize())
out = []
for i in range(100):
    out.append(q3.get())
print('order', out == list(range(100)), q3.empty())
# interleave
for i in range(50):
    q3.put(i)
    q3.put(i+1000)
    q3.get()
print('interleave ok', q3.qsize())
print('doc', _queue.Empty.__doc__)
print('qdoc', type(q).__doc__)
print('methods', type(q).put.__doc__[:20], type(q).get_nowait.__doc__ is not None)
# fifo ordering mixed types
q4 = _queue.SimpleQueue()
q4.put_nowait('a')
q4.put_nowait(1)
q4.put_nowait(None)
print('mixed', q4.get_nowait(), q4.get_nowait(), q4.get_nowait())
try:
    q4.get_nowait()
except _queue.Empty:
    print('nowait empty ok')
# timeout int
try:
    q4.get(timeout=0)
except _queue.Empty:
    print('timeout0 empty ok')
`)
}

// TestSimpleQueueThreadsDifferential exercises the handoff to waiting
// threads, timeouts in threads and ordering.
func TestSimpleQueueThreadsDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import _queue, sys, threading, time
def get(q, *args):
    return q.get(*args)
def until_waits(t):
    # Until the thread t is in the line of get, where others run only while it waits.
    while t.is_alive():
        frame = sys._current_frames().get(t.ident)
        if frame and frame.f_code is get.__code__ and frame.f_lineno == get.__code__.co_firstlineno + 1:
            return
        time.sleep(0.001)
# handoff: getter blocks, putter hands off directly
q = _queue.SimpleQueue()
got = []
def consumer():
    got.append(get(q))
    got.append(get(q, True, 60))
t = threading.Thread(target=consumer)
t.start()
until_waits(t)
q.put('first')
q.put('second')
t.join()
print('handoff', got)
# multiple waiters
q2 = _queue.SimpleQueue()
results = []
def c2(i):
    results.append((i, get(q2)))
ts = [threading.Thread(target=c2, args=(i,)) for i in range(4)]
for x in ts:
    x.start()
    until_waits(x)
for i in range(4):
    q2.put(i*10)
for x in ts: x.join()
print('multi', sorted(results))
# timeout in thread
q3 = _queue.SimpleQueue()
times = []
def c3():
    t0 = time.monotonic()
    try:
        q3.get(timeout=0.2)
        times.append('noexc')
    except _queue.Empty:
        # Not before the timeout; a loaded machine can end it later.
        times.append(0.19 <= time.monotonic() - t0 < 60)
c = threading.Thread(target=c3)
c.start()
c.join()
print('threadtimeout', times)
# blocking get with no timeout, then main thread puts
q4 = _queue.SimpleQueue()
order = []
def c4():
    order.append('got:' + str(get(q4)))
d = threading.Thread(target=c4)
d.start()
until_waits(d)
order.append('putting')
q4.put(42)
d.join()
print('order', order)
# put with block/timeout ignored args still works while waiting threads exist
q5 = _queue.SimpleQueue()
r5 = []
def c5():
    r5.append(get(q5))
e = threading.Thread(target=c5)
e.start()
until_waits(e)
q5.put('x', True, 3.5)
e.join()
print('putargs', r5)
`)
}
