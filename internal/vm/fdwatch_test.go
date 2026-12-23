//go:build darwin || linux

package vm

import (
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// watchPipe returns the ends of a pipe that the test closes.
func watchPipe(t *testing.T) (r, w int) {
	t.Helper()
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		unix.Close(p[0])
		unix.Close(p[1])
	})
	return p[0], p[1]
}

// announced waits for the channel of an armed watcher.
func announced(t *testing.T, ts *ThreadState, w *FDWatcher, limit time.Duration) bool {
	t.Helper()
	switch r := PyThread_WaitChan(ts, nil, w.C(), time.After(limit)); r {
	case WaitAlso:
		return true
	case WaitTimeout:
		return false
	default:
		t.Fatalf("PyThread_WaitChan returned %d", r)
		return false
	}
}

func TestFDWatcher(t *testing.T) {
	ts := newInitializedThreadState(t)
	w := NewFDWatcher(ts)
	if w == nil {
		t.Fatal("no watcher")
	}
	defer w.Close()
	r1, w1 := watchPipe(t)
	r2, w2 := watchPipe(t)
	want := func(what string, got []FDEvent, want ...FDEvent) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: got %v, want %v", what, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s: got %v, want %v", what, got, want)
			}
		}
	}
	set := func(fd, old, events int) {
		t.Helper()
		if w.Set(ts, fd, old, events) < 0 {
			t.Fatalf("Set(%d, %d, %d) failed", fd, old, events)
		}
	}

	want("empty", w.Poll(nil))
	set(r1, 0, FDRead)
	want("nothing to read", w.Poll(nil))
	set(w1, 0, FDWrite)
	want("writable", w.Poll(nil), FDEvent{w1, FDWrite})
	want("still writable", w.Poll(nil), FDEvent{w1, FDWrite})
	set(w1, FDWrite, 0)
	want("not watched", w.Poll(nil))

	// A wait, which the write ends.
	w.Arm()
	if announced(t, ts, w, 20*time.Millisecond) {
		t.Fatal("an event too early")
	}
	want("armed, without an event", w.Poll(nil))
	unix.Write(w1, []byte("x"))
	if !announced(t, ts, w, 10*time.Second) {
		t.Fatal("no event")
	}
	want("readable", w.Take(nil), FDEvent{r1, FDRead})

	// The readiness stays, and is told again only after Arm.
	if announced(t, ts, w, 20*time.Millisecond) {
		t.Fatal("an event of a watcher that is not armed")
	}
	w.Arm()
	if !announced(t, ts, w, 10*time.Second) {
		t.Fatal("no event")
	}
	// The descriptor goes while its event waits to be taken.
	set(r1, FDRead, 0)
	want("dropped", w.Take(nil))
	set(r1, 0, FDRead)
	want("watched again", w.Poll(nil), FDEvent{r1, FDRead})
	set(r1, FDRead, 0)

	// One is added while the goroutine waits.
	set(r2, 0, FDRead)
	w.Arm()
	set(r1, 0, FDRead)
	if !announced(t, ts, w, 10*time.Second) {
		t.Fatal("no event of a descriptor that came during the wait")
	}
	want("added", w.Take(nil), FDEvent{r1, FDRead})
	unix.Write(w2, []byte("x"))
	if got := w.Poll(nil); len(got) != 2 {
		t.Errorf("both: got %v", got)
	}

	// Close ends a wait.
	set(r1, FDRead, 0)
	set(r2, FDRead, 0)
	w.Arm()
	w.Close()
	w.Close()
	if w.Set(ts, r1, 0, FDRead) != -1 || PyErr_Occurred(ts) == nil {
		t.Error("Set of a closed watcher gave no exception")
	}
	PyErr_Clear(ts)
}

// TestFDWatcherClosedFd gives up a descriptor that is closed already.
func TestFDWatcherClosedFd(t *testing.T) {
	ts := newInitializedThreadState(t)
	w := NewFDWatcher(ts)
	defer w.Close()
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(p[1])
	if w.Set(ts, p[0], 0, FDRead) != 0 {
		t.Fatal("Set failed")
	}
	unix.Close(p[0])
	if w.Set(ts, p[0], FDRead, 0) != 0 || PyErr_Occurred(ts) != nil {
		t.Error("the closed descriptor could not be given up")
	}
}

func TestWaitChan(t *testing.T) {
	ts := newInitializedThreadState(t)
	ready, also := make(chan struct{}, 1), make(chan struct{}, 1)
	ready <- struct{}{}
	if r := PyThread_WaitChan(ts, ready, nil, nil); r != WaitReady {
		t.Errorf("ready: %d", r)
	}
	also <- struct{}{}
	if r := PyThread_WaitChan(ts, ready, also, nil); r != WaitAlso {
		t.Errorf("also: %d", r)
	}
	if r := PyThread_WaitChan(ts, ready, also, time.After(time.Millisecond)); r != WaitTimeout {
		t.Errorf("timeout: %d", r)
	}
}
