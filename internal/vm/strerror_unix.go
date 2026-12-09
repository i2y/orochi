//go:build unix

package vm

import (
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// strerror returns the message of the C library for errno, as strerror(3)
// does on darwin and on linux with glibc, which CPython's error messages
// show. orochi: Go's syscall package holds the platform's messages with
// their first letter lowered (by mkerrors.sh, unless the second letter is
// a capital): this undoes that, and adds what Go's table lacks.
func strerror(errno int) string {
	if s, ok := strerrorExtra(errno); ok {
		return s
	}
	s := syscall.Errno(errno).Error()
	if strings.HasPrefix(s, "errno ") {
		if runtime.GOOS == "darwin" {
			return "Unknown error: " + strconv.Itoa(errno)
		}
		return "Unknown error " + strconv.Itoa(errno)
	}
	if len(s) >= 2 && 'a' <= s[0] && s[0] <= 'z' && 'a' <= s[1] && s[1] <= 'z' {
		return string(s[0]-'a'+'A') + s[1:]
	}
	return s
}

// strerrorExtra returns the C library's messages that Go's table does not
// have.
func strerrorExtra(errno int) (string, bool) {
	switch runtime.GOOS {
	case "darwin":
		switch errno {
		case 0:
			return "Undefined error: 0", true
		case 107: // ENOTCAPABLE (macOS 11)
			return "Capabilities insufficient", true
		}
	case "linux":
		if errno == 0 {
			return "Success", true
		}
	}
	return "", false
}
