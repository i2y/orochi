//go:build linux

// The linux backend of multiprocessing_semaphore_unix.go. glibc's POSIX
// semaphores are implemented in libc rather than by a system call, so a
// pure-Go linux build cannot call them without dynamic linking. This
// backend keeps the same cross-process counting semantics in counter files
// protected by flock(2).

package vm

import (
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const multiprocessingBrokenSemGetvalue = false
const multiprocessingSEM_VALUE_MAX_platform = 2147483647

var multiprocessingConfigureFlags = []multiprocessingConfigureFlag{
	{name: "HAVE_SEM_OPEN", value: 1},
	{name: "HAVE_SEM_TIMEDWAIT", value: 1},
}

// multiprocessingSemPath maps the POSIX semaphore name to orochi's file
// namespace. Hex encoding keeps slashes and every other byte out of the
// file name while making the mapping one-to-one.
func multiprocessingSemPath(name string) string {
	return filepath.Join(os.TempDir(), ".orochi-sem-"+hex.EncodeToString([]byte(name)))
}

// multiprocessingSemUnlink is SEM_UNLINK of the file namespace.
func multiprocessingSemUnlink(name string) int {
	if err := unix.Unlink(multiprocessingSemPath(name)); err != nil {
		return int(err.(unix.Errno))
	}
	return 0
}

// multiprocessingSemMutex serializes counter-file operations within this
// process. flock serializes them between processes.
var multiprocessingSemMutex sync.Mutex

// multiprocessingSemLocked runs op with the counter file's flock held. A
// program can hold the flock for as long as it likes, through a descriptor of
// its own: the wait for it keeps no other semaphore waiting, and fails with
// EINTR when the cancellation of the Run of ts interrupts it.
func multiprocessingSemLocked(ts *ThreadState, fd uintptr, op func() int) int {
	multiprocessingSemMutex.Lock()
	defer multiprocessingSemMutex.Unlock()
	var e eintr
	for wait := time.Duration(0); ; wait = min(2*wait, 5*time.Millisecond) {
		err := unix.Flock(int(fd), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			break
		}
		if err != unix.EINTR && err != unix.EWOULDBLOCK {
			return int(err.(unix.Errno))
		}
		if wait == 0 {
			wait = 25 * time.Microsecond
			if ts.cancel != nil {
				e = cancel_wait_detached(ts)
			}
		}
		if e.cancelled() {
			return EINTR
		}
		multiprocessingSemMutex.Unlock()
		time.Sleep(wait)
		multiprocessingSemMutex.Lock()
	}
	errno := op()
	for {
		if err := unix.Flock(int(fd), unix.LOCK_UN); err == nil {
			break
		} else if err != unix.EINTR {
			if errno == 0 {
				errno = int(err.(unix.Errno))
			}
			break
		}
	}
	return errno
}

// multiprocessingSemReadCounter reads the counter with fd locked.
func multiprocessingSemReadCounter(fd uintptr) (int64, int) {
	var buf [8]byte
	n, err := unix.Pread(int(fd), buf[:], 0)
	if err != nil {
		return 0, int(err.(unix.Errno))
	}
	if n != len(buf) {
		return 0, int(unix.EIO)
	}
	return int64(binary.LittleEndian.Uint64(buf[:])), 0
}

// multiprocessingSemWriteCounter writes the counter with fd locked.
func multiprocessingSemWriteCounter(fd uintptr, value int64) int {
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], uint64(value))
	for off := 0; off < len(buf); {
		n, err := unix.Pwrite(int(fd), buf[off:], int64(off))
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			return int(err.(unix.Errno))
		}
		if n == 0 {
			return int(unix.EIO)
		}
		off += n
	}
	return 0
}

// multiprocessingSemValue returns the semaphore's current value.
func multiprocessingSemValue(ts *ThreadState, fd uintptr) (int64, int) {
	var value int64
	errno := multiprocessingSemLocked(ts, fd, func() int {
		var err int
		value, err = multiprocessingSemReadCounter(fd)
		return err
	})
	return value, errno
}

// multiprocessingSemTryAcquire decrements the counter if it is positive.
// acquired is false without an error when it is zero.
func multiprocessingSemTryAcquire(ts *ThreadState, fd uintptr) (acquired bool, errno int) {
	errno = multiprocessingSemLocked(ts, fd, func() int {
		value, err := multiprocessingSemReadCounter(fd)
		if err != 0 {
			return err
		}
		if value <= 0 {
			return 0
		}
		if err = multiprocessingSemWriteCounter(fd, value-1); err != 0 {
			return err
		}
		acquired = true
		return 0
	})
	return acquired, errno
}

// multiprocessingSemRelease increments the counter. checkMax is checked by
// semaphore.c's release implementation before it posts, not here.
func multiprocessingSemRelease(ts *ThreadState, fd uintptr, checkMax int64) int {
	return multiprocessingSemLocked(ts, fd, func() int {
		value, errno := multiprocessingSemReadCounter(fd)
		if errno != 0 {
			return errno
		}
		return multiprocessingSemWriteCounter(fd, value+1)
	})
}

// multiprocessingSemOpen creates a semaphore (O_CREAT|O_EXCL of sem_open)
// or opens an existing one, and returns its file-descriptor handle.
func multiprocessingSemOpen(name string, create bool, value int64) (uintptr, int) {
	if errno := multiprocessingSemValidateName(name); errno != 0 {
		return 0, errno
	}
	path := multiprocessingSemPath(name)
	var fd int
	var err error
	if create {
		fd, err = unix.Open(path, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0o600)
	} else {
		fd, err = unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC, 0)
	}
	if err != nil {
		return 0, int(err.(unix.Errno))
	}
	if create {
		if errno := multiprocessingSemWriteCounter(uintptr(fd), value); errno != 0 {
			unix.Close(fd)
			unix.Unlink(path)
			return 0, errno
		}
	}
	return uintptr(fd), 0
}

func multiprocessingSemCloseHandle(handle uintptr) {
	_ = unix.Close(int(handle))
}

// multiprocessingSemValidateName leaves the namespace limit to the file
// system under /dev/shm.
func multiprocessingSemValidateName(name string) int {
	return 0
}
