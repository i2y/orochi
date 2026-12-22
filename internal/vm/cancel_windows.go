//go:build windows

package vm

import (
	"io"
	"os"
	"sync"
)

// cancelHub wakes the waits of the thread of a cancellation (cancel.go):
// none on Windows, whose waits nothing interrupts (signalmodule_windows.go
// has no interruption of a wait). The interrupt is raised when the wait
// returns.
type cancelHub struct{}

type endingPipe struct{}

func (p *endingPipe) finish() {}

func (h *cancelHub) share(interp *Interpreter) {}

func (h *cancelHub) init(ts *ThreadState) {}

// event returns nil, a channel that is never ready.
func (h *cancelHub) event() <-chan struct{} { return nil }

func (h *cancelHub) wake() {}

func (h *cancelHub) close() {}

// fopen_file opens path with the flags flag for Py_fopen.
func fopen_file(ts *ThreadState, path string, flag int) (*os.File, error) {
	_save := PyEval_SaveThread(ts)
	defer PyEval_RestoreThread(_save)
	if sb := ts.interp.sandbox; sb != nil {
		return sb.openFile(path) // fails
	}
	return os.OpenFile(path, flag, 0o666)
}

// read_file reads the file path.
func read_file(ts *ThreadState, path string) ([]byte, error) {
	_save := PyEval_SaveThread(ts)
	defer PyEval_RestoreThread(_save)
	return os.ReadFile(path)
}

// read_all reads what is left of f.
func read_all(ts *ThreadState, f *os.File) ([]byte, error) {
	_save := PyEval_SaveThread(ts)
	defer PyEval_RestoreThread(_save)
	return io.ReadAll(f)
}

// write_file writes data to f.
func write_file(ts *ThreadState, f *os.File, data string) error {
	_save := PyEval_SaveThread(ts)
	defer PyEval_RestoreThread(_save)
	_, err := f.WriteString(data)
	return err
}

// lock_mutex locks mu with the GIL released, and returns true.
func lock_mutex(ts *ThreadState, mu *sync.Mutex) bool {
	if !mu.TryLock() {
		_save := PyEval_SaveThread(ts)
		mu.Lock()
		attached := false
		defer func() {
			if !attached {
				mu.Unlock() // the thread ends (runtime_end.go)
			}
		}()
		PyEval_RestoreThread(_save)
		attached = true
	}
	return true
}

// open_regular opens the file path to read it.
func open_regular(path string) (*os.File, error) { return os.Open(path) }
