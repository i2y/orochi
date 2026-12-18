//go:build !unix && !windows

package stdfds

import (
	"errors"
	"os"
)

// Protect is not implemented on this platform.
func Protect() (stdin, stdout *os.File, err error) {
	return nil, nil, errors.New("standard-descriptor protection is not implemented on this platform")
}
