//go:build darwin || linux

package vm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// multiprocessingSemlockProgram exercises the deterministic parts of
// _multiprocessing.SemLock. Handles are pointer/fd values, so only their
// domains are printed.
const multiprocessingSemlockProgram = `import _multiprocessing as m
import time

print(m.__doc__)

def show(label, fn):
    try:
        r = fn()
    except BaseException as e:
        print(label, type(e).__name__, getattr(e, 'errno', None), str(e))
    else:
        print(label, '->', r)

print('max', m.SemLock.SEM_VALUE_MAX > 0)
print('flags', sorted(m.flags.items()))
name = '/orsem-diff'
for leftover in (name, name + '-time', name + '-rec', name + '-dup'):
    try:
        m.sem_unlink(leftover)
    except FileNotFoundError:
        pass
s = m.SemLock(1, 2, 3, name, False)
print('init', s.kind, s.maxvalue, s.name, isinstance(s.handle, int), s._count(), s._is_zero())
show('value0', s._get_value)
print('a1', s.acquire(False), s._count(), s._is_zero())
print('a2', s.acquire(False), s._count(), s._is_zero())
print('a3', s.acquire(False), s._count(), s._is_zero())
show('value2', s._get_value)
print('r1', s.release(), s._count())
print('r2', s.release(), s._count())
print('r3', s.release(), s._count())
show('too-many', s.release)
st = m.SemLock(1, 1, 1, name + '-time', False)
print('time-consume', st.acquire(False))
print('timeout0', st.acquire(True, 0))
start = time.monotonic()
print('timeout-small', st.acquire(True, 0.02), time.monotonic() - start >= 0.01)
print('nonblocking-timeout', st.acquire(False, 1.0))
print('time-release', st.release())
print('ctx-enter', st.__enter__(), st._count())
print('ctx-exit', st.__exit__(None, None, None), st._count())
s2 = m.SemLock._rebuild(s.handle, s.kind, s.maxvalue, s.name)
print('rebuild', s2.kind, s2.maxvalue, s2.name, isinstance(s2.handle, int), s2._count())
print('rebuild-acquire', s2.acquire(False), s2.release())
s3 = m.SemLock(0, 1, 1, name + '-rec', False)
print('recursive-mine', s3._is_mine(), s3._count())
print('recursive-acquire', s3.acquire(), s3._is_mine(), s3._count())
print('recursive-again', s3.acquire(), s3._count())
print('recursive-release-inner', s3.release(), s3._count(), s3._is_zero())
print('recursive-release-outer', s3.release(), s3._count(), s3._is_zero())
show('recursive-release-unowned', s3.release)
show('bad-kind', lambda: m.SemLock(99, 1, 1, name + '-bad', False))
dup = m.SemLock(1, 1, 1, name + '-dup', False)
show('duplicate', lambda: m.SemLock(1, 1, 1, name + '-dup', False))
show('unlink-dup', lambda: m.sem_unlink(name + '-dup'))
show('unlink-missing', lambda: m.sem_unlink('/orsem-no-such'))
show('embedded-nul', lambda: m.SemLock(1, 1, 1, 'x\0y', False))
m.sem_unlink(name)
m.sem_unlink(name + '-time')
m.sem_unlink(name + '-rec')
print('done')
`

// TestMultiprocessingSemlockDifferential compares SemLock's observable
// behavior with CPython's.
func TestMultiprocessingSemlockDifferential(t *testing.T) {
	checkSameAsCPython(t, multiprocessingSemlockProgram)
}

// buildOrochiExecutable builds the orochi command for tests whose Python
// children must execute a real Python executable. Building once in the
// test is necessary because multiprocessing spawn cannot re-execute the
// in-process Go test binary as a Python interpreter.
func buildOrochiExecutable(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "orochi")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/orochi")
	cmd.Dir = filepath.Join(wd, "..", "..")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/orochi: %v\n%s", err, out)
	}
	return bin
}

const multiprocessingSpawnProgram = `import multiprocessing as mp
import multiprocessing.spawn
from multiprocessing import shared_memory

def child(q, conn, shmname):
    # write the shared memory before the messages: the parent reads it
    # once both have arrived
    sm = shared_memory.SharedMemory(name=shmname)
    sm.buf[:4] = b'shm\0'
    sm.close()
    q.put(('queue', 40 + 2))
    conn.send(('pipe', 6 * 7))
    conn.close()

if __name__ == '__main__':
@PRELUDE@    mp.set_start_method('spawn', force=True)
    ctx = mp.get_context('spawn')
    q = ctx.Queue()
    parent_conn, child_conn = ctx.Pipe(duplex=False)
    shm = shared_memory.SharedMemory(create=True, size=16)
    p = ctx.Process(target=child, args=(q, child_conn, shm.name))
    p.start()
    child_conn.close()
    print('got', q.get(timeout=10), parent_conn.recv(), bytes(shm.buf[:4]))
    p.join(10)
    print('joined', p.exitcode, p.is_alive())
    q.close()
    q.join_thread()
    shm.close()
    shm.unlink()
`

// TestPosixshmemDifferential compares the POSIX shared-memory operations
// used by multiprocessing.shared_memory with CPython's.
func TestPosixshmemDifferential(t *testing.T) {
	checkSameAsCPython(t, `import _posixshmem as shm
import mmap, os

def show(label, fn):
    try:
        r = fn()
    except BaseException as e:
        print(label, type(e).__name__, getattr(e, 'errno', None), str(e))
    else:
        print(label, '->', r)

name = '/orochi-posixshmem-test'
try:
    shm.shm_unlink(name)
except FileNotFoundError:
    pass
fd = shm.shm_open(name, os.O_CREAT | os.O_EXCL | os.O_RDWR, 0o600)
print('open', isinstance(fd, int))
os.ftruncate(fd, 16)
show('write', lambda: os.write(fd, b'abcdef'))
show('read', lambda: os.pread(fd, 6, 0))
with mmap.mmap(fd, 16) as m:
    m[:6] = b'ABCDEF'
os.close(fd)
fd = shm.shm_open(name, os.O_RDWR)
with mmap.mmap(fd, 16) as m:
    print('reopen', m[2:5])
os.close(fd)
show('duplicate', lambda: shm.shm_open(name, os.O_CREAT | os.O_EXCL | os.O_RDWR, 0o600))
print('unlink', shm.shm_unlink(name))
show('missing', lambda: shm.shm_open(name, os.O_RDWR))
show('unlink-missing', lambda: shm.shm_unlink(name))
show('embedded-nul-open', lambda: shm.shm_open('x\0y', os.O_RDWR))
show('embedded-nul-unlink', lambda: shm.shm_unlink('x\0y'))
show('bad-path-type', lambda: shm.shm_open(1, os.O_RDWR))
print('done')
`)
}

// TestMultiprocessingSpawnDifferential exercises multiprocessing's spawn
// protocol end to end: Process, Pipe, Queue, semaphore pickling and the
// resource tracker. The orochi run spawns the freshly built orochi
// executable because spawn cannot re-execute the in-process Go test binary
// as Python.
func TestMultiprocessingSpawnDifferential(t *testing.T) {
	py := cpython(t)
	dir := t.TempDir()

	writeProgram := func(name, prelude string) string {
		program := filepath.Join(dir, name)
		src := strings.Replace(multiprocessingSpawnProgram, "@PRELUDE@", prelude, 1)
		if err := os.WriteFile(program, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		return program
	}

	reference := writeProgram("mpdiff_cpy.py", "")
	wantOut, wantErr, wantStatus := runProgramCPython(t, py, reference)

	bin := buildOrochiExecutable(t)
	home := filepath.Join(dir, "pythonhome")
	if err := makeTestPythonhome(home, testStdlibDir, "lib"); err != nil {
		t.Fatal(err)
	}
	prelude := "    import os\n" +
		"    os.environ['PYTHONHOME'] = " + strconvQuote(home) + "\n" +
		"    multiprocessing.spawn.set_executable(" + strconvQuote(bin) + ")\n"
	program := writeProgram("mpdiff_orochi.py", prelude)
	// The program runs in this process, and its os.environ is this
	// process's environment: without this, the interpreters of the later
	// tests would get the PYTHONHOME of a removed directory.
	t.Setenv("PYTHONHOME", "")
	gotOut, gotErr, gotStatus := runProgramOrochi(program)
	if gotStatus != wantStatus {
		t.Errorf("exit status %d, want %d; stderr:\n%s", gotStatus, wantStatus, gotErr)
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}
