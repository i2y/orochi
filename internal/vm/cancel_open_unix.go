//go:build darwin || linux

// The files that the C code of CPython opens and reads itself, and the locks
// of orochi, on the thread of a Run that can be cancelled (cancel.go): a FIFO
// or a device can wait, and the cancellation interrupts the wait.

package vm

import (
	"io"
	"os"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// fopen_file opens path with the flags flag for Py_fopen, in the sandbox of
// the interpreter of ts when it has one. It releases the GIL while it does,
// and fails with EINTR when the cancellation of the Run of ts interrupts it.
func fopen_file(ts *ThreadState, path string, flag int) (*os.File, error) {
	if fd, err, ours := programOpen(ts, path, flag); ours { // program_files.go
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(fd), path), nil
	}
	if ts.interp.sandbox == nil && ts.cancel == nil {
		_save := PyEval_SaveThread(ts)
		defer PyEval_RestoreThread(_save)
		return os.OpenFile(path, flag, 0o666)
	}
	var e eintr
	e.cancel, e.stage, e.pre = cancel_wait(ts)
	_save := PyEval_SaveThread(ts)
	defer PyEval_RestoreThread(_save)
	if sb := ts.interp.sandbox; sb != nil {
		fd, err := sandbox_open_intr(ts, e, sb, path, flag|unix.O_CLOEXEC, 0o666)
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(fd), path), nil
	}
	fd := intr_call(ts, e, intr_again, func() int {
		return posix_result_n[int](ts)(unix.Open(path, flag|unix.O_CLOEXEC, 0o666))
	})
	if fd < 0 {
		return nil, syscall.Errno(ts.errno)
	}
	return os.NewFile(uintptr(fd), path), nil
}

// read_file reads the file path as os.ReadFile does, also a FIFO or a
// device. It releases the GIL while it reads, and fails with EINTR when the
// cancellation of the Run of ts interrupts it.
func read_file(ts *ThreadState, path string) ([]byte, error) {
	if ts.cancel == nil {
		_save := PyEval_SaveThread(ts)
		defer PyEval_RestoreThread(_save)
		return os.ReadFile(path)
	}
	f, err := fopen_file(ts, path, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return read_all(ts, f)
}

// read_all reads what is left of f, a file of fopen_file, as io.ReadAll
// does. It releases the GIL while it reads, and fails with EINTR when the
// cancellation of the Run of ts interrupts it.
func read_all(ts *ThreadState, f *os.File) ([]byte, error) {
	_save := PyEval_SaveThread(ts)
	defer PyEval_RestoreThread(_save)
	if ts.cancel == nil {
		return io.ReadAll(f)
	}
	var data []byte
	e := cancel_wait_detached(ts)
	buf := make([]byte, 1<<16)
	for {
		n := read_intr(ts, e, int(f.Fd()), buf)
		switch {
		case n < 0:
			return nil, syscall.Errno(ts.errno)
		case n == 0:
			return data, nil
		}
		data = append(data, buf[:n]...)
	}
}

// write_file writes data to f, a file of fopen_file. It releases the GIL while
// it writes, and fails with EINTR when the cancellation of the Run of ts
// interrupts it.
func write_file(ts *ThreadState, f *os.File, data string) error {
	_save := PyEval_SaveThread(ts)
	defer PyEval_RestoreThread(_save)
	if ts.cancel == nil {
		_, err := f.WriteString(data)
		return err
	}
	e := cancel_wait_detached(ts)
	conn, err := f.SyscallConn()
	for buf := []byte(data); err == nil && len(buf) > 0; {
		n := 0
		err = conn.Write(func(fd uintptr) bool { // f keeps fd until it returns
			n = write_intr(ts, e, int(fd), buf)
			return true
		})
		switch {
		case n >= 0:
			buf = buf[n:]
		case ts.errno != EAGAIN: // another writer took the room of the pipe
			return syscall.Errno(ts.errno)
		}
	}
	return err
}

// lock_mutex locks mu, which another thread can hold for as long as a call
// in the kernel lasts, with the GIL released, and returns true; or false with
// the exception set when the cancellation of the Run of ts interrupts the
// wait.
func lock_mutex(ts *ThreadState, mu *sync.Mutex) bool {
	if mu.TryLock() {
		return true
	}
	var e eintr
	e.cancel, e.stage, e.pre = cancel_wait(ts)
	_save := PyEval_SaveThread(ts)
	locked := cancel_lock(ts, e, mu)
	attached := false
	defer func() {
		if locked && !attached {
			mu.Unlock() // the thread ends (runtime_end.go)
		}
	}()
	PyEval_RestoreThread(_save)
	attached = true
	if !locked {
		PyErr_CheckSignals(ts)
	}
	return locked
}

// open_regular opens the regular file path to read it, and fails for a file
// of another type, such as a FIFO, whose open or reads could wait.
func open_regular(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		unix.Close(fd)
		return nil, &os.PathError{Op: "open", Path: path, Err: unix.EINVAL}
	}
	return os.NewFile(uintptr(fd), path), nil
}
