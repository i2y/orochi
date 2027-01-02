// The sandbox (sandbox.go) is not implemented on Windows: NewSandbox
// fails, so that an interpreter never runs with a sandbox it does not
// enforce.

package vm

import (
	"errors"
	"os"
)

// sandboxFiles is the file part of a sandbox; Windows has none.
type sandboxFiles struct{}

func (f *sandboxFiles) init(code, read, write []string) error {
	return errors.New("orochi: the sandbox is not implemented on windows")
}

func (f *sandboxFiles) close() {}

func (f *sandboxFiles) keep() bool { return false }

func (f *sandboxFiles) unkeep() {}

func (sb *Sandbox) readFile(path string) ([]byte, error) {
	return nil, errors.New("orochi: the sandbox is not implemented on windows")
}

// readRegularFile reads the regular file at path, of limit bytes at most:
// a source line that PyErr_FormatExceptionNoCode shows.
func readRegularFile(ts *ThreadState, path string, limit int64) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > limit {
		return nil, errors.New("orochi: not a regular file, or too large")
	}
	return os.ReadFile(path)
}

// Open stands for the open of the sandbox, which Windows does not have.
func (sb *Sandbox) Open(path string, flags int, mode uint32) (int, error) {
	return -1, errors.New("orochi: the sandbox is not implemented on windows")
}

// CheckFdChange stands for the check of the sandbox, which Windows does
// not have.
func (sb *Sandbox) CheckFdChange(fd int) error {
	return errors.New("orochi: the sandbox is not implemented on windows")
}

func (sb *Sandbox) openFile(path string) (*os.File, error) {
	return nil, errors.New("orochi: the sandbox is not implemented on windows")
}

func (sb *Sandbox) exists(path string, follow bool) error {
	return errors.New("orochi: the sandbox is not implemented on windows")
}

func (sb *Sandbox) CheckPath(path string, write bool) error {
	return errors.New("orochi: the sandbox is not implemented on windows")
}

func (sb *Sandbox) SQLiteFile(path string, write bool) error {
	return errors.New("orochi: the sandbox is not implemented on windows")
}

func sbCloseFd(fd int) error {
	return errors.New("orochi: the sandbox is not implemented on windows")
}

func sbValidFd(fd int) error {
	return errors.New("orochi: the sandbox is not implemented on windows")
}

func descriptorIsTerminal(fd int) bool { return false }
