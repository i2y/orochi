// Translates Parser/myreadline.c of CPython 3.14.6: PyOS_Readline, with
// which the tokenizer's interactive input (tok_underflow_interactive) and
// input() at a terminal read a line, PyOS_StdioReadline and my_fgets,
// which read it as the C library's fgets does, and PyOS_InputHook.
//
// orochi: how this differs from CPython:
//   - There is no readline module, so PyOS_ReadlineFunctionPointer is
//     always PyOS_StdioReadline: the line is read without editing, as
//     CPython reads it from a stdin or stdout that is not a terminal.
//   - C's FILE is a *bufio.Reader: C's stdin is cStdin (pymain.go), and
//     the tokenizer's file is its reader of fp. fgets reads from its
//     buffer; when the buffer is empty and the stream is C's stdin over a
//     file, it first waits until the descriptor is readable
//     (fd_wait_intr), a wait that a signal interrupts as it interrupts the
//     read(2) of C's fgets, the handlers of CPython having no SA_RESTART
//     (signalmodule_eintr.go). The other streams are read as they come,
//     and no signal interrupts them.
//   - The console of Windows is not there: the line read with ReadConsoleW
//     (HAVE_WINDOWS_CONSOLE_IO) and the Ctrl-C of my_fgets
//     (ERROR_OPERATION_ABORTED).

package vm

import (
	"bufio"
	"errors"
	"io"
	"math"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
)

// _PyOS_ReadlineTState is the thread state of the thread that reads a line
// in PyOS_Readline, nil when none does.
var _PyOS_ReadlineTState atomic.Pointer[ThreadState]

// _PyOS_ReadlineLock is held by the thread that reads a line.
var _PyOS_ReadlineLock sync.Mutex

// PyOS_InputHook is the hook that a GUI toolkit sets, to handle its events
// while the REPL waits for input; nil when none is set. my_fgets calls it
// before each read, and os._inputhook calls it. orochi: nothing sets it
// (there is no Tkinter).
var PyOS_InputHook func() int

// my_fgets reads a line of fp, at most size-1 bytes of it, as fgets does,
// for PyOS_StdioReadline, after a call of PyOS_InputHook; fd is the
// descriptor of the file of fp, which fgets waits for (-1: none). A read
// that a signal interrupted (EINTR) runs the signal handlers and reads
// again, unless one raised. It returns the bytes read and 0, or -1 at the
// end of the input, 1 when interrupted and -2 on an error. The caller does
// not hold the GIL.
func my_fgets(tstate *ThreadState, fp *bufio.Reader, fd int, size int) ([]byte, int) {
	for {
		if PyOS_InputHook != nil &&
			// GH-104668: See PyOS_ReadlineFunctionPointer's comment below...
			_Py_IsMainInterpreter(tstate.interp) {
			PyOS_InputHook()
		}

		tstate.errno = 0
		p, eof := fgets(tstate, fp, fd, size)
		if p != nil {
			return p, 0 /* No error */
		}
		err := tstate.errno
		if eof {
			return nil, -1 /* EOF */
		}
		if err == EINTR {
			PyEval_RestoreThread(tstate)
			s := PyErr_CheckSignals(tstate)
			PyEval_SaveThread(tstate)

			if s < 0 {
				return nil, 1
			}
			/* try again */
			continue
		}

		if _PyOS_InterruptOccurred(tstate) != 0 {
			return nil, 1 /* Interrupt */
		}
		return nil, -2 /* Error */
	}
}

// fgets is the C library's fgets(s, size, fp), the error and end-of-file
// flags of fp cleared first (clearerr): it reads at most size-1 bytes of
// fp, through the first newline, and returns them, also at the end of the
// input after some bytes. At the end of the input with no byte read it
// returns nil and true; on an error, nil with ts.errno set, the bytes read
// before it lost, as in C. When the buffer of fp is empty, it first waits
// until fd (not -1) is readable, which a signal whose action has no
// SA_RESTART interrupts: the read then fails with EINTR, as read(2) does.
func fgets(ts *ThreadState, fp *bufio.Reader, fd int, size int) ([]byte, bool) {
	e := eintr_start_restartable(ts)
	line := make([]byte, 0, min(size, 128))
	for len(line) < size-1 {
		if fd >= 0 && fp.Buffered() == 0 && fd_wait_readable(ts, e, fd) < 0 {
			return nil, false
		}
		c, err := fp.ReadByte()
		if err == io.EOF {
			if len(line) == 0 {
				return nil, true
			}
			break
		}
		if err != nil {
			ts.errno = fgets_errno(err)
			return nil, false
		}
		line = append(line, c)
		if c == '\n' {
			break
		}
	}
	return line, false
}

// fgets_errno returns the errno of err, an error of a read of fgets: the
// one it carries, else EIO.
func fgets_errno(err error) int {
	var errno syscall.Errno
	if errors.As(err, &errno) && errno != 0 {
		return int(errno)
	}
	return int(syscall.EIO)
}

// PyOS_StdioReadline reads a line of sys_stdin after writing prompt (NULL:
// none) to C's stderr, C's stdout sys_stdout flushed first, for
// PyOS_Readline, whose thread state, _PyOS_ReadlineTState, it reads in: it
// returns the line with its newline, the bytes that are left at the end of
// the input without one, or an empty line at the end of the input; false
// (C's NULL) when a signal interrupted the read, with the exception that
// its handler raised, and on an error. As C's code sees the line as a C
// string, the bytes after a NUL byte of each part that my_fgets reads are
// dropped. The caller does not hold the GIL.
func PyOS_StdioReadline(sys_stdin *bufio.Reader, sys_stdout io.Writer, prompt cstring) ([]byte, bool) {
	tstate := _PyOS_ReadlineTState.Load()
	if tstate == nil {
		panic("orochi: PyOS_StdioReadline outside PyOS_Readline")
	}

	cFlush(sys_stdout)
	stderr := sysConfigStderr(tstate.interp)
	if !prompt.isNULL() {
		_, _ = io.WriteString(stderr, prompt.s)
	}
	cFlush(stderr)

	fd := cStreamFileno(tstate, sys_stdin)
	n := 0
	var p []byte
	for {
		incr := 100
		if n > 0 {
			incr = n + 2
		}
		if incr > math.MaxInt32 {
			PyEval_RestoreThread(tstate)
			PyErr_SetString(tstate, PyExc_OverflowError, "input line too long")
			PyEval_SaveThread(tstate)
			return nil, false
		}
		chunk, err := my_fgets(tstate, sys_stdin, fd, incr)
		if err == 1 {
			// Interrupt
			return nil, false
		} else if err != 0 {
			// EOF or error
			break
		}
		p = append(p[:n], chunk[:cstrlen(chunk)]...)
		n = len(p)
		if n > 0 && p[n-1] == '\n' {
			break
		}
	}
	if p == nil {
		p = []byte{}
	}
	return p, true
}

// cstrlen is strlen of the bytes b: the number of bytes before the first
// NUL byte, or len(b).
func cstrlen(b []byte) int {
	for i, c := range b {
		if c == 0 {
			return i
		}
	}
	return len(b)
}

// cStreamFileno returns the descriptor of the file of the C stream fp for
// fgets to wait for: that of the run's standard input for C's stdin
// (cStdin) when it is an *os.File, -1 for the other streams.
func cStreamFileno(ts *ThreadState, fp *bufio.Reader) int {
	if !isCStdin(ts, fp) {
		return -1
	}
	if f, ok := cStreamFile(ts, fp).(*os.File); ok && f != nil {
		return int(f.Fd())
	}
	return -1
}

// PyOS_Readline writes prompt (NULL: none) and reads a line of the C
// stream sys_stdin, for the tokenizer's interactive input and input():
// the line with its newline, an empty line at the end of the input, or
// false (C's NULL) with an exception set when a signal interrupted the
// read and its handler raised, and with none when the read failed (input()
// raises KeyboardInterrupt then). sys_stdout is C's stdout, which is
// flushed first. A thread that is reading a line cannot read another:
// RuntimeError. orochi: PyOS_ReadlineFunctionPointer is always
// PyOS_StdioReadline (see the top of the file), so the terminal test of
// CPython, which chooses between the two, is left out.
func PyOS_Readline(ts *ThreadState, sys_stdin *bufio.Reader, sys_stdout io.Writer, prompt cstring) ([]byte, bool) {
	tstate := ts
	if _PyOS_ReadlineTState.Load() == tstate {
		PyErr_SetString(ts, PyExc_RuntimeError, "can't re-enter readline")
		return nil, false
	}

	// GH-123321: We need to acquire the lock before setting
	// _PyOS_ReadlineTState, otherwise the variable may be nullified by a
	// different thread.
	// orochi: the cancellation of the Run of ts interrupts the wait.
	if !lock_mutex(ts, &_PyOS_ReadlineLock) {
		return nil, false
	}
	// orochi: deferred, as the lock is the process's, and the thread can end
	// when it takes the GIL (runtime_end.go).
	defer func() {
		_PyOS_ReadlineTState.Store(nil)
		_PyOS_ReadlineLock.Unlock()
	}()
	_save := PyEval_SaveThread(ts)
	_PyOS_ReadlineTState.Store(tstate)
	rv, ok := PyOS_StdioReadline(sys_stdin, sys_stdout, prompt)
	PyEval_RestoreThread(_save)

	return rv, ok
}
