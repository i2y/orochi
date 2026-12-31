package progfiles

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// errNotRegular is the error of Open for a folder, a FIFO, a socket or a
// device.
var errNotRegular = errors.New("not a regular file")

// Open opens the regular file at path. Anything else is an error, and no FIFO
// keeps Open waiting for a writer: not one that is there, and not one that
// takes the place of a file after a look at it, as Open does not wait and looks
// again at what it has opened.
func Open(path string) (*os.File, fs.FileInfo, error) {
	notRegular := &fs.PathError{Op: "open", Path: path, Err: errNotRegular}
	if info, err := os.Stat(path); err != nil {
		return nil, nil, err
	} else if !info.Mode().IsRegular() {
		return nil, nil, notRegular // opening a device can have effects
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = notRegular
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// ReadFile returns the content of the regular file at path (Open).
func ReadFile(path string) ([]byte, fs.FileInfo, error) {
	f, info, err := Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	data := bytes.NewBuffer(make([]byte, 0, info.Size()+bytes.MinRead))
	if _, err := data.ReadFrom(f); err != nil {
		return nil, nil, err
	}
	return data.Bytes(), info, nil
}
