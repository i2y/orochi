package vm

import "syscall"

// fdPoller has no kernel's side on Windows, whose select takes sockets only
// and cannot be woken: NewFDWatcher fails, and the event loop asks asyncio's
// own selector now and then.
type fdPoller struct{}

func (p *fdPoller) open() int                                { return int(syscall.ENOSYS) }
func (p *fdPoller) set(fd, old, events int) int              { return int(syscall.ENOSYS) }
func (p *fdPoller) wait(buf []FDEvent, block bool) []FDEvent { return buf }
func (p *fdPoller) wake()                                    {}
func (p *fdPoller) close()                                   {}
