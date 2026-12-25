package asgi

import (
	"errors"
	"io"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"sync"
	"time"
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/internal/web"
)

// highWater is the number of bytes that wait on either side of a request
// before its producer waits: the body that the application has not taken,
// and the response that the client has not.
const highWater = 64 << 10

// lingerTime is how long the end of a request whose response is complete
// waits for a client that is slow to send the rest of a body that the
// application began to read. Then the connection closes.
const lingerTime = 500 * time.Millisecond

// httpSession is a request with its response.
//
// Two goroutines share it. The one of net/http (serve) writes the response
// and watches the client; the loop's makes the messages of receive and takes
// those of send. A third one reads the body (readBody): at once when it is
// small, else when the application asks for it. mu guards what they share.
type httpSession struct {
	session

	// Of the thread of the loop.
	hasStart bool  // http.response.start came
	head     *head // the start, until it is handed on with the first body
	started  bool  // the start was handed on
	complete bool  // the last body, or the last trailers, came
	bodyDone bool  // the last body came, and trailers follow
	trailers bool  // the start announced trailers
	lastPart bool  // receive gave the end of the request's body
	noBody   bool  // a response to HEAD, or one whose status has no body
	length   int64 // what is left of the Content-Length, or -1
	inHeads  bool  // in worker.heads

	// notify wakes serve: there are parts, or the end.
	notify chan struct{}

	mu sync.Mutex
	// panicked is what a body of the host's has panicked with in readBody, for serve.
	panicked any
	// The response: the parts for serve, their bytes, whether a call of send
	// waits for them to become fewer, and the end.
	parts     []part
	pending   int
	sendWaits bool
	finished  bool // nothing more comes
	abort     bool // the response is cut off
	hasBegun  bool // the loop has taken the request
	refused   bool // the loop did not take it
	gone      bool // the client is gone, or serve has returned

	// The request's body: what receive did not take yet, whether that is all,
	// or an error ended it.
	body         []byte
	bodyRead     int64 // the bytes that came
	bodyEOF      bool
	bodyErr      error
	readDone     chan struct{} // readBody has returned; nil: it did not begin
	asked        bool          // the application has called receive
	turn         chan struct{} // see holdBody; nil: nobody has to wait
	readEnded    bool          // by holdBody
	wrapped      bool          // see serveHTTP
	receiveWaits bool
	room         sync.Cond // readBody waits for the body to be taken
}

// head is http.response.start: headers are pairs of a name and a value.
type head struct {
	status  int
	headers []string
}

// part is a piece of a response: its start, bytes, trailers, in this order,
// each of which can be missing.
type part struct {
	head     *head
	body     string
	trailers []string
	last     bool
}

// serveHTTP answers r in the worker base, which has one more request for it.
func (a *App) serveHTTP(base *web.Worker, rw http.ResponseWriter, r *http.Request, addr string, unix bool) {
	posted := false // the loop ends the request in base
	defer func() {
		if !posted {
			base.Release() // rw is the host's and has panicked
		}
	}()
	w := base.Data.(*worker)
	h := &httpSession{notify: make(chan struct{}, 1), length: -1}
	h.init(w, h, r, addr, unix)
	h.room.L = &h.mu
	if r.Body == nil || r.Body == http.NoBody || r.ContentLength == 0 {
		h.bodyEOF = true
	} else {
		// The application may answer while it reads the body. An error is
		// from a ResponseWriter of somebody else that has no Unwrap: then
		// nothing can end a read of the body either, and the connection has
		// to end with the response.
		h.wrapped = http.NewResponseController(rw).EnableFullDuplex() != nil
		switch reflect.TypeOf(r.Body).String() {
		case "*http.body":
			if !h.wrapped && r.ContentLength > 0 && r.ContentLength <= highWater {
				// It is there when the application asks for it: the
				// thread of the loop does not go to sleep for it.
				h.readDone = make(chan struct{})
				go h.readBody(h.w, h.readDone)
			}
		case "*http.expectContinueReader", "*http2.requestBody":
			// Its read asks the client for the body, or HTTP/2 has it.
		default:
			// It can be, or have in it, one of http.MaxBytesReader, whose
			// read sets a header of the response when the body is too
			// large: in the same map as writeHead.
			h.turn = make(chan struct{}, 1)
		}
	}
	for {
		posted = true
		w.post(evStart, &h.session)
		if !h.serve(rw) {
			return
		}
		// Its interpreter ended before it took the request.
		if w = h.another(rw); w == nil {
			return
		}
		h.w = w
	}
}

// another returns another worker for the request. When there is none, it has answered the
// request and returns nil.
func (h *httpSession) another(rw http.ResponseWriter) (w *worker) {
	defer func() {
		if w == nil { // also when the context, the host's, has panicked
			h.leave()
			h.endBody(rw, true)
		}
	}()
	a := h.w.app
	base, err := a.pool.Acquire(h.r.Context())
	if err != nil {
		a.unserved(rw, h.r)
		return nil
	}
	return base.Data.(*worker)
}

// serve writes the response as its parts come, until its end, the client's
// or the interpreter's. It returns true when the interpreter has not taken
// the request: another one can. A response that does not come to its end is
// cut off: net/http would end it as if it were complete.
func (h *httpSession) serve(rw http.ResponseWriter) (again bool) {
	var (
		client <-chan struct{}
		dead   = h.w.base.Dead()
		isDead bool
		begun  bool
		whole  bool
		parts  []part
	)
	defer func() {
		if !again {
			h.leave()
			h.endBody(rw, whole)
		}
	}()
	client = h.r.Context().Done() // the context can be the host's, and panic
	for {
		select {
		case <-h.notify:
		case <-client:
			panic(http.ErrAbortHandler)
		case <-dead:
			isDead = true // its last parts can still be here
		}
		h.mu.Lock()
		parts, h.parts = h.parts, parts[:0]
		finished, abort := h.finished, h.abort
		wrote, panicked := h.pending, h.panicked
		again = h.refused || isDead && !h.hasBegun
		h.refused = false
		h.mu.Unlock()
		if panicked != nil {
			panic(panicked)
		}
		if again {
			return true
		}

		for i := range parts {
			p := &parts[i]
			if p.head != nil {
				begun = true
				if h.writeHead(rw, p) {
					client = nil // net/http takes the end of the read for the client's
				}
			}
			if p.body != "" {
				if _, err := io.WriteString(rw, p.body); err != nil && !errors.Is(err, http.ErrBodyNotAllowed) {
					panic(http.ErrAbortHandler)
				}
			}
			for j := 0; j+1 < len(p.trailers); j += 2 {
				rw.Header().Add(http.TrailerPrefix+p.trailers[j], p.trailers[j+1])
			}
			*p = part{}
		}
		switch {
		case finished && !abort:
			whole = true
			return false
		case begun && (abort || isDead):
			// The client gets what there is, and then the end of the
			// connection instead of the end of the response.
			http.NewResponseController(rw).Flush()
			panic(http.ErrAbortHandler)
		case isDead:
			h.holdBody(rw)
			defer h.freeBody()
			web.WriteError(rw, http.StatusInternalServerError)
			return false
		}
		h.mu.Lock()
		h.pending -= wrote
		more := len(h.parts) > 0 || h.finished
		tell := h.sendWaits && h.pending < highWater
		if tell {
			h.sendWaits = false
		}
		h.mu.Unlock()
		if tell {
			h.w.post(evSend, &h.session)
		}
		if !more {
			if err := http.NewResponseController(rw).Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
				panic(http.ErrAbortHandler)
			}
		}
	}
}

// writeHead writes the start of the response, which is that of p. With ended,
// it had to end the reading of the body for it.
func (h *httpSession) writeHead(rw http.ResponseWriter, p *part) (ended bool) {
	ended = h.holdBody(rw)
	defer h.freeBody()
	header := rw.Header()
	web.SetHeaders(header, p.head.headers)
	if p.last && h.sized(p, header) {
		header["Content-Length"] = []string{strconv.Itoa(len(p.body))}
	}
	begun, all, n := h.bodyState()
	if h.r.ProtoMajor == 1 && !all {
		web.CloseUnread(header, h.r, n)
		if h.wrapped || ended {
			header["Connection"] = []string{"close"}
		}
		if begun && p.last && h.r.Header.Get("Expect") != "" {
			// net/http is going to close the connection, but waits for a
			// read of the body before it writes the headers.
			http.NewResponseController(rw).SetReadDeadline(time.Now())
		}
	}
	rw.WriteHeader(p.head.status)
	if h.turn != nil && !all {
		http.NewResponseController(rw).Flush()
	}
	return ended
}

// holdBody lets no read of the body run until freeBody, when its reads can
// change the headers of the response. One that waits for the client gets some
// time, and then the reading ends for good (ended): to the application, the
// client is one that sends no more.
func (h *httpSession) holdBody(rw http.ResponseWriter) (ended bool) {
	if h.turn == nil {
		return false
	}
	var late <-chan time.Time
	if !h.wrapped { // else nothing can end it
		timer := time.NewTimer(h.w.app.cfg.LingerTime)
		defer timer.Stop()
		late = timer.C
	}
	select {
	case h.turn <- struct{}{}:
		return false
	case <-late:
		h.mu.Lock()
		h.readEnded = true
		h.mu.Unlock()
		http.NewResponseController(rw).SetReadDeadline(time.Now())
		h.turn <- struct{}{}
		return true
	}
}

func (h *httpSession) freeBody() {
	if h.turn != nil {
		<-h.turn
	}
}

// sized reports whether the response, of which p is all, can get a
// Content-Length that the application did not give.
func (h *httpSession) sized(p *part, header http.Header) bool {
	if _, ok := header["Content-Length"]; ok {
		return false
	}
	if _, ok := header["Transfer-Encoding"]; ok {
		return false
	}
	if h.r.Method == http.MethodHead {
		return p.body != "" // else the application left it out for HEAD
	}
	return p.head.status != http.StatusNoContent && p.head.status != http.StatusNotModified
}

// bodyState reports whether the reading of the request's body has begun,
// whether all of it has come, and how many bytes have.
func (h *httpSession) bodyState() (begun, all bool, n int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.readDone != nil, h.bodyEOF, h.bodyRead
}

// endBody ends readBody, which must not read any more when ServeHTTP has
// returned. When it waits for the client, the connection cannot be used
// again: with whole, the client gets its response first, and some time. When
// the application never asked for the body, it has all the time that net/http
// gives it to send a body that nobody reads.
func (h *httpSession) endBody(rw http.ResponseWriter, whole bool) {
	h.mu.Lock()
	done, asked := h.readDone, h.asked
	h.mu.Unlock()
	if done == nil || h.wrapped {
		// Without a way to end its read, net/http does that when ServeHTTP
		// has returned, and then closes the connection.
		return
	}
	select {
	case <-done:
		return
	default:
	}
	rc := http.NewResponseController(rw)
	if whole {
		rc.Flush()
		if !asked {
			<-done
			return
		}
		timer := time.NewTimer(h.w.app.cfg.LingerTime)
		defer timer.Stop()
		select {
		case <-done:
			return
		case <-timer.C:
		case <-h.r.Context().Done():
		}
	}
	if rc.SetReadDeadline(time.Now()) == nil {
		<-done
	}
}

// leave says that serve has returned: whatever the application still sends
// goes nowhere.
func (h *httpSession) leave() {
	h.mu.Lock()
	h.gone = true
	h.parts, h.pending = nil, 0
	receive, send := h.receiveWaits, h.sendWaits
	h.receiveWaits, h.sendWaits = false, false
	h.room.Signal()
	h.mu.Unlock()
	if receive {
		h.w.post(evReceive, &h.session)
	}
	if send {
		h.w.post(evSend, &h.session)
	}
}

// readBody reads the body of the request, at most highWater bytes ahead of
// the application.
func (h *httpSession) readBody(w *worker, done chan<- struct{}) {
	defer close(done)
	finished := false
	r := w.guard(func() {
		h.readParts()
		finished = true
	})
	if finished {
		return
	}
	// The interpreter has ended by a mistake, or the body of the host's has panicked: that
	// goes on in the goroutine of the handler, where net/http takes it.
	h.mu.Lock()
	h.panicked, h.bodyErr = r, errBodyPanic
	tell := h.receiveWaits
	h.receiveWaits = false
	h.mu.Unlock()
	if r != nil {
		h.tell() // otherwise serve waits for the end of the interpreter: it answers 500
	}
	if tell {
		// Its loop has set receiveWaits: serveHTTP changes h.w no more.
		h.w.post(evReceive, &h.session)
	}
}

var errBodyPanic = errors.New("the read of the body panicked")

// guard calls f, the work of a goroutine that reads for a request of w. A mistake of
// orochi's in it ends the interpreter of w. The panic of a reader of the host's is
// returned, and logged with its stack, which net/http does not see.
func (w *worker) guard(f func()) (panicked any) {
	panicked, stack := vm.PyInterpreterState_GuardHost(vm.PyThreadState_GetInterpreter(w.ts), f)
	if panicked != nil && panicked != http.ErrAbortHandler {
		w.app.cfg.Logf("asgi: a read of the request panicked: %v\n%s", panicked, stack)
	}
	return panicked
}

// readParts reads the body until its end, an error, or the end of the request.
func (h *httpSession) readParts() {
	size, read := 4<<10, int64(0)
	for h.hasRoom() {
		room := size
		if rest := h.r.ContentLength - read; rest > 0 && rest < int64(size) {
			room = int(rest)
		}
		buf := make([]byte, room)
		n, err := h.readPart(buf)
		read += int64(n)
		if n == size && size < highWater {
			size *= 2
		}
		tell, over := h.came(buf[:n], err)
		if tell {
			h.w.post(evReceive, &h.session)
		}
		if over {
			return
		}
	}
}

// hasRoom waits until the application has taken enough of the body, and reports whether
// the request goes on.
func (h *httpSession) hasRoom() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for len(h.body) >= highWater && !h.gone {
		h.room.Wait()
	}
	return !h.gone
}

// readPart reads a part of the body, in its turn.
func (h *httpSession) readPart(buf []byte) (int, error) {
	if h.turn != nil {
		h.turn <- struct{}{}
	}
	defer h.freeBody()
	return h.r.Body.Read(buf)
}

// came adds a part of the body, whose read returned err. It reports whether the
// application waits for it, and whether nothing more comes.
func (h *httpSession) came(part []byte, err error) (tell, over bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.bodyRead += int64(len(part))
	if h.body == nil {
		h.body = part
	} else {
		h.body = append(h.body, part...)
	}
	switch {
	case err == io.EOF:
		h.bodyEOF = true
	case h.readEnded && errors.Is(err, os.ErrDeadlineExceeded):
		return false, true
	case err != nil:
		h.bodyErr = err
	}
	tell = h.receiveWaits && (len(part) > 0 || err != nil)
	if tell {
		h.receiveWaits = false
	}
	return tell, err != nil
}

/* ----- the thread of the loop */

// lost reports whether the request has no client any more for the
// application: it has left, or its body could not be read, which net/http
// finds out before it says that the client has left. The caller holds h.mu.
func (h *httpSession) lost() bool { return h.gone || h.bodyErr != nil }

// receiveStep is a step of receive(): http.request with the bytes of the
// body that have come, and http.disconnect once the client is gone or the
// response is complete.
func (h *httpSession) receiveStep(ts *vm.ThreadState) (vm.Value, step) {
	n := &h.w.names
	h.mu.Lock()
	h.asked = true
	if h.complete || h.lost() {
		h.mu.Unlock()
		return h.message(ts, n.typ, n.httpDisconnect)
	}
	if len(h.body) > 0 || h.bodyEOF && !h.lastPart {
		body, more := h.body, !h.bodyEOF
		h.body = nil
		h.lastPart = !more
		h.room.Signal()
		h.mu.Unlock()
		data := n.emptyBytes
		if len(body) > 0 {
			// Nobody else has the memory of body: readBody makes new.
			data = vm.PyBytes_FromStringAndSize(unsafe.String(&body[0], len(body)))
		}
		return h.message(ts, n.typ, n.httpRequest, n.body, data, n.moreBody, vm.PyBool_FromLong(more))
	}
	h.receiveWaits = true
	if !h.bodyEOF && h.readDone == nil {
		// The first read makes net/http send 100 Continue to a client that
		// waits for it.
		h.readDone = make(chan struct{})
		go h.readBody(h.w, h.readDone)
	}
	h.mu.Unlock()
	return vm.NULL, stepWait
}

// message returns a dict of pairs of a key and a value.
func (s *session) message(ts *vm.ThreadState, pairs ...vm.Value) (vm.Value, step) {
	d := vm.PyDict_New()
	for i := 0; i < len(pairs); i += 2 {
		if vm.PyDict_SetItem(ts, d, pairs[i], pairs[i+1]) < 0 {
			return vm.NULL, stepError
		}
	}
	return d, stepDone
}

// sendStep is a step of send(message).
func (h *httpSession) sendStep(ts *vm.ThreadState, message vm.Value) step {
	n := &h.w.names
	h.mu.Lock()
	if !h.complete && h.lost() {
		h.mu.Unlock()
		h.raisedGone = true
		h.w.raiseGone(ts)
		return stepError
	}
	if h.pending >= highWater {
		h.sendWaits = true
		h.mu.Unlock()
		return stepWait
	}
	h.mu.Unlock()

	typ, ok := messageType(ts, n, message)
	if !ok {
		return stepError
	}
	switch {
	case h.complete:
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,
			"Unexpected ASGI message '"+typ+"' sent, after response already completed.")
		return stepError
	case !h.hasStart:
		if typ != "http.response.start" {
			return unexpected(ts, "'http.response.start'", typ)
		}
		return h.sendStart(ts, message)
	case h.bodyDone:
		if typ != "http.response.trailers" {
			return unexpected(ts, "'http.response.trailers'", typ)
		}
		return h.sendTrailers(ts, message)
	default:
		if typ != "http.response.body" {
			return unexpected(ts, "'http.response.body'", typ)
		}
		return h.sendBody(ts, message)
	}
}

func unexpected(ts *vm.ThreadState, want, typ string) step {
	vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "Expected ASGI message "+want+", but got '"+typ+"'.")
	return stepError
}

// sendStart keeps the start of the response for its first body: until then,
// an error of the application can still become a 500.
func (h *httpSession) sendStart(ts *vm.ThreadState, message vm.Value) step {
	n := &h.w.names
	hd, length, ok := responseHead(ts, n, message)
	if !ok {
		return stepError
	}
	trailers, st := messageFlag(ts, message, n.trailers)
	if st != stepDone {
		return st
	}
	h.noBody = h.r.Method == http.MethodHead || hd.status == http.StatusNoContent || hd.status == http.StatusNotModified
	if !h.noBody {
		h.length = length
	}
	h.trailers = trailers
	h.hasStart = true
	h.head = hd
	if !h.inHeads {
		h.inHeads = true
		h.w.heads = append(h.w.heads, h)
	}
	return stepDone
}

// responseHead returns the start of a response that is in message, and its
// Content-Length, or -1.
func responseHead(ts *vm.ThreadState, n *names, message vm.Value) (hd *head, length int64, ok bool) {
	v := messageItem(ts, message, n.status)
	if v.IsNULL() {
		return nil, 0, false
	}
	status := vm.PyLong_AsInt(ts, v)
	if status == -1 && vm.PyErr_Occurred(ts) != nil {
		return nil, 0, false
	}
	if status < 200 || status > 999 {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "the status of a response must be from 200 to 999, not "+strconv.Itoa(status))
		return nil, 0, false
	}
	headers, ok := messageHeaders(ts, n, message)
	if !ok {
		return nil, 0, false
	}
	headers, length, ok = web.Framing(ts, headers)
	return &head{status, headers}, length, ok
}

func (h *httpSession) sendBody(ts *vm.ThreadState, message vm.Value) step {
	n := &h.w.names
	body, ok := messageBytes(ts, message, n.body)
	if !ok {
		return stepError
	}
	more, st := messageFlag(ts, message, n.moreBody)
	if st != stepDone {
		return st
	}
	if h.noBody && h.r.Method != http.MethodHead && body != "" {
		// The response goes out without the body that it cannot have.
		h.finish(ts, part{last: true})
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "a response with this status has no body")
		return stepError
	}
	if h.length >= 0 {
		if int64(len(body)) > h.length {
			vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "Response content longer than Content-Length")
			return stepError
		}
		h.length -= int64(len(body))
		if !more && h.length > 0 {
			vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "Response content shorter than Content-Length")
			return stepError
		}
	}
	if !more && h.trailers {
		h.bodyDone = true
		more = true
	}
	p := part{body: body, last: !more}
	if more {
		h.hand(p)
		return stepDone
	}
	return h.finish(ts, p)
}

func (h *httpSession) sendTrailers(ts *vm.ThreadState, message vm.Value) step {
	n := &h.w.names
	headers, ok := messageHeaders(ts, n, message)
	if !ok {
		return stepError
	}
	more, st := messageFlag(ts, message, n.moreTrailers)
	if st != stepDone {
		return st
	}
	p := part{trailers: headers, last: !more}
	if more {
		h.hand(p)
		return stepDone
	}
	return h.finish(ts, p)
}

// hand gives p to serve, after the start if that was kept.
func (h *httpSession) hand(p part) {
	p.head, h.head = h.head, nil
	h.started = true
	h.mu.Lock()
	h.pending += len(p.body)
	if !h.gone {
		h.parts = append(h.parts, p)
	}
	if p.last {
		h.finished = true
	}
	h.mu.Unlock()
	h.tell()
}

// finish hands the last part on. Those who wait for the client's end learn
// that the response is complete.
func (h *httpSession) finish(ts *vm.ThreadState, p part) step {
	h.complete = true
	h.mu.Lock()
	h.receiveWaits = false
	h.mu.Unlock()
	h.hand(p)
	if len(h.receivers) > 0 && !h.wakeAll(ts, &h.receivers) {
		return stepError
	}
	return stepDone
}

func (h *httpSession) tell() {
	select {
	case h.notify <- struct{}{}:
	default:
	}
}

// flushHeads hands on the first n of the starts whose body has not come: the
// client of a stream sees its headers before the first event.
func (w *worker) flushHeads(n int) {
	if n == 0 {
		return
	}
	for _, h := range w.heads[:n] {
		h.inHeads = false
		if h.head != nil {
			h.hand(part{})
		}
	}
	rest := copy(w.heads, w.heads[n:])
	clear(w.heads[rest:])
	w.heads = w.heads[:rest]
	w.oldHeads = 0
}

// ended ends the response after the application's return, or its exception.
func (h *httpSession) ended(ts *vm.ThreadState, result, exc vm.Value) {
	h.mu.Lock()
	lost, bodyErr := h.lost(), h.bodyErr
	h.mu.Unlock()
	switch {
	case !exc.IsNULL():
		h.logFailure(ts, exc)
	case !vm.Is(result, vm.Py_None):
		h.w.log("ASGI callable should return None, but returned '" + web.Str(ts, result) + "'.")
	case lost || h.complete:
	case !h.hasStart:
		h.w.log("ASGI callable returned without starting response.")
	default:
		h.w.log("ASGI callable returned without completing response.")
	}
	if h.complete {
		return
	}
	h.complete = true
	if h.started {
		h.end(true)
		return
	}
	status := http.StatusInternalServerError
	if bodyErr != nil {
		// The application could not read the body: the client's fault.
		status = http.StatusBadRequest
		var tooLarge *http.MaxBytesError
		if errors.As(bodyErr, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
	}
	h.fail(status)
}

func (h *httpSession) failed() { h.complete = true; h.fail(http.StatusInternalServerError) }

func (h *httpSession) began() {
	h.mu.Lock()
	h.hasBegun = true
	h.mu.Unlock()
}

func (h *httpSession) refuse() {
	h.mu.Lock()
	h.refused = true
	h.mu.Unlock()
	h.tell()
}

func (h *httpSession) goingAway() {}

// fail answers with a status of the server's own.
func (h *httpSession) fail(status int) {
	h.head = &head{status: status, headers: []string{"Content-Type", "text/plain; charset=utf-8", "Connection", "close"}}
	h.hand(part{body: http.StatusText(status), last: true})
}

// end tells serve that nothing more comes.
func (h *httpSession) end(abort bool) {
	h.mu.Lock()
	h.finished = true
	h.abort = abort
	h.mu.Unlock()
	h.tell()
}
