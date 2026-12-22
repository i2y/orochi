//go:build darwin || linux

package runtimefds

import (
	"syscall"
	"time"

	"github.com/i2y/orochi/internal/fdlimit"
)

const (
	// room is how many of the last numbers are left when the limit of open
	// files is reached before from: for the runtime's descriptors, three at
	// most, and for files that the initialization of other packages opens.
	room = 8
	// lowest is the first number after the standard streams.
	lowest = 3
)

// taken are the numbers that init took and Free gives back, in ascending
// order.
var taken []int

func init() {
	drop_cpu_limit()
	taken = take(from())
	// The first timer starts the poller.
	time.AfterFunc(time.Hour, func() {}).Stop()
}

// from returns the lowest number for the runtime's descriptors: the soft
// RLIMIT_NOFILE that the process started with, which no descriptor of
// python3 reaches, or most_free when the limit is higher than most_taken.
// Go has raised the limit by now, and vm.UseCFileLimit sets it back.
func from() int {
	limit, _, ok := fdlimit.Original()
	if !ok || limit > most_taken {
		return most_free
	}
	return max(int(limit), lowest)
}

// take opens every free number from lowest to from-1 and returns them. When
// the process cannot have as many files (the hard limit is as low), it
// leaves the last ones free.
func take(from int) []int {
	fd, err := syscall.Open("/dev/null", syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	fds := make([]int, 0, from)
	errno := syscall.Errno(0)
	for errno == 0 && fd < from {
		fds = append(fds, fd)
		fd, errno = fcntl(fds[0], syscall.F_DUPFD_CLOEXEC, fd)
	}
	if errno == 0 {
		syscall.Close(fd)
		return fds
	}
	low := max(len(fds)-room, 0)
	for _, fd := range fds[low:] {
		syscall.Close(fd)
	}
	return fds[:low]
}

// Free gives back the numbers that the package took. It is called once, at
// the start of main, before other goroutines run.
func Free() {
	for len(taken) > 0 {
		n := 1
		for n < len(taken) && taken[n] == taken[n-1]+1 {
			n++
		}
		if !close_range(taken[0], taken[n-1]) {
			for _, fd := range taken[:n] {
				syscall.Close(fd)
			}
		}
		taken = taken[n:]
	}
	taken = nil
}

func fcntl(fd, cmd, arg int) (int, syscall.Errno) {
	r, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), uintptr(cmd), uintptr(arg))
	return int(r), errno
}
