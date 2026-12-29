//go:build darwin || linux

package vm

import (
	"io"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"golang.org/x/sys/unix"
)

// TestProgramFilesSandbox checks the program's files in a sandbox, as those
// of the interpreter: they are read without a Read entry, their descriptors
// are the code's and only read, and nothing else is reached through them.
func TestProgramFilesSandbox(t *testing.T) {
	ro, rw, _, setup := sandboxSubinterpDirs(t)
	sb, err := NewSandbox(SandboxConfig{Read: []string{ro, testStdlibDir, PREFIX}, Write: []string{rw}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sb.Release)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := &lockedBuffer{}
	ts := newSubinterpRunWith(t, strings.NewReader(""), out, out.String, func(config *PyConfig) {
		config.Sandbox = sb
		config.EmbeddedProgram = fstest.MapFS{"data/a.txt": {Data: []byte("in the binary")}, "mod.py": {Data: []byte("X = 1\n")}}
		config.EmbeddedProgramRoot = exe
		config.EmbeddedProgramEntry = "mod.py"
	})
	// The sandbox refuses all others as before.
	if got := sandboxSubinterpRun(t, ts, setup); got != sandboxSubinterpWant {
		t.Errorf("%s, want %s", got, sandboxSubinterpWant)
	}
	const code = `
def read(path):
    fd = os.open(path, os.O_RDONLY)
    try:
        return os.read(fd, 100), t(os.write, fd, b'x'), t(os.ftruncate, fd, 0)
    finally:
        os.close(fd)
results = repr([
    open(EXE + '/data/a.txt').read(), read(EXE + '/data/a.txt'), sorted(os.listdir(EXE)), os.stat(EXE + '/data/a.txt').st_size,
    os.access(EXE + '/data', os.R_OK), t(write, EXE + '/data/a.txt'), t(write, EXE + '/data/b.txt'), t(write, EXE),
    t(open, EXE), t(open, EXE + '/../x'), t(open, EXE + '/data/../../x'), t(os.unlink, EXE + '/data/a.txt'),
])
`
	if e := subinterpExec(ts, "EXE = "+quotePython(exe)+code); e != "" {
		t.Fatal(e)
	}
	const want = `['in the binary', (b'in the binary', 'OSError 9', 'PermissionError 13'), ['data', 'mod.py'], 13, True, ` +
		`'OSError 30', 'OSError 30', 'PermissionError 13', 'PermissionError 13', 'PermissionError 13', 'PermissionError 13', 'PermissionError 13']`
	if got := strings.Trim(subinterpEval(t, ts, "results"), `"`); got != want {
		t.Errorf("got\n%s, want\n%s", got, want)
	}
}

func quotePython(s string) string { return "r'''" + s + "'''" }

// TestAnonymousFile checks the two kinds of files behind the descriptors of
// the program's files.
func TestAnonymousFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	at := time.Unix(1700000001, 0)
	data := []byte(strings.Repeat("data", 50000))
	for name, open := range map[string]func(string, []byte, time.Time) (int, error){"anonymousFile": anonymousFile, "unlinkedFile": unlinkedFile} {
		for _, data := range [][]byte{data, nil} {
			fd, err := open("", data, at)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			var st unix.Stat_t
			if err := unix.Fstat(fd, &st); err != nil || st.Nlink != 0 || st.Size != int64(len(data)) || st.Mode != unix.S_IFREG|0o644 || st.Mtim.Sec != at.Unix() || st.Mtim.Nsec != 0 {
				t.Errorf("%s: %v, %+v", name, err, st)
			}
			if flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0); err != nil || flags&unix.O_ACCMODE != unix.O_RDONLY {
				t.Errorf("%s: the flags %#x, %v", name, flags, err)
			}
			if flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil || flags&unix.FD_CLOEXEC == 0 {
				t.Errorf("%s: the descriptor's flags %#x, %v", name, flags, err)
			}
			f := os.NewFile(uintptr(fd), name)
			if got, err := io.ReadAll(f); err != nil || string(got) != string(data) {
				t.Errorf("%s: %d bytes, %v", name, len(got), err)
			}
			f.Close()
		}
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Errorf("files are left: %v, %v", left, err)
	}
	t.Setenv("TMPDIR", dir+"/missing")
	if _, err := unlinkedFile("", data, at); err != unix.ENOENT {
		t.Errorf("without a directory for temporary files: %v", err)
	}
}
