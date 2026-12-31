//go:build unix

package embedprog

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
)

// Own returns the program in the executable that runs, and nil when there is
// none. The memory of its Zip is the executable's file, which stays mapped.
func Own() (*Program, error) {
	size := binary.LittleEndian.Uint64(place[40:])
	if size == 0 {
		return nil, nil
	}
	offset := binary.LittleEndian.Uint64(place[32:])
	var first error
	for _, path := range ownPaths() {
		data, err := mapPart(path, offset, size)
		if err == nil {
			var p *Program
			if p, err = open(&place, data); err == nil {
				return p, nil
			}
		}
		if first == nil {
			first = fmt.Errorf("the Python program of this executable is not in its file any more, which was cut off, stripped or replaced (%s: %w)", path, err)
		}
	}
	if first == nil {
		first = errors.New("the Python program of this executable cannot be read: its file is not known")
	}
	return nil, first
}

// ownPaths returns the names that the file of the running executable may have.
// The id tells whether a file is the right one.
func ownPaths() []string {
	var paths []string
	if runtime.GOOS == "linux" {
		// The file itself, also when it has been renamed or removed.
		paths = append(paths, "/proc/self/exe")
	}
	if path, err := os.Executable(); err == nil {
		paths = append(paths, path)
	}
	if len(os.Args) != 0 {
		// Without /proc, in a chroot for example.
		if path, err := exec.LookPath(os.Args[0]); err == nil {
			paths = append(paths, path)
		}
	}
	return paths
}

// mapPart maps size bytes at offset of a file. No descriptor stays open.
func mapPart(path string, offset, size uint64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if end := uint64(info.Size()); !info.Mode().IsRegular() || offset > end || size > end-offset {
		return nil, errors.New("the file ends before it")
	}
	// The page size of the running kernel, which is larger than that of the
	// machine that wrote the file on some systems for arm64.
	page := uint64(os.Getpagesize())
	start := offset / page * page
	data, err := syscall.Mmap(int(f.Fd()), int64(start), int(offset-start+size), syscall.PROT_READ, syscall.MAP_PRIVATE)
	if err != nil {
		return nil, err
	}
	return data[offset-start:], nil
}
