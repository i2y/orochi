//go:build darwin || linux

package orochi

import "testing"

// TestSandboxMmapReadable checks that the mappings of a sandbox are readable.
// TestSandboxMmapFlags of internal/vm checks the flags that it refuses.
func TestSandboxMmapReadable(t *testing.T) {
	_, rw, _ := sandboxDirs(t)
	got := runSandboxed(t, Sandbox{Write: []string{rw}}, nil, map[string]string{"rw": rw}, `
import mmap, os
P = mmap.PAGESIZE
S, A = mmap.MAP_SHARED, mmap.MAP_ANONYMOUS
t('plain', lambda: len(mmap.mmap(-1, P, S | A)) == P)
f = open(os.path.join(rw, 'f'), 'w+b'); f.truncate(P)
t('no prot', lambda: mmap.mmap(f.fileno(), P, S, 0)[0])
t('write only', lambda: mmap.mmap(f.fileno(), P, S, mmap.PROT_WRITE)[0])
m = mmap.mmap(-1, P)
t('normal', m.madvise, mmap.MADV_NORMAL)
t('flush', m.flush)
t('flush async', lambda: m.flush(flags=mmap.MS_ASYNC))
`)
	checkLines(t, got, `
		plain: ok True
		no prot: ok 0
		write only: ok 0
		normal: ok None
		flush: ok None
		flush async: ok None`)
}

// TestSandboxSQLiteMmapSize checks that SQLite maps no file in a sandbox.
func TestSandboxSQLiteMmapSize(t *testing.T) {
	_, rw, _ := sandboxDirs(t)
	got := runSandboxed(t, Sandbox{Write: []string{rw}}, nil, map[string]string{"rw": rw}, `
import sqlite3
c = sqlite3.connect(os.path.join(rw, 'db'))
c.execute('create table t(x)')
c.executemany('insert into t values (?)', [(b'x' * 1000,)] * 1000); c.commit()
t('set', lambda: c.execute('pragma mmap_size=100000000').fetchall())
t('get', lambda: c.execute('pragma mmap_size').fetchall())
t('read', lambda: c.execute('select count(*) from t').fetchall())
os.truncate(os.path.join(rw, 'db'), 4096)
t('cut', lambda: c.execute('select sum(length(x)) from t').fetchall())
`)
	checkLines(t, got, `
		set: ok []
		get: ok [(0,)]
		read: ok [(1000,)]
		cut: DatabaseError`)
}
