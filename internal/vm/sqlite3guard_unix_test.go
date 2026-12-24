//go:build (darwin || linux) && !orochi_nosqlite

package vm

import "testing"

// TestSignalBackupWait checks that a signal's handler interrupts a backup that
// waits for the lock of its target. CPython tries again for ever.
func TestSignalBackupWait(t *testing.T) {
	signalChildCheck()
	got, gotErr, end := signalRunChild(t, "main", signalPrelude+`
import sqlite3, os, tempfile
def handler(*args): raise TimeoutError('interrupted')
signal.signal(signal.SIGALRM, within(handler))
with tempfile.TemporaryDirectory() as d:
    path = os.path.join(d, 'a.db')
    lock = sqlite3.connect(path)
    lock.execute('begin exclusive')
    source = sqlite3.connect(':memory:')
    source.execute('create table t(a)')
    target = sqlite3.connect(path, timeout=0)
    signal.setitimer(signal.ITIMER_REAL, 0.05, 0.05)
    try:
        begin()
        source.backup(target, sleep=0.001)
    except TimeoutError as e:
        print('backup', e)
    signal.setitimer(signal.ITIMER_REAL, 0)
    lock.rollback()
    show('backup', source.backup, target)
    show('count', lambda: target.execute('select count(*) from t').fetchall())
    for con in lock, source, target: con.close()
`)
	if want := "backup interrupted\nbackup None\ncount [(0,)]\n"; got != want || gotErr != "" || end != "exit 0" {
		t.Errorf("%s, stdout:\n%s\nstderr:\n%s", end, got, gotErr)
	}
}

// TestSignalBackupWaitsForCall checks that a signal's handler interrupts a
// backup that waits for a call of another thread with its target.
func TestSignalBackupWaitsForCall(t *testing.T) {
	signalChildCheck()
	got, gotErr, end := signalRunChild(t, "main", signalPrelude+`
import sqlite3, threading
def handler(*args): raise TimeoutError('interrupted')
signal.signal(signal.SIGALRM, within(handler))
started, finish = threading.Event(), threading.Event()
def f():
    started.set()
    finish.wait()
    return 5
source = sqlite3.connect(':memory:')
target = sqlite3.connect(':memory:', check_same_thread=False)
target.create_function('f', 0, f)
rows = []
thread = threading.Thread(target=lambda: rows.append(target.execute('select f()').fetchall()))
thread.start()
started.wait()
signal.setitimer(signal.ITIMER_REAL, 0.05, 0.05)
try:
    begin()
    source.backup(target, pages=1)
except TimeoutError as e:
    print('backup', e)
signal.setitimer(signal.ITIMER_REAL, 0)
finish.set()
thread.join()
show('rows', lambda: rows)
show('backup', source.backup, target, pages=1)
`)
	if want := "backup interrupted\nrows [[(5,)]]\nbackup None\n"; got != want || gotErr != "" || end != "exit 0" {
		t.Errorf("%s, stdout:\n%s\nstderr:\n%s", end, got, gotErr)
	}
}
