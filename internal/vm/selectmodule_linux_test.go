package vm

import (
	"math"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestSelectLibcSelect checks libc_select against the results that a C
// program saw select return.
func TestSelectLibcSelect(t *testing.T) {
	ts := newTestThreadState(t)
	var p [2]int
	if err := unix.Pipe2(p[:], unix.O_CLOEXEC); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(p[0])
	defer unix.Close(p[1])
	n := max(p[0], p[1]) + 1
	for _, c := range []struct {
		name    string
		nfds    int
		ready   bool // the write end is watched too
		timeout *timeval
		want    int
		errno   unix.Errno
		waits   time.Duration
	}{
		{"zero", n, true, &timeval{}, 1, 0, 0},
		{"no timeout", n, true, nil, 1, 0, 0},
		{"none ready", n, false, &timeval{}, 0, 0, 0},
		{"wait", n, false, &timeval{0, 50000}, 0, 0, 50 * time.Millisecond},
		{"negative nfds", -1, true, &timeval{}, -1, unix.EINVAL, 0},
		{"negative tv_sec", n, true, &timeval{-1, 0}, -1, unix.EINVAL, 0},
		{"negative tv_sec, big tv_usec", n, true, &timeval{-1, 2000000}, -1, unix.EINVAL, 0},
		{"negative tv_usec", n, true, &timeval{1, -500000}, -1, unix.EINVAL, 0},
		{"tv_usec of a second", n, false, &timeval{0, 1000000}, 0, 0, time.Second},
		{"biggest tv_usec", n, true, &timeval{0, math.MaxInt64}, -1, unix.EINVAL, 0},
		{"biggest tv_sec", n, true, &timeval{math.MaxInt64, 5000000}, 1, 0, 0},
	} {
		var r, w fd_set
		r.Set(p[0])
		if c.ready {
			w.Set(p[1])
		}
		ts.errno = 0
		start := time.Now()
		got := libc_select(ts, c.nfds, &r, &w, nil, c.timeout)
		if got != c.want || ts.errno != int(c.errno) {
			t.Errorf("%s: %d errno %d, want %d errno %d", c.name, got, ts.errno, c.want, c.errno)
		}
		if d := time.Since(start); d < c.waits || d > c.waits+5*time.Second {
			t.Errorf("%s: took %v", c.name, d)
		}
		// Only a call that works changes the sets.
		if r.IsSet(p[0]) != (got < 0) || w.IsSet(p[1]) != c.ready {
			t.Errorf("%s: sets %v %v", c.name, r.IsSet(p[0]), w.IsSet(p[1]))
		}
	}

	// A descriptor that is not open.
	bad, _ := unix.FcntlInt(uintptr(p[0]), unix.F_DUPFD_CLOEXEC, 900)
	unix.Close(bad)
	var r fd_set
	r.Set(bad)
	if got := libc_select(ts, bad+1, &r, nil, nil, &timeval{}); got != -1 || ts.errno != int(unix.EBADF) {
		t.Errorf("bad descriptor: %d errno %d", got, ts.errno)
	}

	tv := timeval{0, 1}
	var w fd_set
	if a := testing.AllocsPerRun(100, func() {
		w.Set(p[1])
		libc_select(ts, n, nil, &w, nil, &tv)
	}); a != 0 {
		t.Errorf("%v allocations", a)
	}
}
