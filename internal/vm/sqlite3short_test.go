//go:build !orochi_nosqlite

package vm

import "testing"

// TestSqliteReadsBesideCallbacks reads the rows of statements in threads that share
// one connection, while the functions of the statements run Python code that lets
// the other threads run: a thread that has the GIL then finds the mutex of the
// connection taken in each function that reads a column, and the owner needs the
// GIL to go on. The results are written down: CPython 3.15.3 did not finish this
// program within a minute.
func TestSqliteReadsBesideCallbacks(t *testing.T) {
	out, err, status := runOrochi(`
import sqlite3, sys, threading, time

sys.setswitchinterval(1e-6)
con = sqlite3.connect(':memory:', check_same_thread=False, isolation_level=None)
con.execute('create table t (i, f, s, b, n)')
con.executemany('insert into t values (?, ?, ?, ?, ?)', [(i, i / 4, 'text %d' % i, b'%d' % i, None) for i in range(60)])

def slow(x):
    time.sleep(0)
    return x
con.create_function('slow', 1, slow)

results = {}
def read(k):
    out = []
    for _ in range(5):
        cur = con.execute('select i, slow(f), s, b, n from t where i %% 4 = %d' % k)
        out.append((cur.description[1][0], cur.fetchall()))
    results[k] = out

threads = [threading.Thread(target=read, args=(k,)) for k in range(4)]
for th in threads: th.start()
for th in threads: th.join()
for k in sorted(results):
    assert results[k] == [('slow(f)', [(i, i / 4, 'text %d' % i, b'%d' % i, None) for i in range(k, 60, 4)])] * 5, results[k]
assert len(results) == 4

print('done')
`)
	if out != "done\n" || err != "" || status != 0 {
		t.Errorf("status %d, stdout %q, stderr:\n%s", status, out, err)
	}

	checkSameAsCPython(t, `
import sqlite3
con = sqlite3.connect(':memory:', isolation_level=None)
con.execute('create table t (i, f, s, b, n)')
cur = con.execute('insert into t values (1, 2, 3, 4, 5)')
print(cur.lastrowid, cur.rowcount, cur.description)
cur = con.execute('insert into t values (1, 2.5, 3, 4, null) returning rowid, i, f, n')
print(cur.lastrowid, cur.fetchall(), cur.rowcount, cur.description)
print(con.execute('select 1 where 0').fetchall(), con.execute('').description, con.execute('-- nothing').fetchone())
`)
}
