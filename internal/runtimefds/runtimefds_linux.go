package runtimefds

import (
	"runtime"
	"syscall"
)

// 1024 is the usual limit of open files on linux, and the end of the numbers
// that select takes.
const (
	most_taken = 1024
	most_free  = 1024
)

const sys_close_range = 436 // <asm-generic/unistd.h>, the same on every machine

// close_range closes the descriptors from first to last (close_range(2),
// linux 5.9), and reports whether it could.
func close_range(first, last int) bool {
	_, _, errno := syscall.Syscall(sys_close_range, uintptr(first), uintptr(last), 0)
	return errno == 0
}

// drop_cpu_limit closes the runtime's files of the cgroup's CPU limit. The
// runtime reads them again from time to time while GOMAXPROCS has its
// default, so the program sets it to the value that it has: a limit that
// changes later is not followed. When GOMAXPROCS returns, the runtime has
// stopped, also when it was about to read them.
func drop_cpu_limit() {
	runtime.GOMAXPROCS(runtime.GOMAXPROCS(0))
	// They have the lowest numbers that were free at the start.
	for fd, free := lowest, 0; free < 4; fd++ {
		flags, errno := fcntl(fd, syscall.F_GETFD, 0)
		if errno != 0 {
			free++
			continue
		}
		// One that execve would have closed was not inherited.
		if flags&syscall.FD_CLOEXEC != 0 && is_cpu_limit(fd) {
			syscall.Close(fd)
		}
	}
}

// is_cpu_limit reports whether fd is a file of a cgroup's CPU limit: the
// runtime opens cpu.max, or cpu.cfs_quota_us and cpu.cfs_period_us.
func is_cpu_limit(fd int) bool {
	var buf [4096]byte
	n, err := syscall.Readlink("/proc/self/fd/"+itoa(fd), buf[:])
	if err != nil {
		return false
	}
	path := string(buf[:n])
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' {
			switch path[i+1:] {
			case "cpu.max", "cpu.cfs_quota_us", "cpu.cfs_period_us":
				return true
			}
			return false
		}
	}
	return false
}

// itoa is strconv.Itoa for a descriptor: strconv may not be initialized yet.
func itoa(n int) string {
	var buf [20]byte
	i := len(buf)
	for {
		i--
		buf[i] = byte('0' + n%10)
		if n /= 10; n == 0 {
			return string(buf[i:])
		}
	}
}
