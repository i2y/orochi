//go:build darwin || linux

package vm

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"weak"

	"golang.org/x/sys/unix"

	"github.com/i2y/orochi/internal/cpytest"
)

// fileutilsPipe returns the descriptors of a new pipe, closed when the test
// ends.
func fileutilsPipe(t *testing.T) (int, int) {
	t.Helper()
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Close(p[0]); unix.Close(p[1]) })
	return p[0], p[1]
}

// fileutilsExc returns the exception that is set as CPython's
// type(e).__name__ + ": " + str(e), clearing it, or "" when none is set.
func fileutilsExc(t *testing.T, ts *ThreadState) string {
	t.Helper()
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		return ""
	}
	s := mustOK(t, ts, PyObject_Str(ts, exc))
	return _PyType_Name(Py_TYPE(exc)) + ": " + asStr(s).goString()
}

// fileutilsPython returns CPython 3.15 when there is one, else the
// python3 of PATH, for probes of the C library that only need ctypes.
func fileutilsPython(t *testing.T) string {
	t.Helper()
	path := os.Getenv("OROCHI_CPYTHON")
	if path == "" {
		path = "/opt/homebrew/bin/python3"
	}
	if _, err := os.Stat(path); err == nil {
		return path
	}
	path, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	return path
}

// fileutilsRun runs the Python source src with python and the environment
// env alone (as env -i does), and returns its standard output.
func fileutilsRun(t *testing.T, python string, env []string, src string, args ...string) string {
	t.Helper()
	cmd := exec.Command(python, append([]string{"-I", "-c", src}, args...)...)
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v\n%s", python, err, out)
	}
	return string(out)
}

// fileutilsCompare fails the test when the lines of got and want differ.
func fileutilsCompare(t *testing.T, what, got, want string) {
	t.Helper()
	g := strings.Split(got, "\n")
	w := strings.Split(want, "\n")
	bad := 0
	for i := 0; i < max(len(g), len(w)); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			t.Errorf("%s, line %d:\n got %s\nwant %s", what, i+1, gl, wl)
			if bad++; bad == 10 {
				return
			}
		}
	}
}

func TestFileutilsReadWrite(t *testing.T) {
	ts := newInitializedThreadState(t)
	r, w := fileutilsPipe(t)
	if n := _Py_write(ts, w, []byte("hello")); n != 5 {
		t.Fatalf("_Py_write: %d %s", n, fileutilsExc(t, ts))
	}
	if n := _Py_write_noraise(ts, w, []byte(", world")); n != 7 {
		t.Fatalf("_Py_write_noraise: %d", n)
	}
	buf := make([]byte, 64)
	if n := _Py_read(ts, r, buf); n != 12 || string(buf[:n]) != "hello, world" {
		t.Fatalf("_Py_read: %d %q", n, buf[:max(n, 0)])
	}

	// A file opened by _Py_open: non-inheritable, read to its end.
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	fd := _Py_open(ts, path, unix.O_RDONLY)
	if fd < 0 {
		t.Fatalf("_Py_open: %s", fileutilsExc(t, ts))
	}
	defer unix.Close(fd)
	if flags, _ := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); flags&unix.FD_CLOEXEC == 0 {
		t.Errorf("_Py_open made an inheritable descriptor")
	}
	if n := _Py_read(ts, fd, buf); n != 4 || string(buf[:n]) != "data" {
		t.Errorf("_Py_read of the file: %d %q", n, buf[:max(n, 0)])
	}
	if n := _Py_read(ts, fd, buf); n != 0 {
		t.Errorf("_Py_read at the end of the file: %d", n)
	}
	if fd := _Py_open_noraise(ts, path, unix.O_RDONLY); fd < 0 {
		t.Errorf("_Py_open_noraise: %d", ts.errno)
	} else {
		unix.Close(fd)
	}
	if _Py_open_cloexec_works != 1 {
		t.Errorf("_Py_open_cloexec_works = %d", _Py_open_cloexec_works)
	}

	// _Py_wfopen and _Py_fopen_obj.
	f := _Py_wfopen(ts, path, "r")
	if f == nil {
		t.Fatalf("_Py_wfopen: errno %d", ts.errno)
	}
	if flags, _ := unix.FcntlInt(f.Fd(), unix.F_GETFD, 0); flags&unix.FD_CLOEXEC == 0 {
		t.Errorf("_Py_wfopen made an inheritable descriptor")
	}
	if Py_fclose(ts, f) != 0 {
		t.Errorf("Py_fclose: errno %d", ts.errno)
	}
	if f := _Py_wfopen(ts, path, "q"); f != nil || ts.errno != int(unix.EINVAL) {
		t.Errorf("_Py_wfopen with mode q: %v, errno %d", f, ts.errno)
	}
}

// fileutilsErrorsPy does with os what TestFileutilsErrors does with the
// functions of fileutils.go that os calls.
const fileutilsErrorsPy = `
import os
def exc(f):
    try:
        r = f()
    except Exception as e:
        return type(e).__name__ + ": " + str(e)
    return repr(r)
r, bad = os.pipe()
os.close(bad)
print(exc(lambda: os.read(bad, 1)))
print(exc(lambda: os.write(bad, b"x")))
print(exc(lambda: os.dup(bad)))
print(exc(lambda: os.get_inheritable(bad)))
print(exc(lambda: os.set_inheritable(bad, True)))
print(exc(lambda: os.set_inheritable(bad, False)))
print(exc(lambda: os.get_blocking(bad)))
print(exc(lambda: os.set_blocking(bad, False)))
print(exc(lambda: os.device_encoding(bad)))
r2, w2 = os.pipe()
os.set_blocking(r2, False)
print(os.get_blocking(r2))
print(exc(lambda: os.read(r2, 10)))
os.set_blocking(w2, False)
try:
    while True:
        os.write(w2, b"x" * 65536)
except BlockingIOError as e:
    print(type(e).__name__ + ": " + str(e))
os.set_blocking(r2, True)
print(os.get_blocking(r2))
print(os.sysconf("SC_CLK_TCK"))
`

// fileutilsHaveCPython reports whether cpython(t) finds CPython 3.15,
// without skipping the test.
func fileutilsHaveCPython(t *testing.T) bool {
	_, ok := cpytest.Lookup()
	return ok
}

func TestFileutilsErrors(t *testing.T) {
	// The comparison with CPython needs CPython 3.15; the rest does not.
	want := ""
	haveCPython := fileutilsHaveCPython(t)
	if haveCPython {
		want = runCPython(t, fileutilsErrorsPy)
	}

	ts := newInitializedThreadState(t)
	var b strings.Builder
	out := func(res int) {
		if e := fileutilsExc(t, ts); e != "" {
			fmt.Fprintln(&b, e)
		} else {
			fmt.Fprintln(&b, res)
		}
	}
	// A descriptor that is not open (the Python closes one).
	bad := 999999
	buf := make([]byte, 10)
	out(_Py_read(ts, bad, buf[:1]))
	if ts.errno != int(unix.EBADF) {
		t.Errorf("_Py_read: errno %d", ts.errno)
	}
	out(_Py_write(ts, bad, []byte("x")))
	out(_Py_dup(ts, bad))
	out(_Py_get_inheritable(ts, bad))
	out(_Py_set_inheritable(ts, bad, 1, nil))
	out(_Py_set_inheritable(ts, bad, 0, nil))
	out(_Py_get_blocking(ts, bad))
	out(_Py_set_blocking(ts, bad, 0))
	if v := _Py_device_encoding(ts, bad); !Is(v, Py_None) {
		t.Errorf("_Py_device_encoding: %s", reprOf(t, ts, v))
	}
	fmt.Fprintln(&b, "None")

	r2, w2 := fileutilsPipe(t)
	_Py_set_blocking(ts, r2, 0)
	fmt.Fprintln(&b, map[int]string{0: "False", 1: "True"}[_Py_get_blocking(ts, r2)])
	out(_Py_read(ts, r2, buf))
	if ts.errno != int(unix.EAGAIN) {
		t.Errorf("_Py_read of an empty non-blocking pipe: errno %d", ts.errno)
	}
	_Py_set_blocking(ts, w2, 0)
	for _Py_write(ts, w2, make([]byte, 65536)) > 0 {
	}
	out(-1)
	_Py_set_blocking(ts, r2, 1)
	fmt.Fprintln(&b, map[int]string{0: "False", 1: "True"}[_Py_get_blocking(ts, r2)])
	var ticks int64
	if _Py_GetTicksPerSecond(&ticks) != 0 {
		t.Error("_Py_GetTicksPerSecond failed")
	}
	fmt.Fprintln(&b, ticks)
	if haveCPython {
		fileutilsCompare(t, "errors", b.String(), want)
	}

	// The functions that do not raise set errno only.
	if n := _Py_write_noraise(ts, bad, []byte("x")); n != -1 || ts.errno != int(unix.EBADF) || PyErr_Occurred(ts) != nil {
		t.Errorf("_Py_write_noraise: %d, errno %d", n, ts.errno)
	}
	if n := _Py_set_inheritable_async_safe(ts, bad, 1, nil); n != -1 || ts.errno != int(unix.EBADF) || PyErr_Occurred(ts) != nil {
		t.Errorf("_Py_set_inheritable_async_safe: %d, errno %d", n, ts.errno)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if fd := _Py_open_noraise(ts, missing, unix.O_RDONLY); fd != -1 || ts.errno != int(unix.ENOENT) || PyErr_Occurred(ts) != nil {
		t.Errorf("_Py_open_noraise: %d, errno %d", fd, ts.errno)
	}
	_Py_open(ts, missing, unix.O_RDONLY)
	if got, want := fileutilsExc(t, ts), "FileNotFoundError: [Errno 2] No such file or directory: '"+missing+"'"; got != want {
		t.Errorf("_Py_open: %s, want %s", got, want)
	}
	var st _Py_stat_struct
	if _Py_fstat_noraise(ts, bad, &st) != -1 || ts.errno != int(unix.EBADF) {
		t.Errorf("_Py_fstat_noraise: errno %d", ts.errno)
	}
	_Py_fstat(ts, bad, &st)
	if got := fileutilsExc(t, ts); got != "OSError: [Errno 9] Bad file descriptor" {
		t.Errorf("_Py_fstat: %s", got)
	}
	if _Py_IsValidFD(ts, bad) != 0 || _Py_IsValidFD(ts, -1) != 0 || _Py_IsValidFD(ts, r2) == 0 {
		t.Error("_Py_IsValidFD")
	}
}

func TestFileutilsInheritable(t *testing.T) {
	ts := newInitializedThreadState(t)
	r, _ := fileutilsPipe(t)
	cloexec := func(fd int) bool {
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		if err != nil {
			t.Fatal(err)
		}
		return flags&unix.FD_CLOEXEC != 0
	}
	for _, inheritable := range []int{1, 0, 0, 1} {
		if _Py_set_inheritable(ts, r, inheritable, nil) != 0 {
			t.Fatal(fileutilsExc(t, ts))
		}
		if cloexec(r) == (inheritable == 1) || _Py_get_inheritable(ts, r) != inheritable {
			t.Errorf("inheritable %d: FD_CLOEXEC %v", inheritable, cloexec(r))
		}
		if _Py_set_inheritable_async_safe(ts, r, 1-inheritable, nil) != 0 || _Py_get_inheritable(ts, r) != 1-inheritable {
			t.Errorf("_Py_set_inheritable_async_safe(%d)", 1-inheritable)
		}
	}

	// atomic_flag_works: -1 learns whether the descriptor was made
	// non-inheritable; 1 leaves the descriptor as it is.
	var works int32 = -1
	unix.CloseOnExec(r)
	if _Py_set_inheritable(ts, r, 0, &works) != 0 || works != 1 {
		t.Errorf("atomic_flag_works %d", works)
	}
	_Py_set_inheritable(ts, r, 1, nil)
	if _Py_set_inheritable(ts, r, 0, &works) != 0 || !(_Py_get_inheritable(ts, r) == 1) {
		t.Error("atomic_flag_works 1 changed the descriptor")
	}
	works = -1
	if _Py_set_inheritable(ts, r, 0, &works) != 0 || works != 0 || cloexec(r) != true {
		t.Errorf("atomic_flag_works -1 of an inheritable descriptor: %d", works)
	}

	dup := _Py_dup(ts, r)
	if dup < 0 {
		t.Fatal(fileutilsExc(t, ts))
	}
	defer unix.Close(dup)
	if !cloexec(dup) {
		t.Error("_Py_dup made an inheritable descriptor")
	}
}

func TestFileutilsFstat(t *testing.T) {
	ts := newInitializedThreadState(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	if err := os.WriteFile(path, []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, _ := fileutilsPipe(t)
	for _, c := range []struct {
		path string
		mode uint32
	}{{path, unix.S_IFREG}, {dir, unix.S_IFDIR}, {"", unix.S_IFIFO}} {
		fd := r
		if c.path != "" {
			var err error
			if fd, err = unix.Open(c.path, unix.O_RDONLY, 0); err != nil {
				t.Fatal(err)
			}
			defer unix.Close(fd)
		}
		var st _Py_stat_struct
		if _Py_fstat(ts, fd, &st) != 0 {
			t.Fatal(fileutilsExc(t, ts))
		}
		if uint32(st.Mode)&unix.S_IFMT != c.mode {
			t.Errorf("%q: mode %o", c.path, st.Mode)
		}
		if c.mode == unix.S_IFREG && st.Size != 5 {
			t.Errorf("size %d", st.Size)
		}
	}

	var st unix.Stat_t
	if _Py_stat(ts, PyUnicode_FromString(path), &st) != 0 || st.Size != 5 {
		t.Errorf("_Py_stat: %d", st.Size)
	}
	if res := _Py_stat(ts, PyUnicode_FromString(filepath.Join(dir, "missing")), &st); res != -1 || ts.errno != int(unix.ENOENT) {
		t.Errorf("_Py_stat of a missing file: %d, errno %d", res, ts.errno)
	}
	_Py_stat(ts, PyUnicode_FromString("a\x00b"), &st)
	if got := fileutilsExc(t, ts); got != "ValueError: embedded null byte" {
		t.Errorf("_Py_stat with a null character: %s", got)
	}
	if _Py_wstat(ts, path, &st) != 0 || st.Size != 5 {
		t.Errorf("_Py_wstat: %d", st.Size)
	}
}

func TestFileutilsBigCounts(t *testing.T) {
	ts := newInitializedThreadState(t)
	// A buffer of 2 GiB and a page that is only reserved: darwin's read()
	// and write() fail with EINVAL for more than INT_MAX bytes, so these
	// work only when the counts are clamped to _PY_READ_MAX and
	// _PY_WRITE_MAX.
	var size uint64 = 1<<31 + 4096
	if uint64(int(size)) != size {
		t.Skip("a 32-bit address space")
	}
	huge, err := unix.Mmap(-1, 0, int(size), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_ANON|unix.MAP_PRIVATE)
	if err != nil {
		t.Skip(err)
	}
	defer unix.Munmap(huge)
	r, w := fileutilsPipe(t)
	unix.Write(w, []byte("hello"))
	if n := _Py_read(ts, r, huge); n != 5 || string(huge[:5]) != "hello" {
		t.Errorf("_Py_read: %d %s", n, fileutilsExc(t, ts))
	}
	_Py_set_blocking(ts, w, 0)
	if n := _Py_write(ts, w, huge); n <= 0 {
		t.Errorf("_Py_write: %d %s", n, fileutilsExc(t, ts))
	}
	if _PY_READ_MAX != INT_MAX && runtime.GOOS == "darwin" {
		t.Errorf("_PY_READ_MAX = %d", _PY_READ_MAX)
	}
}

func TestFileutilsMisc(t *testing.T) {
	// _Py_closerange closes the descriptors of the range only.
	r, w := fileutilsPipe(t)
	for i := 900; i < 904; i++ {
		src := r
		if i%2 == 1 {
			src = w
		}
		if err := unix.Dup2(src, i); err != nil {
			t.Skip(err)
		}
	}
	defer unix.Close(903)
	_Py_closerange(900, 902)
	for i := 900; i < 904; i++ {
		_, err := unix.FcntlInt(uintptr(i), unix.F_GETFD, 0)
		if (err == nil) != (i == 903) {
			t.Errorf("descriptor %d: %v", i, err)
		}
	}

	// The paths.
	for _, c := range []struct{ dir, rel, want string }{
		{"/a/b", "c", "/a/b/c"}, {"/a/b/", "c", "/a/b/c"}, {"", "c", "c"},
		{"/", "c", "/c"}, {"ab", "c", "ab/c"},
		// A directory of one character gets no separator, as in C.
		{"\u00e9", "\U0001f600", "\u00e9\U0001f600"}, {"a", "b", "ab"},
	} {
		if got := _Py_join_relfile(c.dir, c.rel); got == nil || *got != c.want {
			t.Errorf("_Py_join_relfile(%q, %q) = %v, want %q", c.dir, c.rel, got, c.want)
		}
	}
	buffer := "/a"
	if _Py_add_relfile(&buffer, "b", 5) != 0 || buffer != "/a/b" {
		t.Errorf("_Py_add_relfile: %q", buffer)
	}
	if _Py_add_relfile(&buffer, "cd", 6) != -1 {
		t.Error("_Py_add_relfile beyond bufsize")
	}
	for path, want := range map[string]int{"/a/bc": 3, "abc": 0, "/abc": 0, "a/": 2, "\u00e9/x": 2} {
		if got := _Py_find_basename(path); got != want {
			t.Errorf("_Py_find_basename(%q) = %d, want %d", path, got, want)
		}
	}
	if !_PyIsSelectable_fd(1023) || _PyIsSelectable_fd(1024) || _PyIsSelectable_fd(-1) {
		t.Error("_PyIsSelectable_fd")
	}
	if _Py_GetForceASCII() != 0 {
		t.Error("_Py_GetForceASCII")
	}
}

// fileutilsLocaleTS returns a thread state of a new interpreter whose run
// has the environment env and the pre-configuration preconfig.
func fileutilsLocaleTS(t *testing.T, env []string, preconfig PyPreConfig) *ThreadState {
	t.Helper()
	ts := newTestThreadState(t)
	rt := &_PyRuntimeState{environ: env}
	rt.preconfig = preconfig
	ts.interp.config.runtime = rt
	return ts
}

// fileutilsLocaleNames returns locale names to try: the platform's
// locales and names its C library does not have.
func fileutilsLocaleNames(t *testing.T) []string {
	t.Helper()
	names := []string{"C", "POSIX", "bogus", "en_US.UTF-8", "en_US.utf8", "C.UTF-8",
		"C.utf8", "UTF-8", "en_US", "en", "en_US.", ".", "..", "../x", "a/b",
		"en_US.UTF-8@euro", "en_US.utf8@foo", "en_US.ISO-8859-1",
		"en_US.ISO8859-1", "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}
	if runtime.GOOS == "darwin" {
		entries, err := os.ReadDir("/usr/share/locale")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			names = append(names, e.Name())
		}
	} else {
		out, err := exec.Command("locale", "-a").Output()
		if err == nil {
			names = append(names, strings.Fields(string(out))...)
		}
		names = append(names, "/usr/lib/locale/C.utf8", "c.utf8", "en_US.UTF8", "bokmal")
	}
	return names
}

func TestFileutilsLocaleEncoding(t *testing.T) {
	python := cpython(t)
	const src = "import locale, sys; print(locale.getencoding(), sys.getfilesystemencoding())"
	names := []string{"C", "POSIX", "en_US.UTF-8", "UTF-8", "bogus", "en_US.ISO8859-1", "C.UTF-8"}
	for _, name := range names {
		env := []string{"LC_ALL=" + name}
		want := fileutilsRun(t, python, env, src)

		var preconfig PyPreConfig
		_PyPreConfig_InitCompatConfig(&preconfig)
		ts := fileutilsLocaleTS(t, env, preconfig)
		encoding := _Py_GetLocaleEncoding(ts)
		if encoding == nil {
			t.Fatal("_Py_GetLocaleEncoding failed")
		}
		t.Setenv("LC_ALL", name)
		fsencoding, stderr, _ := runOrochi("import sys; print(sys.getfilesystemencoding())")
		got := *encoding + " " + fsencoding
		if got != want {
			t.Errorf("LC_ALL=%s: got %q, want %q %s", name, got, want, stderr)
		}
		if v := _Py_GetLocaleEncodingObject(ts); reprOf(t, ts, v) != "'"+*encoding+"'" {
			t.Errorf("_Py_GetLocaleEncodingObject: %s", reprOf(t, ts, v))
		}
	}

	// Without configure_locale, the locale stays C.
	ts := fileutilsLocaleTS(t, []string{"LC_ALL=en_US.UTF-8"}, PyPreConfig{})
	if got, want := *_Py_GetLocaleEncoding(ts), libc_C_ctype().codeset; got != want {
		t.Errorf("without configure_locale: %s, want %s", got, want)
	}
}

// fileutilsDeviceEncodingPy prints os.device_encoding of a terminal.
const fileutilsDeviceEncodingPy = `
import os
m, s = os.openpty()
print(os.device_encoding(m), os.device_encoding(s))
`

func TestFileutilsDeviceEncoding(t *testing.T) {
	python := cpython(t)
	m, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip(err)
	}
	defer unix.Close(m)
	// The UTF-8 mode is on by default (PEP 686), where device_encoding is
	// "utf-8" in every locale; -X utf8=0 turns it off, where it is the
	// codeset of the locale ("US-ASCII" in C, "UTF-8" in en_US.UTF-8).
	// Both are compared with CPython, so that the locale path stays tested.
	for _, name := range []string{"C", "en_US.UTF-8"} {
		for _, utf8off := range []bool{false, true} {
			env := []string{"LC_ALL=" + name}
			flags := []string{"-I"}
			var preconfig PyPreConfig
			_PyPreConfig_InitCompatConfig(&preconfig) // UTF-8 mode, as in CPython 3.15
			if utf8off {
				flags = append(flags, "-X", "utf8=0")
				preconfig.Utf8Mode = 0
			}
			cmd := exec.Command(python, append(flags, "-c", fileutilsDeviceEncodingPy)...)
			cmd.Env = env
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("%s: %v\n%s", python, err, out)
			}
			want := strings.Fields(string(out))[0]
			ts := fileutilsLocaleTS(t, env, preconfig)
			v := _Py_device_encoding(ts, m)
			if got := asStr(mustOK(t, ts, PyObject_Str(ts, v))).goString(); got != want {
				t.Errorf("LC_ALL=%s utf8off=%v: %s, want %s", name, utf8off, got, want)
			}
		}
	}
}

// fileutilsCodecPy prints what _Py_DecodeLocaleEx, _Py_EncodeLocaleEx,
// PyUnicode_DecodeLocale, PyUnicode_DecodeLocaleAndSize and
// PyUnicode_EncodeLocale make of some strings.
const fileutilsCodecPy = `
import sys, _testinternalcapi as m, _testlimitedcapi as l
sys.stdout.reconfigure(encoding="utf-8", errors="backslashreplace")
def exc(f):
    try:
        r = f()
    except Exception as e:
        return type(e).__name__ + ": " + str(e)
    return repr(r)
bs = [b"abc", b"caf\xc3\xa9", b"\xe9", b"a\xffb", b"\xed\xa0\x80", b"\xed\xb2\x80", b"\xf4\x90\x80\x80", b"\xc3", b"\xf0\x9f\x98\x80", b"\x7f\x80"]
ss = ["abc", "caf\xe9", "\u20ac", "\udc80", "\udcff", "\ud800", "a\udce9b", "\U0010ffff", "\x80", "\xff", "\U0001f600"]
errs = ["strict", "surrogateescape", "surrogatepass", "replace"]
for cl in (0, 1):
    for e in errs:
        for b in bs:
            print(cl, e, exc(lambda: m.DecodeLocaleEx(b, cl, e)))
        for s in ss:
            print(cl, e, exc(lambda: m.EncodeLocaleEx(s, cl, e)))
for e in errs + [None]:
    for b in bs + [b"a\x00b"]:
        print(e, exc(lambda: l.unicode_decodelocaleandsize(b, e)))
    for b in bs:
        print(e, exc(lambda: l.unicode_decodelocale(b, e)))
    for s in ss + ["a\x00b"]:
        print(e, exc(lambda: l.unicode_encodelocale(s, e)))
`

func TestFileutilsLocaleCodec(t *testing.T) {
	python := cpython(t)
	bs := []string{"abc", "caf\xc3\xa9", "\xe9", "a\xffb", "\xed\xa0\x80", "\xed\xb2\x80", "\xf4\x90\x80\x80", "\xc3", "\xf0\x9f\x98\x80", "\x7f\x80"}
	ss := []string{"abc", "caf\u00e9", "\u20ac", "\xed\xb2\x80", "\xed\xb3\xbf", "\xed\xa0\x80", "a\xed\xb3\xa9b", "\U0010ffff", "\u0080", "\u00ff", "\U0001f600"}
	errs := []string{"strict", "surrogateescape", "surrogatepass", "replace"}
	for _, name := range []string{"C", "en_US.UTF-8", "en_US.ISO8859-1", "UTF-8"} {
		env := []string{"LC_ALL=" + name}
		want := fileutilsRun(t, python, env, fileutilsCodecPy)

		// The pre-configuration of the reference's run (python -I): its
		// UTF-8 Mode, which the C locale and the locales that do not
		// exist turn on (PEP 540), says whether _Py_DecodeLocaleEx and
		// _Py_EncodeLocaleEx with current_locale 0 are UTF-8 on linux.
		var preconfig PyPreConfig
		PyPreConfig_InitPythonConfig(&preconfig)
		preconfig.Isolated = 1
		rt := new(_PyRuntimeState)
		_PyRuntimeState_Init(rt, nil, nil, nil, env)
		if status := _PyPreConfig_Read(rt, &preconfig, nil); _PyStatus_EXCEPTION(status) {
			t.Fatal(status.ErrMsg)
		}
		ts := fileutilsLocaleTS(t, rt.environ, preconfig)
		var b strings.Builder
		show := func(prefix string, v Value) {
			if v.IsNULL() {
				fmt.Fprintln(&b, prefix, fileutilsExc(t, ts))
			} else {
				fmt.Fprintln(&b, prefix, reprOf(t, ts, v))
			}
		}
		for cl := 0; cl < 2; cl++ {
			for _, e := range errs {
				prefix := fmt.Sprint(cl, " ", e)
				handler := _Py_GetErrorHandler(cstr(e))
				for _, s := range bs {
					var wstr, reason string
					var wlen int
					switch res := _Py_DecodeLocaleEx(ts, s, &wstr, &wlen, &reason, cl, handler); res {
					case 0:
						show(prefix, PyUnicode_FromString(wstr))
					case -2:
						fmt.Fprintf(&b, "%s RuntimeError: decode error: pos=%d, reason=%s\n", prefix, wlen, reason)
					case -3:
						fmt.Fprintln(&b, prefix, "ValueError: unsupported error handler")
					default:
						fmt.Fprintln(&b, prefix, res)
					}
				}
				for _, s := range ss {
					var str, reason string
					var pos int
					switch res := _Py_EncodeLocaleEx(ts, s, &str, &pos, &reason, cl, handler); res {
					case 0:
						show(prefix, PyBytes_FromString(str))
					case -2:
						fmt.Fprintf(&b, "%s RuntimeError: encode error: pos=%d, reason=%s\n", prefix, pos, reason)
					case -3:
						fmt.Fprintln(&b, prefix, "ValueError: unsupported error handler")
					default:
						fmt.Fprintln(&b, prefix, res)
					}
				}
			}
		}
		for _, e := range append(errs, "") {
			prefix := e
			errors := cstr(e)
			if e == "" {
				prefix, errors = "None", cstring{}
			}
			for _, s := range append(bs, "a\x00b") {
				show(prefix, PyUnicode_DecodeLocaleAndSize(ts, s, errors))
			}
			for _, s := range bs {
				show(prefix, PyUnicode_DecodeLocale(ts, s, errors))
			}
			for _, s := range append(ss, "a\x00b") {
				show(prefix, PyUnicode_EncodeLocale(ts, PyUnicode_FromString(s), errors))
			}
		}
		fileutilsCompare(t, "LC_ALL="+name, b.String(), want)
	}
}

// fileutilsLibcPy prints, as JSON lines, what the C library's
// setlocale(LC_CTYPE, name), nl_langinfo(CODESET), wcstombs() and
// mbstowcs() make of each locale name of argv.
const fileutilsLibcPy = `
import ctypes, json, sys
libc = ctypes.CDLL(None)
libc.setlocale.restype = ctypes.c_char_p
libc.setlocale.argtypes = [ctypes.c_int, ctypes.c_char_p]
libc.nl_langinfo.restype = ctypes.c_char_p
LC_CTYPE = 0 if sys.platform == "linux" else 2
CODESET = 14 if sys.platform == "linux" else 0
libc.wcstombs.restype = ctypes.c_ssize_t
libc.wcstombs.argtypes = [ctypes.c_char_p, ctypes.c_void_p, ctypes.c_size_t]
libc.mbstowcs.restype = ctypes.c_ssize_t
libc.mbstowcs.argtypes = [ctypes.c_void_p, ctypes.c_char_p, ctypes.c_size_t]
codes = json.loads(sys.argv[1])
mbs = [bytes.fromhex(h) for h in json.loads(sys.argv[2])]
def wc(code):
    arr = (ctypes.c_uint32 * 2)(code, 0)
    out = ctypes.create_string_buffer(16)
    n = libc.wcstombs(out, arr, 16)
    return [n, out.raw[:max(n, 0)].hex()]
def mb(b):
    arr = (ctypes.c_uint32 * 16)()
    n = libc.mbstowcs(arr, b, 16)
    return [n, [arr[i] for i in range(max(n, 0))]]
for name in sys.argv[3:]:
    r = libc.setlocale(LC_CTYPE, name.encode())
    res = {"name": name, "ok": r is not None, "codeset": libc.nl_langinfo(CODESET).decode("latin-1")}
    if r is not None:
        res["wc"] = [wc(c) for c in codes]
        res["mb"] = [mb(b) for b in mbs]
    print(json.dumps(res))
    libc.setlocale(LC_CTYPE, b"C")
`

type fileutilsLibcResult struct {
	Name    string  `json:"name"`
	OK      bool    `json:"ok"`
	Codeset string  `json:"codeset"`
	WC      [][]any `json:"wc"`
	MB      [][]any `json:"mb"`
}

func TestFileutilsLibcLocales(t *testing.T) {
	fileutilsCheckLibc(t, nil, fileutilsLocaleNames(t))

	// Locales of another directory: PATH_LOCALE (Apple) or LOCPATH
	// (glibc).
	dir := t.TempDir()
	variable := "PATH_LOCALE"
	copies := map[string]string{"zz_ZZ.UTF-8": "/usr/share/locale/UTF-8/LC_CTYPE",
		"en_US.UTF-8": "/usr/share/locale/en_US.ISO8859-1/LC_CTYPE", "bad.UTF-8": ""}
	if runtime.GOOS == "linux" {
		variable = "LOCPATH"
		copies = map[string]string{"zz_ZZ.utf8": "/usr/lib/locale/C.utf8/LC_CTYPE",
			"yy_YY": "/usr/lib/locale/C.utf8/LC_CTYPE", "bad.utf8": ""}
	}
	for name, src := range copies {
		data := []byte("garbage")
		if src != "" {
			var err error
			if data, err = os.ReadFile(src); err != nil {
				t.Skip(err)
			}
		}
		os.Mkdir(filepath.Join(dir, name), 0o755)
		if err := os.WriteFile(filepath.Join(dir, name, "LC_CTYPE"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fileutilsCheckLibc(t, []string{variable + "=" + dir}, []string{"zz_ZZ.UTF-8", "zz_ZZ.utf8",
		"zz_ZZ", "zz_ZZ.utf8@x", "yy_YY", "yy_YY.UTF-8", "yy_YY@x", "yy", "en_US.UTF-8", "en_US.utf8",
		"en_US.ISO8859-1", "bad.UTF-8", "bad.utf8", "C"})
}

// fileutilsCheckLibc compares setlocale(LC_CTYPE, name) of the C library
// with libc_setlocale_ctype for each of names, in the environment env.
func fileutilsCheckLibc(t *testing.T, env []string, names []string) {
	python := fileutilsPython(t)
	codes := []rune{0x41, 0x7f, 0x80, 0xe9, 0xff, 0x100, 0x7ff, 0x800, 0xd800, 0xdc80, 0xffff,
		0x10000, 0x10ffff, 0x110000, 0x1fffff, 0x200000, 0x3ffffff, 0x4000000, 0x7fffffff}
	mbs := []string{"41", "7f", "80", "e9", "ff", "c3a9", "c080", "c1bf", "e08080", "eda080",
		"edb280", "efbfbf", "f0908080", "f48fbfbf", "f4908080", "f7bfbfbf", "f888808080",
		"fbbfbfbfbf", "fc8480808080", "fdbfbfbfbfbf", "fe", "c3", "e282", "41c3a942"}
	codesJSON, _ := json.Marshal(codes)
	mbsJSON, _ := json.Marshal(mbs)
	out := fileutilsRun(t, python, env, fileutilsLibcPy, append([]string{string(codesJSON), string(mbsJSON)}, names...)...)

	ts := newTestThreadState(t)
	setCtype := func(ctype *libc_ctype) {
		libc_ctypes.Lock()
		if libc_ctypes.m == nil {
			libc_ctypes.m = make(map[weak.Pointer[Interpreter]]*libc_ctype)
		}
		libc_ctypes.m[weak.Make(ts.interp)] = ctype
		libc_ctypes.Unlock()
	}
	compared, convs := 0, 0
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var want fileutilsLibcResult
		if err := json.Unmarshal([]byte(line), &want); err != nil {
			t.Fatal(err)
		}
		ctype := libc_setlocale_ctype(append([]string{}, env...), want.Name)
		if (ctype != nil) != want.OK {
			t.Errorf("setlocale(LC_CTYPE, %q): got %v, want %v", want.Name, ctype != nil, want.OK)
			continue
		}
		if ctype == nil {
			ctype = libc_C_ctype()
		}
		compared++
		if ctype.codeset != want.Codeset {
			t.Errorf("%q: CODESET %q, want %q", want.Name, ctype.codeset, want.Codeset)
		}
		if !want.OK || ctype.enc == libc_enc_unsupported {
			continue
		}
		convs++
		setCtype(ctype)
		for i, code := range codes {
			dest := make([]byte, 16)
			n := wcstombs(ts, dest, []rune{code, 0})
			got := fmt.Sprint(n, " ", fmt.Sprintf("%x", dest[:max(n, 0)]))
			if w := fmt.Sprint(want.WC[i][0], " ", want.WC[i][1]); got != w {
				t.Errorf("%q: wcstombs(%#x) = %s, want %s", want.Name, code, got, w)
			}
		}
		for i, h := range mbs {
			var s []byte
			fmt.Sscanf(h, "%x", &s)
			dest := make([]rune, 16)
			n := mbstowcs(ts, dest, string(s), 16)
			var gotCodes []string
			for _, c := range dest[:max(n, 0)] {
				gotCodes = append(gotCodes, fmt.Sprint(uint32(c)))
			}
			var wantCodes []string
			for _, c := range want.MB[i][1].([]any) {
				wantCodes = append(wantCodes, fmt.Sprint(int64(c.(float64))))
			}
			got := fmt.Sprint(n, gotCodes)
			if w := fmt.Sprint(want.MB[i][0], wantCodes); got != w {
				t.Errorf("%q: mbstowcs(%s) = %s, want %s", want.Name, h, got, w)
			}
		}
	}
	t.Logf("%d locale names, %d with their conversions", compared, convs)
}

// fileutilsFopenPy prints the flags of the descriptors that the C
// library's fopen() opens with each mode of argv.
const fileutilsFopenPy = `
import ctypes, os, fcntl, sys
libc = ctypes.CDLL(None, use_errno=True)
libc.fopen.restype = ctypes.c_void_p
libc.fopen.argtypes = [ctypes.c_char_p, ctypes.c_char_p]
libc.fileno.argtypes = [ctypes.c_void_p]
libc.fclose.argtypes = [ctypes.c_void_p]
p = sys.argv[1]
for mode in sys.argv[2:]:
    if os.path.exists(p):
        os.unlink(p)
    if "x" in mode or mode.startswith("r"):
        open(p, "w").close()
    f = libc.fopen(p.encode(), mode.encode())
    if not f:
        print(repr(mode), "errno", ctypes.get_errno())
        continue
    fd = libc.fileno(f)
    fl = fcntl.fcntl(fd, fcntl.F_GETFL)
    print(repr(mode), fl & os.O_ACCMODE, bool(fl & os.O_APPEND), bool(fcntl.fcntl(fd, fcntl.F_GETFD) & fcntl.FD_CLOEXEC))
    libc.fclose(f)
`

func TestFileutilsFopen(t *testing.T) {
	python := fileutilsPython(t)
	path := filepath.Join(t.TempDir(), "f")
	modes := []string{"r", "re", "rx", "r+", "rb+", "r+b", "rq+", "rbe", "w", "wx", "ax", "a", "a+",
		"w+x", "wbx", "q", "r,ccs=UTF-8", "rbbbbbb+", "rbbbbb+", "x"}
	want := fileutilsRun(t, python, nil, fileutilsFopenPy, append([]string{path}, modes...)...)

	ts := newTestThreadState(t)
	var b strings.Builder
	for _, mode := range modes {
		os.Remove(path)
		if strings.Contains(mode, "x") || strings.HasPrefix(mode, "r") {
			os.WriteFile(path, nil, 0o644)
		}
		f := fopen(ts, path, mode)
		if f == nil {
			fmt.Fprintf(&b, "'%s' errno %d\n", mode, ts.errno)
			continue
		}
		fl, _ := unix.FcntlInt(f.Fd(), unix.F_GETFL, 0)
		fd, _ := unix.FcntlInt(f.Fd(), unix.F_GETFD, 0)
		pyBool := map[bool]string{false: "False", true: "True"}
		fmt.Fprintf(&b, "'%s' %d %s %s\n", mode, fl&unix.O_ACCMODE, pyBool[fl&unix.O_APPEND != 0], pyBool[fd&unix.FD_CLOEXEC != 0])
		f.Close()
	}
	fileutilsCompare(t, "fopen", b.String(), want)
}
