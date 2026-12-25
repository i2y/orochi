package asgi

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/internal/web"
)

const (
	// closeTime is how long the client has to answer a Close frame, and
	// hurriedTime the same when the server shuts down.
	closeTime   = 10 * time.Second
	hurriedTime = time.Second
	// writeTime is how long the client may take no byte of what is sent.
	writeTime = 30 * time.Second
	// maxMessages is the number of messages that wait for the application
	// before the reading stops: small ones cost more than their bytes.
	maxMessages = 64
	// writeSize is the size of the pieces in which a message is written.
	writeSize = 64 << 10
)

// wsSession is a websocket, from its handshake.
//
// serve, in the goroutine of net/http's handler, writes; read, in a goroutine
// of its own from the application's websocket.accept on, reads.
type wsSession struct {
	session
	accept string // Sec-WebSocket-Accept

	// notify tells serve that out or another field of its own has changed.
	notify chan struct{}

	// Of the thread of the loop.
	state       wsState
	connectSent bool
	appClosed   bool // the application itself has sent all, not the server

	mu       sync.Mutex
	hasBegun bool // the loop took it
	refused  bool // the loop did not take it

	// For the application: the messages that receive did not take yet, and
	// then the end of the connection, with its code and reason. Its own
	// websocket.close is such an end, too.
	in           []wsMessage
	inBytes      int
	receiveWaits bool
	room         sync.Cond // read waits for messages to be taken
	over         bool
	code         int
	reason       string

	// For the client.
	out       []wsPart
	pending   int // the bytes of out and those that serve writes
	sendWaits bool
	pong      []byte // the answer to the last ping, if not nil
	left      bool   // serve has returned
}

type wsState uint8

const (
	wsConnecting wsState = iota // the application has not answered the handshake
	wsOpen
	wsResponding // it answers with a response of HTTP
	wsClosed     // it has sent all that it can
)

// wsMessage is a message of the client.
type wsMessage struct {
	op   byte
	data []byte
}

// wsPart is something that serve writes.
type wsPart struct {
	kind    wsPartKind
	op      byte     // of partMessage
	data    string   // of partMessage and partBody
	status  int      // of partHead; the code of partClose
	headers []string // of partAccept and partHead
	last    bool     // of partHead and partBody: the response is complete
	cut     bool     // of partBody: it never will be
}

type wsPartKind uint8

const (
	partAccept wsPartKind = iota
	partHead
	partBody
	partMessage
	partClose
)

// serveWebSocket answers the handshake r in the worker base, which has one
// more request for it.
func (a *App) serveWebSocket(base *web.Worker, rw http.ResponseWriter, r *http.Request, addr string, unix bool) {
	h := &wsSession{notify: make(chan struct{}, 1), accept: acceptKey(r.Header["Sec-Websocket-Key"])}
	h.init(base.Data.(*worker), h, r, addr, unix)
	h.room.L = &h.mu
	for {
		h.w.post(evStart, &h.session)
		if !h.serve(rw) {
			return
		}
		// Its interpreter ended before it took the handshake.
		base, err := a.pool.Acquire(r.Context())
		if err != nil {
			a.unserved(rw, r)
			return
		}
		h.w = base.Data.(*worker)
	}
}

// checkHandshake answers a handshake that is none, and returns false.
func checkHandshake(rw http.ResponseWriter, r *http.Request) bool {
	if v := r.Header["Sec-Websocket-Version"]; len(v) != 1 || v[0] != "13" {
		rw.Header().Set("Sec-WebSocket-Version", "13")
		web.WriteError(rw, http.StatusUpgradeRequired)
		return false
	}
	if acceptKey(r.Header["Sec-Websocket-Key"]) == "" {
		web.WriteError(rw, http.StatusBadRequest)
		return false
	}
	return true
}

/* ----- the goroutines of the connection */

// serve writes what the application sends, until the end of the connection.
// It returns true when the interpreter has not taken the handshake: another
// one can.
func (h *wsSession) serve(rw http.ResponseWriter) (again bool) {
	defer func() {
		if !again {
			h.disconnect(closeAbnormal, "")
			h.mu.Lock()
			h.left = true
			h.out, h.pending = nil, 0
			h.mu.Unlock()
		}
	}()
	begun := false // the response of HTTP
	for {
		isDead := false
		select {
		case <-h.notify:
		case <-h.r.Context().Done():
			panic(http.ErrAbortHandler)
		case <-h.w.base.Dead():
			isDead = true // its last parts can still be here
		}
		h.mu.Lock()
		parts := h.out
		h.out = nil
		again = h.refused || isDead && !h.hasBegun
		h.refused = false
		h.mu.Unlock()
		if again {
			return true
		}
		written := 0
		for i := range parts {
			p := &parts[i]
			switch p.kind {
			case partAccept:
				h.upgrade(rw, p, parts[i+1:])
				return false
			case partHead:
				begun = true
				web.SetHeaders(rw.Header(), p.headers)
				rw.WriteHeader(p.status)
			}
			if p.data != "" {
				if _, err := io.WriteString(rw, p.data); err != nil && !errors.Is(err, http.ErrBodyNotAllowed) {
					panic(http.ErrAbortHandler)
				}
				written += len(p.data)
			}
			if p.last {
				return false
			}
			isDead = isDead || p.cut
		}
		if begun {
			err := http.NewResponseController(rw).Flush()
			if isDead || err != nil && !errors.Is(err, http.ErrNotSupported) {
				panic(http.ErrAbortHandler)
			}
		} else if isDead {
			web.WriteError(rw, http.StatusInternalServerError)
			return false
		}
		h.wrote(written)
	}
}

// wrote says that n bytes of out are written. A send that waited goes on.
func (h *wsSession) wrote(n int) {
	h.mu.Lock()
	h.pending -= n
	tell := h.sendWaits && h.pending < highWater
	if tell {
		h.sendWaits = false
	}
	h.mu.Unlock()
	if tell {
		h.w.post(evSend, &h.session)
	}
}

// upgrade takes the connection over from net/http and serves the websocket
// until its end. parts are what the application has sent after p, its
// websocket.accept.
func (h *wsSession) upgrade(rw http.ResponseWriter, p *wsPart, parts []wsPart) {
	conn, brw, err := http.NewResponseController(rw).Hijack()
	if err != nil {
		h.w.log("The server cannot take over the connection of a websocket: " + err.Error())
		web.WriteError(rw, http.StatusInternalServerError)
		return
	}
	defer conn.Close()
	conn.SetDeadline(time.Time{}) // those of http.Server
	// A client can send its first messages before it has the answer.
	early, _ := brw.Reader.Peek(brw.Reader.Buffered())
	live := &liveConn{Conn: conn, start: time.Now(), hurries: make(chan struct{}), hurriedTime: h.w.app.cfg.HurriedTime, writeTime: h.w.app.cfg.WriteTime}
	h.w.app.addConn(live)
	defer h.w.app.removeConn(live)

	w := wsWriter{h: h, live: live, out: bufio.NewWriter(live), done: make(chan struct{})}
	w.out.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + h.accept + "\r\n")
	for i := 0; i+1 < len(p.headers); i += 2 {
		w.out.WriteString(p.headers[i] + ": " + p.headers[i+1] + "\r\n")
	}
	w.out.WriteString("\r\n")
	reader := &frameReader{r: bufio.NewReader(io.MultiReader(bytes.NewReader(bytes.Clone(early)), live)), max: h.w.app.cfg.WebSocketMaxSize}
	go func() {
		defer close(w.done)
		w.end = &closeError{closeInternalError, ""} // unless the read returns
		w.panicked = h.w.guard(func() { w.end = h.read(reader) })
	}()
	defer func() {
		// live.finish has waited for the reader, unless run has panicked. The panic of a
		// connection of the host's goes on here, where net/http takes it.
		if p := live.panicked.Load(); p != nil {
			if p.value != http.ErrAbortHandler {
				h.w.log(fmt.Sprintf("The deadline of a connection panicked: %v\n%s", p.value, p.stack))
			}
			panic(p.value)
		}
		select {
		case <-w.done:
			if w.panicked != nil {
				panic(w.panicked)
			}
		default:
		}
	}()
	w.run(parts)
	// The reader stops with the connection, or before.
	h.disconnect(closeAbnormal, "")
	live.finish(w.done, w.closeSent && !w.peerClosed)
}

// liveConn is a connection that knows when the client has last sent
// something, and that ends when the client takes nothing for long.
type liveConn struct {
	net.Conn
	start    time.Time
	lastRead atomic.Int64 // in ns from start
	hurried  atomic.Bool
	hurries  chan struct{} // closes when hurried is set

	hurriedTime, writeTime time.Duration // of the Config

	// panicked is what the connection, one of the host's, has panicked with in hurry.
	panicked atomic.Pointer[hostPanic]
}

type hostPanic struct {
	value any
	stack []byte
}

func (c *liveConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.lastRead.Store(int64(time.Since(c.start)))
	}
	return n, err
}

func (c *liveConn) Write(b []byte) (n int, err error) {
	for {
		limit, hurried := c.writeTime, c.hurried.Load()
		if hurried {
			limit = c.hurriedTime
		}
		c.SetWriteDeadline(time.Now().Add(limit))
		if !hurried && c.hurried.Load() {
			c.SetWriteDeadline(time.Now().Add(c.hurriedTime)) // hurry's was the one before
		}
		m, err := c.Conn.Write(b[n:min(len(b), n+writeSize)])
		n += m
		if err != nil || n == len(b) {
			return n, err
		}
	}
}

// hurry says that the server shuts down: the client has less time. The App calls it for all
// connections: a panic of one, of the host's, goes on in the goroutine of its handler.
func (c *liveConn) hurry() {
	if !c.hurried.Swap(true) {
		defer close(c.hurries)
	}
	defer func() {
		if r := recover(); r != nil {
			c.panicked.CompareAndSwap(nil, &hostPanic{r, debug.Stack()})
		}
	}()
	c.SetWriteDeadline(time.Now().Add(c.hurriedTime))
}

// finish closes the connection. When the last thing that was sent is a Close
// frame that the client has not answered, it gets the time to read it: a
// connection that is closed with bytes that nobody has read is reset, and
// the client could lose the frame.
func (c *liveConn) finish(done <-chan struct{}, linger bool) {
	if half, ok := c.Conn.(interface{ CloseWrite() error }); ok && linger && half.CloseWrite() == nil {
		c.SetReadDeadline(time.Now().Add(c.hurriedTime))
		<-done
		io.Copy(io.Discard, c.Conn)
	}
	c.Close()
	<-done
}

// wsWriter is what serve has of a websocket that is open.
type wsWriter struct {
	h    *wsSession
	live *liveConn
	out  *bufio.Writer

	done chan struct{} // closes when read has returned end
	end  error
	// panicked is what a connection of the host's has panicked with in read.
	panicked any

	closeSent  bool
	peerClosed bool
}

// run writes until the end of the connection.
func (w *wsWriter) run(parts []wsPart) {
	h := w.h
	ping := h.w.app.cfg.WebSocketPing
	timer := time.NewTimer(max(ping, 0))
	defer timer.Stop()
	if ping <= 0 {
		timer.Stop() // until a Close frame waits for its answer
	}
	pinged := time.Duration(-1) // when the last ping was sent, from live.start
	done, dead, hurries := (<-chan struct{})(w.done), h.w.base.Dead(), w.live.hurries
	isDead := false
	for {
		h.mu.Lock()
		pong := h.pong
		h.pong = nil
		h.mu.Unlock()
		if pong != nil && !w.closeSent {
			w.frame(opPong, string(pong))
		}
		written, closing := 0, false
		for i := range parts {
			p := &parts[i]
			written += len(p.data)
			switch {
			case w.closeSent || w.peerClosed: // nobody wants it any more
			case p.kind == partClose:
				if p.status == closeRestart {
					w.live.hurry() // CloseWebSockets can have come before the connection
				}
				w.close(p.status, p.data)
				closing = true
			default:
				w.frame(p.op, p.data)
			}
		}
		if done == nil { // read has returned
			var fail *closeError
			var peer peerClose
			switch {
			case w.closeSent:
			case errors.As(w.end, &peer):
				w.close(peer.code, "")
			case errors.As(w.end, &fail):
				w.close(fail.code, fail.reason)
			}
			w.out.Flush()
			return
		}
		if isDead && !w.closeSent {
			w.close(closeInternalError, "")
		}
		if w.out.Flush() != nil || isDead {
			return
		}
		h.wrote(written)
		if closing {
			limit := closeTime
			if w.live.hurried.Load() {
				limit = w.live.hurriedTime
			}
			timer.Reset(limit)
		}

		select {
		case <-h.notify:
		case <-done:
			done = nil
			var peer peerClose
			w.peerClosed = errors.As(w.end, &peer)
		case <-hurries:
			hurries = nil
			if w.live.panicked.Load() != nil {
				return // with live.finish, which closes the connection
			}
			if w.closeSent {
				timer.Reset(w.live.hurriedTime)
			}
		case <-dead:
			isDead = true // its last parts can still be here
		case <-timer.C:
			if w.closeSent {
				return
			}
			now, last := time.Since(w.live.start), time.Duration(w.live.lastRead.Load())
			switch {
			case h.readerWaits():
				pinged = -1 // the answer can wait behind messages
				timer.Reset(ping)
			case now-last < ping:
				timer.Reset(ping - (now - last))
			case last >= pinged:
				pinged = now
				w.frame(opPing, "")
				timer.Reset(ping)
			default:
				h.disconnect(closeAbnormal, "the client did not answer a ping")
				w.close(closeInternalError, "keepalive ping timeout")
				w.out.Flush()
				return
			}
		}
		h.mu.Lock()
		parts = h.out
		h.out = nil
		h.mu.Unlock()
	}
}

func (w *wsWriter) frame(op byte, data string) {
	var b [10]byte
	w.out.Write(appendFrameHeader(b[:0], op, len(data)))
	w.out.WriteString(data)
}

func (w *wsWriter) close(code int, reason string) {
	w.frame(opClose, string(closePayload(code, reason)))
	w.closeSent = true
}

// peerClose is the end of the reading with a Close frame of the client.
type peerClose struct{ code int }

func (peerClose) Error() string { return "the client has closed the websocket" }

// read gives the messages of the client to the application, until the end of
// the connection, which it returns.
func (h *wsSession) read(r *frameReader) error {
	for {
		op, data, err := r.next()
		if err == nil && op == opClose {
			var code int
			var reason string
			if code, reason, err = parseClose(data); err == nil {
				h.disconnect(code, reason)
				return peerClose{code}
			}
		}
		if err != nil {
			reason := ""
			var fail *closeError
			if errors.As(err, &fail) {
				reason = fail.reason
			}
			// No Close frame of the client came (RFC 6455, 7.1.5).
			h.disconnect(closeAbnormal, reason)
			return err
		}
		tell, answer := h.came(op, data)
		if answer {
			h.tell()
		}
		if tell {
			h.w.post(evReceive, &h.session)
		}
		h.waitForRoom()
	}
}

// came takes a frame of the client's. It reports whether the application waits for it,
// and whether it needs an answer.
func (h *wsSession) came(op byte, data []byte) (tell, answer bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch op {
	case opPing:
		// Only the last one needs an answer (5.5.3).
		h.pong, answer = data, true
	case opText, opBinary:
		if h.over {
			break // the application has closed it
		}
		h.in = append(h.in, wsMessage{op, data})
		h.inBytes += len(data)
		tell = h.receiveWaits
		h.receiveWaits = false
	}
	return tell, answer
}

// waitForRoom waits until the application has taken enough messages.
func (h *wsSession) waitForRoom() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for h.full() {
		h.room.Wait()
	}
}

// full reports whether the reading waits for the application. The caller
// holds h.mu.
func (h *wsSession) full() bool {
	return !h.over && (h.inBytes >= highWater || len(h.in) >= maxMessages)
}

func (h *wsSession) readerWaits() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.full()
}

// disconnect says that the application gets nothing more from the client but
// what is here and then websocket.disconnect. The first call counts.
func (h *wsSession) disconnect(code int, reason string) {
	h.mu.Lock()
	if h.over {
		h.mu.Unlock()
		return
	}
	h.over, h.code, h.reason = true, code, reason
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

func (h *wsSession) tell() {
	select {
	case h.notify <- struct{}{}:
	default:
	}
}

/* ----- the thread of the loop */

// scope returns the scope of a websocket.
func (h *wsSession) scope(ts *vm.ThreadState) vm.Value {
	n := &h.w.names
	scheme := n.ws
	if h.r.TLS != nil {
		scheme = n.wss
	}
	d := h.commonScope(ts, n.websocket, n.wsASGI, scheme)
	if d.IsNULL() {
		return vm.NULL
	}
	var protocols []vm.Value
	for _, p := range tokens(h.r.Header["Sec-Websocket-Protocol"]) {
		v := vm.PyUnicode_DecodeLatin1(ts, p, vm.Cstr("strict"))
		if v.IsNULL() {
			return vm.NULL
		}
		protocols = append(protocols, v)
	}
	ext := vm.PyDict_New()
	if !setItems(ts, ext, n.wsResponseExt, vm.PyDict_New()) ||
		!setItems(ts, d, n.subprotocols, vm.PyList_Pack(protocols...), n.extensions, ext) {
		return vm.NULL
	}
	return d
}

// receiveStep is a step of receive(): websocket.connect, then the messages,
// then websocket.disconnect, again and again.
func (h *wsSession) receiveStep(ts *vm.ThreadState) (vm.Value, step) {
	n := &h.w.names
	if !h.connectSent {
		h.connectSent = true
		return h.message(ts, n.typ, n.wsConnect)
	}
	h.mu.Lock()
	if len(h.in) > 0 {
		m := h.in[0]
		h.in[0] = wsMessage{}
		h.in = h.in[1:]
		h.inBytes -= len(m.data)
		h.room.Signal()
		h.mu.Unlock()
		// Nobody else has the memory of the message.
		data := unsafe.String(unsafe.SliceData(m.data), len(m.data))
		if m.op == opBinary {
			return h.message(ts, n.typ, n.wsReceive, n.bytes, vm.PyBytes_FromStringAndSize(data))
		}
		text := vm.PyUnicode_DecodeUTF8(ts, data, vm.Cstr("strict"))
		if text.IsNULL() {
			return vm.NULL, stepError
		}
		return h.message(ts, n.typ, n.wsReceive, n.text, text)
	}
	if h.over {
		code, reason := h.code, h.reason
		h.mu.Unlock()
		return h.message(ts, n.typ, n.wsDisconnect, n.code, vm.PyLong_FromLong(int64(code)), n.reason, vm.PyUnicode_FromString(reason))
	}
	h.receiveWaits = true
	h.mu.Unlock()
	return vm.NULL, stepWait
}

// sendStep is a step of send(message).
func (h *wsSession) sendStep(ts *vm.ThreadState, message vm.Value) step {
	n := &h.w.names
	h.mu.Lock()
	lost := h.over && !h.appClosed
	if !h.over && h.pending >= highWater {
		h.sendWaits = true
		h.mu.Unlock()
		return stepWait
	}
	h.mu.Unlock()
	typ, ok := messageType(ts, n, message)
	if !ok {
		return stepError
	}
	if lost {
		if typ == "websocket.close" {
			return stepDone // it is
		}
		h.raisedGone = true
		h.w.raiseGone(ts)
		return stepError
	}
	switch h.state {
	case wsConnecting:
		switch typ {
		case "websocket.accept":
			return h.sendAccept(ts, message)
		case "websocket.close":
			h.state, h.appClosed = wsClosed, true
			h.hand(wsPart{kind: partHead, status: http.StatusForbidden, headers: []string{"Content-Length", "0"}, last: true})
			h.disconnect(closeAbnormal, "")
			return stepDone
		case "websocket.http.response.start":
			hd, _, ok := responseHead(ts, n, message)
			if !ok {
				return stepError
			}
			h.state = wsResponding
			h.hand(wsPart{kind: partHead, status: hd.status, headers: hd.headers})
			return stepDone
		}
		return unexpected(ts, "'websocket.accept', 'websocket.close' or 'websocket.http.response.start'", typ)
	case wsResponding:
		if typ != "websocket.http.response.body" {
			return unexpected(ts, "'websocket.http.response.body'", typ)
		}
		body, ok := messageBytes(ts, message, n.body)
		if !ok {
			return stepError
		}
		more, st := messageFlag(ts, message, n.moreBody)
		if st != stepDone {
			return st
		}
		h.hand(wsPart{kind: partBody, data: body, last: !more})
		if !more {
			h.state, h.appClosed = wsClosed, true
			h.disconnect(closeAbnormal, "")
		}
		return stepDone
	case wsOpen:
		switch typ {
		case "websocket.send":
			return h.sendMessage(ts, message)
		case "websocket.close":
			return h.sendClose(ts, message)
		}
		return unexpected(ts, "'websocket.send' or 'websocket.close'", typ)
	}
	vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,
		"Unexpected ASGI message '"+typ+"', after sending 'websocket.close' or response already completed.")
	return stepError
}

func (h *wsSession) sendAccept(ts *vm.ThreadState, message vm.Value) step {
	n := &h.w.names
	headers, ok := messageHeaders(ts, n, message)
	if !ok {
		return stepError
	}
	kept := headers[:0]
	for i := 0; i < len(headers); i += 2 {
		switch web.LowerName(headers[i]) {
		case "connection", "upgrade", "content-length", "transfer-encoding", "sec-websocket-accept", "sec-websocket-extensions":
			// The server's.
		default:
			kept = append(kept, headers[i], headers[i+1])
		}
	}
	protocol, st := messageGet(ts, message, n.subprotocol)
	if st != stepDone {
		return st
	}
	if !protocol.IsNULL() && !vm.Is(protocol, vm.Py_None) {
		text, ok := vm.PyUnicode_AsGoString(protocol)
		if !ok {
			vm.PyErr_Format(ts, vm.PyExc_TypeError, "the subprotocol must be a str, not %T", protocol)
			return stepError
		}
		if !web.ValidHeaderName(text) { // a token, too
			vm.PyErr_Format(ts, vm.PyExc_ValueError, "invalid subprotocol %R", protocol)
			return stepError
		}
		kept = append(kept, "Sec-WebSocket-Protocol", text)
	}
	h.state = wsOpen
	h.hand(wsPart{kind: partAccept, headers: kept})
	return stepDone
}

func (h *wsSession) sendMessage(ts *vm.ThreadState, message vm.Value) step {
	n := &h.w.names
	data, st := messageGet(ts, message, n.bytes)
	if st != stepDone {
		return st
	}
	if !data.IsNULL() && !vm.Is(data, vm.Py_None) {
		b, ok := bytesOf(ts, data)
		if !ok {
			return stepError
		}
		h.hand(wsPart{kind: partMessage, op: opBinary, data: b})
		return stepDone
	}
	if data, st = messageGet(ts, message, n.text); st != stepDone {
		return st
	}
	if data.IsNULL() || !vm.PyUnicode_Check(data) {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "a websocket.send message must have bytes, or text that is a str")
		return stepError
	}
	b := vm.PyUnicode_AsUTF8String(ts, data)
	if b.IsNULL() {
		return stepError
	}
	h.hand(wsPart{kind: partMessage, op: opText, data: vm.PyBytes_AS_STRING(b)})
	return stepDone
}

func (h *wsSession) sendClose(ts *vm.ThreadState, message vm.Value) step {
	n := &h.w.names
	code := closeNormal
	v, st := messageGet(ts, message, n.code)
	if st != stepDone {
		return st
	}
	if !v.IsNULL() && !vm.Is(v, vm.Py_None) {
		if code = vm.PyLong_AsInt(ts, v); code == -1 && vm.PyErr_Occurred(ts) != nil {
			return stepError
		}
		if !validCloseCode(code) {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError, "invalid close code "+strconv.Itoa(code))
			return stepError
		}
	}
	reason := ""
	if v, st = messageGet(ts, message, n.reason); st != stepDone {
		return st
	}
	if !v.IsNULL() && !vm.Is(v, vm.Py_None) {
		if !vm.PyUnicode_Check(v) {
			vm.PyErr_Format(ts, vm.PyExc_TypeError, "the reason must be a str, not %T", v)
			return stepError
		}
		b := vm.PyUnicode_AsUTF8String(ts, v)
		if b.IsNULL() {
			return stepError
		}
		reason = vm.PyBytes_AS_STRING(b)
	}
	h.appClosed = true
	h.closeWith(code, reason)
	return stepDone
}

// closeWith closes the websocket, which is open, from the server's side.
func (h *wsSession) closeWith(code int, reason string) {
	h.state = wsClosed
	h.mu.Lock()
	if h.over {
		// The client was first, or broke the protocol: the writer has the
		// Close frame for that.
		h.mu.Unlock()
		return
	}
	h.in, h.inBytes = nil, 0
	h.mu.Unlock()
	h.hand(wsPart{kind: partClose, status: code, data: reason})
	h.disconnect(code, reason)
}

// hand gives p to serve.
func (h *wsSession) hand(p wsPart) {
	h.mu.Lock()
	if !h.left {
		h.out = append(h.out, p)
		h.pending += len(p.data)
	}
	h.mu.Unlock()
	h.tell()
}

// ended ends the websocket after the application's return, or its exception.
func (h *wsSession) ended(ts *vm.ThreadState, result, exc vm.Value) {
	h.mu.Lock()
	lost := h.over && !h.appClosed
	h.mu.Unlock()
	switch {
	case !exc.IsNULL():
		h.logFailure(ts, exc)
	case !vm.Is(result, vm.Py_None):
		h.w.log("ASGI callable should return None, but returned '" + web.Str(ts, result) + "'.")
	case lost:
	case h.state == wsConnecting:
		h.w.log("ASGI callable returned without sending handshake.")
	case h.state == wsResponding:
		h.w.log("ASGI callable returned without completing response.")
	}
	switch h.state {
	case wsConnecting:
		h.fail(http.StatusInternalServerError)
	case wsResponding:
		h.hand(wsPart{kind: partBody, cut: true})
	case wsOpen:
		code := closeNormal
		if !exc.IsNULL() {
			code = closeInternalError
		}
		h.closeWith(code, "")
	}
	h.state = wsClosed
}

// fail answers the handshake with a status of the server's own.
func (h *wsSession) fail(status int) {
	h.state = wsClosed
	h.hand(wsPart{kind: partHead, status: status, data: http.StatusText(status), last: true,
		headers: []string{"Content-Type", "text/plain; charset=utf-8", "Connection", "close"}})
	h.disconnect(closeAbnormal, "")
}

func (h *wsSession) failed() { h.fail(http.StatusInternalServerError) }

func (h *wsSession) began() {
	h.mu.Lock()
	h.hasBegun = true
	h.mu.Unlock()
}

func (h *wsSession) refuse() {
	h.mu.Lock()
	h.refused = true
	h.mu.Unlock()
	h.tell()
}

// goingAway closes the websocket: unlike a request, it has no end of its own
// for which the server could wait.
func (h *wsSession) goingAway() {
	switch h.state {
	case wsConnecting:
		h.disconnect(closeRestart, "")
		h.fail(http.StatusServiceUnavailable)
	case wsOpen:
		h.closeWith(closeRestart, "")
	}
}
