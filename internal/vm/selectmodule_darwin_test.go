package vm

import (
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// TestSelectKqueue compares what kqueue objects return with CPython: looks at
// an empty queue, at one whose event is over, filters and flags, changes that
// fail, two objects of one queue, and a closed one.
func TestSelectKqueue(t *testing.T) {
	checkSameAsCPython(t, `
import errno, os, select, socket
from select import *
def show(events):
    return [(names.get(e.ident, e.ident), e.filter, e.flags, e.fflags, e.data, e.udata) for e in events]
names = {}
def pair(name):
    a, b = socket.socketpair()
    names[a.fileno()], names[b.fileno()] = name + "a", name + "b"
    return a, b
def tries(f, *args):
    try:
        r = f(*args)
        return r if isinstance(r, int) or r is None else show(r)
    except OSError as e:
        return type(e).__name__, errno.errorcode[e.errno]
    except Exception as e:
        return repr(e)

a, b = pair("1")
kq = kqueue()
print("empty", kq.control(None, 4, 0), kq.control([], 4, 0), kq.control(None, 0, 0))
print("added", kq.control([kevent(a, udata=2**64 - 1)], 4, 0))
b.send(b"abc")
print("data", show(kq.control(None, 4, 0)), show(kq.control(None, 4)), show(kq.control(None, 4, 5)))
print("one of two", len(kq.control([kevent(b, KQ_FILTER_WRITE, udata=7)], 1, 0)), len(kq.control(None, 4, 0)))
kq.control([kevent(b, KQ_FILTER_WRITE, KQ_EV_DELETE)], 0, 0)
a.recv(10)
print("taken", kq.control(None, 4, 0), kq.control(None, 4, 0), kq.control(None, 4, 0.01))
b.send(b"x")
a.recv(10)
print("gone before the look", kq.control(None, 4, 0))
kq.control([kevent(a, KQ_FILTER_READ, KQ_EV_DISABLE)], 0)
b.send(b"xy")
print("disabled", kq.control(None, 4, 0))
print("enabled in the same call", show(kq.control([kevent(a, KQ_FILTER_READ, KQ_EV_ENABLE)], 4, 0)))
print("clear", show(kq.control([kevent(a, KQ_FILTER_READ, KQ_EV_ADD | KQ_EV_CLEAR)], 4, 0)), show(kq.control(None, 4, 0)))
kq.control([kevent(a, KQ_FILTER_READ, KQ_EV_DELETE)], 0)
print("deleted", kq.control(None, 4, 0))
print("one shot", show(kq.control([kevent(a, KQ_FILTER_READ, KQ_EV_ADD | KQ_EV_ONESHOT)], 4, 0)), kq.control(None, 4, 0))
delete = kevent(a, KQ_FILTER_READ, KQ_EV_DELETE)
print("not there", tries(kq.control, [delete], 0, 0), tries(kq.control, [delete], 0))
print("not there, with room", tries(kq.control, [delete], 4, 0), tries(kq.control, [delete], 4), tries(kq.control, [delete, delete], 1, 0))
b.close()
print("end of file", show(kq.control([kevent(a, KQ_FILTER_READ, KQ_EV_ADD)], 4, 0)))
kq.control([delete], 0)
e, = kq.control([kevent(1, KQ_FILTER_TIMER, KQ_EV_ADD | KQ_EV_ONESHOT, 0, 5, 9)], 4)
# The data are how many times 5 ms had passed when the event was read, more than one on a busy machine.
print("a timer", e.ident, e.filter, e.flags, e.fflags, e.data >= 1, e.udata, kq.control(None, 4, 0))
r, w = os.pipe()
pid = os.posix_spawn("/bin/sh", ["sh", "-c", "read x; exit 3"], {}, file_actions=[(os.POSIX_SPAWN_DUP2, r, 0), (os.POSIX_SPAWN_CLOSE, w)])
names[pid] = "child"
kq.control([kevent(pid, KQ_FILTER_PROC, KQ_EV_ADD | KQ_EV_ONESHOT, KQ_NOTE_EXIT)], 0)
print("a process", kq.control(None, 4, 0))
os.write(w, b"\n")
e, = kq.control(None, 4)
print(names[e.ident], e.filter, e.fflags & KQ_NOTE_EXIT == KQ_NOTE_EXIT, os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1]))
os.close(r); os.close(w)
print("a very long timeout", tries(kq.control, None, 4, 1e10))
print("negative", tries(kq.control, None, 4, -1), tries(kq.control, None, -1, 0))
other = kqueue.fromfd(kq.fileno())
c, d = pair("2")
d.send(b"1")
print("another object", show(other.control([kevent(c)], 4, 0)), show(kq.control(None, 4, 0)))
many = [pair("m%d" % i) for i in range(20)]
kq.control([kevent(x) for x, y in many], 0)
for x, y in many: y.send(b"z")
kq.control([kevent(c, KQ_FILTER_READ, KQ_EV_DELETE)], 0)
got = kq.control(None, 100, 0)
print("many", len(got), sorted(show(got)) == sorted((names[x.fileno()], KQ_FILTER_READ, KQ_EV_ADD, 0, 1, 0) for x, y in many), len(kq.control(None, 7, 0)))
nested = kqueue()
print("a queue in a queue", [(e.filter, e.data) for e in nested.control([kevent(kq.fileno())], 4, 0)])
os.close(kq.fileno())
print("closed", tries(kq.control, None, 4, 0), tries(kq.control, None, 4, 1))
`)
}

// TestSelectKqueueOfHost checks a queue that the program that embeds the
// interpreter uses too, with the C library's kevent: the kernel refuses
// kevent64 then.
func TestSelectKqueueOfHost(t *testing.T) {
	a := newAttrTest(t)
	run := a.run
	object := func() *kqueue_queue_Object {
		return kqueue_queue_Object_CAST(a.eval("kq"))
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	w.WriteString("abc")
	// The host watches the pipe and takes its event.
	host := func(kq int, flags int) {
		t.Helper()
		var changes []unix.Kevent_t
		if flags != 0 {
			changes = make([]unix.Kevent_t, 1)
			unix.SetKevent(&changes[0], int(r.Fd()), unix.EVFILT_READ, flags)
		}
		events := make([]unix.Kevent_t, 4)
		n, err := unix.Kevent(kq, changes, events, &unix.Timespec{})
		if err != nil || n != 1 || events[0].Ident != uint64(r.Fd()) || events[0].Data != 3 {
			t.Fatalf("kevent of the host: %d %v %v", n, events[0], err)
		}
	}
	run(fmt.Sprintf("r = %d", r.Fd()))
	run(`
import os, select
def check(kq):
    a, b = os.pipe()
    changes = [select.kevent(a, udata=5), select.kevent(b, select.KQ_FILTER_WRITE, udata=2**64 - 1)]
    for timeout in 0, None, 5:
        got = sorted((e.ident, e.filter, e.flags, e.data, e.udata) for e in kq.control(changes, 8, timeout))
        assert len(got) == 2 and got[0] == (r, -1, 1, 3, 0) and got[1][0::4] == (b, 2**64 - 1), got
        assert len(kq.control(changes, 1, timeout)) == 1
    os.write(b, b'xy')
    got = sorted((e.ident, e.filter, e.data, e.udata) for e in kq.control(None, 8, 0))
    assert len(got) == 3 and got[1] == (a, -1, 2, 5), got
    try:
        kq.control([select.kevent(r, select.KQ_FILTER_WRITE, select.KQ_EV_DELETE)], 0, 0)
    except FileNotFoundError:
        pass
    else:
        raise AssertionError
    os.close(a)
    os.close(b)
`)

	t.Run("the host first", func(t *testing.T) {
		kq, err := unix.Kqueue()
		if err != nil {
			t.Fatal(err)
		}
		host(kq, unix.EV_ADD)
		run(fmt.Sprintf("kq = select.kqueue.fromfd(%d); check(kq); check(kq)", kq))
		host(kq, 0)
		run("kq.close()")
	})
	t.Run("the object of fromfd first", func(t *testing.T) {
		kq, err := unix.Kqueue()
		if err != nil {
			t.Fatal(err)
		}
		run(fmt.Sprintf("kq = select.kqueue.fromfd(%d); assert kq.control(None, 4, 0) == []", kq))
		host(kq, unix.EV_ADD)
		run("check(kq)")
		host(kq, 0)
		run("kq.close()")
	})
	t.Run("a queue of the program, the host first", func(t *testing.T) {
		run("kq = select.kqueue()")
		host(object().kqfd, unix.EV_ADD)
		run("check(kq); check(kq)")
		host(object().kqfd, 0)
		if !object().old.Load() {
			t.Error("the object still calls kevent64")
		}
		run("kq.close()")
	})
	t.Run("a queue of the program, and fromfd", func(t *testing.T) {
		run(`
kq = select.kqueue()
assert kq.control([select.kevent(r)], 0) == []
other = select.kqueue.fromfd(kq.fileno())
check(other)
check(kq)
`)
		if object().old.Load() {
			t.Error("the object calls kevent")
		}
		run("kq.close()")
	})
	// EINVAL for a value of the program stays, and changes nothing.
	t.Run("a refused timeout", func(t *testing.T) {
		run("kq = select.kqueue(); kq.control([select.kevent(r)], 0)")
		ts, q := a.ts, object()
		for _, old := range []bool{false, true} {
			var events [4]struct_kevent
			q.old.Store(old)
			ts.errno = 0
			n := kevent(ts, q.kqfd, &q.old, nil, 0, events[:], 4, &timespec{tv_sec: 1, tv_nsec: -1})
			if n != -1 || ts.errno != int(unix.EINVAL) || q.old.Load() != old {
				t.Errorf("old %v: got %d, errno %d, old %v", old, n, ts.errno, q.old.Load())
			}
		}
		run("check(kq)")
		if q.old.Load() {
			t.Error("the object calls kevent")
		}
		run("kq.close()")
	})
}

// TestSelectKqueueLook checks that a look at an empty queue does not put the
// thread to sleep, as a kevent with a timeout of zero does.
func TestSelectKqueueLook(t *testing.T) {
	a := newAttrTest(t)
	a.run(`
import resource, select
kq = select.kqueue()
def sleeps():
    before = resource.getrusage(resource.RUSAGE_SELF).ru_nvcsw
    for i in range(500):
        assert kq.control(None, 4, 0) == []
    return resource.getrusage(resource.RUSAGE_SELF).ru_nvcsw - before
least = min(sleeps() for i in range(5))
assert least < 250, least
kq.close()
`)
}
