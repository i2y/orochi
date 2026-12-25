//go:build !orochi_nosqlite

// A GIL-aware replacement for modernc.org/sqlite/lib's mutex implementation
// on the platforms where that implementation is Go code. SQLite can invoke a
// Python callback while it holds a connection mutex. If another Python thread
// then blocked on that mutex while still holding the GIL, neither thread could
// advance. Entering a contended mutex therefore drops the GIL first. The fast
// paths are unchanged: an uncontended mutex, and a recursive mutex already
// owned by this libc TLS, do not yield.

package vm

import (
	"fmt"
	"sync"
	"sync/atomic"
	"unsafe"

	"modernc.org/libc"
	"modernc.org/libc/sys/types"
	sqlite3 "modernc.org/sqlite/lib"
)

type sqliteGILMutex struct {
	mu        PyMutex
	cnt       int32
	id        int32 // libc TLS ID of the owner
	recursive bool
	left      bool    // the owner has ended in the middle of a call of SQLite (sqliteLeftInCall)
	db        uintptr // the connection that has the mutex, or 0
	freed     func()  // if not nil, called when SQLite frees the mutex (sqliteDBStays)
}

func (m *sqliteGILMutex) TryLock() bool { return PyMutex_LockFast(&m.mu) }
func (m *sqliteGILMutex) Unlock()       { PyMutex_Unlock(&m.mu) }

var (
	sqliteMutexMethods = sqlite3.Sqlite3_mutex_methods{
		FxMutexInit: *(*uintptr)(unsafe.Pointer(&struct{ f func(*libc.TLS) int32 }{sqliteMutexInit})),
		FxMutexEnd:  *(*uintptr)(unsafe.Pointer(&struct{ f func(*libc.TLS) int32 }{sqliteMutexEnd})),
		FxMutexAlloc: *(*uintptr)(unsafe.Pointer(&struct {
			f func(*libc.TLS, int32) uintptr
		}{sqliteMutexAlloc})),
		FxMutexFree:  *(*uintptr)(unsafe.Pointer(&struct{ f func(*libc.TLS, uintptr) }{sqliteMutexFree})),
		FxMutexEnter: *(*uintptr)(unsafe.Pointer(&struct{ f func(*libc.TLS, uintptr) }{sqliteMutexEnter})),
		FxMutexTry: *(*uintptr)(unsafe.Pointer(&struct {
			f func(*libc.TLS, uintptr) int32
		}{sqliteMutexTry})),
		FxMutexLeave: *(*uintptr)(unsafe.Pointer(&struct{ f func(*libc.TLS, uintptr) }{sqliteMutexLeave})),
		FxMutexHeld: *(*uintptr)(unsafe.Pointer(&struct {
			f func(*libc.TLS, uintptr) int32
		}{sqliteMutexHeld})),
		FxMutexNotheld: *(*uintptr)(unsafe.Pointer(&struct {
			f func(*libc.TLS, uintptr) int32
		}{sqliteMutexNotheld})),
	}

	sqliteMutexApp10   sqliteGILMutex
	sqliteMutexApp20   sqliteGILMutex
	sqliteMutexApp30   sqliteGILMutex
	sqliteMutexLRU0    sqliteGILMutex
	sqliteMutexMaster0 sqliteGILMutex
	sqliteMutexMem0    sqliteGILMutex
	sqliteMutexOpen0   sqliteGILMutex
	sqliteMutexPMem0   sqliteGILMutex
	sqliteMutexPRNG0   sqliteGILMutex
	sqliteMutexVFS10   sqliteGILMutex
	sqliteMutexVFS20   sqliteGILMutex
	sqliteMutexVFS30   sqliteGILMutex

	// SQLite mutexes are opaque to SQLite itself, so the numeric
	// sqlite3_mutex* of the pure-Go binding can be a token rather than the
	// address of a Go object. Static mutexes are type+1 (their types are
	// SQLITE_MUTEX_STATIC_*). Dynamic mutexes come from a lazily allocated
	// pool of 1024 shards of 1024 objects: their tokens start at 1<<20 and
	// encode shard and slot, so the hot enter/leave paths need no table
	// lock or map lookup. Slots are reused after xMutexFree, as malloc
	// memory is in the C implementation. Keeping Go objects in Go memory
	// avoids placing a sync.Mutex inside libc's untyped heap.
	sqliteMutexShards [1024]atomic.Pointer[sqliteMutexShard]

	sqliteConfigureMutexOnce sync.Once
	sqliteConfigureMutexErr  error
)

const (
	sqliteDynamicMutexBase = uintptr(1) << 20
	sqliteMutexShardBits   = 10
	sqliteMutexShardSize   = 1 << sqliteMutexShardBits
)

type sqliteMutexShard struct {
	objects [sqliteMutexShardSize]sqliteGILMutex
	inUse   [sqliteMutexShardSize]bool
	allocMu sync.Mutex
}

func sqliteStaticMutex(typ int32) *sqliteGILMutex {
	switch typ {
	case sqlite3.SQLITE_MUTEX_STATIC_MASTER:
		return &sqliteMutexMaster0
	case sqlite3.SQLITE_MUTEX_STATIC_MEM:
		return &sqliteMutexMem0
	case sqlite3.SQLITE_MUTEX_STATIC_OPEN:
		return &sqliteMutexOpen0
	case sqlite3.SQLITE_MUTEX_STATIC_PRNG:
		return &sqliteMutexPRNG0
	case sqlite3.SQLITE_MUTEX_STATIC_LRU:
		return &sqliteMutexLRU0
	case sqlite3.SQLITE_MUTEX_STATIC_PMEM:
		return &sqliteMutexPMem0
	case sqlite3.SQLITE_MUTEX_STATIC_APP1:
		return &sqliteMutexApp10
	case sqlite3.SQLITE_MUTEX_STATIC_APP2:
		return &sqliteMutexApp20
	case sqlite3.SQLITE_MUTEX_STATIC_APP3:
		return &sqliteMutexApp30
	case sqlite3.SQLITE_MUTEX_STATIC_VFS1:
		return &sqliteMutexVFS10
	case sqlite3.SQLITE_MUTEX_STATIC_VFS2:
		return &sqliteMutexVFS20
	case sqlite3.SQLITE_MUTEX_STATIC_VFS3:
		return &sqliteMutexVFS30
	default:
		return nil
	}
}

func sqliteMutexOf(mp uintptr) *sqliteGILMutex {
	if mp < sqliteDynamicMutexBase {
		if mp == 0 {
			return nil
		}
		if typ := int32(mp - 1); typ >= sqlite3.SQLITE_MUTEX_STATIC_MASTER && typ <= sqlite3.SQLITE_MUTEX_STATIC_VFS3 {
			return sqliteStaticMutex(typ)
		}
		return nil
	}
	off := mp - sqliteDynamicMutexBase
	shard := off >> sqliteMutexShardBits
	if shard >= uintptr(len(sqliteMutexShards)) {
		return nil
	}
	sp := sqliteMutexShards[shard].Load()
	if sp == nil {
		return nil
	}
	return &sp.objects[off&(sqliteMutexShardSize-1)]
}

func sqliteMutexInit(tls *libc.TLS) int32 { return sqlite3.SQLITE_OK }
func sqliteMutexEnd(tls *libc.TLS) int32  { return sqlite3.SQLITE_OK }

func sqliteMutexShardForAlloc(shard uintptr) *sqliteMutexShard {
	if sp := sqliteMutexShards[shard].Load(); sp != nil {
		return sp
	}
	sp := &sqliteMutexShard{}
	if sqliteMutexShards[shard].CompareAndSwap(nil, sp) {
		return sp
	}
	return sqliteMutexShards[shard].Load()
}

func sqliteMutexAlloc(tls *libc.TLS, typ int32) uintptr {
	switch typ {
	case sqlite3.SQLITE_MUTEX_FAST, sqlite3.SQLITE_MUTEX_RECURSIVE:
		recursive := typ == sqlite3.SQLITE_MUTEX_RECURSIVE
		for shard := uintptr(0); shard < uintptr(len(sqliteMutexShards)); shard++ {
			sp := sqliteMutexShardForAlloc(shard)
			sp.allocMu.Lock()
			for slot := uintptr(0); slot < sqliteMutexShardSize; slot++ {
				if !sp.inUse[slot] {
					sp.inUse[slot] = true
					sp.allocMu.Unlock()
					m := &sp.objects[slot]
					m.cnt = 0
					atomic.StoreInt32(&m.id, 0)
					m.recursive = recursive
					return sqliteDynamicMutexBase + shard<<sqliteMutexShardBits + slot
				}
			}
			sp.allocMu.Unlock()
		}
		return 0
	default:
		if sqliteStaticMutex(typ) != nil {
			return uintptr(typ) + 1
		}
		return 0
	}
}

func sqliteMutexFree(tls *libc.TLS, mp uintptr) {
	if mp < sqliteDynamicMutexBase {
		return
	}
	off := mp - sqliteDynamicMutexBase
	shard := off >> sqliteMutexShardBits
	if shard >= uintptr(len(sqliteMutexShards)) {
		return
	}
	sp := sqliteMutexShards[shard].Load()
	if sp == nil {
		return
	}
	slot := off & (sqliteMutexShardSize - 1)
	m := &sp.objects[slot]
	if atomic.LoadInt32(&m.id) != 0 {
		// SQLite frees no mutex that it holds, but the thread of a call that
		// never ended can have held it (sqlite3end.go): the next user of the
		// slot must not find it locked.
		m.forget()
	}
	m.left, m.db = false, 0
	if freed := m.freed; freed != nil {
		m.freed = nil
		freed()
	}
	sp.allocMu.Lock()
	sp.inUse[slot] = false
	sp.allocMu.Unlock()
}

// forget unlocks m, whose owner ended in the middle of a call of SQLite.
func (m *sqliteGILMutex) forget() {
	m.cnt = 0
	atomic.StoreInt32(&m.id, 0)
	m.Unlock()
}

// own makes tls the owner of m, which it has locked.
func (m *sqliteGILMutex) own(tls *libc.TLS) {
	atomic.StoreInt32(&m.id, tls.ID)
	if m.recursive {
		m.cnt = 1
	}
}

// sqliteMutexLockBlocking locks m for tls. If this Python thread still holds
// the GIL, the blocking acquisition is made after detaching it. This is the
// central lock-order rule of the binding: never wait for an SQLite mutex
// while holding the GIL, since SQLite can wait for the GIL while holding
// that mutex in a callback.
//
// The thread is in the middle of a call of SQLite, whose mutexes other
// interpreters use too: when a memory fault ends its run (runtime_end.go),
// it goes on to the end of the call, and ends only when the owner of m has
// ended, and so never unlocks m (sqlite3end.go). When its interpreter is
// finalized, it cannot have the GIL back and ends here, before it has used m,
// which it unlocks.
func sqliteMutexLockBlocking(tls *libc.TLS, m *sqliteGILMutex) {
	ts := sqliteTSOfTLS(tls)
	detach := ts != nil && ts.holdsGil
	if detach {
		PyEval_SaveThread(ts)
	}
	if sqliteMutexWait(tls, ts, m, nil) == sqliteMutexLocked {
		m.own(tls)
	}
	if !detach {
		return
	}
	attached := false
	defer func() {
		if !attached {
			m.forget()
		}
	}()
	sqliteAttach(ts)
	attached = true
}

// The results of sqliteMutexWait.
const (
	sqliteMutexLocked    = iota // the thread has m, and becomes the owner
	sqliteMutexInherited        // sqliteMutexInherit gave it m
	sqliteMutexEnded            // ends ended the wait
)

// sqliteMutexWait locks m for the thread of ts, which has released the GIL. The
// wait ends without m soon after ends, if it is not nil, reports true.
func sqliteMutexWait(tls *libc.TLS, ts *ThreadState, m *sqliteGILMutex, ends func() bool) int {
	if ts == nil {
		PyMutex_LockFlags(nil, &m.mu, _Py_LOCK_DONT_DETACH)
		return sqliteMutexLocked
	}
	// The other threads of an interpreter that is finalized end: the one that
	// finalizes it does not wait for what they do.
	finalizes := _PyInterpreterState_GetFinalizing(ts.interp) == ts
	interval := sqliteMutexWaitInterval
	if ends != nil {
		interval = sqliteMutexWaitInterval / 10
	}
	if finalizes {
		interval = sqliteMutexWaitInterval / 50
	}
	var ended int32
	for {
		if finalizes {
			if sqliteMutexInherit(tls, m) {
				ts.sqliteWaits.Store(nil)
				return sqliteMutexInherited
			}
			ended = sqliteEndOwner(ts, atomic.LoadInt32(&m.id), ended)
		}
		if _PyMutex_LockTimed(nil, &m.mu, interval, _Py_LOCK_DONT_DETACH) == PY_LOCK_ACQUIRED {
			ts.sqliteWaits.Store(nil)
			return sqliteMutexLocked
		}
		if ends != nil && ends() {
			ts.sqliteWaits.Store(nil)
			return sqliteMutexEnded
		}
		ts.sqliteWaits.Store(&m.id) // Not for a moment only: sqliteOwnerGone.
		if sqliteThreadEnds(ts) && sqliteOwnerGone(atomic.LoadInt32(&m.id)) {
			if _, heir := sqliteHeirs.Load(tls.ID); !heir {
				sqliteLeaveOpen(tls, ts, m)
				_PyThreadState_HangThread(ts)
			}
			// The mutex of another run that has ended, which unlocks it.
		}
	}
}

// sqliteHeirs has, by the number of its TLS, each thread that closes the
// databases of an ended run, with the TLSs of the threads of the run
// (sqlite3end.go), and sqliteHeirCount is how many there are, with the threads
// of sqliteLeft.
var (
	sqliteHeirs     sync.Map // int32 -> map[int32]*libc.TLS
	sqliteHeirCount atomic.Int32
)

// sqliteMutexInherit locks m, which is locked, for tls when the owner is a
// thread of the ended run whose databases tls closes, or tls itself, or when it
// is a thread that has ended with the interpreter that tls finalizes: m has
// then one lock more, that of a mutex that is not recursive too, so that it
// stays locked for the call of SQLite that the owner did not end. The heir uses
// the connection as the function of the program could that the call was in.
func sqliteMutexInherit(tls *libc.TLS, m *sqliteGILMutex) bool {
	if sqliteHeirCount.Load() == 0 {
		return false
	}
	owner := atomic.LoadInt32(&m.id)
	if ended, ok := sqliteHeirs.Load(tls.ID); ok {
		if ended.(map[int32]*libc.TLS)[owner] == nil {
			return false
		}
	} else if !sqliteLeftTo(tls, owner) {
		return false
	}
	m.cnt++
	return true
}

// sqliteMutexWaitInterval is how often, in nanoseconds, a thread that waits
// for a mutex of SQLite looks whether its run has ended. One that the
// cancellation of its Run interrupts looks ten times as often.
const sqliteMutexWaitInterval PyTime_t = 50e6

// sqliteAttach gives ts the GIL in the middle of a call of SQLite, also when
// its run has ended: the threads of the run give the GIL back as they end.
func sqliteAttach(ts *ThreadState) {
	closes := ts.closesEnded
	ts.closesEnded = true
	_PyThreadState_Attach(ts)
	ts.closesEnded = closes
}

func sqliteMutexEnter(tls *libc.TLS, mp uintptr) {
	if mp == 0 {
		return
	}
	m := sqliteMutexOf(mp)
	if m == nil {
		return
	}
	if !m.recursive {
		if m.TryLock() {
			atomic.StoreInt32(&m.id, tls.ID)
			return
		}
		if sqliteMutexInherit(tls, m) {
			return
		}
		sqliteMutexLockBlocking(tls, m)
		return
	}
	if atomic.LoadInt32(&m.id) == tls.ID {
		m.cnt++
		return
	}
	if m.TryLock() {
		atomic.StoreInt32(&m.id, tls.ID)
		m.cnt = 1
		return
	}
	if sqliteMutexInherit(tls, m) {
		return
	}
	sqliteMutexLockBlocking(tls, m)
}

func sqliteMutexTry(tls *libc.TLS, mp uintptr) int32 {
	if mp == 0 {
		return sqlite3.SQLITE_OK
	}
	m := sqliteMutexOf(mp)
	if m == nil {
		return sqlite3.SQLITE_BUSY
	}
	if m.recursive && atomic.LoadInt32(&m.id) == tls.ID {
		m.cnt++
		return sqlite3.SQLITE_OK
	}
	if m.TryLock() {
		atomic.StoreInt32(&m.id, tls.ID)
		if m.recursive {
			m.cnt = 1
		}
		return sqlite3.SQLITE_OK
	}
	if sqliteMutexInherit(tls, m) {
		return sqlite3.SQLITE_OK
	}
	return sqlite3.SQLITE_BUSY
}

func sqliteMutexLeave(tls *libc.TLS, mp uintptr) {
	if mp == 0 {
		return
	}
	m := sqliteMutexOf(mp)
	if m == nil {
		return
	}
	if !m.recursive {
		if m.cnt != 0 {
			m.cnt-- // sqliteMutexInherit
			return
		}
		atomic.StoreInt32(&m.id, 0)
		m.Unlock()
		return
	}
	m.leave()
}

// leave is sqliteMutexLeave for a recursive mutex.
//
//go:noinline
func (m *sqliteGILMutex) leave() {
	m.cnt--
	if m.cnt == 0 {
		atomic.StoreInt32(&m.id, 0)
		m.Unlock()
	}
}

// sqliteMutexEnterBoth enters the mutexes a and b of two databases. It never
// waits for one while it holds the other: a thread that holds the other one can
// run a callback that uses the first.
func sqliteMutexEnterBoth(tls *libc.TLS, a, b uintptr) {
	for {
		sqliteMutexEnter(tls, a)
		if sqliteMutexTry(tls, b) == sqlite3.SQLITE_OK {
			return
		}
		sqliteMutexLeave(tls, a)
		a, b = b, a
	}
}

func sqliteMutexHeld(tls *libc.TLS, mp uintptr) int32 {
	if mp == 0 {
		return 1
	}
	m := sqliteMutexOf(mp)
	if m == nil {
		return 0
	}
	return libc.Bool32(atomic.LoadInt32(&m.id) == tls.ID)
}

func sqliteMutexNotheld(tls *libc.TLS, mp uintptr) int32 {
	if mp == 0 {
		return 1
	}
	m := sqliteMutexOf(mp)
	if m == nil {
		return 1
	}
	return libc.Bool32(atomic.LoadInt32(&m.id) != tls.ID)
}

func sqliteConfigureMutex(tls *libc.TLS) error {
	sqliteConfigureMutexOnce.Do(func() {
		// Until it is done, for a panic: SQLite must not run with other mutexes.
		sqliteConfigureMutexErr = fmt.Errorf("sqlite mutex configuration failed")
		varArgs := libc.Xmalloc(tls, types.Size_t(unsafe.Sizeof(uintptr(0))))
		if varArgs == 0 {
			sqliteConfigureMutexErr = fmt.Errorf("cannot allocate sqlite mutex configuration")
			return
		}
		rc := sqlite3.Xsqlite3_config(tls, sqlite3.SQLITE_CONFIG_MUTEX,
			libc.VaList(varArgs, uintptr(unsafe.Pointer(&sqliteMutexMethods))))
		libc.Xfree(tls, varArgs)
		if rc != sqlite3.SQLITE_OK {
			msg := sqliteGoString(sqlite3.Xsqlite3_errstr(tls, rc))
			sqliteConfigureMutexErr = fmt.Errorf("sqlite mutex configuration failed: %s", msg)
			return
		}
		sqliteConfigureMutexErr = nil
	})
	return sqliteConfigureMutexErr
}
