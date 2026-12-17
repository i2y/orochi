//go:build !unix && !windows

package main

import (
	"errors"
	"os"
)

func protectStandardFDs() (stdin, stdout *os.File, err error) {
	return nil, nil, errors.New("standard-descriptor protection is not implemented on this platform")
}
