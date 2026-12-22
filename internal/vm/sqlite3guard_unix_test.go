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
signal.signal(signal.SIGALRM, handler)
with tempfile.TemporaryDirectory() as d:
    path = os.path.join(d, 'a.db')
    lock = sqlite3.connect(path)
    lock.execute('begin exclusive')
    source = sqlite3.connect(':memory:')
    source.execute('create table t(a)')
    target = sqlite3.connect(path, timeout=0)
    signal.setitimer(signal.ITIMER_REAL, 0.05)
    show('backup', source.backup, target, sleep=0.001)
    lock.rollback()
    show('backup', source.backup, target)
    show('count', lambda: target.execute('select count(*) from t').fetchall())
    for con in lock, source, target: con.close()
`)
	if want := "backup EXC TimeoutError interrupted\nbackup None\ncount [(0,)]\n"; got != want || gotErr != "" || end != "exit 0" {
		t.Errorf("%s, stdout:\n%s\nstderr:\n%s", end, got, gotErr)
	}
}
