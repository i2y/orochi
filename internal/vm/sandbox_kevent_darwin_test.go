package vm

import (
	"testing"

	"golang.org/x/sys/unix"
)

// TestSandboxKevents checks the filters and the flags of the changes of a
// kqueue in a sandbox, with the checking function alone.
func TestSandboxKevents(t *testing.T) {
	for _, c := range []struct {
		filter     int16
		flags      uint16
		fflags     uint32
		want       error
		wantFlags  uint16
		wantFflags uint32
	}{
		{EVFILT_READ, EV_ADD | EV_CLEAR, 0, nil, EV_ADD | EV_CLEAR, 0},
		{EVFILT_WRITE, EV_ADD | EV_ONESHOT, NOTE_LOWAT, nil, EV_ADD | EV_ONESHOT, NOTE_LOWAT},
		{EVFILT_READ, EV_ADD | EV_EOF | EV_ERROR, 0, nil, EV_ADD, 0},
		{EVFILT_READ, EV_DELETE, 54, nil, EV_DELETE, 0},
		{EVFILT_READ, EV_ADD, 54, errSandboxForbidden, EV_ADD, 54},
		{EVFILT_READ, EV_ADD | 0x100, 0, errSandboxForbidden, EV_ADD | 0x100, 0},
		{EVFILT_READ, EV_ADD | 0x800, 0, errSandboxForbidden, EV_ADD | 0x800, 0},
		{EVFILT_VNODE, EV_ADD, NOTE_WRITE | NOTE_DELETE, nil, EV_ADD, NOTE_WRITE | NOTE_DELETE},
		{EVFILT_VNODE, EV_ADD, 0x200, errSandboxForbidden, EV_ADD, 0x200}, // NOTE_LEASE_DOWNGRADE
		{EVFILT_TIMER, EV_ADD, unix.NOTE_SECONDS, nil, EV_ADD, unix.NOTE_SECONDS},
		{EVFILT_TIMER, EV_ADD, 1 << 20, errSandboxForbidden, EV_ADD, 1 << 20},
		{EVFILT_USER, EV_ENABLE, unix.NOTE_TRIGGER | 7, nil, EV_ENABLE, unix.NOTE_TRIGGER | 7},
		{EVFILT_SIGNAL, EV_ADD, 0, nil, EV_ADD, 0},
		{EVFILT_SIGNAL, EV_ADD, 1, errSandboxForbidden, EV_ADD, 1},
		{EVFILT_PROC, EV_ADD, 0, errSandboxForbidden, EV_ADD, 0},
		{EVFILT_PROC, EV_DELETE, 0, errSandboxForbidden, EV_DELETE, 0},
		{0, EV_ADD, 0, errSandboxForbidden, EV_ADD, 0},
		{-8, EV_ADD, 0, errSandboxForbidden, EV_ADD, 0},
	} {
		kev := struct_kevent{ident: 1, filter: c.filter, flags: c.flags, fflags: c.fflags}
		if err := sandbox_kevent_check(&kev); err != c.want || kev.flags != c.wantFlags || kev.fflags != c.wantFflags {
			t.Errorf("filter %d, flags %#x, fflags %#x: %v, flags %#x, fflags %#x; want %v, %#x, %#x",
				c.filter, c.flags, c.fflags, err, kev.flags, kev.fflags, c.want, c.wantFlags, c.wantFflags)
		}
	}
}
