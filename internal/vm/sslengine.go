//go:build !orochi_nossl

// Parts of this file are translated to Go, with changes, from these files of
// OpenSSL 3.6:
//   ssl/t1_lib.c
//     Copyright 1995-2026 The OpenSSL Project Authors. All Rights Reserved.
//   ssl/ssl_err.c
//     Copyright The OpenSSL Project Authors
// Licensed under the Apache License 2.0; its text is in section 3.9 of
// THIRD_PARTY_NOTICES.md.

// The TLS engine of _ssl: crypto/tls over memory BIOs.
//
// At most one input operation and one output operation per connection can
// exist. Their results are retained until the Python call that continues the
// operation collects them, so no plaintext is lost across SSLWantReadError
// retries.
//
// The handshake runs on a short-lived operation goroutine because that of
// tls.Conn is synchronous while OpenSSL's memory-BIO API is not. Python
// callbacks are never invoked on those goroutines: the goroutine blocks on a
// response channel and the Python thread that is waiting for the operation
// performs the callback with the GIL held.
//
// Once the handshake is complete, a read runs on the Python thread that calls
// it, with the GIL released (sslPendingOp.here, stepOp): handing each record
// to another thread and back takes longer than decrypting it. An incoming BIO
// that is empty is then an error of the transport (errSSLNoInput), which
// tls.Conn takes as a temporary one: it keeps what it has read of a record,
// and the next Read goes on from there. The operation stays in its slot
// meanwhile, and whoever calls next goes on with it. So do writes, unless
// they are large (sslWritesHere).

package vm

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"weak"
)

type sslOpKind int

const (
	sslOpNone sslOpKind = iota
	sslOpHandshake
	sslOpRead
	sslOpWrite
)

type sslOpResult struct {
	n   int
	err error
	// state is the state of the connection, nil when it is the one that
	// the engine has (connectionState).
	state     *tls.ConnectionState
	wantWrite bool
	// handshakeOnly marks the result of an SSL_write that ran the
	// handshake and took no data (sslSocketWrite).
	handshakeOnly bool
}

type sslPendingOp struct {
	kind sslOpKind
	// here is whether the threads that wait for the operation run it
	// (stepOp), by calling fn, and no goroutine does.
	here bool
	// stepping is set while a thread runs fn.
	stepping atomic.Bool
	fn       func() sslOpResult

	// finished is set once result is there; done is closed then, if a
	// thread waits for it (sslOpSlot.doneChan).
	finished atomic.Bool
	done     chan struct{}
	result   sslOpResult
}

type sslOpTask struct {
	op *sslPendingOp
	fn func() sslOpResult
}

type sslOpSlot struct {
	mu           sync.Mutex
	op           *sslPendingOp
	task         *sslOpTask
	workerActive bool
	signal       chan struct{}
}

const sslOpWorkerIdleTimeout = time.Millisecond

// runWorker executes one operation slot's tasks. It stays alive briefly after
// each task because adjacent SSL_read/SSL_write calls commonly consume one TLS
// record apiece; starting a goroutine for every record dominated localhost
// throughput. The idle timeout keeps the worker bounded even when its Python
// object is dropped without close.
func (s *sslOpSlot) waitForTask() *sslOpTask {
	timer := time.NewTimer(sslOpWorkerIdleTimeout)
	for {
		select {
		case <-s.signal:
			if task := s.takeTask(false); task != nil {
				timer.Stop()
				return task
			}
		case <-timer.C:
			return s.takeTask(true)
		}
	}
}

// takeTask returns the task that waits for the worker, or nil: then, with ends, the
// worker ends.
func (s *sslOpSlot) takeTask(ends bool) *sslOpTask {
	s.mu.Lock()
	defer s.mu.Unlock()
	task := s.task
	s.task = nil
	if task == nil && ends {
		s.workerActive = false
	}
	return task
}

// runWorker is the goroutine of the slot's worker. A mistake in a task ends the run
// of the interpreter of wi, and then the task, for the threads that wait for it.
func (s *sslOpSlot) runWorker(first *sslOpTask, wi weak.Pointer[Interpreter]) {
	task := first
	run_guard_of(wi, func() {
		for ; task != nil; task = s.waitForTask() {
			s.finish(task.op, task.fn())
		}
	})
	if task != nil && !task.op.finished.Load() {
		s.finish(task.op, sslOpResult{err: net.ErrClosed})
	}
}

// finish ends op, an operation of the slot, with res.
func (s *sslOpSlot) finish(op *sslPendingOp, res sslOpResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	op.result = res
	op.finished.Store(true)
	if op.done != nil {
		close(op.done)
	}
}

// doneChan returns the channel that is closed when op, an operation of the
// slot, has finished.
func (s *sslOpSlot) doneChan(op *sslPendingOp) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if op.done == nil {
		op.done = make(chan struct{})
		if op.finished.Load() {
			close(op.done)
		}
	}
	return op.done
}

// getOrStart returns the slot's operation and whether it is of kind. When
// the slot has none, it starts one of kind, which runs the function that
// start returns: start runs only then, under the slot's lock. With here, the
// caller and the threads that wait for the operation run it (stepOp).
func (s *sslOpSlot) getOrStart(ts *ThreadState, kind sslOpKind, here bool, start func() func() sslOpResult) (*sslPendingOp, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.op != nil {
		return s.op, s.op.kind == kind
	}
	op := &sslPendingOp{kind: kind, here: here}
	s.op = op
	if here {
		op.fn = start()
		return op, true
	}
	task := &sslOpTask{op: op, fn: start()}
	if s.workerActive {
		s.task = task
		select {
		case s.signal <- struct{}{}:
		default:
		}
		return op, true
	}
	if s.signal == nil {
		s.signal = make(chan struct{}, 1)
	}
	s.workerActive = true
	go s.runWorker(task, interpreterWeakPointer(ts.interp))
	return op, true
}

func (s *sslOpSlot) collect(op *sslPendingOp) sslOpResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.op == op {
		s.op = nil
	}
	return op.result
}

// busyWithOther reports whether the slot has an operation of another kind.
func (s *sslOpSlot) busyWithOther(kind sslOpKind) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.op != nil && s.op.kind != kind
}

func (s *sslOpSlot) busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.op != nil
}

type sslMemoryTransport struct {
	inbio  *PySSLMemoryBIO
	outbio *PySSLMemoryBIO
	engine *sslEngine

	closed    chan struct{}
	closeOnce sync.Once
	eofHit    atomic.Bool

	// noWait is set while a Python thread runs the operation that reads:
	// Read then fails with errSSLNoInput where it would wait.
	noWait atomic.Bool

	// firstChecked is set once the header of the first record has been
	// checked; headerErr is the error of a header that failed the check.
	firstChecked bool
	// held is the first record of a server when that is an alert, which is
	// being read while holding is set.
	held      []byte
	holding   bool
	headerErr error

	// inRecords follows the records that crypto/tls has read. A Read gives
	// no more than the rest of one record: OpenSSL without read-ahead takes
	// no more either, and crypto/tls would move a part of the next record
	// to the front of its buffer before it reads the rest.
	inRecords sslRecordScanner

	// outRecords follows the records written to the outgoing BIO;
	// sentHandshake is set once one was a handshake record and sentCCS
	// once one was a ChangeCipherSpec.
	outRecords    sslRecordScanner
	sentHandshake atomic.Bool
	sentCCS       atomic.Bool

	// alert is the number of the next fatal alert (setAlert in sslalert.go).
	alert atomic.Int32
}

// sslRecordScanner follows the record headers of a stream of TLS records.
type sslRecordScanner struct {
	hdr  [5]byte
	nhdr int
	left int // bytes of the current record's body still to come
}

// scan takes the next bytes of the stream and calls record with the type
// of each record whose header they complete.
func (s *sslRecordScanner) scan(p []byte, record func(typ byte)) {
	for len(p) != 0 {
		if s.left != 0 {
			n := min(s.left, len(p))
			s.left -= n
			p = p[n:]
			continue
		}
		n := copy(s.hdr[s.nhdr:], p)
		s.nhdr += n
		p = p[n:]
		if s.nhdr < len(s.hdr) {
			return
		}
		record(s.hdr[0])
		s.left = int(s.hdr[3])<<8 | int(s.hdr[4])
		s.nhdr = 0
	}
}

// rest returns how many of the next bytes p of the stream belong to the record
// that the bytes before them have started, or that p starts.
func (s *sslRecordScanner) rest(p []byte) int {
	n := s.left
	if n == 0 {
		hdr := s.hdr
		n = len(hdr) - s.nhdr
		if copy(hdr[s.nhdr:], p) == n {
			n += int(hdr[3])<<8 | int(hdr[4])
		}
	}
	return min(n, len(p))
}

// sslKeyLogWriter is _PySSL_keylog_callback: OpenSSL calls it through the
// context the SSL object has when a secret is logged (SSL_set_SSL_CTX and
// the context attribute change it), which writes the line to that
// context's keylog file, if it has one at that moment. orochi: crypto/tls
// holds a lock of the whole process while it logs, and the write waits when
// the file is a pipe that is full, so the thread of the SSL call writes the
// line, before the call returns (keylogFlush).
type sslKeyLogWriter struct{ e *sslEngine }

func (w sslKeyLogWriter) Write(line []byte) (int, error) {
	if ctx := w.e.socketContext.Load(); ctx != nil {
		if f := ctx.keylogFile.Load(); f != nil {
			w.e.keylogMu.Lock()
			w.e.keylogEntries = append(w.e.keylogEntries, sslKeylogEntry{file: f, line: string(line)})
			w.e.keylogPending.Store(true)
			w.e.keylogMu.Unlock()
		}
	}
	return len(line), nil
}

// sslKeylogEntry is a line that the engine left to keylogFlush, or, without a
// file, the moment at which it emptied the error queue (emptyErrorQueue).
type sslKeylogEntry struct {
	file *os.File
	line string
}

// keylogFlush writes the lines that the engine left. It returns false with
// the exception set when the cancellation of the Run of ts interrupts the
// write to a pipe that is full.
//
// orochi: _PySSL_keylog_callback keeps the exception of a failed BIO_printf,
// chains it to the one it finds pending (3.15) and raises it after the SSL
// call. That write goes through a buffered FILE, which fails only once its
// buffer is full, so the few lines of a handshake never reach it. What
// CPython does see is the failed flush, which BIO_flush leaves in the OpenSSL
// error queue: an SSL call that then returns without completing raises
// SSLError "[BIO] system lib" for it (sslQueuedError).
func (e *sslEngine) keylogFlush(ts *ThreadState) bool {
	for e.keylogPending.Load() {
		e.keylogMu.Lock()
		if len(e.keylogEntries) == 0 {
			e.keylogPending.Store(false)
			e.keylogMu.Unlock()
			return true
		}
		entry := e.keylogEntries[0]
		e.keylogEntries = e.keylogEntries[1:]
		e.keylogMu.Unlock()
		if entry.file == nil {
			e.errorQueueEmptied()
			continue
		}
		err := write_file(ts, entry.file, entry.line)
		for errors.Is(err, syscall.EINTR) {
			if PyErr_CheckSignals(ts) != 0 {
				return false
			}
			err = write_file(ts, entry.file, entry.line)
		}
		switch {
		case err == nil:
		case e.serverSide && strings.HasPrefix(entry.line, "CLIENT_TRAFFIC_SECRET_0 "):
			// A TLS 1.3 server logs this secret once it has the client's
			// Finished, where crypto/tls does so with the rest of its
			// flight: the handshake that completes queues it.
			e.keylogDeferred.Store(true)
		default:
			sslErrorQueue.Add(1)
		}
	}
	return true
}

// emptyErrorQueue empties the error queue, after the errors of the lines that
// keylogFlush has still to write.
func (e *sslEngine) emptyErrorQueue() {
	e.keylogMu.Lock()
	defer e.keylogMu.Unlock()
	if len(e.keylogEntries) == 0 {
		e.errorQueueEmptied()
		return
	}
	e.keylogEntries = append(e.keylogEntries, sslKeylogEntry{})
}

func (e *sslEngine) errorQueueEmptied() {
	sslErrorQueue.Store(0)
	if e.keylogDeferred.Swap(false) {
		sslErrorQueue.Add(1)
	}
}

// sslErrorQueue counts the entries of OpenSSL's error queue that a failed
// flush of the keylog file left (ERR_raise in file_ctrl). The queue belongs
// to a thread and every SSL object that it calls, and the next SSL call
// that returns without completing finds an entry in SSL_get_error and
// raises it: SSL_ERROR_SYSCALL, as the first entry is the system error,
// with the text of the last one. Raising it empties the queue
// (PySSL_SetError); so do a handshake that a server completes and the
// session ticket that a TLS 1.3 client reads.
//
// orochi: the count is shared by all threads, where the queue is a
// thread's: only a keylog file that fails to write puts anything in it.
var sslErrorQueue atomic.Int32

// sslQueuedError raises the error that SSL_get_error finds in the queue
// for a call that returned without completing, and reports whether there
// was one.
func sslQueuedError(ts *ThreadState, state *sslmoduleState, line int) bool {
	if sslErrorQueue.Swap(0) == 0 {
		return false
	}
	fillAndSetSSLError(ts, state, NULL, 5, "system lib", "BIO", "", -1, "", line)
	return true
}

// sslRecordHeaderError is a record header that OpenSSL's record layer
// rejects: reason and text are the error it reports.
type sslRecordHeaderError struct {
	reason, text string
}

func (e *sslRecordHeaderError) Error() string { return e.text }

// sslCheckFirstRecordHeader checks the header of the first record as
// OpenSSL's record layer does before it reads the body (ssl3_get_record,
// tls_default_validate_record_header). A peer that does not speak TLS
// fails here at once, without an alert, and errors that come with an
// alert are reported as RECORD_LAYER_FAILURE (the alert is SSLfatal's).
// alert is the alert to send, nil if none.
func sslCheckFirstRecordHeader(hdr []byte, serverSide bool) (err error, alert []byte) {
	if serverSide && hdr[0]&0x80 != 0 && hdr[2] == 1 {
		// An SSLv2 format ClientHello, which has its own header.
		return nil, nil
	}
	if hdr[1] != 3 {
		// Not even the major version of SSLv3 and TLS.
		for _, method := range []string{"GET ", "POST ", "HEAD ", "PATCH", "OPTIO", "DELET", "TRACE", "PUT "} {
			if strings.HasPrefix(string(hdr), method) {
				return &sslRecordHeaderError{"HTTP_REQUEST", "http request"}, nil
			}
		}
		if strings.HasPrefix(string(hdr), "CONNE") {
			return &sslRecordHeaderError{"HTTPS_PROXY_REQUEST", "https proxy request"}, nil
		}
		return &sslRecordHeaderError{"WRONG_VERSION_NUMBER", "wrong version number"}, nil
	}
	version := byte(3)
	if !serverSide {
		version = 1
	}
	if int(hdr[3])<<8|int(hdr[4]) > 16384 {
		// Longer than a record that is not encrypted can be.
		return &sslRecordHeaderError{"RECORD_LAYER_FAILURE", "record layer failure"}, []byte{21, 3, version, 0, 2, 2, 22}
	}
	alertLength := hdr[3] == 0 && hdr[4] == 2
	if hdr[0] != 22 && (hdr[0] != 21 || serverSide && !alertLength) {
		// Neither a handshake nor an alert, which ssl3_read_bytes rejects
		// with an unexpected_message alert. A server rejects an alert too,
		// once it is complete (sslMemoryTransport.Read).
		return &sslRecordHeaderError{"UNEXPECTED_MESSAGE", "unexpected message"}, []byte{21, 3, version, 0, 2, 2, 10}
	}
	if hdr[0] == 21 && !alertLength {
		// Not the two bytes of an alert. No more of it is waited for: the
		// peer may have sent all it has.
		return &sslRecordHeaderError{"INVALID_ALERT", "invalid alert"}, []byte{21, 3, version, 0, 2, 2, 10}
	}
	return nil, nil
}

func (t *sslMemoryTransport) inputGeneration() uint64 {
	t.inbio.mu.Lock()
	generation := t.inbio.generation
	t.inbio.mu.Unlock()
	return generation
}

// errSSLNoInput is the error of a Read of the transport that would wait for
// input (noWait). It is a temporary net.Error, after which crypto/tls reads
// on where it was.
var errSSLNoInput net.Error = sslNoInputError{}

type sslNoInputError struct{}

func (sslNoInputError) Error() string   { return "the incoming BIO is empty" }
func (sslNoInputError) Timeout() bool   { return true }
func (sslNoInputError) Temporary() bool { return true }

func (t *sslMemoryTransport) Read(p []byte) (int, error) {
	if t.headerErr != nil {
		return 0, t.headerErr
	}
	for {
		in := t.take(p)
		if in.n != 0 {
			return in.n, nil
		}
		if in.failed != nil {
			t.headerErr = in.failed
			if in.alert != nil {
				t.Write(in.alert)
			}
			return 0, in.failed
		}
		if in.eof {
			t.eofHit.Store(true)
			return 0, io.EOF
		}
		if t.engine != nil {
			t.engine.inputWaitGen.Store(in.generation)
			t.engine.inputWaiting.Store(true)
		}
		if in.notify == nil {
			return 0, errSSLNoInput
		}
		if t.engine != nil {
			t.engine.signalInputWait()
		}
		select {
		case <-in.notify:
			if t.engine != nil {
				t.engine.inputWaiting.Store(false)
				t.engine.signalInputWait()
			}
		case <-t.closed:
			if t.engine != nil {
				t.engine.inputWaiting.Store(false)
			}
			return 0, net.ErrClosed
		}
	}
}

// sslInput is what take finds: n bytes, the error of a first record that is none, with
// the alert for it, the end of the input, or nothing. Then notify, which is nil when
// the transport does not wait, is closed when there is more than at generation.
type sslInput struct {
	n          int
	failed     error
	alert      []byte
	eof        bool
	generation uint64
	notify     <-chan struct{}
}

// take reads what the incoming BIO has into p, for Read.
func (t *sslMemoryTransport) take(p []byte) sslInput {
	t.inbio.mu.Lock()
	defer t.inbio.mu.Unlock()
	pending := sslBIOPendingLocked(t.inbio)
	if !t.firstChecked && pending != 0 {
		if pending >= 5 {
			t.firstChecked = true
			hdr := t.inbio.buf[t.inbio.off : t.inbio.off+5]
			serverSide := t.engine != nil && t.engine.serverSide
			if err, alert := sslCheckFirstRecordHeader(hdr, serverSide); err != nil {
				return sslInput{failed: err, alert: alert}
			}
			// An alert, of two bytes as checked, is held until it is
			// complete, for sslCloseNotifyFatal or for a server to
			// reject it. The bytes leave the BIO, because the engine
			// reads the body only once the header was consumed.
			t.holding = hdr[0] == 21
		} else if !t.inbio.eofWritten {
			// Wait for the whole header of the first record.
			pending = 0
		}
	}
	if t.holding {
		n := min(sslAlertRecordSize-len(t.held), pending)
		t.held = append(t.held, t.inbio.buf[t.inbio.off:t.inbio.off+n]...)
		sslBIOConsumeLocked(t.inbio, n)
		pending = 0
		if len(t.held) == sslAlertRecordSize || t.inbio.eofWritten {
			t.holding = false
			if t.engine != nil && t.engine.serverSide {
				if len(t.held) == sslAlertRecordSize {
					return sslInput{failed: &sslRecordHeaderError{"UNEXPECTED_MESSAGE", "unexpected message"},
						alert: []byte{21, 3, 3, 0, 2, 2, 10}}
				}
			} else if err := sslCloseNotifyFatal(t.held); err != nil {
				return sslInput{failed: err}
			}
		}
	}
	if !t.holding && len(t.held) != 0 {
		n := copy(p, t.held)
		t.held = t.held[n:]
		return sslInput{n: n}
	}
	if pending != 0 {
		next := t.inbio.buf[t.inbio.off:]
		n := copy(p, next[:t.inRecords.rest(next)])
		t.inRecords.scan(p[:n], func(byte) {})
		sslBIOConsumeLocked(t.inbio, n)
		return sslInput{n: n}
	}
	if t.inbio.eofWritten {
		return sslInput{eof: true}
	}
	if t.noWait.Load() {
		return sslInput{generation: t.inbio.generation}
	}
	if t.inbio.notify == nil {
		t.inbio.notify = make(chan struct{})
	}
	return sslInput{generation: t.inbio.generation, notify: t.inbio.notify}
}

func (t *sslMemoryTransport) Write(p []byte) (int, error) {
	if t.engine != nil {
		sslTestHookPumpWrite(t.engine)
	}
	t.outbio.mu.Lock()
	defer t.outbio.mu.Unlock()
	// BIO_write takes data also after MemoryBIO.write_eof, which only
	// MemoryBIO.write minds.
	written := len(p)
	p = t.replaceAlert(p)
	sslBIOAppendLocked(t.outbio, p)
	// The outgoing BIO can be the incoming one of the peer (wrap_bio(a, b)
	// and wrap_bio(b, a)), whose reads wait for the signal.
	t.outbio.generation++
	sslMemoryBIOSignal(t.outbio)
	t.outRecords.scan(p, func(typ byte) {
		switch typ {
		case 20:
			t.sentCCS.Store(true)
		case 22:
			t.sentHandshake.Store(true)
		}
	})
	if t.engine != nil && t.engine.outputWaitCh != nil {
		select {
		case t.engine.outputWaitCh <- struct{}{}:
		default:
		}
	}
	return written, nil
}

func (t *sslMemoryTransport) Close() error {
	t.closeOnce.Do(func() { close(t.closed) })
	return nil
}

type sslNetAddr string

func (a sslNetAddr) Network() string { return "memory" }
func (a sslNetAddr) String() string  { return string(a) }

func (t *sslMemoryTransport) LocalAddr() net.Addr                { return sslNetAddr("local") }
func (t *sslMemoryTransport) RemoteAddr() net.Addr               { return sslNetAddr("remote") }
func (t *sslMemoryTransport) SetDeadline(tm time.Time) error     { return nil }
func (t *sslMemoryTransport) SetReadDeadline(tm time.Time) error { return nil }
func (t *sslMemoryTransport) SetWriteDeadline(tm time.Time) error {
	return nil
}

type sslSNICallbackRequest struct {
	serverName string
	// base is the configuration the socket was wrapped with, and policy
	// the verification settings SSL_new copied from its context.
	base     *tls.Config
	policy   sslServerVerifyPolicy
	response chan sslSNICallbackResponse
}

// sslServerVerifyPolicy is what a server connection keeps of its original
// context for verifying the client's certificate when the servername
// callback switches contexts: SSL_new copied the verify mode and the
// X509_VERIFY_PARAM into the SSL, which SSL_set_SSL_CTX leaves alone.
type sslServerVerifyPolicy struct {
	mode      int
	flags     uint64
	hostFlags uint64
}

type sslSNICallbackResponse struct {
	config *tls.Config
	err    error
	// alert is the number of the alert that ends the handshake with err.
	alert int
}

type sslClientSessionCache struct {
	mu      sync.Mutex
	engine  *sslEngine
	pending *tls.ClientSessionState
	latest  *tls.ClientSessionState
}

func (c *sslClientSessionCache) Get(key string) (*tls.ClientSessionState, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending == nil {
		return nil, false
	}
	return c.pending, true
}

func (c *sslClientSessionCache) Put(key string, cs *tls.ClientSessionState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// The session ticket that the client reads empties the error queue.
	c.engine.emptyErrorQueue()
	if cs == nil {
		c.pending = nil
		c.latest = nil
		return
	}
	c.latest = cs
}

func (c *sslClientSessionCache) setPending(cs *tls.ClientSessionState) {
	c.mu.Lock()
	c.pending = cs
	c.mu.Unlock()
}

// offered reports whether the session setter gave the client a session
// to offer (SSL_set_session).
func (c *sslClientSessionCache) offered() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pending != nil
}

func (c *sslClientSessionCache) getLatest() *tls.ClientSessionState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.latest
}

type sslEngine struct {
	conn      *tls.Conn
	transport *sslMemoryTransport

	input  sslOpSlot
	output sslOpSlot

	inputWaiting atomic.Bool
	inputWaitGen atomic.Uint64
	inputWaitCh  chan struct{}
	outputWaitCh chan struct{}
	callbackCh   chan *sslSNICallbackRequest
	hasSocket    bool
	// callbackThread is the thread state that runs the servername callback
	// of the handshake, nil while none runs.
	callbackThread atomic.Pointer[ThreadState]
	// localSigalg is the signature algorithm this endpoint last signed
	// its handshake with (sslSigRecorder), 0 before it did.
	localSigalg atomic.Uint32

	pythonObject weak.Pointer[Object]
	// contextWeak is the context the SSL object was made with (OpenSSL's
	// session_ctx, which the SSL object keeps without the Python object of
	// the context: the SSLContext object may be freed once the socket's
	// context attribute has changed, as the attribute is the only
	// reference of the socket to it, test_ssl's
	// test_sni_callback_context_released_before_second_client_hello).
	contextWeak weak.Pointer[Object]
	// socketContext is the context of the SSL object, which its context
	// attribute changes (SSL_set_SSL_CTX): sslKeyLogWriter logs through it
	// and the servername callback and certificate are those of it.
	socketContext atomic.Pointer[PySSLContext]
	serverSide    bool
	hostname      string
	// keylogDeferred is whether the keylog line of a TLS 1.3 server that
	// OpenSSL writes when the handshake completes failed to write.
	keylogDeferred  atomic.Bool
	keylogCompleted atomic.Bool
	// keylogEntries are what the engine left to keylogFlush, if keylogPending.
	keylogMu      sync.Mutex
	keylogEntries []sslKeylogEntry
	keylogPending atomic.Bool

	// plain is the plaintext of the record that was read last, from
	// plainOff on, in memory of plainPool.
	plainMu       sync.Mutex
	plain         *sslPlainBuf
	plainOff      int
	plainEnd      int
	plainPool     *sync.Pool
	afterPlainErr error

	// pumpBuf holds the record the socket pump is reading, of which the
	// first pumpFed bytes are in the input BIO already.
	pumpMu  sync.Mutex
	pumpBuf []byte
	pumpFed int
	// inputWaiters counts the threads that wait in waitForSocketOp for the
	// engine to want input, or for pumpMu: the thread that unlocks pumpMu
	// wakes one of them (unlockPump).
	inputWaiters atomic.Int32

	// noProtocols is set when the context enabled no protocol version,
	// noGroups when a client's groups give it none that it can offer.
	noProtocols      bool
	noGroups         bool
	noProtocolsAlert sync.Once

	// sendMu is held by the one thread that sends the outgoing BIO to the
	// socket; writersActive counts the threads pumping a handshake, write
	// or shutdown. See sslEngine.flushOutput.
	sendMu        sync.Mutex
	writersActive atomic.Int32

	// writeMu is held by the one thread that is in SSL_write, writeOwner:
	// the output slot takes a second SSL_write for a retry of the first,
	// which returns what the first wrote.
	writeMu    PyMutex
	writeOwner *ThreadState

	stateMu          sync.Mutex
	state            tls.ConnectionState
	verifiedChain    []*x509.Certificate // SSL_get0_verified_chain, nil for NULL
	verifyResult     int                 // SSL_get_verify_result
	sessionCache     *sslClientSessionCache
	clientCiphers    []uint16
	serverCipherIDs  map[uint16]bool
	shutdownSent     bool
	handshakeStarted bool
	// failed is set when the connection failed the way OpenSSL's SSLfatal
	// leaves it: in init, with its state machine in MSG_FLOW_ERROR, where
	// SSL_read and SSL_do_handshake fail with no error queued (an EOF, for
	// CPython) and SSL_shutdown with SHUTDOWN_WHILE_IN_INIT.
	failed bool
	// receivedShutdown is SSL_RECEIVED_SHUTDOWN: the peer's records ended
	// (peerClosed), and SSL_read returns 0 with SSL_ERROR_ZERO_RETURN.
	receivedShutdown bool

	// gotEOFError is got_eof_error: once an SSLEOFError was raised for the
	// connection, read, write and do_handshake raise it again at once.
	gotEOFError bool

	// ignoreUnexpectedEOF is SSL_OP_IGNORE_UNEXPECTED_EOF of the options
	// that SSL_new copied from the context.
	ignoreUnexpectedEOF bool

	// noTicket is SSL_OP_NO_TICKET of the options that SSL_new copied,
	// and ticketExpected is set when a server will issue a TLS 1.2 ticket
	// to a client that offered the session_ticket extension.
	noTicket       bool
	ticketExpected bool

	// handshakeCounted and handshakeEndCounted are set once the start and
	// the end of the handshake are in the context's session statistics.
	handshakeCounted    bool
	handshakeEndCounted bool
}

// contextObject returns the context the SSL object was made with, or NULL
// once its Python object is gone.
func (e *sslEngine) contextObject() Value {
	if o := e.contextWeak.Value(); o != nil {
		return objectValue(o)
	}
	return NULL
}

// handshake runs the handshake for SSL_do_handshake, and for SSL_read and
// SSL_write in init, and keeps the session statistics of the context the
// connection was made with (session_ctx) as OpenSSL's state machine does,
// once whichever call runs it: connect or accept once the connection has
// a protocol version (tls_setup_handshake), and when the handshake ends
// connect_good or accept_good and a hit for a resumed session
// (tls_finish_handshake, and ssl_get_prev_session for a server), or a miss
// for a client whose session the server did not resume
// (tls_process_server_hello).
func (e *sslEngine) handshake() error {
	if err := e.checkProtocols(); err != nil {
		return err
	}
	ctxv := e.contextObject()
	e.stateMu.Lock()
	start := !e.handshakeCounted
	e.handshakeCounted = true
	e.stateMu.Unlock()
	if start && !ctxv.IsNULL() {
		ctx := sslContextCast(ctxv)
		ctx.mu.Lock()
		if e.serverSide {
			ctx.sessionStats["accept"]++
		} else {
			ctx.sessionStats["connect"]++
		}
		ctx.mu.Unlock()
	}
	err := e.conn.Handshake()
	if err == nil && e.serverSide && !e.keylogCompleted.Swap(true) {
		// A server that completes its handshake empties the error queue
		// before the secret of the client's traffic is logged.
		e.emptyErrorQueue()
	}
	st := e.conn.ConnectionState()
	if errors.Is(err, net.ErrClosed) {
		// The SSL object was dropped.
		return err
	}
	e.stateMu.Lock()
	// The connection's state is the handshake's from now on, also while
	// the SSL_read that ran it waits for data (SSL_is_init_finished).
	e.state = st
	end := !e.handshakeEndCounted
	e.handshakeEndCounted = true
	e.stateMu.Unlock()
	if !end {
		return err
	}
	ctxv = e.contextObject()
	if ctxv.IsNULL() {
		// The context is gone, and its statistics with it.
		return err
	}
	ctx := sslContextCast(ctxv)
	offered := !e.serverSide && e.sessionCache != nil && e.sessionCache.offered()
	ctx.mu.Lock()
	switch {
	case err == nil && e.serverSide:
		ctx.sessionStats["accept_good"]++
	case err == nil:
		ctx.sessionStats["connect_good"]++
	}
	if st.DidResume && (e.serverSide || err == nil) {
		ctx.sessionStats["hits"]++
	}
	if offered && st.Version != 0 && !st.DidResume {
		ctx.sessionStats["misses"]++
	}
	ctx.mu.Unlock()
	return err
}

// peerClosed reports whether err of crypto/tls is the end of the peer's
// records that OpenSSL takes as SSL_RECEIVED_SHUTDOWN, with no error: a
// close_notify alert, or, with SSL_OP_IGNORE_UNEXPECTED_EOF, an EOF of the
// transport (ossl_tls_handle_rlayer_return). Without that option, an EOF
// of the transport is UNEXPECTED_EOF_WHILE_READING.
func (e *sslEngine) peerClosed(err error) bool {
	if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return false
	}
	if !e.transport.eofHit.Load() {
		return errors.Is(err, io.EOF)
	}
	return e.ignoreUnexpectedEOF
}

// raiseError raises the error of an SSL call that crypto/tls failed with
// err. The end of the peer's records (peerClosed) sets
// SSL_RECEIVED_SHUTDOWN and is SSL_ERROR_ZERO_RETURN, also in the
// handshake.
//
// orochi: after a close_notify in the handshake, OpenSSL's next
// SSL_do_handshake or SSL_write reads on (WANT_READ until more records or
// an EOF come); crypto/tls's handshake has ended with it, so they raise
// SSLZeroReturnError again.
func (e *sslEngine) raiseError(ts *ThreadState, state *sslmoduleState, err error, line int) {
	sslErrorQueue.Store(0)
	if e.peerClosed(err) {
		e.stateMu.Lock()
		e.receivedShutdown = true
		e.stateMu.Unlock()
		fillAndSetSSLError(ts, state, state.PySSLZeroReturnError, 6, "TLS/SSL connection has been closed (EOF)", "", "", -1, "", line)
		return
	}
	if sslErrorIsFatal(err) {
		// SSLfatal: the connection is in error from now on. A fatal alert
		// of the peer also sets SSL_RECEIVED_SHUTDOWN (ssl3_read_bytes).
		_, alert := sslRemoteAlert(err)
		e.stateMu.Lock()
		e.failed = true
		if alert {
			e.receivedShutdown = true
		}
		e.stateMu.Unlock()
	}
	sslRaiseGoError(ts, state, e, err, line)
}

// handshakeCipherSet reports whether OpenSSL's session has the cipher of a
// handshake that st, its state, has not completed (SSL_get_current_cipher).
// TLS 1.3 sets it with the handshake keys (tls13_setup_key_block), once a
// client has read the ServerHello and a server has sent it. TLS 1.2 sets it
// with a ChangeCipherSpec, this side's (ossl_statem_*_post_work) or the
// peer's (ssl3_do_change_cipher_spec); only this side's is known here, as
// crypto/tls may have read the peer's before it failed on a record before.
func (e *sslEngine) handshakeCipherSet(st tls.ConnectionState) bool {
	if st.Version >= tls.VersionTLS13 {
		return !e.serverSide || e.transport.sentHandshake.Load()
	}
	return e.transport.sentCCS.Load()
}

// sslRemoteAlert reports the number of the fatal alert from the peer that
// crypto/tls failed with as err, if it did.
func sslRemoteAlert(err error) (uint8, bool) {
	var opErr *net.OpError
	if !errors.As(err, &opErr) || opErr.Op != "remote error" {
		return 0, false
	}
	// crypto/tls's alert type is unexported: take its number.
	v := reflect.ValueOf(opErr.Err)
	if v.Kind() != reflect.Uint8 {
		return 0, false
	}
	return uint8(v.Uint()), true
}

// sslAlertReasons are OpenSSL's reasons for a fatal alert from the peer
// (SSL_R_SSLV3_ALERT_*, SSL_R_TLSV1_* and SSL_R_TLSV13_*, numbered
// SSL_AD_REASON_OFFSET plus the alert's number) with their strings
// (ssl_err.c), by the alert's number.
var sslAlertReasons = map[uint8][2]string{
	10:  {"SSLV3_ALERT_UNEXPECTED_MESSAGE", "ssl/tls alert unexpected message"},
	20:  {"SSLV3_ALERT_BAD_RECORD_MAC", "ssl/tls alert bad record mac"},
	21:  {"TLSV1_ALERT_DECRYPTION_FAILED", "tlsv1 alert decryption failed"},
	22:  {"TLSV1_ALERT_RECORD_OVERFLOW", "tlsv1 alert record overflow"},
	30:  {"SSLV3_ALERT_DECOMPRESSION_FAILURE", "ssl/tls alert decompression failure"},
	40:  {"SSLV3_ALERT_HANDSHAKE_FAILURE", "ssl/tls alert handshake failure"},
	41:  {"SSLV3_ALERT_NO_CERTIFICATE", "ssl/tls alert no certificate"},
	42:  {"SSLV3_ALERT_BAD_CERTIFICATE", "ssl/tls alert bad certificate"},
	43:  {"SSLV3_ALERT_UNSUPPORTED_CERTIFICATE", "ssl/tls alert unsupported certificate"},
	44:  {"SSLV3_ALERT_CERTIFICATE_REVOKED", "ssl/tls alert certificate revoked"},
	45:  {"SSLV3_ALERT_CERTIFICATE_EXPIRED", "ssl/tls alert certificate expired"},
	46:  {"SSLV3_ALERT_CERTIFICATE_UNKNOWN", "ssl/tls alert certificate unknown"},
	47:  {"SSLV3_ALERT_ILLEGAL_PARAMETER", "ssl/tls alert illegal parameter"},
	48:  {"TLSV1_ALERT_UNKNOWN_CA", "tlsv1 alert unknown ca"},
	49:  {"TLSV1_ALERT_ACCESS_DENIED", "tlsv1 alert access denied"},
	50:  {"TLSV1_ALERT_DECODE_ERROR", "tlsv1 alert decode error"},
	51:  {"TLSV1_ALERT_DECRYPT_ERROR", "tlsv1 alert decrypt error"},
	60:  {"TLSV1_ALERT_EXPORT_RESTRICTION", "tlsv1 alert export restriction"},
	70:  {"TLSV1_ALERT_PROTOCOL_VERSION", "tlsv1 alert protocol version"},
	71:  {"TLSV1_ALERT_INSUFFICIENT_SECURITY", "tlsv1 alert insufficient security"},
	80:  {"TLSV1_ALERT_INTERNAL_ERROR", "tlsv1 alert internal error"},
	86:  {"TLSV1_ALERT_INAPPROPRIATE_FALLBACK", "tlsv1 alert inappropriate fallback"},
	90:  {"TLSV1_ALERT_USER_CANCELLED", "tlsv1 alert user cancelled"},
	100: {"TLSV1_ALERT_NO_RENEGOTIATION", "tlsv1 alert no renegotiation"},
	109: {"TLSV13_ALERT_MISSING_EXTENSION", "tlsv13 alert missing extension"},
	110: {"TLSV1_UNSUPPORTED_EXTENSION", "tlsv1 unsupported extension"},
	111: {"TLSV1_CERTIFICATE_UNOBTAINABLE", "tlsv1 certificate unobtainable"},
	112: {"TLSV1_UNRECOGNIZED_NAME", "tlsv1 unrecognized name"},
	113: {"TLSV1_BAD_CERTIFICATE_STATUS_RESPONSE", "tlsv1 bad certificate status response"},
	114: {"TLSV1_BAD_CERTIFICATE_HASH_VALUE", "tlsv1 bad certificate hash value"},
	115: {"TLSV1_ALERT_UNKNOWN_PSK_IDENTITY", "tlsv1 alert unknown psk identity"},
	116: {"TLSV13_ALERT_CERTIFICATE_REQUIRED", "tlsv13 alert certificate required"},
	120: {"TLSV1_ALERT_NO_APPLICATION_PROTOCOL", "tlsv1 alert no application protocol"},
}

// sslErrorIsFatal reports whether OpenSSL fails the connection (SSLfatal)
// with the error that crypto/tls returned as err. SSL_write after
// close_notify and SSL_shutdown in init fail without it.
func sslErrorIsFatal(err error) bool {
	if errors.Is(err, errSSLWouldBlock) || errors.Is(err, errSSLPumpRaised) {
		return false
	}
	switch err.Error() {
	case "tls: protocol is shutdown", "tls: CloseWrite called before handshake complete":
		return false
	}
	return true
}

// getSocket is get_socket: a connection over a socket fails with
// "Underlying socket connection gone" once the socket was collected or
// closed (or detached). Connections over memory BIOs have none.
func (e *sslEngine) getSocket(ts *ThreadState, state *sslmoduleState, line int) bool {
	if !e.hasSocket {
		return true
	}
	if sock, ok := e.socketObject(); !ok || get_sock_fd(sock) == INVALID_SOCKET {
		fillAndSetSSLError(ts, state, NULL, 0, "Underlying socket connection gone", "", "", -1, "", line)
		return false
	}
	return true
}

// eofError is fill_and_set_sslerror for an SSLEOFError of the connection,
// which sets got_eof_error.
func (e *sslEngine) eofError(ts *ThreadState, state *sslmoduleState, library, reason string, line int) {
	e.stateMu.Lock()
	e.gotEOFError = true
	e.stateMu.Unlock()
	fillAndSetSSLError(ts, state, state.PySSLEOFError, 8, "EOF occurred in violation of protocol", library, reason, -1, "", line)
}

// setEOFError is set_eof_error: the error of a call that follows an EOF
// error, if there was one.
func (e *sslEngine) setEOFError(ts *ThreadState, state *sslmoduleState) bool {
	e.stateMu.Lock()
	got := e.gotEOFError
	e.stateMu.Unlock()
	if got {
		fillAndSetSSLError(ts, state, state.PySSLEOFError, 8, "EOF occurred in violation of protocol", "", "", -1, "", 675)
	}
	return got
}

// failedCallError raises the error of an SSL call on a connection that a
// fatal error left in init (failed): its handshake fails at once with no
// error queued, which SSL_get_error makes SSL_ERROR_ZERO_RETURN once
// SSL_RECEIVED_SHUTDOWN is set and SSL_ERROR_SYSCALL, an EOF for CPython,
// otherwise. It reports false, raising nothing, while the connection has
// not failed.
func (e *sslEngine) failedCallError(ts *ThreadState, state *sslmoduleState, line int) bool {
	e.stateMu.Lock()
	failed, received := e.failed, e.receivedShutdown
	e.stateMu.Unlock()
	if !failed {
		return false
	}
	if received {
		fillAndSetSSLError(ts, state, state.PySSLZeroReturnError, 6, "TLS/SSL connection has been closed (EOF)", "", "", -1, "", line)
	} else {
		e.eofError(ts, state, "", "", line)
	}
	return true
}

// unlockPump unlocks pumpMu and wakes a thread that waits, which reads the
// socket next, or waits for it with the timeout of its own.
func (e *sslEngine) unlockPump() {
	e.pumpMu.Unlock()
	if e.inputWaiters.Load() != 0 {
		e.signalInputWait()
	}
}

func (e *sslEngine) signalInputWait() {
	select {
	case e.inputWaitCh <- struct{}{}:
	default:
	}
}

// sslEnabledVersions is the range of protocol versions a connection
// enables, as ssl_get_min_max_version computes it from the context's
// minimum and maximum versions and its SSL_OP_NO_* options. crypto/tls
// implements TLS 1.2 and 1.3 of them; the security level of a default
// context disables the older versions (SSL_SECOP_VERSION) anyway. ok is
// false when no version is left: SSL_R_NO_PROTOCOLS_AVAILABLE.
func sslEnabledVersions(minv, maxv int, options uint64) (lo, hi uint16, ok bool) {
	enabled := func(v int, noOption uint64) bool {
		if minv > v {
			return false
		}
		if maxv != pyProtoMaximumSupported && maxv < v {
			return false
		}
		return options&noOption == 0
	}
	has12 := enabled(pyProtoTLSv1_2, sslOpNoTLSv1_2)
	has13 := enabled(pyProtoTLSv1_3, sslOpNoTLSv1_3)
	switch {
	case has12 && has13:
		return tls.VersionTLS12, tls.VersionTLS13, true
	case has12:
		return tls.VersionTLS12, tls.VersionTLS12, true
	case has13:
		return tls.VersionTLS13, tls.VersionTLS13, true
	}
	return 0, 0, false
}

// errSSLNoProtocols is ssl_get_min_max_version's failure: the context's
// versions and options leave no protocol version enabled.
var errSSLNoProtocols = errors.New("no protocols available")

// sslProtocolVersionAlert is the fatal protocol_version alert record that
// SSLfatal sends when no protocol version is available.
var sslProtocolVersionAlert = []byte{21, 3, 3, 0, 2, 2, 70}

// errSSLNoSuitableGroups is tls_construct_ctos_supported_groups's
// failure: the client has no group to offer for its versions.
var errSSLNoSuitableGroups = errors.New("no suitable groups")

// sslInternalErrorAlert is the fatal internal_error alert record that
// SSLfatal sends before the ClientHello.
var sslInternalErrorAlert = []byte{21, 3, 1, 0, 2, 2, 80}

// checkProtocols fails a handshake that has no protocol version to offer
// before it sends or reads anything, as tls_setup_handshake does, or a
// client's that has no group to offer, as its ClientHello's construction
// does, and sends the alert SSLfatal sends with it.
func (e *sslEngine) checkProtocols() error {
	switch {
	case e.noProtocols:
		e.noProtocolsAlert.Do(func() {
			e.transport.Write(sslProtocolVersionAlert)
		})
		return errSSLNoProtocols
	case e.noGroups:
		e.noProtocolsAlert.Do(func() {
			e.transport.Write(sslInternalErrorAlert)
		})
		return errSSLNoSuitableGroups
	}
	return nil
}

func sslALPNProtocols(wire []byte) []string {
	var out []string
	for len(wire) != 0 {
		n := int(wire[0])
		wire = wire[1:]
		if len(wire) < n {
			break
		}
		out = append(out, string(wire[:n]))
		wire = wire[n:]
	}
	return out
}

// sslTLSGroups are the groups that SSL_CTX_set1_groups takes by NID
// (ssl/t1_lib.c's nid_to_group), by the short name of the NID, with their
// TLS code points.
var sslTLSGroups = map[string]tls.CurveID{
	"sect163k1":                            1,
	"sect163r1":                            2,
	"sect163r2":                            3,
	"sect193r1":                            4,
	"sect193r2":                            5,
	"sect233k1":                            6,
	"sect233r1":                            7,
	"sect239k1":                            8,
	"sect283k1":                            9,
	"sect283r1":                            10,
	"sect409k1":                            11,
	"sect409r1":                            12,
	"sect571k1":                            13,
	"sect571r1":                            14,
	"secp160k1":                            15,
	"secp160r1":                            16,
	"secp160r2":                            17,
	"secp192k1":                            18,
	"prime192v1":                           19,
	"secp224k1":                            20,
	"secp224r1":                            21,
	"secp256k1":                            22,
	"prime256v1":                           23,
	"secp384r1":                            24,
	"secp521r1":                            25,
	"brainpoolP256r1":                      26,
	"brainpoolP384r1":                      27,
	"brainpoolP512r1":                      28,
	"X25519":                               29,
	"X448":                                 30,
	"brainpoolP256r1tls13":                 31,
	"brainpoolP384r1tls13":                 32,
	"brainpoolP512r1tls13":                 33,
	"id-tc26-gost-3410-2012-256-paramSetA": 34,
	"id-tc26-gost-3410-2012-256-paramSetB": 35,
	"id-tc26-gost-3410-2012-256-paramSetC": 36,
	"id-tc26-gost-3410-2012-256-paramSetD": 37,
	"id-tc26-gost-3410-2012-512-paramSetA": 38,
	"id-tc26-gost-3410-2012-512-paramSetB": 39,
	"id-tc26-gost-3410-2012-512-paramSetC": 40,
	"ffdhe2048":                            256,
	"ffdhe3072":                            257,
	"ffdhe4096":                            258,
	"ffdhe6144":                            259,
	"ffdhe8192":                            260,
}

// sslHasECDHESuite reports whether one of the TLS 1.2 suites ids uses
// ECDHE, which use_ecc looks for.
func sslHasECDHESuite(ids []uint16) bool {
	for _, id := range ids {
		for _, c := range sslOpenSSLCiphers {
			if c.id == id && c.mkey&sslkECDHE != 0 {
				return true
			}
		}
	}
	return false
}

// sslGoGroup reports whether crypto/tls implements the group.
func sslGoGroup(id tls.CurveID) bool {
	switch id {
	case tls.CurveP256, tls.CurveP384, tls.CurveP521, tls.X25519,
		tls.X25519MLKEM768, tls.SecP256r1MLKEM768, tls.SecP384r1MLKEM1024:
		return true
	}
	return false
}

// sslCipherSuiteIDs is the crypto/tls cipher suite list of an OpenSSL
// cipher rule. It is never nil, which would be crypto/tls's defaults: a
// rule that selects only ciphers crypto/tls lacks enables no TLS 1.2 suite.
func sslCipherSuiteIDs(rule string) []uint16 {
	ids := []uint16{}
	for _, c := range sslSelectCiphers(rule) {
		if c.goName != "" {
			ids = append(ids, c.id)
		}
	}
	return ids
}

// setServerCipherIDs records the cipher suites a server connection enables,
// for shared_ciphers. A nil list means crypto/tls's defaults.
func (e *sslEngine) setServerCipherIDs(suites []uint16) {
	if suites == nil {
		e.serverCipherIDs = nil
		return
	}
	ids := make(map[uint16]bool, len(suites))
	for _, id := range suites {
		ids[id] = true
	}
	e.serverCipherIDs = ids
}

func sslBuildTLSConfig(ts *ThreadState, e *sslEngine, ctxv Value, serverSide bool, hostname string) *tls.Config {
	ctx := sslContextCast(ctxv)
	ctx.mu.Lock()
	protocol := ctx.protocol
	minv, maxv := ctx.minVersion, ctx.maxVersion
	if protocol == pySslVersionTLS1_2 {
		minv, maxv = pyProtoTLSv1_2, pyProtoTLSv1_2
	}
	options := ctx.options
	verifyMode := ctx.verifyMode
	checkHostname := ctx.checkHostname
	hostFlags := ctx.hostFlags
	cipherRule := ctx.cipherString
	alpn := append([]byte(nil), ctx.alpnWire...)
	certs := ctx.certificates
	algs := ctx.serverSigalgs
	if !serverSide && ctx.clientSigalgs != nil {
		algs = ctx.clientSigalgs
	}
	hasCert := ctx.hasCertificate
	groupsSet := ctx.groupsSet
	groups := append([]tls.CurveID(nil), ctx.groups...)
	store := ctx.store
	verifyFlags := ctx.verifyFlags
	secLevel := ctx.securityLevel
	ticketKey := ctx.sessionTicketKey
	ctx.mu.Unlock()

	certs = sslSigalgCerts(certs, algs, &e.localSigalg)
	e.ignoreUnexpectedEOF = options&sslOpIgnoreUnexpectedEOF != 0
	e.noTicket = options&sslOpNoTicket != 0
	minWire, maxWire, ok := sslEnabledVersions(minv, maxv, options)
	if !ok {
		// An empty range, which crypto/tls also rejects.
		minWire, maxWire = tls.VersionTLS13, tls.VersionTLS12
		e.noProtocols = true
	}
	cfg := &tls.Config{
		MinVersion:                  minWire,
		MaxVersion:                  maxWire,
		NextProtos:                  sslALPNProtocols(alpn),
		DynamicRecordSizingDisabled: true,
	}
	cfg.KeyLogWriter = sslKeyLogWriter{e}
	cfg.CipherSuites = sslCipherSuiteIDs(cipherRule)
	if hasCert && serverSide {
		cfg.GetCertificate = sslServerCertificate(certs, store)
	} else if hasCert {
		cfg.Certificates = certs
		// OpenSSL presents the configured client certificate whenever the
		// server asks for one. crypto/tls instead suppresses a chain that
		// does not match the server's acceptable-CA list, which changes
		// which alert a STRICT server sends back.
		cert := certs[len(certs)-1]
		cfg.GetClientCertificate = func(info *tls.CertificateRequestInfo) (*tls.Certificate, error) {
			c := sslAutoChain(store, cert)
			return &c, nil
		}
	}
	if !groupsSet {
		// The groups of OpenSSL's default list, in its order: crypto/tls
		// would also take the P-256 and P-384 hybrids, which OpenSSL's
		// server does not.
		groups = sslDefaultGroups
	}
	// set_ecdh_curve and set_groups made groups the only ones
	// (SSL_CTX_set1_groups). crypto/tls leaves out a group it does not
	// implement, as OpenSSL does one that no provider offers
	// (tls_valid_group), so it may then have none: a client fails before
	// its ClientHello, unless it would send no supported_groups
	// (tls_construct_ctos_supported_groups), and a server finds no group
	// or ECDHE cipher in common. An empty list is that case too:
	// crypto/tls would take its defaults for it, so it gets the reserved
	// group 0, which it does not implement.
	//
	// orochi: OpenSSL's server takes the first group of the client's key
	// shares that it supports, and sends a HelloRetryRequest only when
	// none is. crypto/tls does not report the key shares to the program:
	// its server moves the groups that have a key share to the front of
	// its own list, and then the post-quantum hybrids, so with several
	// groups in common it can pick another group than OpenSSL does, and
	// it sends a HelloRetryRequest only for the group it picked.
	if len(groups) == 0 {
		groups = []tls.CurveID{0}
	}
	cfg.CurvePreferences = groups
	if !serverSide && !slices.ContainsFunc(groups, sslGoGroup) && (maxWire >= tls.VersionTLS13 || sslHasECDHESuite(cfg.CipherSuites)) {
		e.noGroups = true
	}
	if serverSide {
		e.setServerCipherIDs(cfg.CipherSuites)
		cfg.SessionTicketKey = ticketKey
		// SSL_VERIFY_PEER asks for a client certificate and
		// SSL_VERIFY_FAIL_IF_NO_PEER_CERT requires one; the certificate
		// is verified by ssl_verify_internal (sslVerifyConnection), and a
		// failure ends the handshake in either mode
		// (tls_process_client_certificate). _ssl sets no client CA list.
		switch verifyMode {
		case pySslCertNone:
			cfg.ClientAuth = tls.NoClientCert
		case pySslCertOptional:
			cfg.ClientAuth = tls.RequestClientCert
		case pySslCertRequired:
			cfg.ClientAuth = tls.RequireAnyClientCert
		}
		if verifyMode != pySslCertNone {
			cfg.VerifyConnection = func(cs tls.ConnectionState) error {
				return e.verifyConnection(cs, store, sslNewVerifyParam(verifyFlags, true, secLevel, uint32(hostFlags), "", nil), true, "")
			}
		}
		policy := sslServerVerifyPolicy{mode: verifyMode, flags: verifyFlags, hostFlags: hostFlags}
		cfg.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			with_lock(&e.stateMu, func() {
				e.clientCiphers = append([]uint16(nil), hello.CipherSuites...)
				// tls_get_ticket_from_client: the session_ticket extension
				// of a client that wants a ticket, unless tickets are off.
				e.ticketExpected = !e.noTicket && slices.Contains(hello.Extensions, 35)
			})
			adjustALPN := func(in *tls.Config) *tls.Config {
				if len(in.NextProtos) == 0 || len(hello.SupportedProtos) == 0 {
					return in
				}
				for _, serverProto := range in.NextProtos {
					for _, clientProto := range hello.SupportedProtos {
						if serverProto == clientProto {
							return in
						}
					}
				}
				// OpenSSL's server-side ALPN selection does not make a
				// lack of overlap fatal; the connection simply has no
				// selected protocol. crypto/tls is fatal unless ALPN is
				// disabled for this one connection.
				clone := in.Clone()
				clone.NextProtos = nil
				return clone
			}
			// final_server_name runs the callback of the context the
			// socket has now, which SSL_set_SSL_CTX may have changed
			// since SSL_new, and the certificate is that context's: the
			// Python thread decides (handleSNICallback) unless the
			// socket still has its first context, which has no callback.
			withoutCallback := func() *tls.Config {
				if hasCert {
					return adjustALPN(cfg)
				}
				c := cfg.Clone()
				e.setNoCertificate(c, false)
				return adjustALPN(c)
			}
			cur := e.socketContext.Load()
			if cur == nil || cur == sslContextCast(ctxv) && !cur.sniSet.Load() {
				return withoutCallback(), nil
			}
			req := &sslSNICallbackRequest{
				serverName: hello.ServerName,
				base:       cfg,
				policy:     policy,
				response:   make(chan sslSNICallbackResponse, 1),
			}
			// The callback runs on the Python thread of the next call
			// that waits for the handshake (handleSNICallback). If none
			// comes, the SSL object is dropped and its cleanup closes
			// the transport, which ends the handshake instead of leaving
			// this goroutine waiting for an answer that cannot come.
			var res sslSNICallbackResponse
			select {
			case e.callbackCh <- req:
			case <-e.transport.closed:
				return nil, net.ErrClosed
			}
			select {
			case res = <-req.response:
			case <-e.transport.closed:
				return nil, net.ErrClosed
			}
			if res.err != nil {
				e.transport.setAlert(res.alert, sslHelloTLS13(cfg, hello))
				return nil, res.err
			}
			if res.config == nil {
				// The context's callback was removed in the meantime.
				return withoutCallback(), nil
			}
			return adjustALPN(res.config), nil
		}
	} else {
		// _ssl_configure_hostname: the SNI extension is sent only for a
		// server_hostname that a2i_IPADDRESS does not accept as an IP address.
		if hostname != "" && sslA2iIPADDRESS(hostname) == nil {
			cfg.ServerName = hostname
		}
		// crypto/tls's own verifier is not used: ssl_verify_internal
		// (sslVerifyConnection) verifies the server's chain against the
		// context's store, also under CERT_NONE, where a failure does not
		// end the handshake (tls_post_process_server_certificate).
		// _ssl_configure_hostname gives the verifier the host name or IP
		// address only when check_hostname is set.
		host, ip := "", []byte(nil)
		if checkHostname && hostname != "" {
			if ip = sslA2iIPADDRESS(hostname); ip == nil {
				host = hostname
			}
		}
		param := func() *sslVerifyParam {
			return sslNewVerifyParam(verifyFlags, false, secLevel, uint32(hostFlags), host, ip)
		}
		cfg.InsecureSkipVerify = true
		cfg.VerifyConnection = func(cs tls.ConnectionState) error {
			return e.verifyConnection(cs, store, param(), verifyMode != pySslCertNone, hostname)
		}
	}
	_ = protocol
	return cfg
}

func sslNewEngine(ts *ThreadState, ctxv Value, serverSide bool, hostname string, hasHostname bool,
	inbio, outbio *PySSLMemoryBIO, owner, socketv, session Value) Value {

	ctx := sslContextCast(ctxv)
	state := ssl_get_state(ts)
	if serverSide && ctx.protocol == pySslVersionTLSClient {
		fillAndSetSSLError(ts, state, state.PySSLErrorObject, 0, "Cannot create a server socket with a PROTOCOL_TLS_CLIENT context", "", "", -1, "", 933)
		return NULL
	}
	if !serverSide && ctx.protocol == pySslVersionTLSServer {
		fillAndSetSSLError(ts, state, state.PySSLErrorObject, 0, "Cannot create a client socket with a PROTOCOL_TLS_SERVER context", "", "", -1, "", 940)
		return NULL
	}

	objv := PyType_GenericAlloc(ts, &PySSLSocketType, 0)
	if objv.IsNULL() {
		return NULL
	}
	obj := sslSocketCast(objv)
	obj.ctxValue = ctxv
	if !socketv.IsNULL() && !Is(socketv, Py_None) {
		obj.socketWeak = weak.Make(socketv.O)
	}
	obj.serverSide = serverSide
	obj.isBIO = socketv.IsNULL() || Is(socketv, Py_None)
	obj.inbio = inbio
	obj.outbio = outbio
	if hasHostname {
		// _ssl_configure_hostname: disable OpenSSL's special mode with a
		// leading dot in the host name.
		if len(hostname) == 0 || hostname[0] == '.' {
			PyErr_SetString(ts, PyExc_ValueError,
				"server_hostname cannot be an empty string or start with a leading dot.")
			return NULL
		}
		obj.serverHostname = PyUnicode_FromString(hostname)
	}

	if ts.interp.sslPlain == nil {
		ts.interp.sslPlain = new(sync.Pool)
	}
	e := &sslEngine{
		inputWaitCh:  make(chan struct{}, 1),
		outputWaitCh: make(chan struct{}, 1),
		callbackCh:   make(chan *sslSNICallbackRequest, 1),
		hasSocket:    !socketv.IsNULL() && !Is(socketv, Py_None),
		pythonObject: weak.Make(objv.O),
		contextWeak:  weak.Make(ctxv.O),
		serverSide:   serverSide,
		hostname:     hostname,
		plainPool:    ts.interp.sslPlain,
	}
	e.socketContext.Store(ctx)
	transport := &sslMemoryTransport{inbio: inbio, outbio: outbio, engine: e, closed: make(chan struct{})}
	e.transport = transport
	cfg := sslBuildTLSConfig(ts, e, ctxv, serverSide, hostname)
	if !serverSide {
		cache := &sslClientSessionCache{engine: e}
		e.sessionCache = cache
		cfg.ClientSessionCache = cache
	}
	e.conn = tls.Client(transport, cfg)
	if serverSide {
		e.conn = tls.Server(transport, cfg)
	}
	obj.engine = e
	runtime.AddCleanup(objv.O, guarded_cleanup(ts, func(e *sslEngine) {
		if e != nil && e.transport != nil {
			_ = e.transport.Close()
		}
	}), e)
	if !Is(owner, Py_None) {
		if sslSocketOwnerSet(ts, objv, owner, nil) < 0 {
			return NULL
		}
	}
	if !Is(session, Py_None) {
		if sslSocketSessionSet(ts, objv, session, nil) < 0 {
			return NULL
		}
	}
	return objv
}

// sslHostname is the "es" conversion that clinic's _wrap_socket and _wrap_bio
// do for server_hostname: PyArg_Parse(hostname_obj, "es", "ascii", &hostname).
func sslHostname(ts *ThreadState, v Value) (string, bool, bool) {
	if Is(v, Py_None) {
		return "", false, true
	}
	var hostname string
	if !PyArg_Parse(ts, v, "es", cstr("ascii"), &hostname) {
		return "", false, false
	}
	return hostname, true, true
}

func sslNewMemoryBIOForEngine(ts *ThreadState) (*PySSLMemoryBIO, Value) {
	v := PyType_GenericAlloc(ts, &PySSLMemoryBIOType, 0)
	if v.IsNULL() {
		return nil, NULL
	}
	bio := sslMemoryBIOCast(v)
	return bio, v
}

// sslContextWrapBIO is _ssl__SSLContext__wrap_bio_impl.
func sslContextWrapBIO(ts *ThreadState, self Value, incoming, outgoing *PySSLMemoryBIO, serverSide bool,
	hostnameObj, owner, session Value) Value {
	// server_hostname is either None (or absent), or to be encoded as IDNA
	// A-label (punycode)
	hostname, hasHostname, ok := sslHostname(ts, hostnameObj)
	if !ok {
		return NULL
	}
	return sslNewEngine(ts, self, serverSide, hostname, hasHostname, incoming, outgoing, owner, NULL, session)
}

// sslContextWrapSocket is _ssl__SSLContext__wrap_socket_impl.
func sslContextWrapSocket(ts *ThreadState, self, sock Value, serverSide bool,
	hostnameObj, owner, session Value) Value {
	hostname, hasHostname, ok := sslHostname(ts, hostnameObj)
	if !ok {
		return NULL
	}
	inbio, inobj := sslNewMemoryBIOForEngine(ts)
	if inobj.IsNULL() {
		return NULL
	}
	outbio, outobj := sslNewMemoryBIOForEngine(ts)
	if outobj.IsNULL() {
		return NULL
	}
	return sslNewEngine(ts, self, serverSide, hostname, hasHostname, inbio, outbio, owner, sock, session)
}

func sslRaiseWantRead(ts *ThreadState, state *sslmoduleState, line int) {
	if sslQueuedError(ts, state, line) {
		return
	}
	fillAndSetSSLError(ts, state, state.PySSLWantReadError, 2, "The operation did not complete (read)", "", "", -1, "", line)
}

func sslRaiseWantWrite(ts *ThreadState, state *sslmoduleState, line int) {
	if sslQueuedError(ts, state, line) {
		return
	}
	fillAndSetSSLError(ts, state, state.PySSLWantWriteError, 3, "The operation did not complete (write)", "", "", -1, "", line)
}

type sslCertVerifyError struct {
	err     error
	code    int
	message string
}

func (e *sslCertVerifyError) Error() string { return e.err.Error() }
func (e *sslCertVerifyError) Unwrap() error { return e.err }

// sslServerCertificate is the certificate a server sends: of certs, the
// one crypto/tls picks among Config.Certificates (the first one the
// client supports, else the first), with the chain ssl_add_cert_chain
// sends from the verify store.
func sslServerCertificate(certs []tls.Certificate, store *sslX509Store) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		c := certs[0]
		if len(certs) > 1 {
			for i := range certs {
				if hello.SupportsCertificate(&certs[i]) == nil {
					c = certs[i]
					break
				}
			}
		}
		c = sslAutoChain(store, c)
		return &c, nil
	}
}

// The errors of a server without a certificate, with texts of crypto/tls, for
// which sslRaiseGoError has OpenSSL's.
var (
	errSSLNoSharedCipher       = errors.New("tls: no cipher suite supported by both client and server")
	errSSLNoSignatureAlgorithm = errors.New("tls: peer doesn't support any of the certificate's signature algorithms")
)

// setNoCertificate makes cfg that of a server without a certificate, which
// crypto/tls would answer with an unrecognized_name alert. In TLS 1.2 no
// cipher suite can be used without one (ssl3_choose_cipher), and in TLS 1.3 no
// signature algorithm (tls_choose_sigalg): handshake_failure. TLS 1.3 is only
// chosen when a servername callback could still set a certificate
// (is_tls13_capable).
func (e *sslEngine) setNoCertificate(cfg *tls.Config, callback bool) {
	if !callback {
		cfg.MaxVersion = min(cfg.MaxVersion, tls.VersionTLS12)
	}
	cfg.GetCertificate = func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		tls13 := sslHelloTLS13(cfg, hello)
		e.transport.setAlert(ssl_AD_HANDSHAKE_FAILURE, tls13)
		if tls13 {
			return nil, errSSLNoSignatureAlgorithm
		}
		return nil, errSSLNoSharedCipher
	}
}

// sslAutoChain is ssl_add_cert_chain for a certificate whose file had no
// chain certificates, so that its chain is NULL (_ssl sets no extra chain
// certificates and no SSL_MODE_NO_AUTO_CHAIN): it sends the chain that
// X509_verify_cert builds for the certificate from the context's verify
// store, as far as it gets, when it sends the Certificate message. The
// store context has the store's own parameters and the default ones
// (X509_STORE_CTX_init with no SSL; _ssl's verify_flags are the
// SSL_CTX's, not the store's).
func sslAutoChain(store *sslX509Store, c tls.Certificate) tls.Certificate {
	if store == nil || len(c.Certificate) != 1 {
		return c
	}
	x, _, err := sslD2iX509(c.Certificate[0])
	if err != nil {
		return c
	}
	param := &sslVerifyParam{flags: X509_V_FLAG_TRUSTED_FIRST, depth: 100, trust: x509TrustDefault, authLevel: -1}
	var chain []*sslX509
	with_lock(&store.mu, func() {
		xs := sslX509StoreCtxInit(store, x, nil, param)
		xs.X509VerifyCert()
		chain = xs.chain
	})
	if len(chain) <= 1 {
		return c
	}
	der := [][]byte{c.Certificate[0]}
	for _, cx := range chain[1:] {
		der = append(der, cx.der)
	}
	c.Certificate = der
	return c
}

// verifyConnection is ssl_verify_internal for the peer's chain, run by
// crypto/tls once the peer's Certificate message has been read: the
// verified chain and the verify result are kept on the engine whatever the
// outcome, and with mustVerify a failure ends the handshake with the
// CERTIFICATE_VERIFY_FAILED error. It runs on crypto/tls's goroutine and
// touches no Python object.
//
// orochi: how this differs from OpenSSL:
//   - crypto/tls answers every VerifyConnection error with a
//     bad_certificate alert, where OpenSSL picks the alert from the verify
//     error (ssl_x509err2alert). In a TLS 1.2 handshake the transport
//     replaces the number (sslalert.go); in a TLS 1.3 one the alert is
//     encrypted, so the peer sees a different alert. The local side raises
//     the same SSLCertVerificationError.
//   - crypto/tls parses every peer certificate with x509.ParseCertificate
//     before this runs, so a certificate that Go's parser refuses (for
//     example a duplicate extension or certificatePolicies OID) ends the
//     handshake with "tls: failed to parse certificate" where OpenSSL
//     would parse it and let the verifier decide.
func (e *sslEngine) verifyConnection(cs tls.ConnectionState, store *sslX509Store, param *sslVerifyParam, mustVerify bool, serverHostname string) error {
	if len(cs.PeerCertificates) == 0 || cs.DidResume {
		// No certificate (a server that asked for an optional one), or a
		// resumed session, which OpenSSL does not verify again.
		return nil
	}
	peer := make([]*sslX509, len(cs.PeerCertificates))
	pub := make(map[*sslX509]*x509.Certificate, len(cs.PeerCertificates))
	for i, c := range cs.PeerCertificates {
		x := sslX509FromGo(c)
		if x == nil {
			// d2i_X509 refuses a certificate Go's parser took: OpenSSL
			// ends the handshake while reading the Certificate message.
			return errors.New("tls: ASN1 lib")
		}
		peer[i] = x
		pub[x] = c
	}
	res := sslVerifyPeerChain(store, peer, param)
	chain := make([]*x509.Certificate, len(res.chain))
	for i, x := range res.chain {
		chain[i] = sslPublicCertificate(x, pub)
	}
	e.stateMu.Lock()
	e.verifiedChain = chain
	e.verifyResult = res.code
	e.stateMu.Unlock()
	if res.ok || !mustVerify {
		return nil
	}
	if cs.Version < tls.VersionTLS13 {
		e.transport.setAlert(ssl_x509err2alert(res.code), false)
	}
	// fill_and_set_sslerror's verify message.
	message := X509_verify_cert_error_string(res.code)
	switch res.code {
	case X509_V_ERR_HOSTNAME_MISMATCH:
		message = fmt.Sprintf("Hostname mismatch, certificate is not valid for '%s'.", serverHostname)
	case X509_V_ERR_IP_ADDRESS_MISMATCH:
		message = fmt.Sprintf("IP address mismatch, certificate is not valid for '%s'.", serverHostname)
	}
	return &sslCertVerifyError{err: errors.New("certificate verify failed"), code: res.code, message: message}
}

func sslRaiseGoError(ts *ThreadState, state *sslmoduleState, e *sslEngine, err error, line int) {
	if err == nil {
		return
	}
	if errors.Is(err, net.ErrClosed) {
		e.eofError(ts, state, "SSL", "UNEXPECTED_EOF_WHILE_READING", line)
		return
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		e.eofError(ts, state, "SSL", "UNEXPECTED_EOF_WHILE_READING", line)
		return
	}
	if errors.Is(err, errSNICallback) {
		fillAndSetSSLError(ts, state, NULL, 1, "callback failed", "SSL", "CALLBACK_FAILED", -1, "", line)
		return
	}
	if errors.Is(err, errSSLNoProtocols) {
		fillAndSetSSLError(ts, state, NULL, 1, "no protocols available", "SSL", "NO_PROTOCOLS_AVAILABLE", -1, "", line)
		return
	}
	if errors.Is(err, errSSLNoSuitableGroups) {
		fillAndSetSSLError(ts, state, NULL, 1, "no suitable groups", "SSL", "NO_SUITABLE_GROUPS", -1, "", line)
		return
	}
	var hdrErr *sslRecordHeaderError
	if errors.As(err, &hdrErr) {
		fillAndSetSSLError(ts, state, NULL, 1, hdrErr.text, "SSL", hdrErr.reason, -1, "", line)
		return
	}
	var goHdrErr tls.RecordHeaderError
	if errors.As(err, &goHdrErr) {
		switch {
		case strings.HasPrefix(goHdrErr.Msg, "received record with version"),
			strings.HasPrefix(goHdrErr.Msg, "oversized record received"):
			// Record layer errors that come with an alert.
			fillAndSetSSLError(ts, state, NULL, 1, "record layer failure", "SSL", "RECORD_LAYER_FAILURE", -1, "", line)
			return
		}
	}
	var verr *sslCertVerifyError
	if errors.As(err, &verr) {
		fillAndSetSSLError(ts, state, state.PySSLCertVerificationError, 1,
			"certificate verify failed", "SSL", "CERTIFICATE_VERIFY_FAILED", verr.code, verr.message, line)
		return
	}
	msg := err.Error()
	reason := "SSL_ERROR_SSL"
	errstr := msg
	if strings.HasPrefix(msg, "tls: peer doesn't support") && strings.HasSuffix(msg, "signature algorithms") ||
		msg == "tls: certificate RSA key size too small for supported signature algorithms" {
		// tls_choose_sigalg found none that the certificate and the
		// peer have in common.
		errstr = "no suitable signature algorithm"
		reason = "NO_SUITABLE_SIGNATURE_ALGORITHM"
	}
	if msg == "tls: client didn't provide a certificate" {
		errstr = "peer did not return a certificate"
		reason = "PEER_DID_NOT_RETURN_A_CERTIFICATE"
	}
	if msg == "tls: protocol is shutdown" {
		// SSL_write after SSL_shutdown sent close_notify (ssl_write_internal).
		errstr = "protocol is shutdown"
		reason = "PROTOCOL_IS_SHUTDOWN"
	}
	if msg == "tls: CloseWrite called before handshake complete" {
		errstr = "shutdown while in init"
		reason = "SHUTDOWN_WHILE_IN_INIT"
	}
	if strings.HasPrefix(msg, "tls: client offered only unsupported versions") {
		// ssl_choose_server_version found no version in common.
		errstr = "unsupported protocol"
		reason = "UNSUPPORTED_PROTOCOL"
	}
	if strings.HasPrefix(msg, "tls: no cipher suite supported by both client and server") {
		errstr = "no shared cipher"
		reason = "NO_SHARED_CIPHER"
	}
	if msg == "local error: tls: bad record MAC" || msg == "local error: tls: record overflow" {
		// A record that fails decryption, or whose plaintext is too long,
		// fails in OpenSSL's record layer (RLAYERfatal), which
		// ossl_tls_handle_rlayer_return reports as RECORD_LAYER_FAILURE.
		errstr = "record layer failure"
		reason = "RECORD_LAYER_FAILURE"
	}
	if strings.HasPrefix(msg, "tls: received unexpected handshake message") {
		// ossl_statem_client_read_transition and its server twin.
		errstr = "unexpected message"
		reason = "UNEXPECTED_MESSAGE"
	}
	if msg == "tls: no key exchanges supported by both client and server" {
		// A TLS 1.3 server with no group in common with the client
		// (tls_parse_ctos_key_share's caller).
		errstr = "no suitable key share"
		reason = "NO_SUITABLE_KEY_SHARE"
	}
	if desc, ok := sslRemoteAlert(err); ok {
		// ssl3_read_bytes fails with SSL_AD_REASON_OFFSET plus the
		// alert's number, which only OpenSSL's known alerts name.
		if m, ok := sslAlertReasons[desc]; ok {
			reason, errstr = m[0], m[1]
		} else {
			fillAndSetSSLError(ts, state, NULL, 1, fmt.Sprintf("unknown error (0x%x)", 20<<23|(1000+int(desc))), "SSL", "", -1, "", line)
			return
		}
	}
	fillAndSetSSLError(ts, state, NULL, 1, errstr, "SSL", reason, -1, "", line)
}

// sslPlainBuf holds the plaintext of a record, of at most 16384 bytes. The
// connections of an interpreter share a pool of them: one that has no
// plaintext waiting keeps none, as OpenSSL frees its buffers then
// (SSL_MODE_RELEASE_BUFFERS).
type sslPlainBuf [16384]byte

func (e *sslEngine) plainPendingLocked() int { return e.plainEnd - e.plainOff }

func (e *sslEngine) consumePlainLocked(n int) {
	e.plainOff += n
	if e.plainOff == e.plainEnd && e.plain != nil {
		e.plainPool.Put(e.plain)
		e.plain = nil
		e.plainOff, e.plainEnd = 0, 0
	}
}

// takePlain takes up to size bytes of the plaintext, for the result of
// SSL_read: into mem, or, without one, into a new bytes object. n is their
// number and err the error of crypto/tls behind them, if they were the last.
func (e *sslEngine) takePlain(size int, hasBuffer bool, mem []byte) (data Value, n int, err error) {
	e.plainMu.Lock()
	// orochi: mem can be memory of a mapped file, whose fault must not
	// leave the lock to the other threads (runtime_end.go).
	defer e.plainMu.Unlock()
	if n = min(size, e.plainPendingLocked()); n != 0 {
		plain := e.plain[e.plainOff : e.plainOff+n]
		if hasBuffer {
			copy(mem, plain)
		} else {
			data = bytesCopy(plain)
		}
		e.consumePlainLocked(n)
	}
	if e.plainPendingLocked() == 0 {
		err = e.afterPlainErr
		e.afterPlainErr = nil
	}
	return data, n, err
}

func (e *sslEngine) inputUnchanged() bool {
	return e.inputWaiting.Load() && e.inputWaitGen.Load() == e.transport.inputGeneration()
}

// sslCancelEvent returns the event that wakes a wait of ts for the engine
// when the cancellation of its Run moves on (nil without one), or raised
// true when the cancellation interrupts the wait at once (cancel.go). The
// engine itself needs no input for long, but an operation can wait for
// another thread that reads the socket, or that runs the SNI callback. The event of
// a Run without a cancellation is the end of its run: that thread can have ended
// with it.
func sslCancelEvent(ts *ThreadState) (event <-chan struct{}, raised bool) {
	c, stage, pre := cancel_wait(ts)
	if c == nil {
		return run_end_event(ts), false
	}
	event = c.hub.event()
	if (pre || cancel_moved(c, stage)) && _PyThreadState_CheckCancel(ts) != 0 {
		return nil, true
	}
	return event, false
}

// waitForOp waits until op is done, or cannot go on without input or room in
// the output (false), and writes the lines of the keylog file.
func (e *sslEngine) waitForOp(ts *ThreadState, op *sslPendingOp, watchInput, sends bool) (sslOpResult, bool) {
	res, complete := e.waitForOpDone(ts, op, watchInput, sends)
	if res.err != errSSLPumpRaised && !e.keylogFlush(ts) {
		return sslOpResult{err: errSSLPumpRaised}, true
	}
	return res, complete
}

func (e *sslEngine) waitForOpDone(ts *ThreadState, op *sslPendingOp, watchInput, sends bool) (sslOpResult, bool) {
	if e.hasSocket {
		return e.waitForSocketOp(ts, op, watchInput, sends)
	}
	// Another thread can wait for input too, and inputWaitCh wakes one: that
	// one wakes the next. A thread that does not wait for input leaves the
	// signal alone.
	var inputWaitCh chan struct{}
	if watchInput {
		inputWaitCh = e.inputWaitCh
	}
	var done <-chan struct{}
	for {
		if op.finished.Load() {
			return op.result, true
		}
		if watchInput && e.inputUnchanged() {
			return sslOpResult{}, false
		}
		if op.here && e.stepOp(ts, op) {
			continue
		}
		cancelled, raised := sslCancelEvent(ts)
		if raised {
			return sslOpResult{err: errSSLPumpRaised}, true
		}
		if done == nil {
			done = e.slotOf(op).doneChan(op)
		}
		save := PyEval_SaveThread(ts)
		select {
		case <-cancelled:
			PyEval_RestoreThread(save)
		case <-done:
			PyEval_RestoreThread(save)
			return op.result, true
		case <-inputWaitCh:
			PyEval_RestoreThread(save)
			if e.inputUnchanged() {
				e.signalInputWait()
				return sslOpResult{}, false
			}
		case req := <-e.callbackCh:
			PyEval_RestoreThread(save)
			e.handleSNICallback(ts, req)
		}
	}
}

// slotOf returns the slot of op.
func (e *sslEngine) slotOf(op *sslPendingOp) *sslOpSlot {
	if op.kind == sslOpWrite {
		return &e.output
	}
	return &e.input
}

// stepOp goes on with op, an operation that the waiting threads run (here),
// on this thread with the GIL released, until it has finished or needs input
// (inputUnchanged). It reports false when another thread does so: that one
// wakes a thread that waits for the input signal when it stops.
func (e *sslEngine) stepOp(ts *ThreadState, op *sslPendingOp) bool {
	if !op.stepping.CompareAndSwap(false, true) {
		return false
	}
	if op.finished.Load() {
		op.stepping.Store(false)
		return true
	}
	save := PyEval_SaveThread(ts)
	reads := op.kind == sslOpRead
	if reads {
		e.inputWaiting.Store(false)
		e.transport.noWait.Store(true)
	}
	res := op.fn()
	if reads {
		e.transport.noWait.Store(false)
	}
	parked := res.err == errSSLNoInput
	if !parked {
		op.fn = nil
		e.slotOf(op).finish(op, res)
	}
	op.stepping.Store(false)
	if parked {
		e.signalInputWait()
	}
	PyEval_RestoreThread(save)
	return true
}

func (e *sslEngine) handleSNICallback(ts *ThreadState, req *sslSNICallbackRequest) {
	res := sslSNICallbackResponse{err: errSNICallback, alert: ssl_AD_INTERNAL_ERROR}
	// _servername_callback takes the context of the socket (ssl->ctx), not
	// the one that installed the callback in the SSL_CTX, and calls its
	// callback if it has one.
	//
	// orochi: the C code needs this because the servername argument of the
	// SSL_CTX is a borrowed pointer to the _SSLContext that installed the
	// callback, which may be gone when OpenSSL reaches the callback through
	// session_ctx, and resets the callback when the _SSLContext dies. Here
	// a context is reached through Go references, so nothing dangles. The
	// second call that OpenSSL makes for the ClientHello that follows a
	// HelloRetryRequest cannot be made, for two reasons in crypto/tls:
	// serverHandshakeStateTLS13.doHelloRetryRequest reads that ClientHello
	// itself and calls no callback of the Config for it (GetConfigForClient
	// and GetCertificate ran for the first), so the program never sees the
	// message; and the Config that the first call returned is the one the
	// connection keeps, so whatever the second call would do to the socket,
	// a context with another certificate, store or ALPN list, or an alert,
	// could not reach the rest of the handshake. Running the callback alone,
	// from a parse of the bytes that pass through the transport, would
	// repeat its side effects without their effect on the connection.
	pyobjPtr := e.pythonObject.Value()
	ctxv := e.contextObject()
	if pyobjPtr != nil {
		ctxv = sslSocketCast(objectValue(pyobjPtr)).ctxValue
	}
	if ctxv.IsNULL() {
		// The context the connection was made with is gone, and the
		// socket never had another: nothing is left to call.
		req.response <- res
		return
	}
	ctx := sslContextCast(ctxv)
	cb := ctx.sniCallback
	if cb.IsNULL() {
		res.err = nil
		if !Is(ctxv, e.contextObject()) {
			// The callback of the socket's first context counts for
			// is_tls13_capable, but SSL_set_SSL_CTX has replaced the
			// SSL_CTX whose callback runs.
			first := e.contextObject()
			res.config = e.sniConfig(req, ctx, !first.IsNULL() && sslContextCast(first).sniSet.Load())
		}
		req.response <- res
		return
	}
	if pyobjPtr == nil {
		req.response <- res
		return
	}
	pyobj := objectValue(pyobjPtr)
	obj := sslSocketCast(pyobj)
	target := Py_None
	if owner := obj.ownerWeak.Value(); owner != nil {
		target = objectValue(owner)
	} else if obj.ownerWasSet {
		// OpenSSL's callback bridge fails before entering Python when the
		// owner object passed to wrap_bio has already died.
		req.response <- res
		return
	} else if sock := obj.socketWeak.Value(); sock != nil {
		target = objectValue(sock)
	} else {
		target = pyobj
	}
	name := Py_None
	if req.serverName != "" {
		name = PyUnicode_FromString(req.serverName)
	}
	callargs := PyTuple_Pack(target, name, ctxv)
	result := func() Value {
		// Deferred, as the thread can end in the callback (runtime_end.go):
		// the goroutines of e would keep the interpreter of ts, and with it
		// the connection whose collection ends them.
		returned := false
		defer func() {
			e.callbackThread.Store(nil)
			if !returned { // or a panic of the host's: the handshake fails
				res.alert = ssl_AD_HANDSHAKE_FAILURE
				req.response <- res
			}
		}()
		e.callbackThread.Store(ts)
		result := PyObject_CallObject(ts, cb, callargs)
		returned = true
		return result
	}()
	if result.IsNULL() {
		PyErr_FormatUnraisable(ts, "Exception ignored in ssl servername callback while calling set SNI callback %R", cb)
		res.alert = ssl_AD_HANDSHAKE_FAILURE
		req.response <- res
		return
	}
	if Is(result, Py_None) {
		// The callback customarily assigns sslobj.context. Use the context now
		// associated with the socket for the rest of the handshake.
		res.config = e.sniConfig(req, sslContextCast(obj.ctxValue), true)
		res.err = nil
		req.response <- res
		return
	}
	// Any other result, an alert number included, is an error, even
	// ALERT_DESCRIPTION_CLOSE_NOTIFY (0): SSL_TLSEXT_ERR_ALERT_FATAL.
	res.alert = int(int32(PyLong_AsLongLong(ts, result))) // (int) PyLong_AsLong(result)
	if PyErr_Occurred(ts) != nil {
		res.alert = ssl_AD_INTERNAL_ERROR
		PyErr_FormatUnraisable(ts, "Exception ignored in ssl servername callback while calling set SNI callback (result=%R)", result)
	}
	req.response <- res
}

// sniConfig is the configuration for the rest of a server handshake whose
// servername callback has run, ctx being the context now set on the
// socket. SSL_set_SSL_CTX replaces only the connection's CERT, so the
// certificate and key and the security level, and its SSL_CTX, whose
// store verifies the client's certificate and whose cipher list and ALPN
// callback apply. What SSL_new copied from the original context stays:
// the verify mode and parameters, the options and protocol versions, the
// groups, and the session and ticket settings (s->session_ctx). callback is
// whether there was a callback when the version was chosen.
func (e *sslEngine) sniConfig(req *sslSNICallbackRequest, ctx *PySSLContext, callback bool) *tls.Config {
	ctx.mu.Lock()
	certs := sslSigalgCerts(ctx.certificates, ctx.serverSigalgs, &e.localSigalg)
	hasCert := ctx.hasCertificate
	cipherRule := ctx.cipherString
	alpn := append([]byte(nil), ctx.alpnWire...)
	store := ctx.store
	secLevel := ctx.securityLevel
	ctx.mu.Unlock()

	cfg := req.base.Clone()
	cfg.GetConfigForClient = nil
	cfg.Certificates = nil
	cfg.GetCertificate = nil
	if hasCert {
		cfg.GetCertificate = sslServerCertificate(certs, store)
	} else {
		e.setNoCertificate(cfg, callback)
	}
	cfg.CipherSuites = sslCipherSuiteIDs(cipherRule)
	e.setServerCipherIDs(cfg.CipherSuites)
	cfg.NextProtos = sslALPNProtocols(alpn)
	if p := req.policy; p.mode != pySslCertNone {
		cfg.VerifyConnection = func(cs tls.ConnectionState) error {
			return e.verifyConnection(cs, store, sslNewVerifyParam(p.flags, true, secLevel, uint32(p.hostFlags), "", nil), true, "")
		}
	}
	return cfg
}

// runInputOperation runs the handshake, SSL_read or the read of
// SSL_shutdown. sends is whether the caller sends the pending output: all
// but SSL_read do (see sslEngine.flushOutput).
func (e *sslEngine) runInputOperation(ts *ThreadState, kind sslOpKind, line int, sends bool, fn func() sslOpResult) (sslOpResult, bool) {
	op, compatible := e.input.getOrStart(ts, kind, kind == sslOpRead && e.handshakeComplete(), func() func() sslOpResult { return fn })
	if !compatible {
		return sslOpResult{err: errSSLWouldBlock}, false
	}
	res, complete := e.waitForOp(ts, op, true, sends)
	if !complete {
		return res, false
	}
	if errors.Is(res.err, errSSLPumpRaised) {
		return res, true
	}
	return e.input.collect(op), true
}

var errSSLWouldBlock = errors.New("SSL operation would block")
var errSNICallback = errors.New("sni callback failed")

func sslSocketDoHandshake(ts *ThreadState, self Value) Value {
	obj := sslSocketCast(self)
	e := obj.engine
	e.stateMu.Lock()
	e.handshakeStarted = true
	e.stateMu.Unlock()
	state := ssl_get_state(ts)
	if !e.getSocket(ts, state, 1084) || e.setEOFError(ts, state) {
		return NULL
	}
	if e.failedCallError(ts, state, 1148) {
		return NULL
	}
	if e.callbackThread.Load() == ts {
		// The servername callback calls do_handshake() of its own socket:
		// OpenSSL reads the ClientHello that it is in the middle of again,
		// fails, and goes on with the handshake after the callback.
		// orochi: the handshake waits for the callback here, so a second
		// one would wait for ever.
		fillAndSetSSLError(ts, state, NULL, 1, "length mismatch", "SSL", "LENGTH_MISMATCH", -1, "", 1148)
		return NULL
	}
	if sslInitFinished(obj) && e.input.busyWithOther(sslOpHandshake) &&
		(!e.hasSocket || sslBIOLen(e.transport.outbio) == 0) {
		// SSL_do_handshake has nothing to do, also after an SSL_read that
		// wants input.
		return Py_None
	}
	res, complete := e.runInputOperation(ts, sslOpHandshake, 1148, true, func() sslOpResult {
		err := e.handshake()
		return sslOpResult{err: err, state: e.connectionState()}
	})
	if !complete {
		if res.wantWrite {
			sslRaiseWantWrite(ts, state, 1148)
		} else {
			sslRaiseWantRead(ts, state, 1148)
		}
		return NULL
	}
	if res.err != nil {
		if errors.Is(res.err, errSSLPumpRaised) {
			return NULL
		}
		// The cipher and certificates of the failed handshake stay
		// (SSL_get_current_cipher, get_unverified_chain).
		e.setConnectionState(res.state)
		e.raiseError(ts, state, res.err, 1148)
		return NULL
	}
	e.setConnectionState(res.state)
	return Py_None
}

// readRecord is the input operation of SSL_read, and of SSL_shutdown while
// it waits for the peer's close_notify: crypto/tls reads one record, whose
// plaintext goes to e.plain. User-visible reads may use a different size on
// every retry, so the size is not part of the operation; plaintext that a
// read does not take stays in e.plain.
func (e *sslEngine) readRecord() sslOpResult {
	e.plainMu.Lock()
	pending := e.plainPendingLocked()
	e.plainMu.Unlock()
	if pending != 0 {
		return sslOpResult{state: e.connectionState()}
	}
	if !e.handshakeComplete() {
		// SSL_read in init runs the handshake first.
		if err := e.handshake(); err != nil {
			return sslOpResult{err: err, state: e.connectionState()}
		}
	}
	buf, _ := e.plainPool.Get().(*sslPlainBuf)
	if buf == nil {
		buf = new(sslPlainBuf)
	}
	n, err := e.conn.Read(buf[:])
	if n > 0 {
		e.plainMu.Lock()
		e.plain, e.plainOff, e.plainEnd = buf, 0, n
		if err != nil && err != errSSLNoInput {
			// With errSSLNoInput, only a part of the alert behind the
			// data is there: a later read takes it.
			e.afterPlainErr = err
		}
		e.plainMu.Unlock()
		return sslOpResult{state: e.connectionState()}
	}
	e.plainPool.Put(buf)
	return sslOpResult{err: err, state: e.connectionState()}
}

// handshakeComplete is whether the engine has the state of a handshake that
// is complete.
func (e *sslEngine) handshakeComplete() bool {
	e.stateMu.Lock()
	defer e.stateMu.Unlock()
	return e.state.HandshakeComplete
}

// connectionState returns the state of the connection for the result of an
// operation, or nil once the engine has that of the complete handshake, which
// nothing changes any more: crypto/tls does not renegotiate, and the messages
// after a TLS 1.3 handshake are session tickets and key updates.
func (e *sslEngine) connectionState() *tls.ConnectionState {
	if e.handshakeComplete() {
		return nil
	}
	st := e.conn.ConnectionState()
	return &st
}

// setConnectionState keeps the state that an operation returned.
func (e *sslEngine) setConnectionState(st *tls.ConnectionState) {
	if st != nil {
		e.stateMu.Lock()
		e.state = *st
		e.stateMu.Unlock()
	}
}

// writeOutstanding reports whether the output slot holds an SSL_write of
// the established connection that has not returned yet, because it timed
// out, failed on the socket or would block. Its records that are still in
// the outgoing BIO are OpenSSL's pending write buffer, which only a retry
// of the write sends.
func (e *sslEngine) writeOutstanding() bool {
	if !e.output.busy() {
		return false
	}
	e.stateMu.Lock()
	defer e.stateMu.Unlock()
	return e.state.HandshakeComplete
}

func (e *sslEngine) hasFailed() bool {
	e.stateMu.Lock()
	defer e.stateMu.Unlock()
	return e.failed
}

// sslSocketRead is _ssl__SSLSocket_read_impl; mem is the buffer of the
// optional buffer argument (hasBuffer).
func sslSocketRead(ts *ThreadState, self Value, size int, hasBuffer bool, mem []byte) Value {
	for {
		data, again := sslSocketReadOnce(ts, self, size, hasBuffer, mem)
		if !again {
			return data
		}
	}
}

// sslSocketReadOnce is one SSL_read. again is whether another thread took what
// it read: the caller reads again then.
func sslSocketReadOnce(ts *ThreadState, self Value, size int, hasBuffer bool, mem []byte) (data Value, again bool) {
	obj := sslSocketCast(self)
	e := obj.engine
	state := ssl_get_state(ts)
	if !hasBuffer && size < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "size should not be negative")
		return NULL, false
	}
	if !e.getSocket(ts, state, 2958) || e.setEOFError(ts, state) {
		return NULL, false
	}
	if !hasBuffer && size == 0 {
		return PyBytes_FromStringAndSize(""), false
	}
	if hasBuffer && (size <= 0 || size > len(mem)) {
		size = len(mem)
		if size == 0 {
			return MakeInt(0), false
		}
	}
	e.stateMu.Lock()
	e.handshakeStarted = true
	received, sent, failed := e.receivedShutdown, e.shutdownSent, e.failed
	e.stateMu.Unlock()
	if received {
		// ssl_read_internal returns 0 at once (SSL_ERROR_ZERO_RETURN).
		if sent {
			fillAndSetSSLError(ts, state, state.PySSLZeroReturnError, 6, "TLS/SSL connection has been closed (EOF)", "", "", -1, "", 3043)
			return NULL, false
		}
		if hasBuffer {
			return MakeInt(0), false
		}
		return PyBytes_FromStringAndSize(""), false
	}
	if failed {
		e.eofError(ts, state, "", "", 3043)
		return NULL, false
	}
	res, complete := e.runInputOperation(ts, sslOpRead, 3043, false, e.readRecord)
	if !complete {
		if res.wantWrite {
			sslRaiseWantWrite(ts, state, 3043)
		} else {
			sslRaiseWantRead(ts, state, 3043)
		}
		return NULL, false
	}
	if errors.Is(res.err, errSSLPumpRaised) {
		// A timeout or socket error of the pump, already raised. The
		// operation may still finish later; the connection keeps its state.
		return NULL, false
	}
	e.setConnectionState(res.state)

	data, n, err := e.takePlain(size, hasBuffer, mem)
	if n != 0 {
		if err != nil {
			// crypto/tls has read the alert behind the data, which
			// SSL_read leaves to the next call: it returns the data
			// here, and crypto/tls gives the error again.
			with_lock(&e.stateMu, func() {
				if !e.shutdownSent && e.peerClosed(err) {
					e.receivedShutdown = true
				}
			})
		}
		if hasBuffer {
			return MakeInt(int64(n)), false
		}
		return data, false
	}
	if res.err != nil {
		err = res.err
	}
	if err == nil {
		// Another thread that read at the same time has taken the data. More
		// can be there: SSL_read wants input only when none is.
		return NULL, true
	}
	if e.peerClosed(err) {
		// The end of the peer's records is a clean end of the stream:
		// SSL_read reports SSL_ERROR_ZERO_RETURN, which SSL_get_shutdown
		// turns into a zero-length result while our own close_notify is
		// unsent. A bare transport EOF is UNEXPECTED_EOF_WHILE_READING,
		// unless SSL_OP_IGNORE_UNEXPECTED_EOF makes it the same end.
		e.stateMu.Lock()
		e.receivedShutdown = true
		sent := e.shutdownSent
		e.stateMu.Unlock()
		if !sent {
			if hasBuffer {
				return MakeInt(0), false
			}
			return PyBytes_FromStringAndSize(""), false
		}
	}
	e.raiseError(ts, state, err, 3043)
	return NULL, false
}

// lockWriter waits until no other thread is in SSL_write. It returns false
// with an exception when a signal handler raised one.
func (e *sslEngine) lockWriter(ts *ThreadState) bool {
	for {
		switch _PyMutex_LockTimed(ts, &e.writeMu, -1, _PY_LOCK_DETACH|_PY_LOCK_HANDLE_SIGNALS) {
		case PY_LOCK_ACQUIRED:
			e.writeOwner = ts
			return true
		case PY_LOCK_INTR:
			if PyErr_CheckSignals(ts) != 0 {
				return false
			}
		}
	}
}

func (e *sslEngine) unlockWriter() {
	e.writeOwner = nil
	PyMutex_Unlock(&e.writeMu)
}

// sslWritesHere is whether an SSL_write of n bytes runs on the thread that
// calls it. A larger one on a socket runs beside that thread, which sends the
// records meanwhile, and one that takes long over BIOs leaves the thread to
// the cancellation of its Run.
func (e *sslEngine) sslWritesHere(n int) bool {
	if e.hasSocket {
		return n <= 4*16384
	}
	return n <= 1<<24
}

func sslSocketWrite(ts *ThreadState, self Value, data []byte) Value {
	obj := sslSocketCast(self)
	e := obj.engine
	if e.writeOwner != ts { // a callback of the handshake can write
		if !e.lockWriter(ts) {
			return NULL
		}
		defer e.unlockWriter()
	}
	state := ssl_get_state(ts)
	if !e.getSocket(ts, state, 2813) || e.setEOFError(ts, state) {
		return NULL
	}
	e.stateMu.Lock()
	e.handshakeStarted = true
	sent := e.shutdownSent
	e.stateMu.Unlock()
	// ssl_write_internal fails with PROTOCOL_IS_SHUTDOWN after close_notify
	// first, which crypto/tls does too.
	if !sent && e.failedCallError(ts, state, 2886) {
		return NULL
	}
	for {
		e.stateMu.Lock()
		handshakeComplete := e.state.HandshakeComplete
		e.stateMu.Unlock()
		if !handshakeComplete && e.callbackThread.Load() == ts {
			// orochi: the servername callback writes to its own socket.
			// OpenSSL sends the data before its ServerHello, which
			// crypto/tls cannot; the handshake waits for the callback, so
			// the write takes no data, as one that waits for the
			// handshake.
			sslRaiseWantRead(ts, state, 2886)
			return NULL
		}
		here := handshakeComplete && e.sslWritesHere(len(data))
		op, compatible := e.output.getOrStart(ts, sslOpWrite, here, func() func() sslOpResult {
			if !handshakeComplete {
				// SSL_write in init runs the handshake and takes no data
				// until it is done (ssl3_write_bytes): a call that wants
				// read or write took none, and the call that retries it
				// writes its own data.
				return func() sslOpResult {
					err := e.handshake()
					return sslOpResult{err: err, state: e.connectionState(), handshakeOnly: true}
				}
			}
			if here {
				// It has finished before this call returns.
				return func() sslOpResult {
					n, err := e.conn.Write(data)
					return sslOpResult{n: n, err: err}
				}
			}
			// The operation may go on after this call returns, wanting
			// write, when the caller's buffer is the caller's again: it
			// writes a copy, whose records the retry finishes sending.
			buf := bytes.Clone(data)
			return func() sslOpResult {
				if err := e.checkProtocols(); err != nil {
					return sslOpResult{err: err, state: e.connectionState()}
				}
				n, err := e.conn.Write(buf)
				return sslOpResult{n: n, err: err, state: e.connectionState()}
			}
		})
		if !compatible {
			sslRaiseWantWrite(ts, state, 2886)
			return NULL
		}
		if op.here && !op.finished.Load() {
			// Before anything can end this call, as the data is the
			// caller's. Only the thread with writeMu gets here.
			e.stepOp(ts, op)
		}
		// A post-handshake TLS write does not consume input in
		// crypto/tls. In particular it must not be reported as wanting
		// read merely because an earlier nonblocking read is still
		// waiting for more input.
		res, complete := e.waitForOp(ts, op, !handshakeComplete, true)
		if !complete {
			if res.wantWrite {
				sslRaiseWantWrite(ts, state, 2886)
			} else {
				sslRaiseWantRead(ts, state, 2886)
			}
			return NULL
		}
		if errors.Is(res.err, errSSLPumpRaised) {
			// A timeout or socket error of the pump, already raised. The
			// connection keeps its state.
			return NULL
		}
		res = e.output.collect(op)
		e.setConnectionState(res.state)
		if res.err != nil {
			e.raiseError(ts, state, res.err, 2886)
			return NULL
		}
		if res.handshakeOnly && e.handshakeComplete() {
			// The handshake is done: write this call's data.
			continue
		}
		return MakeInt(int64(res.n))
	}
}

func sslSocketPending(ts *ThreadState, self Value) Value {
	e := sslSocketCast(self).engine
	e.plainMu.Lock()
	n := e.plainPendingLocked()
	e.plainMu.Unlock()
	return MakeInt(int64(n))
}

func sslSocketShutdown(ts *ThreadState, self Value) Value {
	obj := sslSocketCast(self)
	e := obj.engine
	state := ssl_get_state(ts)
	if !e.getSocket(ts, state, 3091) {
		return NULL
	}
	if e.hasFailed() {
		fillAndSetSSLError(ts, state, NULL, 1, "shutdown while in init", "SSL", "SHUTDOWN_WHILE_IN_INIT", -1, "", 3169)
		return NULL
	}
	// Sending close_notify only encrypts into the outgoing memory BIO, so
	// it cannot block, and crypto/tls serializes it against writers through
	// the output lock independently of a reader parked in the input engine.
	// Doing it here rather than inside the input operation matters: a
	// nonblocking SSL_read commonly leaves the input engine parked when
	// unwrap starts (asyncio's SSLProtocol always has one), and the peer's
	// close_notify answer is exactly what un-parks it.
	if !e.shutdownSent {
		var err error
		with_lock(&e.stateMu, func() {
			if !e.shutdownSent {
				err = e.conn.CloseWrite()
				e.shutdownSent = err == nil
			}
		})
		if err != nil {
			sslRaiseGoError(ts, state, e, err, 3169)
			return NULL
		}
	}
	// With its close_notify sent, ssl3_shutdown reads the peer's records
	// (ssl3_read_bytes with no record type) for the peer's close_notify.
	// Application data there, in a record that SSL_read has not finished
	// or a new one, is the peer still sending: ssl3_read_bytes drops it and
	// fails the connection with APPLICATION_DATA_AFTER_CLOSE_NOTIFY. The
	// read is SSL_read's own operation, so when it waits for input, a later
	// SSL_read takes it over and returns the peer's data, as SSL_read does
	// after SSL_shutdown.
	for {
		var err error
		e.stateMu.Lock()
		received := e.receivedShutdown
		e.stateMu.Unlock()
		e.plainMu.Lock()
		pending := !received && e.plainPendingLocked() != 0
		e.plainMu.Unlock()
		if !pending {
			read := e.readRecord
			if received {
				// Once SSL_RECEIVED_SHUTDOWN is set, ssl3_shutdown only
				// sends its close_notify, which the operation's pump does
				// on a socket, and reads nothing.
				read = func() sslOpResult { return sslOpResult{state: e.connectionState()} }
			}
			res, complete := e.runInputOperation(ts, sslOpRead, 3169, true, read)
			if !complete {
				if res.wantWrite {
					sslRaiseWantWrite(ts, state, 3169)
				} else {
					sslRaiseWantRead(ts, state, 3169)
				}
				return NULL
			}
			if errors.Is(res.err, errSSLPumpRaised) {
				return NULL
			}
			e.setConnectionState(res.state)
			if received {
				break
			}
			err = res.err
			with_lock(&e.plainMu, func() {
				pending = e.plainPendingLocked() != 0
			})
		}
		if pending {
			with_lock(&e.plainMu, func() {
				e.consumePlainLocked(e.plainPendingLocked())
				e.afterPlainErr = nil
			})
			e.stateMu.Lock()
			e.failed = true
			e.stateMu.Unlock()
			fillAndSetSSLError(ts, state, NULL, 1, "application data after close notify", "SSL", "APPLICATION_DATA_AFTER_CLOSE_NOTIFY", -1, "", 3169)
			return NULL
		}
		if err == nil {
			// A record that was neither application data nor an alert,
			// such as a TLS 1.3 post-handshake message: read on.
			continue
		}
		if errors.Is(err, net.ErrClosed) || e.peerClosed(err) {
			// The peer's close_notify (SSL_RECEIVED_SHUTDOWN), or an EOF
			// that SSL_OP_IGNORE_UNEXPECTED_EOF takes as one.
			e.stateMu.Lock()
			e.receivedShutdown = true
			e.stateMu.Unlock()
			break
		}
		// An EOF of the transport without close_notify is
		// UNEXPECTED_EOF_WHILE_READING, as for SSL_read.
		e.raiseError(ts, state, err, 3169)
		return NULL
	}
	obj.shutdownDone = true
	if obj.isBIO {
		return Py_None
	}
	if sock := obj.socketWeak.Value(); sock != nil {
		return objectValue(sock)
	}
	return Py_None
}
