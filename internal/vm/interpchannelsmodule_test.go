package vm

import (
	"runtime"
	"testing"
)

// TestInterpChannels compares the _interpchannels module with CPython's.
// The channels are kept in variables: one without an ID object goes at once
// in CPython, and at the next collection here.
func TestInterpChannels(t *testing.T) {
	checkSameAsCPython(t, `
import _interpchannels as C, _interpreters as I
import inspect, sys, threading, time

def call(f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
    except BaseException as e:
        print(getattr(f, "__name__", f), args, kwargs, "->", type(e), e)
    else:
        print(getattr(f, "__name__", f), args, kwargs, "->", repr(r))
        return r

print(sorted(n for n in vars(C) if n not in ("__file__",)), C.__doc__)
for n, f in sorted(vars(C).items()):
    if callable(f) and n != "__loader__":
        print(n, f, f.__doc__)
for n in "ChannelError", "ChannelNotFoundError", "ChannelClosedError", "ChannelEmptyError", "ChannelNotEmptyError":
    t = getattr(C, n)
    print(t, t.__mro__, t.__module__, t.__doc__)

# ChannelID
T = C.ChannelID
print(T, T.__basicsize__, T.__flags__ & (1 << 7 | 1 << 8 | 1 << 10 | 1 << 14), T.__text_signature__, T.end.__doc__, T.send.__doc__, T.recv.__doc__)
call(T, 0)
call(setattr, T, "x", 1)
c = C.create()
d = C.create(1, 0)
call(C.create, 4)
call(C.create, -1, 7)
call(C.create, "x")
call(C.create, x=1)
print(repr(c), str(c), int(c), c.end, c.send, c.recv, c.send.end, c.recv.end, repr(c.send.recv), "%d" % c, [0, 1, 2][c])
print(hash(c) == hash(0), c == 0, c != 0, c == 1, c == 0.0, c == -1, c == 1 << 70, c == "0", c == c.send, c.send == c.send, c == d, c != d, 0 == c)
for op in "__lt__", "__le__", "__gt__", "__ge__":
    print(getattr(c, op)(c))
print([(x, type(x[0])) for x in C.list_all() if x[0] in (0, 1)])
for args, kwargs in [((), {}), ((0,), {}), ((c,), {}), ((c.send,), {}), ((0,), {"send": True}), ((0,), {"recv": True}),
        ((0,), {"send": True, "recv": True}), ((0,), {"send": False, "recv": False}), ((c.recv,), {"send": True}),
        ((0,), {"send": False}), ((0,), {"recv": 0, "send": 1}),
        ((99,), {}), ((99,), {"force": True}), ((-1,), {}), (("0",), {}), ((1.0,), {}), ((1 << 64,), {}), ((0, True), {}), ((0,), {"_resolve": True})]:
    call(C._channel_id, *args, **kwargs)

# send and recv in one interpreter
call(C.recv, c)
call(C.recv, c, 5)
call(C.recv, c, default=None)
for obj in None, 1, 1 << 100, "é", b"x", 1.5, True, (1, ("a", None)), [1, {"a": 2}], c, c.send, d.recv, int, print:
    call(C.send, c, obj, blocking=False)
call(lambda: C.send(c, lambda: 1, blocking=False))
call(C.send, c, sys.stdin, blocking=False)
call(C.send, d, [1], blocking=False)
call(C.send, d, [1], -1, 1, blocking=False)
call(C.send, d, 1, 7, blocking=False)
call(C.send, d, 1, 1, 7, blocking=False)
call(C.send, d, 1, blocking=False, timeout=1)
call(C.send, d, 1, timeout=-1)
call(C.send, d, 1, timeout="x")
call(C.send, d, 1, timeout=1e300)
call(C.send)
call(C.send, 99, 1)
call(C.get_count, c); call(C.get_count, d)
call(C.get_channel_defaults, c); call(C.get_channel_defaults, d)
i = C.get_info(c)
print(i, i.send_associated, i.send_released, i.recv_associated, i.recv_released, i.n_fields, i.n_sequence_fields)
while C.get_count(c) > 1:
    call(C.recv, c)
print(C.recv(c)[0]())
call(C.recv, d); call(C.recv, d)

# buffers
b = bytearray(b"abc")
call(C.send_buffer, d, b, blocking=False)
call(C.send_buffer, d, 1, blocking=False)
m, _ = C.recv(d)
m[0] = 120
print(type(m), b)
m.release(); del m

# blocking
call(C.send, c, 1, timeout=0.01)
call(C.get_count, c)
r = []
th = threading.Thread(target=lambda: r.append(call(C.send, c, "blocked", timeout=60)))
th.start()
while not C.get_count(c): time.sleep(0.001)
call(C.recv, c)
th.join()
th = threading.Thread(target=lambda: call(C.send, c, "closed", timeout=60))
th.start()
while not C.get_count(c): time.sleep(0.001)
C.close(c, force=True)
th.join()

# close and release
for f in C.send, C.close, C.recv, C.release, C.get_count, C.get_info, C.get_channel_defaults, C.list_interpreters, C.destroy, C.destroy:
    call(f, c, *([1] if f is C.send else []))
e = C.create()
C.send(e, 1, blocking=False)
call(C.close, e); call(C.close, e, recv=True); call(C.close, e, send=True, recv=True)
call(C.close, e, send=True); call(C.close, e, send=True)
call(C.get_info, e)
call(C.send, e, 2, blocking=False)
call(C.list_interpreters, e, send=True); call(C.list_interpreters, e, send=False); call(C.list_interpreters, e)
call(C.recv, e); call(C.recv, e); call(C.get_info, e)
for kw in {}, {"send": True}, {"recv": True}, {"send": True, "recv": True, "force": True}:
    e = C.create()
    C.send(e, 1, blocking=False); C.recv(e)
    call(C.release, e, **kw); call(C.release, e, **kw)
    print(tuple(C.get_info(e)))
    call(C.send, e, 1, blocking=False); call(C.recv, e)

# between interpreters
def run(i, code, **shared):
    err = I.exec(i, code, shared or None)
    if err is not None: print(err.formatted)
subs = [I.create("legacy") for _ in range(2)] + [I.create()]
for op in 1, 2, 3:
    e = C.create(op)
    for i in subs:
        run(i, """if 1:
            import _interpchannels as C
            C.send(cid, "from sub", blocking=False)
            print(type(cid), cid == cid, C.get_info(cid)[:12], C.recv(cid))
            C.send(cid, ("left", 1), blocking=False)
            """, cid=e)
    C.send(e, "main", blocking=False)
    print(C.list_interpreters(e, send=True) == [0] + [int(i) for i in subs], C.list_interpreters(e, send=False) == [int(i) for i in subs])
    print(C.get_info(e), C.get_count(e))
    I.destroy(subs.pop(0))
    print(C.get_info(e), C.get_count(e))
    C.send(e, "last", blocking=False)
    while C.get_count(e): print(C.recv(e))
print(not subs)

# the types of the ends
class End:
    def __init__(self, cid): self._id = cid
    def __repr__(self): return f"{type(self).__name__}({self._id!r})"
class Send(End): pass
class Recv(End): pass
call(C._register_end_types, 1, Recv); call(C._register_end_types, Send, 1); call(C._register_end_types, Send)
C._register_end_types(Send, Recv)
C._register_end_types(Send, Recv)
e = C.create()
for obj in Send(e.send), Recv(e.recv), C._channel_id(e, send=True, _resolve=True), C._channel_id(e, recv=True, _resolve=True), Send(e), Send(1):
    call(lambda: C.send(e, obj, blocking=False))
    if C.get_count(e): print(repr(C.recv(e)[0]))
`)
}

// TestInterpChannelsCollected checks that a channel goes when the last
// ChannelID of it is collected, and that this wakes the sender.
func TestInterpChannelsCollected(t *testing.T) {
	checkSameAsCPython(t, `
import _interpchannels as C, gc, threading, time
def gone(n):
    for _ in range(6000):
        gc.collect()
        if n not in [int(x[0]) for x in C.list_all()]:
            return True
        time.sleep(0.01)
    return False
c = C.create(); n = int(c)
C.send(c, [1, 2], blocking=False)
s = c.send
del c
print(n in [int(x[0]) for x in C.list_all()])
del s
print(gone(n))
c = C.create(); n = int(c)
errors = []
def send():
    try: C.send(n, 1, timeout=60)
    except C.ChannelClosedError as e: errors.append(str(e) == f"channel {n} has closed")
t = threading.Thread(target=send); t.start()
while not C.get_count(n): time.sleep(0.001)
del c
print(gone(n))
t.join()
print(errors)
`)
}

// TestInterpChannelsListAllCollected checks list_all() when the collector
// removes a channel after its ID was read.
func TestInterpChannelsListAllCollected(t *testing.T) {
	ts := newInitializedThreadState(t)
	mod := PyImport_ImportModule(ts, "_interpchannels")
	if mod.IsNULL() {
		t.Fatal(PyErr_Occurred(ts))
	}
	cid := PyObject_CallMethodNoArgs(ts, mod, PyUnicode_FromString("create"))
	if cid.IsNULL() {
		t.Fatal(PyErr_Occurred(ts))
	}
	live := channelid_CAST(cid).cid
	ids := interpchannels_list_ids(ts, mod, _global_channels(ts),
		[]channel_id_and_info{{id: live + 1}, {id: live}, {id: live + 2}})
	if ids.IsNULL() {
		t.Fatal(PyErr_Occurred(ts))
	}
	if n := PyObject_Size(ts, ids); n != 1 {
		t.Errorf("%d channels, want 1", n)
	}
	runtime.KeepAlive(cid)
}
