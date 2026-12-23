//go:build darwin || linux

// The pipe through which a port tells its event loop that works have returned
// (hostasync.go): the loop watches the read end with add_reader.
//
// Its ends are descriptors of orochi's own, as those of the interrupt fds are
// (startup_fds_unix.go): Python code cannot read, write, close or replace them,
// and os.closerange passes over them, but the selectors take the read end
// (sandboxFdWatch). The program that embeds the interpreter can close them all
// the same, so each use asks first whether the number is still the pipe's.

package vm

import (
	"slices"

	"golang.org/x/sys/unix"
)

// hostPipe is the pipe of a bell, whose mu guards it.
type hostPipe struct {
	open bool
	fd   [2]int // the read and the write end
	id   [2]fd_identity
}

// openPipe opens the pipe of b, unless it has one that is still its own, and
// returns the read end, or -1 and an errno.
func (b *hostBell) openPipe() (int, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p := &b.pipe
	if b.closed {
		return -1, int(unix.EBADF)
	}
	if p.open && p.id[0].is(p.fd[0]) && p.id[1].is(p.fd[1]) {
		return p.fd[0], 0
	}
	before := -1 // the number of the read end that the loop still has
	if p.open {
		before = p.fd[0]
		p.close(b)
	}
	var fds [2]int
	if err := intr_pipe(&fds); err != nil {
		return -1, posix_errno(err)
	}
	for i := range fds {
		fds[i] = own_fd_high(fds[i])
	}
	if fds[0] == before {
		// The selector would take the new pipe for the one that it knows, and
		// not watch it.
		fds[0] = own_fd_high(fds[0])
	}
	for i := range fds {
		id, ok := fd_identity_of(fds[i])
		if !ok {
			unix.Close(fds[0])
			unix.Close(fds[1])
			return -1, int(unix.EBADF)
		}
		p.id[i] = id
	}
	p.open, p.fd = true, fds
	b.rung = false
	for i := range fds {
		own_fds_add(own_fd_entry{fd: fds[i], id: p.id[i], bell: b})
	}
	return p.fd[0], 0
}

// ring writes a byte to the pipe, and reports whether it did.
func (p *hostPipe) ring() bool {
	if !p.open || !p.id[1].is(p.fd[1]) {
		return false
	}
	b := [1]byte{0}
	for {
		n, err := unix.Write(p.fd[1], b[:])
		if err != unix.EINTR {
			return n == 1 || err == unix.EAGAIN // a full pipe holds a byte
		}
	}
}

// hear takes what ring wrote.
func (p *hostPipe) hear() {
	if p.open && p.id[0].is(p.fd[0]) {
		intr_drain(p.fd[0])
	}
}

// close closes the pipe of b, and leaves an end whose number is another file's
// now.
func (p *hostPipe) close(b *hostBell) {
	if !p.open {
		return
	}
	p.open = false
	for i, fd := range p.fd {
		ours := p.id[i].is(fd)
		own_fds_update(func(own []own_fd_entry) []own_fd_entry {
			return slices.DeleteFunc(own, func(o own_fd_entry) bool { return o.fd == fd && o.bell == b })
		})
		if ours {
			unix.Close(fd)
		}
	}
}

// host_port_fd reports whether fd is the read end of the pipe of a port of the
// interpreter of ts.
func host_port_fd(ts *ThreadState, fd int) bool {
	ha := ts.interp.hostAsync
	if ha == nil {
		return false
	}
	b := own_fd_find(fd).bell
	if b == nil || b.home != ha.home {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pipe.open && b.pipe.fd[0] == fd
}
