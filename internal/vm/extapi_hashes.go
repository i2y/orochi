// What _hashlib has beyond Go's standard library, for the Go packages outside
// internal/vm that need it: BLAKE2, and key derivations that a cancellation
// ends.

package vm

import (
	"hash"
	"time"
)

// NewBLAKE2b512 returns a BLAKE2b hash with a digest of 64 bytes and no key.
func NewBLAKE2b512() hash.Hash { return hashopenssl_blake2b_new() }

// NewBLAKE2s256 returns a BLAKE2s hash with a digest of 32 bytes and no key.
func NewBLAKE2s256() hash.Hash { return hashopenssl_blake2s_new() }

// PBKDF2 derives a key of keyLen bytes. It releases the GIL, so the caller
// owns password and salt. It returns false with an exception set when a
// signal handler raises, a Run is cancelled or Go refuses the arguments.
func PBKDF2(ts *ThreadState, newHash func() hash.Hash, password, salt []byte, iterations, keyLen int) ([]byte, bool) {
	for {
		stop := kdfStop(ts)
		save := PyEval_SaveThread(ts)
		key, err := pbkdf2Key(newHash, string(password), salt, iterations, keyLen, stop)
		PyEval_RestoreThread(save)
		if err == nil {
			return key, true
		}
		if err != errKDFStopped {
			PyErr_SetString(ts, PyExc_ValueError, err.Error())
			return nil, false
		}
		if PyErr_CheckSignals(ts) < 0 {
			return nil, false
		}
	}
}

// RunInterruptible runs f, which does not touch Python objects, without the
// GIL. When a Run is cancelled meanwhile it returns false with the exception
// set and leaves f to end on its own: for a computation in Go's standard
// library that cannot be stopped.
func RunInterruptible(ts *ThreadState, f func()) bool {
	stop := kdfStop(ts)
	if stop == nil {
		save := PyEval_SaveThread(ts)
		f()
		PyEval_RestoreThread(save)
		return true
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		run_guard(ts.interp.runtime, f)
	}()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		save := PyEval_SaveThread(ts)
		finished := false
		for !finished && !stop() {
			select {
			case <-done:
				finished = true
			case <-tick.C:
			}
		}
		PyEval_RestoreThread(save)
		if finished {
			return true
		}
		if PyErr_CheckSignals(ts) < 0 {
			return false
		}
		if stop = kdfStop(ts); stop == nil {
			stop = func() bool { return false }
		}
	}
}

// PyBytes_FromFunc returns a new bytes object of size bytes that fill fills in
// one call, which keeps nothing of p. When fill returns false the result is
// NULL, and the exception is the caller's to set.
func PyBytes_FromFunc(ts *ThreadState, size int, fill func(p []byte) bool) Value {
	v := PyBytes_FromStringAndSizeNULL(ts, size)
	if v.IsNULL() || !fill(bytesData(v)) {
		return NULL
	}
	return v
}

// PyBytes_FromReader returns a new bytes object of size bytes that read fills,
// a piece at a time, so that a signal ends a long one.
func PyBytes_FromReader(ts *ThreadState, size int, read func(p []byte)) Value {
	v := PyBytes_FromStringAndSizeNULL(ts, size)
	if v.IsNULL() {
		return NULL
	}
	for b := bytesData(v); len(b) > 0; {
		n := min(len(b), 1<<20)
		read(b[:n])
		b = b[n:]
		if PyErr_CheckSignals(ts) < 0 {
			return NULL
		}
	}
	return v
}
