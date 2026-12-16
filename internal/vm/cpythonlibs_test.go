package vm

// Some differential tests compare what CPython shows through a C library
// whose results change between the library's versions: OpenSSL's errors,
// alerts, cipher rules and digest names, SQLite's limits, liblzma's
// accounting of memory. orochi's results are those of OpenSSL 3.6, SQLite
// 3.54 and liblzma 5.8 (README.md, DESIGN.md); the reference CPython shows
// those of the versions it links, which are older in setup-python's CPython
// 3.14.6 for Ubuntu 24.04 (OpenSSL 3.0, SQLite 3.45, liblzma 5.4). Those
// results are compared only where the reference's version has orochi's
// results, as CPython's own tests check the versions of the libraries
// (test.support.requires_openssl_version and the like); the rest of each
// test runs with any version. The versions where the results changed were
// checked with the libraries' releases.

import (
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// refLibVersions are the versions of the C libraries of the reference
// CPython: OpenSSL's major, minor and patch numbers (OPENSSL_VERSION_INFO
// keeps the patch of OpenSSL 3 in its fourth item), sqlite3.sqlite_version_info, and
// liblzma's lzma_version_number, which the program reads with ctypes from
// the library that _lzma uses (zeros where it cannot).
type refLibVersions struct {
	OpenSSL, SQLite, LZMA [3]int
}

const refLibsProgram = `import ssl, sqlite3
v = ssl.OPENSSL_VERSION_INFO
print(*(v[:2] + v[3:4] if v[0] >= 3 else v[:3]))
print(*sqlite3.sqlite_version_info)
try:
    import ctypes, _lzma
    f = ctypes.CDLL(_lzma.__file__).lzma_version_number
    f.restype = ctypes.c_uint32
    n = f()
    print(n // 10000000, n // 10000 % 1000, n // 10 % 1000)
except Exception:
    print(0, 0, 0)
`

var refLibs struct {
	once sync.Once
	v    refLibVersions
	err  error
}

// cpythonLibVersions returns the versions of the C libraries of the
// reference CPython, skipping the test when there is no reference.
func cpythonLibVersions(t testing.TB) refLibVersions {
	t.Helper()
	path := cpython(t)
	refLibs.once.Do(func() {
		cmd := exec.Command(path, "-I", "-B", "-c", refLibsProgram)
		cmd.Env = cpytest.Env()
		out, err := cmd.Output()
		if err != nil {
			refLibs.err = fmt.Errorf("%s: %v", path, err)
			return
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		vs := []*[3]int{&refLibs.v.OpenSSL, &refLibs.v.SQLite, &refLibs.v.LZMA}
		if len(lines) != len(vs) {
			refLibs.err = fmt.Errorf("%s printed %q", path, out)
			return
		}
		for i, line := range lines {
			if _, err := fmt.Sscan(line, &vs[i][0], &vs[i][1], &vs[i][2]); err != nil {
				refLibs.err = fmt.Errorf("%s printed %q: %v", path, line, err)
				return
			}
		}
	})
	if refLibs.err != nil {
		t.Fatal(refLibs.err)
	}
	return refLibs.v
}

// refLibsPrelude is the start of a program whose results depend on the
// version of a library: it defines REF_OPENSSL, REF_SQLITE and REF_LZMA,
// the reference's versions as tuples of three ints, which the program
// compares to the version where the results changed. orochi runs the same
// program, so both print the same lines.
func refLibsPrelude(t testing.TB) string {
	t.Helper()
	v := cpythonLibVersions(t)
	tuple := func(x [3]int) string { return fmt.Sprintf("(%d, %d, %d)", x[0], x[1], x[2]) }
	return fmt.Sprintf("REF_OPENSSL = %s\nREF_SQLITE = %s\nREF_LZMA = %s\n",
		tuple(v.OpenSSL), tuple(v.SQLite), tuple(v.LZMA))
}

// requireRefOpenSSL skips a test whose results are all those of OpenSSL
// major.minor and later, where the reference's OpenSSL is older: why says
// what changed there.
func requireRefOpenSSL(t *testing.T, major, minor int, why string) {
	t.Helper()
	v := cpythonLibVersions(t).OpenSSL
	if v[0] < major || v[0] == major && v[1] < minor {
		t.Skipf("the reference links OpenSSL %d.%d.%d: %s in OpenSSL %d.%d, and orochi's results are those of OpenSSL 3.6",
			v[0], v[1], v[2], why, major, minor)
	}
}
