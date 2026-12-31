//go:build (darwin || linux) && !orochi_nossl

// Pumping between a Python socket and the memory BIOs of an SSL engine.
// The engine sees OpenSSL-shaped non-blocking memory transport; this file
// performs the socket select/recv/send side of _ssl.c's PySSL_select loop.

package vm

import (
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

var errSSLPumpRaised = errors.New("SSL socket pump error already raised")

// sslTestHookEINTR, when a test sets it, is asked before each socket call
// of the pump ("send", "recv" or "poll") on the descriptor fd, with the GIL
// released, whether a signal interrupts the call: the call then fails with
// EINTR without being made, as when the kernel delivers a signal to the
// thread during it.
var sslTestHookEINTR atomic.Pointer[func(call string, fd int) bool]

// sslTestHookPump, when a test sets it, is called with "write" when the
// engine e writes to its outgoing memory BIO (on the thread or goroutine
// that runs the operation, with the GIL released, before the write), and
// with "read" when a pass of the pump of e has sent the engine's output, or
// left it to its writer, and is about to look whether there is more and
// whether the engine waits for input from the socket (with the GIL held). A
// test that holds them up orders the engine's writes and the pump's passes
// as the machine may.
var sslTestHookPump atomic.Pointer[func(where string, e *sslEngine)]

// sslTestHookPumpWrite calls sslTestHookPump with "write".
func sslTestHookPumpWrite(e *sslEngine) {
	if h := sslTestHookPump.Load(); h != nil {
		(*h)("write", e)
	}
}

func sslInterrupted(call string, sock *PySocketSockObject) bool {
	h := sslTestHookEINTR.Load()
	return h != nil && (*h)(call, int(get_sock_fd(sock)))
}

func (e *sslEngine) socketObject() (*PySocketSockObject, bool) {
	pyobjPtr := e.pythonObject.Value()
	if pyobjPtr == nil {
		return nil, false
	}
	obj := sslSocketCast(objectValue(pyobjPtr))
	sockptr := obj.socketWeak.Value()
	if sockptr == nil {
		return nil, false
	}
	return cast[PySocketSockObject](sockptr), true
}

func sslBIOPeek(bio *PySSLMemoryBIO, n int) []byte {
	bio.mu.Lock()
	defer bio.mu.Unlock()
	pending := sslBIOPendingLocked(bio)
	if pending < n {
		n = pending
	}
	// Bytes already in a memory BIO are immutable. Appending may replace the
	// backing array but never modifies this prefix while it is borrowed, and
	// only the holder of the engine's sendMu consumes the outgoing BIO, so
	// the pump can borrow it until sslBIODiscard consumes it.
	bio.borrowed = true
	return bio.buf[bio.off : bio.off+n]
}

func sslBIODiscard(bio *PySSLMemoryBIO, n int) {
	bio.mu.Lock()
	defer bio.mu.Unlock()
	bio.borrowed = false
	sslBIOConsumeLocked(bio, n)
}

func sslBIOWriteBytes(bio *PySSLMemoryBIO, data []byte) {
	bio.mu.Lock()
	defer bio.mu.Unlock()
	if !bio.eofWritten {
		sslBIOAppendLocked(bio, data)
		bio.generation++
		sslMemoryBIOSignal(bio)
	}
}

func sslBIOWriteEOF(bio *PySSLMemoryBIO) {
	bio.mu.Lock()
	defer bio.mu.Unlock()
	if !bio.eofWritten {
		bio.eofWritten = true
		bio.generation++
		sslMemoryBIOSignal(bio)
	}
}

// sslBlockingCall returns the interruption of a send or a receive on sock,
// as sock_call_ex takes it for those of the socket module: that of a
// blocking socket waits in the call (socketmodule_eintr.go).
func sslBlockingCall(ts *ThreadState, sock *PySocketSockObject) eintr {
	var e eintr
	if sock.sock_timeout < 0 {
		e = eintr_start_restartable(ts)
	} else if sock_made_blocking(ts, sock) {
		e.cancel, e.stage, e.pre = cancel_wait(ts)
	}
	return e
}

func sslRawSend(ts *ThreadState, sock *PySocketSockObject, data []byte) (int, int) {
	e := sslBlockingCall(ts, sock)
	save := PyEval_SaveThread(ts)
	if sslInterrupted("send", sock) {
		PyEval_RestoreThread(save)
		return -1, int(unix.EINTR)
	}
	n := sock_send_intr(ts, e, sock, len(data), 0, false, func(off, n, flags int) int {
		return libc_send(ts, get_sock_fd(sock), data[off:off+n], flags)
	})
	errno := GET_SOCK_ERROR(ts)
	PyEval_RestoreThread(save)
	return n, errno
}

func sslRawRecv(ts *ThreadState, sock *PySocketSockObject, data []byte) (int, int) {
	e := sslBlockingCall(ts, sock)
	save := PyEval_SaveThreadToWait(ts)
	if sslInterrupted("recv", sock) {
		PyEval_RestoreThread(save)
		return -1, int(unix.EINTR)
	}
	n := sock_recv_intr(ts, e, get_sock_fd(sock), 0, func(flags int) int {
		return libc_recv(ts, get_sock_fd(sock), data, flags)
	})
	errno := GET_SOCK_ERROR(ts)
	PyEval_RestoreThread(save)
	return n, errno
}

// sslSelect is PySSL_select's poll(): it waits until sock is writable
// (writing) or readable, at most interval. It returns 1 on timeout, -1 on
// error (errno set) and 0 otherwise, as internal_select does.
func sslSelect(ts *ThreadState, sock *PySocketSockObject, writing int, interval PyTime_t) int {
	save := PyEval_SaveThread(ts)
	interrupted := sslInterrupted("poll", sock)
	PyEval_RestoreThread(save)
	if interrupted {
		SET_SOCK_ERROR(ts, EINTR)
		return -1
	}
	return internal_select(ts, sock, writing, interval, 0)
}

func sslErrnoIsWouldBlock(errno int) bool {
	return errno == int(unix.EAGAIN) || errno == int(unix.EWOULDBLOCK)
}

func sslRaisePumpOSError(ts *ThreadState, errno int) {
	if errno == 0 {
		errno = int(unix.EIO)
	}
	PyErr_SetFromErrno(ts, PyExc_OSError, errno)
}

// sslPumpRecordNeed reports how many more bytes complete the TLS record
// being accumulated in pumpBuf: first the 5-byte record header, then the
// payload the header announces.
func sslPumpRecordNeed(pumpBuf []byte) int {
	if len(pumpBuf) < 5 {
		return 5 - len(pumpBuf)
	}
	total := 5 + int(pumpBuf[3])<<8 + int(pumpBuf[4])
	if total <= len(pumpBuf) {
		return 0
	}
	return total - len(pumpBuf)
}

// sslPumpCompleteRecord returns pumpBuf as a complete TLS record, or nil if
// more bytes are needed.
func sslPumpCompleteRecord(pumpBuf []byte) []byte {
	if len(pumpBuf) < 5 {
		return nil
	}
	total := 5 + int(pumpBuf[3])<<8 + int(pumpBuf[4])
	if len(pumpBuf) < total {
		return nil
	}
	return pumpBuf
}

// feedPumpBuf passes the record being read in pumpBuf to the engine: its
// header as soon as it is complete, and its body once that is complete.
// ssl3_get_record reads and checks the header before it reads the body,
// so a peer that does not speak TLS, such as a server sending a plaintext
// banner, fails the handshake at once instead of leaving it waiting for
// the body the header seems to announce. The engine checks the header
// before it asks for more, so the body is read only after that.
func (e *sslEngine) feedPumpBuf() {
	if e.pumpFed == 0 && len(e.pumpBuf) >= 5 {
		sslBIOWriteBytes(e.transport.inbio, e.pumpBuf[:5])
		e.pumpFed = 5
	}
	if rec := sslPumpCompleteRecord(e.pumpBuf); rec != nil {
		if len(rec) > e.pumpFed {
			sslBIOWriteBytes(e.transport.inbio, rec[e.pumpFed:])
		}
		e.pumpBuf = e.pumpBuf[:0]
		e.pumpFed = 0
	}
}

// sslRaisePumpTimeout raises the TimeoutError of an operation whose socket
// timed out. SSL_read's and SSL_write's name the call whatever it waited
// for, as _ssl.c's read and write loops do, and SSL_shutdown's (a read
// operation that sends: writer) name what it waited for: the write, when
// wantWrite.
func sslRaisePumpTimeout(ts *ThreadState, kind sslOpKind, writer, wantWrite bool) {
	if kind == sslOpHandshake {
		PyErr_SetString(ts, PyExc_TimeoutError, "_ssl.c:1130: The handshake operation timed out")
		return
	}
	what := "read"
	if kind == sslOpWrite || writer && wantWrite {
		what = "write"
	}
	PyErr_SetString(ts, PyExc_TimeoutError, "The "+what+" operation timed out")
}

// sslRaiseSocketGone raises the SSLError of a socket that is gone before an
// operation starts (get_socket) or closed while it waits (PySSL_select's
// SOCKET_HAS_BEEN_CLOSED). Only the handshake wraps the text with the file
// and line (ERRSTR at _ssl.c:1134); the other operations do not.
func sslRaiseSocketGone(ts *ThreadState, closed bool, kind sslOpKind) {
	state := ssl_get_state(ts)
	msg := "Underlying socket connection gone"
	if closed {
		msg = "Underlying socket has been closed."
		if kind == sslOpHandshake {
			msg = "_ssl.c:1134: " + msg
		}
	}
	if state != nil {
		PyErr_SetString(ts, sslErrorType(state, state.PySSLErrorObject), msg)
	}
}

// flushOutput sends the ciphertext of the outgoing BIO to the socket until
// the BIO is empty or the socket would block. SSL_write sends its own
// records, and SSL_read never sends those of an SSL_write: neither of one
// on another thread nor of one that has not returned (writeOutstanding),
// which OpenSSL keeps in its pending write buffer for the retry. So one
// thread sends at a time, and a read operation leaves the output to a
// handshake, write or shutdown (writer) pumping on another thread or to
// the retry of the write (deferred): sending the writer's records too
// would duplicate or reorder them, and a reader blocked in send() while
// the peer waits for this side to read would deadlock the pair. A writer
// waits for the sender to finish with the GIL released. As OpenSSL's
// ssl3_write_pending does, the sender sends the rest of what a send()
// took only part of, which a signal does to a blocking send(), and sends
// again after a send() that a signal interrupted (EINTR) once the signal
// handlers ran (PEP 475). errno is that of a failed send, 0 if none, and
// -1 if a signal handler raised an exception.
func (e *sslEngine) flushOutput(ts *ThreadState, sock *PySocketSockObject, writer bool) (writeBlocked, deferred bool, errno int) {
	for sslBIOLen(e.transport.outbio) != 0 {
		if !writer && (e.writersActive.Load() > 0 || e.writeOutstanding()) {
			return false, true, 0
		}
		writeBlocked, deferred, errno = e.sendOutput(ts, sock, writer)
		if errno == int(unix.EINTR) {
			// The handlers run without sendMu, which one that uses this
			// socket waits for.
			if PyErr_CheckSignals(ts) != 0 {
				return false, false, -1
			}
			continue
		}
		if writeBlocked || deferred || errno != 0 {
			return writeBlocked, deferred, errno
		}
	}
	return false, false, 0
}

// sendOutput is flushOutput for what is in the outgoing BIO now, up to the
// signal that interrupts a send(): errno is EINTR then.
func (e *sslEngine) sendOutput(ts *ThreadState, sock *PySocketSockObject, writer bool) (writeBlocked, deferred bool, errno int) {
	locked := e.sendMu.TryLock()
	defer func() {
		// Also when the thread ends, in the wait or in the send(), which
		// give the GIL up (runtime_end.go): others wait for sendMu.
		if locked {
			e.sendMu.Unlock()
		}
	}()
	if !locked {
		if !writer {
			return false, true, 0
		}
		// The other thread sends for as long as the peer does not
		// read: the cancellation of the Run of ts interrupts the
		// wait (cancel.go).
		var wait eintr
		wait.cancel, wait.stage, wait.pre = cancel_wait(ts)
		save := PyEval_SaveThread(ts)
		locked = cancel_lock(ts, wait, &e.sendMu)
		PyEval_RestoreThread(save)
		if !locked {
			PyErr_CheckSignals(ts)
			return false, false, -1
		}
	}
	for sslBIOLen(e.transport.outbio) != 0 {
		data := sslBIOPeek(e.transport.outbio, 16384)
		n, err := sslRawSend(ts, sock, data)
		sslBIODiscard(e.transport.outbio, max(n, 0))
		switch {
		case n > 0:
		case n == 0 || sslErrnoIsWouldBlock(err):
			return true, false, 0
		case err == 0:
			return false, false, int(unix.EIO)
		default:
			return false, false, err
		}
	}
	return false, false, 0
}

// waitForSocketOp is the socket-backed counterpart of waitForOp. It pumps
// ciphertext from the outgoing memory BIO to the socket and ciphertext from
// the socket into the incoming memory BIO until the TLS operation finishes,
// the socket timeout expires, or a non-blocking socket would block.
func (e *sslEngine) waitForSocketOp(ts *ThreadState, op *sslPendingOp, watchInput, writer bool) (sslOpResult, bool) {
	sock, ok := e.socketObject()
	if !ok {
		sslRaiseSocketGone(ts, false, op.kind)
		return sslOpResult{err: errSSLPumpRaised}, true
	}
	timeout := sock.sock_timeout
	hasTimeout := timeout > 0
	var deadline PyTime_t
	if hasTimeout {
		deadline = _PyDeadline_Init(timeout)
	}
	remaining := timeout
	var done <-chan struct{}
	if writer {
		e.writersActive.Add(1)
		defer e.writersActive.Add(-1)
	}

	for {
		if get_sock_fd(sock) == INVALID_SOCKET {
			sslRaiseSocketGone(ts, true, op.kind)
			return sslOpResult{err: errSSLPumpRaised}, true
		}

		// Send all ciphertext the engine has produced so far. Keep unsent
		// bytes in the BIO, so a WANT_WRITE retry continues exactly there.
		writeBlocked, deferred, errno := e.flushOutput(ts, sock, writer)
		if errno != 0 {
			if errno > 0 {
				sslRaisePumpOSError(ts, errno)
			}
			return sslOpResult{err: errSSLPumpRaised}, true
		}
		// Whether the operation has finished is looked at before the BIO:
		// what it wrote before it finished is there then. The other way
		// round, one that wrote and finished in between returned with its
		// last records unsent.
		finished := op.finished.Load()
		if h := sslTestHookPump.Load(); h != nil {
			(*h)("read", e)
		}
		// Output that this read left to a writer on another thread does
		// not hold the read up.
		outputPending := !deferred && sslBIOLen(e.transport.outbio) != 0

		if finished && !outputPending {
			return op.result, true
		}

		// inputUnchanged means the engine is blocked for input and no bytes
		// have been added since it started waiting. If the generation changed,
		// it is still consuming what was just fed and will signal again.
		// Only an operation that itself consumes input may wait on the
		// socket's read side here: a concurrent SSL_read commonly has the
		// input engine parked while an SSL_write on another thread merely
		// flushes ciphertext, and a blocking recv in the writer would
		// deadlock the pair (GH-137583-shaped concurrency).
		needRead := watchInput && e.inputUnchanged()
		readBlocked := false
		// Feed the engine one TLS record at a time, and only when it has
		// consumed everything fed so far, in every socket mode. OpenSSL's
		// socket BIO reads exactly the ciphertext of the record being
		// processed when read-ahead is off, as CPython leaves it: the
		// header, then the length the header announces. Bytes after that
		// record stay in the socket, so the cleartext a peer sends right
		// after close_notify is left for the caller of unwrap() (CPython's
		// _ssl__SSLSocket_shutdown_impl relies on this), and select() still
		// reports records the engine has not reached yet, which
		// non-blocking event loops (asyncore) rely on to call SSL_read again.
		if needRead && sslBIOLen(e.transport.inbio) != 0 {
			needRead = false
		}
		// Output that is here though the socket did not block was written
		// after flushOutput looked, and the next pass sends it, or leaves
		// it to its writer. This pass must not wait before that. The engine
		// writes what it sends and then waits for the answer: a client
		// writes its ClientHello and waits for the ServerHello, and a read
		// now would wait for the answer to bytes that were not sent, so
		// that the pair of a threaded handshake waited in recv for good, or
		// until its timeout. And the output can be the record of a write on
		// another thread, which is not in the pump yet (writersActive): a
		// read that waited here for room in the socket left the peer's
		// records where they were, so that a peer that sent more before it
		// read, and the writer, waited as well.
		if !writeBlocked && !deferred && sslBIOLen(e.transport.outbio) != 0 {
			continue
		}
		feeding, pumpBusy := false, false
		if needRead {
			if e.pumpMu.TryLock() {
				feeding = true
			} else {
				needRead = false
				pumpBusy = true
			}
		}
		if feeding {
			if rec := sslPumpCompleteRecord(e.pumpBuf); rec != nil {
				e.feedPumpBuf()
				e.unlockPump()
				continue
			}
			need := sslPumpRecordNeed(e.pumpBuf)
			have := len(e.pumpBuf)
			e.pumpBuf = slices.Grow(e.pumpBuf, need)
			n, errno := sslRawRecv(ts, sock, e.pumpBuf[have:have+need])
			if n > 0 {
				e.pumpBuf = e.pumpBuf[:have+n]
				e.feedPumpBuf()
				e.unlockPump()
				continue
			}
			if n == 0 {
				if len(e.pumpBuf) > e.pumpFed {
					sslBIOWriteBytes(e.transport.inbio, e.pumpBuf[e.pumpFed:])
				}
				e.pumpBuf = e.pumpBuf[:0]
				e.pumpFed = 0
				sslBIOWriteEOF(e.transport.inbio)
				e.unlockPump()
				continue
			}
			e.unlockPump()
			if errno == int(unix.EINTR) {
				// A recv that a signal interrupts runs the handlers and
				// then is one that would block (BIO_sock_should_retry).
				if PyErr_CheckSignals(ts) != 0 {
					return sslOpResult{err: errSSLPumpRaised}, true
				}
				readBlocked = true
			} else if sslErrnoIsWouldBlock(errno) {
				readBlocked = true
			} else {
				sslRaisePumpOSError(ts, errno)
				return sslOpResult{err: errSSLPumpRaised}, true
			}
		}

		if timeout == 0 && (writeBlocked || (needRead && readBlocked)) {
			return sslOpResult{wantWrite: writeBlocked}, false
		}
		if hasTimeout {
			remaining = _PyDeadline_Get(deadline)
			if remaining <= 0 {
				sslRaisePumpTimeout(ts, op.kind, writer, writeBlocked)
				return sslOpResult{err: errSSLPumpRaised}, true
			}
		}

		if writeBlocked {
			res := sslSelect(ts, sock, 1, remaining)
			if res == 1 {
				sslRaisePumpTimeout(ts, op.kind, writer, true)
				return sslOpResult{err: errSSLPumpRaised}, true
			}
			if res < 0 {
				if CHECK_ERRNO(ts, EINTR) {
					// poll() was interrupted by a signal: run the
					// handlers, then wait again for the time that is
					// left, which the next pass computes (PEP 475).
					if PyErr_CheckSignals(ts) != 0 {
						return sslOpResult{err: errSSLPumpRaised}, true
					}
					continue
				}
				sslRaisePumpOSError(ts, GET_SOCK_ERROR(ts))
				return sslOpResult{err: errSSLPumpRaised}, true
			}
			continue
		}
		if needRead && readBlocked {
			res := sslSelect(ts, sock, 0, remaining)
			if res == 1 {
				sslRaisePumpTimeout(ts, op.kind, writer, false)
				return sslOpResult{err: errSSLPumpRaised}, true
			}
			if res < 0 {
				if CHECK_ERRNO(ts, EINTR) {
					if PyErr_CheckSignals(ts) != 0 {
						return sslOpResult{err: errSSLPumpRaised}, true
					}
					continue
				}
				sslRaisePumpOSError(ts, GET_SOCK_ERROR(ts))
				return sslOpResult{err: errSSLPumpRaised}, true
			}
			continue
		}

		// An operation of the waiting threads goes on with what was fed.
		if op.here && !op.finished.Load() && !(watchInput && e.inputUnchanged()) && e.stepOp(ts, op) {
			continue
		}

		// The engine is computing, consuming freshly fed input, or about to
		// produce output. Wait for one of its state transitions. Python
		// callbacks still run on this thread, as in the memory-BIO path.
		cancelled, raised := sslCancelEvent(ts)
		if raised {
			return sslOpResult{err: errSSLPumpRaised}, true
		}
		// Or another thread reads the socket (pumpBusy), until it unlocks
		// the pump or the time is over. A signal of inputWaitCh wakes one
		// thread only: that one reads the socket and wakes the next when it
		// unlocks the pump, so what it saw before this one counted itself
		// is looked at again.
		// A thread that does not wait for input leaves the signal alone, as in
		// waitForOpDone.
		var inputWaitCh chan struct{}
		if watchInput {
			inputWaitCh = e.inputWaitCh
			e.inputWaiters.Add(1)
			again := false
			if pumpBusy {
				if again = e.pumpMu.TryLock(); again {
					e.unlockPump()
				}
			} else {
				again = e.inputUnchanged() && sslBIOLen(e.transport.inbio) == 0
			}
			if again {
				e.inputWaiters.Add(-1)
				continue
			}
		}
		var timer *time.Timer
		var expired <-chan time.Time
		if pumpBusy && hasTimeout {
			timer = time.NewTimer(time.Duration(remaining))
			expired = timer.C
		}
		if done == nil {
			done = e.slotOf(op).doneChan(op)
		}
		save := PyEval_SaveThreadToWait(ts)
		select {
		case <-cancelled:
			PyEval_RestoreThread(save)
		case <-done:
			PyEval_RestoreThread(save)
		case <-inputWaitCh:
			PyEval_RestoreThread(save)
		case <-e.outputWaitCh:
			PyEval_RestoreThread(save)
		case <-expired:
			PyEval_RestoreThread(save)
		case req := <-e.callbackCh:
			PyEval_RestoreThread(save)
			e.handleSNICallback(ts, req)
		}
		if timer != nil {
			timer.Stop()
		}
		if watchInput {
			e.inputWaiters.Add(-1)
		}
	}
}
