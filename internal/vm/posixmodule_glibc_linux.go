// The version of the system's GNU C library, for os.confstr.
//
// orochi: orochi's linux binary does not link a C library, but Python code
// asks for the version of the system's to choose binaries that run there
// (platform.libc_ver, the manylinux tags of pip). It is read from the
// library itself: libc.so.6 lies beside the program interpreter of the
// system's programs, or in /lib64 where that is the folder of the 64-bit
// libraries, and has the results of confstr as strings. A system
// without it (Alpine, a container with nothing but orochi) has no such
// names, as in a CPython built there.

package vm

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
)

// The names of the version (<unistd.h>).
const (
	csGNU_LIBC_VERSION       = 2
	csGNU_LIBPTHREAD_VERSION = 3
)

// glibc_loaders are the program interpreters of the GNU C library in the
// ABI of each architecture.
var glibc_loaders = map[string]string{
	"amd64": "/lib64/ld-linux-x86-64.so.2",
	"arm64": "/lib/ld-linux-aarch64.so.1",
}

// glibc_path is the path of the system's libc.so.6, or "" when there is
// none.
var glibc_path = sync.OnceValue(func() string { return glibc_find(glibc_loaders[runtime.GOARCH], "/lib64") })

// glibc_find is the path of the libc.so.6 of the program interpreter
// loader, or "" when there is none: beside the loader (Debian, Ubuntu), or
// in lib64 (Red Hat's systems on arm64, whose loader is in /lib as the ABI
// says, and whose 64-bit libraries are in /lib64).
func glibc_find(loader, lib64 string) string {
	loader, err := filepath.EvalSymlinks(loader)
	if err != nil {
		return ""
	}
	// platform.libc_ver searches the executable for this name when the system
	// has no version: it must not be in orochi's as one string.
	name := strings.Join([]string{"libc", "so", "6"}, ".")
	for _, dir := range [...]string{filepath.Dir(loader), lib64} {
		path := filepath.Join(dir, name)
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

// glibc_versions are the values of CS_GNU_LIBC_VERSION and
// CS_GNU_LIBPTHREAD_VERSION, such as "glibc 2.39" and "NPTL 2.39", or ""
// when the library does not have them. The file is read once, at the first
// call.
var glibc_versions = sync.OnceValue(func() [2]string {
	path := glibc_path()
	if path == "" {
		return [2]string{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return [2]string{}
	}
	return glibc_version_strings(data)
})

// glibc_version_strings finds the values in the contents of libc.so.6.
func glibc_version_strings(data []byte) (versions [2]string) {
	for i, name := range [2]string{"glibc", "NPTL"} {
		m := regexp.MustCompile(`\x00(` + name + ` [0-9]+(?:\.[0-9]+)+)\x00`).FindSubmatch(data)
		if m != nil {
			versions[i] = string(m[1])
		}
	}
	return versions
}
