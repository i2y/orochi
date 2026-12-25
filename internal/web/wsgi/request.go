package wsgi

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/internal/web"
)

// request is a call of the application with its response. It holds the
// Python objects that the application gets: wsgi.input, start_response and
// what that returns, write.
type request struct {
	w    *worker
	r    *http.Request
	rw   http.ResponseWriter
	addr string // see web.LocalAddr

	input inputObject
	start callableObject
	write callableObject

	// done tells ServeHTTP that the interpreter uses neither rw nor the body any
	// more, or that interrupt could not end that. cut says that the response is cut off.
	done chan struct{}
	cut  bool

	// panicked is the first panic of the host's code that the interpreter, or its end, has
	// called for the request: it goes on in ServeHTTP, where net/http takes it.
	panicked atomic.Pointer[hostPanic]

	// io is held, without the GIL, while rw or the body is used, and use says
	// whether a call of them runs. useOver ends that: the request has ended, or its
	// interpreter.
	io       sync.Mutex
	use      atomic.Int32
	sent     bool // the headers were sent
	body     *bufio.Reader
	bodyRead int64 // the bytes of the body that came
	bodyErr  error // of a body that could not be read

	// Of the threads that have the GIL.
	started bool // start_response was called
	status  int
	headers []string
	length  int64 // what is left of the Content-Length, or -1
	noBody  bool
	// left is the exception that told the application that its client has
	// left, or did not send what it should.
	left vm.Value
}

type hostPanic struct{ value any }

// The values of request.use.
const (
	useNone int32 = iota
	useRuns
	useOver
)

// enter begins a call of rw or the body, and leave ends it. After end, no call begins, also
// when a thread that has io is between two of them: ServeHTTP can have returned.
func (q *request) enter() bool { return q.use.CompareAndSwap(useNone, useRuns) }
func (q *request) leave()      { q.use.CompareAndSwap(useRuns, useNone) }

// end ends the use of rw and the body. It returns false when something else has.
func (q *request) end() bool { return q.use.Swap(useOver) != useOver }

func (q *request) isOver() bool { return q.use.Load() == useOver }

// responseWriter is rw for the threads of the interpreter.
type responseWriter request

func (w *responseWriter) Header() http.Header {
	q := (*request)(w)
	if !q.enter() {
		return http.Header{}
	}
	defer q.leave()
	return q.rw.Header()
}

func (w *responseWriter) WriteHeader(status int) {
	if q := (*request)(w); q.enter() {
		defer q.leave()
		q.rw.WriteHeader(status)
	}
}

func (w *responseWriter) Write(b []byte) (int, error) {
	q := (*request)(w)
	if !q.enter() {
		return 0, errOver
	}
	defer q.leave()
	return q.rw.Write(b)
}

func (w *responseWriter) WriteString(s string) (int, error) {
	q := (*request)(w)
	if !q.enter() {
		return 0, errOver
	}
	defer q.leave()
	return io.WriteString(q.rw, s)
}

func (w *responseWriter) flush() error {
	q := (*request)(w)
	if !q.enter() {
		return errOver
	}
	defer q.leave()
	return http.NewResponseController(q.rw).Flush()
}

type inputObject struct {
	vm.Object
	q *request
}

type callableObject struct {
	vm.Object
	q *request
}

func newRequest(rw http.ResponseWriter, r *http.Request) *request {
	q := &request{rw: rw, r: r, done: make(chan struct{}, 1), length: -1}
	q.addr, _ = web.LocalAddr(r)
	q.input = inputObject{vm.Object{ObType: &inputType}, q}
	q.start = callableObject{vm.Object{ObType: &startResponseType}, q}
	q.write = callableObject{vm.Object{ObType: &writeType}, q}
	return q
}

var (
	errOver = errors.New("the request has ended")
	errLong = errors.New("the body is longer than its Content-Length")

	errPanicked = errors.New("the ResponseWriter or the body has panicked")
)

// guard calls f, which uses rw or the body, and returns its error, or errPanicked. The
// caller holds q.io.
func (q *request) guard(ts *vm.ThreadState, f func() error) error {
	if q.panicked.Load() != nil {
		return errPanicked
	}
	err := errPanicked
	r, stack := vm.PyInterpreterState_GuardHost(vm.PyThreadState_GetInterpreter(ts), func() { err = f() })
	if r != nil {
		q.panics(r, "The use of a request panicked", stack)
	}
	return err
}

// panics keeps r, a panic of the host's code, for ServeHTTP. net/http does not see its
// stack, so that goes to the log.
func (q *request) panics(r any, what string, stack []byte) {
	if q.panicked.CompareAndSwap(nil, &hostPanic{r}) && r != http.ErrAbortHandler {
		q.w.log(fmt.Sprintf("%s: %v\n%s", what, r, stack))
	}
}

// wake ends the wait of ServeHTTP.
func (q *request) wake() {
	select {
	case q.done <- struct{}{}:
	default:
	}
}

// interrupt ends the reads and writes that wait for the client, now and
// later. A thread of the interpreter or the end of the App calls it, so the panic of a
// ResponseWriter of the host's ends the request at once: ServeHTTP raises it, and net/http
// closes the connection, which is what ends the reads and writes then.
func (q *request) interrupt() {
	if q.io.TryLock() { // else what is to be interrupted has it
		defer q.io.Unlock()
	}
	if q.isOver() {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			q.panics(r, "The deadlines of a request panicked", debug.Stack())
			q.wake()
		}
	}()
	rc := http.NewResponseController(q.rw)
	rc.SetReadDeadline(time.Now())
	rc.SetWriteDeadline(time.Now())
}

// detach takes the ResponseWriter and the body from the threads of an
// interpreter that has ended: some can still run. It returns whether the
// headers were sent.
func (q *request) detach() (sent bool) {
	if !q.io.TryLock() {
		q.interrupt()
		if q.panicked.Load() != nil {
			q.end() // the lock can stay taken until the connection ends
			return true
		}
		q.io.Lock()
	}
	defer q.io.Unlock()
	q.end()
	return q.sent
}

// finish ends the use of the ResponseWriter, and lets ServeHTTP return.
func (q *request) finish(ts *vm.ThreadState, cut bool) {
	save := vm.PyEval_SaveThread(ts)
	q.io.Lock()
	if !q.isOver() {
		q.cut = cut
		if cut {
			// The client gets what there is, and then the end of the
			// connection instead of the end of the response.
			q.guard(ts, (*responseWriter)(q).flush)
		}
		if q.end() {
			q.wake()
		}
	}
	q.io.Unlock()
	vm.PyEval_RestoreThread(save)
}

// duplex lets the application answer while it reads the body. ServeHTTP calls it, as rw can
// be the host's and panic: base, which has one more request for q, is free again then.
func (q *request) duplex(base *web.Worker) {
	done := false
	defer func() {
		if !done {
			base.Release()
		}
	}()
	http.NewResponseController(q.rw).EnableFullDuplex()
	done = true
}

// serve is answer for a request that can have ended already. The panic of a function of the
// host's that the application calls goes on in ServeHTTP, and the thread goes on, too.
func (q *request) serve(ts *vm.ThreadState) (ok bool) {
	ok = true
	if q.panicked.Load() == nil { // of interrupt
		r, stack := vm.PyThreadState_GuardHost(ts, func() { ok = q.answer(ts) })
		if r == nil {
			return ok
		}
		q.panics(r, "A WSGI application called code that panicked", stack)
	}
	q.finish(ts, true)
	return true
}

// answer calls the application and sends what it returns. It returns false
// with an exception set that ends the thread.
func (q *request) answer(ts *vm.ThreadState) bool {
	env := q.environ(ts)
	if env.IsNULL() {
		return q.failed(ts)
	}
	result := vm.PyObject_Vectorcall(ts, q.w.application, []vm.Value{env, vm.ValueOf(&q.start)}, nil)
	if result.IsNULL() {
		return q.failed(ts)
	}
	ok := q.sendAll(ts, result) || q.failed(ts)
	pending := vm.PyErr_GetRaisedException(ts) // when !ok
	// The client has its response by now, whatever close() does.
	var closeMethod vm.Value
	if r := vm.PyObject_GetOptionalAttr(ts, result, q.w.names.close, &closeMethod); r < 0 ||
		r > 0 && vm.PyObject_CallNoArgs(ts, closeMethod).IsNULL() {
		exc := vm.PyErr_GetRaisedException(ts)
		q.w.logException(ts, "Exception in close() of the result of the WSGI application", exc)
		if ok && endsThread(ts, exc) {
			ok, pending = false, exc
		}
	}
	if !ok {
		vm.PyErr_SetRaisedException(ts, pending)
	}
	return ok
}

// endsThread reports whether an exception of the application ends the
// thread: the interpreter is interrupted.
func endsThread(ts *vm.ThreadState, exc vm.Value) bool {
	return vm.PyErr_GivenExceptionMatches(ts, exc, vm.TypeValue(vm.PyExc_KeyboardInterrupt))
}

// sendAll sends the blocks of the application's result and ends the
// response. It returns false with an exception set.
func (q *request) sendAll(ts *vm.ThreadState, result vm.Value) bool {
	if vm.PyList_CheckExact(result) || vm.PyTuple_CheckExact(result) {
		// All blocks are here: none has to wait for the next one.
		for i := 0; ; i++ {
			items := vm.PySequence_Fast_ITEMS(result)
			if i >= len(items) {
				break
			}
			if len(items) == 1 && q.started && !q.sent && q.length < 0 && vm.PyBytes_Check(items[0]) {
				q.setLength(len(vm.PyBytes_AS_STRING(items[0])))
			}
			if more, ok := q.block(ts, items[i], false); !more {
				return ok
			}
		}
	} else {
		iter := vm.PyObject_GetIter(ts, result)
		if iter.IsNULL() {
			return false
		}
		for {
			var item vm.Value
			if r := vm.PyIter_NextItem(ts, iter, &item); r < 0 {
				return false
			} else if r == 0 {
				break
			}
			if more, ok := q.block(ts, item, true); !more {
				return ok
			}
		}
	}
	if !q.started {
		vm.PyErr_SetString(ts, vm.PyExc_AssertionError, "the application did not call start_response()")
		return false
	}
	if q.length > 0 && !q.noBody {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "the body of the response is shorter than its Content-Length")
		return false
	}
	if !q.sent {
		if q.length < 0 && q.r.Method != http.MethodHead {
			q.setLength(0)
		}
		q.send(ts, "", false)
	}
	q.finish(ts, false)
	return true
}

// setLength gives the response the Content-Length that the application left
// out, for a body that is known before the headers are sent.
func (q *request) setLength(n int) {
	if q.status != http.StatusNoContent && q.status != http.StatusNotModified {
		q.headers = append(q.headers, "Content-Length", strconv.Itoa(n))
		q.length = int64(n)
	}
}

// block sends a block of the result. more is false when no other one can
// follow: ok says whether that is an exception, which is set, or the client's
// end.
func (q *request) block(ts *vm.ThreadState, item vm.Value, flush bool) (more, ok bool) {
	if !vm.PyBytes_Check(item) {
		vm.PyErr_Format(ts, vm.PyExc_TypeError, "a WSGI application must yield bytes, not %T", item)
		return false, false
	}
	data := vm.PyBytes_AS_STRING(item)
	if data == "" {
		return true, true
	}
	if !q.started {
		vm.PyErr_SetString(ts, vm.PyExc_AssertionError, "the application did not call start_response() before its first block")
		return false, false
	}
	switch err := q.send(ts, data, flush); err {
	case nil:
		return true, true
	case errLong:
		// The client has all that it was promised.
		q.w.log("The body of a WSGI application's response is longer than its Content-Length")
		q.finish(ts, false)
	default:
		q.finish(ts, true) // the client has left
	}
	return false, true
}

// send sends data, after the headers if they were not sent, and with flush
// lets the client have it now. It releases the GIL.
func (q *request) send(ts *vm.ThreadState, data string, flush bool) error {
	long := false
	if q.length >= 0 && !q.noBody {
		if int64(len(data)) > q.length {
			data, long = data[:q.length], true
		}
		q.length -= int64(len(data))
	}
	save := vm.PyEval_SaveThread(ts)
	err := q.writeOut(ts, data, flush)
	vm.PyEval_RestoreThread(save)
	if err == nil && long {
		return errLong
	}
	return err
}

func (q *request) writeOut(ts *vm.ThreadState, data string, flush bool) error {
	q.io.Lock()
	defer q.io.Unlock()
	if q.isOver() {
		return errOver
	}
	return q.guard(ts, func() error { return q.writePart(data, flush) })
}

func (q *request) writePart(data string, flush bool) error {
	rw := (*responseWriter)(q)
	if !q.sent {
		q.sent = true
		header := rw.Header()
		web.SetHeaders(header, q.headers)
		web.CloseUnread(header, q.r, q.bodyRead)
		rw.WriteHeader(q.status)
	}
	if data != "" {
		if _, err := rw.WriteString(data); err != nil && !errors.Is(err, http.ErrBodyNotAllowed) {
			return err
		}
	}
	if flush {
		if err := rw.flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
	}
	return nil
}

// failed logs the exception that is set and answers with status 500, or cuts
// the response off. It returns true, or false with the exception set again
// when it ends the thread.
func (q *request) failed(ts *vm.ThreadState) bool {
	exc := vm.PyErr_GetRaisedException(ts)
	// What comes from the client's end is nobody's error.
	if !web.InContext(exc, func(e vm.Value) bool { return !q.left.IsNULL() && vm.Is(e, q.left) }) {
		q.w.logException(ts, "Exception in WSGI application", exc)
	}
	save := vm.PyEval_SaveThread(ts)
	q.io.Lock()
	sent := q.sent
	if !sent && !q.isOver() {
		status := http.StatusInternalServerError
		if q.bodyErr != nil {
			// The application could not read the body: the client's fault.
			status = http.StatusBadRequest
			var tooLarge *http.MaxBytesError
			if errors.As(q.bodyErr, &tooLarge) {
				status = http.StatusRequestEntityTooLarge
			}
		}
		q.sent = true
		q.guard(ts, func() error {
			web.WriteError((*responseWriter)(q), status)
			return nil
		})
	}
	q.io.Unlock()
	vm.PyEval_RestoreThread(save)
	q.finish(ts, sent)
	if endsThread(ts, exc) {
		vm.PyErr_SetRaisedException(ts, exc)
		return false
	}
	return true
}

// raiseLeft raises OSError with errno for a client that has left.
func (q *request) raiseLeft(ts *vm.ThreadState, errno syscall.Errno) {
	vm.PyErr_SetFromErrno(ts, vm.PyExc_OSError, int(errno))
	q.left = vm.PyErr_GetRaisedException(ts)
	vm.PyErr_SetRaisedException(ts, q.left)
}

/* ----- start_response and write */

// startResponse is start_response(status, headers, exc_info=None).
func startResponse(ts *vm.ThreadState, callable vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	q := vm.ObjectOf[callableObject](callable).q
	excInfo := vm.Py_None
	switch {
	case len(args) == 3 && (kwnames == nil || len(kwnames.ObItem) == 1 && vm.PyUnicode_EqualToUTF8(kwnames.ObItem[0], "exc_info")):
		excInfo = args[2]
	case len(args) == 2 && kwnames == nil:
	default:
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "start_response() takes the status, the headers and exc_info=None")
		return vm.NULL
	}
	replace := vm.PyObject_IsTrue(ts, excInfo)
	if replace < 0 {
		return vm.NULL
	}
	if replace > 0 {
		if q.headersSent(ts) {
			return raiseExcInfo(ts, excInfo)
		}
	} else if q.started {
		vm.PyErr_SetString(ts, vm.PyExc_AssertionError, "Headers already set!")
		return vm.NULL
	}
	status, ok := parseStatus(ts, args[0])
	if !ok {
		return vm.NULL
	}
	headers, length, ok := parseHeaders(ts, args[1])
	if !ok {
		return vm.NULL
	}
	q.started, q.status, q.headers, q.length = true, status, headers, length
	q.noBody = q.r.Method == http.MethodHead || status == http.StatusNoContent || status == http.StatusNotModified
	return vm.ValueOf(&q.write)
}

func (q *request) headersSent(ts *vm.ThreadState) bool {
	save := vm.PyEval_SaveThread(ts)
	q.io.Lock()
	sent := q.sent
	q.io.Unlock()
	vm.PyEval_RestoreThread(save)
	return sent
}

// raiseExcInfo raises the exception of a tuple of sys.exc_info().
func raiseExcInfo(ts *vm.ThreadState, excInfo vm.Value) vm.Value {
	info := vm.PySequence_Fast(ts, excInfo, "exc_info must be a tuple")
	if info.IsNULL() {
		return vm.NULL
	}
	items := vm.PySequence_Fast_ITEMS(info)
	if len(items) != 3 || !vm.PyExceptionInstance_Check(items[1]) {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "exc_info must be the tuple of sys.exc_info()")
		return vm.NULL
	}
	exc, tb := items[1], items[2]
	if vm.PyException_SetTraceback(ts, exc, tb) < 0 {
		return vm.NULL
	}
	vm.PyErr_SetRaisedException(ts, exc)
	return vm.NULL
}

func parseStatus(ts *vm.ThreadState, v vm.Value) (int, bool) {
	text, ok := vm.PyUnicode_AsGoString(v)
	if !ok {
		vm.PyErr_Format(ts, vm.PyExc_AssertionError, "Status must be of type str (got %R)", v)
		return 0, false
	}
	for i := range len(text) {
		if text[i] < ' ' || text[i] == 0x7f {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError, "Control characters are not allowed in status")
			return 0, false
		}
	}
	message := ""
	switch {
	case len(text) < 4:
		message = "Status must be at least 4 characters"
	case strings.Trim(text[:3], "0123456789") != "":
		message = "Status message must begin w/3-digit code"
	case text[3] != ' ':
		message = "Status message must have a space after code"
	case text[0] < '2':
		message = "the status of a response must be from 200 to 999, not " + text[:3]
	default:
		status, _ := strconv.Atoi(text[:3])
		return status, true
	}
	vm.PyErr_SetString(ts, vm.PyExc_AssertionError, message)
	return 0, false
}

// parseHeaders returns the pairs of the headers, a list of tuples of two
// native strings, and their Content-Length, or -1.
func parseHeaders(ts *vm.ThreadState, v vm.Value) (pairs []string, length int64, ok bool) {
	if !vm.PyList_Check(v) {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "Headers must be a list of name/value tuples")
		return nil, 0, false
	}
	items := vm.PySequence_Fast_ITEMS(v)
	pairs = make([]string, 0, 2*len(items)+2)
	for _, item := range items {
		var two []vm.Value
		if vm.PyTuple_Check(item) || vm.PyList_Check(item) {
			two = vm.PySequence_Fast_ITEMS(item)
		}
		if len(two) != 2 {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError, "Headers must be a list of name/value tuples")
			return nil, 0, false
		}
		name, ok := native(ts, two[0], "Header name")
		if !ok {
			return nil, 0, false
		}
		value, ok := native(ts, two[1], "Header value")
		if !ok {
			return nil, 0, false
		}
		if !web.ValidHeaderName(name) || !web.ValidHeaderValue(value) {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError, "invalid header "+strconv.QuoteToASCII(name+": "+value))
			return nil, 0, false
		}
		switch strings.ToLower(name) {
		case "connection":
			// The connection is the server's. The application can end it.
			if !strings.EqualFold(strings.TrimSpace(value), "close") {
				continue
			}
		case "keep-alive", "proxy-authenticate", "proxy-authorization", "te", "trailers", "transfer-encoding", "upgrade":
			continue // hop-by-hop (PEP 3333, "Other HTTP Features")
		}
		pairs = append(pairs, name, value)
	}
	return web.Framing(ts, pairs)
}

// native returns the bytes of a native string, which has characters of
// latin-1 only.
func native(ts *vm.ThreadState, v vm.Value, what string) (string, bool) {
	if !vm.PyUnicode_Check(v) {
		vm.PyErr_Format(ts, vm.PyExc_AssertionError, what+" must be of type str (got %R)", v)
		return "", false
	}
	if vm.PyUnicode_IS_ASCII(vm.ObjectOf[vm.StrObject](v)) {
		s, _ := vm.PyUnicode_AsGoString(v)
		return s, true
	}
	b := vm.PyUnicode_AsLatin1String(ts, v)
	if b.IsNULL() {
		return "", false
	}
	return vm.PyBytes_AS_STRING(b), true
}

// write is the callable that start_response returns.
func write(ts *vm.ThreadState, callable vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	q := vm.ObjectOf[callableObject](callable).q
	if len(args) != 1 || kwnames != nil {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "write() takes one argument, the block")
		return vm.NULL
	}
	if !vm.PyBytes_Check(args[0]) {
		vm.PyErr_SetString(ts, vm.PyExc_AssertionError, "write() argument must be a bytes instance")
		return vm.NULL
	}
	switch err := q.send(ts, vm.PyBytes_AS_STRING(args[0]), true); err {
	case nil:
		return vm.Py_None
	case errLong:
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "the body of the response is longer than its Content-Length")
	case errOver:
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "write() after the end of the request")
	default:
		q.raiseLeft(ts, syscall.EPIPE)
	}
	return vm.NULL
}
