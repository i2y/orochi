package vm

// hostPipe is the pipe of a bell (hostasync_unix.go). The event loops of
// windows watch no pipe.
type hostPipe struct{}

func (b *hostBell) openPipe() (int, int)        { return -1, 0 }
func (p *hostPipe) ring() bool                  { return false }
func (p *hostPipe) hear()                       {}
func (p *hostPipe) close(b *hostBell)           {}
func host_port_fd(ts *ThreadState, fd int) bool { return false }
