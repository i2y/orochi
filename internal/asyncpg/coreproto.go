// Translates asyncpg/protocol/coreproto.pyx: the parsing of the messages of the
// server with the states of the protocol, and the messages of the client. The
// authentication and BaseProtocol are in Python, in
// asyncpg/protocol/protocol.py.
//
// orochi: the methods that are cdef in the original are methods of the class
// here, as the Python code calls them.

package asyncpg

import (
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

// The states of the connection (ConnectionStatus).
const (
	connectionOK      = 1
	connectionBad     = 2
	connectionStarted = 3 // Waiting for connection to be made.
)

// The states of the protocol (ProtocolState).
const (
	protocolIdle = 0

	protocolFailed       = 1
	protocolErrorConsume = 2
	protocolCancelled    = 3
	protocolTerminating  = 4

	protocolAuth            = 10
	protocolPrepare         = 11
	protocolBindExecute     = 12
	protocolBindExecuteMany = 13
	protocolCloseStmtPortal = 14
	protocolSimpleQuery     = 15
	protocolExecute         = 16
	protocolBind            = 17
	protocolCopyOut         = 18
	protocolCopyOutData     = 19
	protocolCopyOutDone     = 20
	protocolCopyIn          = 21
	protocolCopyInData      = 22
)

const (
	resultOK     = 1
	resultFailed = 2
)

// The states of the transaction (TransactionStatus).
const (
	xactIdle    = 0 // connection idle
	xactIntrans = 2 // idle, within transaction block
	xactInerror = 3 // idle, within failed transaction
	xactUnknown = 4 // cannot determine status
)

const (
	executeManyBufNum  = 4
	executeManyBufSize = 32768
)

const (
	syncMessage  = "S\x00\x00\x00\x04"
	flushMessage = "H\x00\x00\x00\x04"
)

// coreProtocol is CoreProtocol.
type coreProtocol struct {
	vm.Object
	buffer      *readBuffer
	discardData bool

	// executemany support data
	executeIter       Value
	executePortalName Value
	executeStmtName   Value

	conStatus     int32
	state         int32
	xactStatus    int32
	encoding      string
	transport     Value
	statement     *statementState // nil for None
	backendPID    int32
	backendSecret int32

	// Result
	resultType             int32
	result                 Value
	resultParamDesc        Value
	resultRowDesc          Value
	resultStatusMsg        Value
	resultExecuteCompleted bool
}

func (p *coreProtocol) value() Value { return vm.ValueOf(p) }

func (p *coreProtocol) resetResult() {
	p.resultType, p.result = resultOK, vm.Py_None
	p.resultParamDesc, p.resultRowDesc, p.resultStatusMsg = vm.Py_None, vm.Py_None, vm.Py_None
	p.resultExecuteCompleted, p.discardData = false, false
	p.executeIter, p.executePortalName, p.executeStmtName = vm.Py_None, vm.Py_None, vm.Py_None
}

func internalError(ts *TS, format string, args ...any) bool {
	raiseError(ts, strInternalClientError, format, args...)
	return false
}

/* ----- the messages of the server */

// readServerMessages is _read_server_messages.
func (p *coreProtocol) readServerMessages(ts *TS) bool {
	for {
		there, ok := p.buffer.takeMessage(ts)
		if !ok {
			return false
		}
		if !there {
			return true
		}
		if vm.X_Py_CheckVisit(ts) {
			return false
		}
		typ := p.buffer.typ
		ok = p.process(ts, typ)
		if !ok {
			if exc, caught := catch(ts, vm.PyExc_Exception); caught {
				p.resultType, p.result = resultFailed, exc
				// The next failure takes its place, so nobody may see it.
				vm.X_PyErr_Dropped(ts, exc)
				ok = true
				if p.buffer.short {
					// The message ends too early, so nothing that the server
					// sends can be relied on: asyncio closes a connection whose
					// data_received raises. The original reads on in the next
					// message, and then raises here, too, or waits for ever.
					p.state = protocolErrorConsume
					vm.PyErr_SetRaisedException(ts, exc)
					ok = false
				} else if typ == 'Z' {
					if ok = p.pushResult(ts); !ok {
						raiseWithin(ts, exc, vm.NULL)
					}
				} else {
					p.state = protocolErrorConsume
				}
			}
		}
		p.buffer.finish()
		if !ok {
			return false
		}
	}
}

// process handles one message.
func (p *coreProtocol) process(ts *TS, typ byte) bool {
	switch typ {
	case 'S': // ParameterStatus
		return p.parseParameterStatus(ts)
	case 'A': // NotificationResponse
		return p.parseNotification(ts)
	case 'N': // NoticeResponse
		parsed := p.parseFields(ts)
		return !parsed.IsNULL() && callOK(ts, p.value(), strOnNotice, parsed)
	}
	b := p.buffer
	switch p.state {
	case protocolAuth:
		return p.processAuth(ts, typ)

	case protocolPrepare:
		switch typ {
		case 't': // Parameters description
			p.resultParamDesc = vm.PyBytes_FromStringAndSize(string(b.consumeMessage()))
		case '1': // ParseComplete
			b.finish()
		case 'T': // Row description
			p.resultRowDesc = vm.PyBytes_FromStringAndSize(string(b.consumeMessage()))
			return p.pushResult(ts)
		case 'E': // ErrorResponse
			// We don't send a sync during the parse/describe sequence but send
			// a FLUSH instead. If an error happens we need to send a SYNC
			// explicitly in order to mark the end of the transaction.
			if !p.parseError(ts) || !p.writeString(ts, syncMessage) {
				return false
			}
			p.state = protocolErrorConsume
		case 'n': // NoData
			b.finish()
			return p.pushResult(ts)
		}

	case protocolBindExecute, protocolExecute, protocolBindExecuteMany:
		switch typ {
		case 'D': // DataRow
			return p.parseData(ts)
		case 's', '1', '2', 'I': // PortalSuspended, ParseComplete, BindComplete, EmptyQueryResponse
			b.finish()
		case 'C': // CommandComplete
			if p.state != protocolBindExecuteMany {
				p.resultExecuteCompleted = true
			}
			return p.parseCommandComplete(ts)
		case 'E', 'Z':
			return p.parseEnd(ts, typ)
		}

	case protocolBind:
		switch typ {
		case '1', '2': // ParseComplete, BindComplete
			b.finish()
		case 'E', 'Z':
			return p.parseEnd(ts, typ)
		}

	case protocolCloseStmtPortal:
		switch typ {
		case '3': // CloseComplete
			b.finish()
		case 'E', 'Z':
			return p.parseEnd(ts, typ)
		}

	case protocolSimpleQuery:
		switch typ {
		case 'E', 'Z':
			return p.parseEnd(ts, typ)
		case 'C': // CommandComplete
			return p.parseCommandComplete(ts)
		default:
			// We don't really care about COPY IN etc
			b.finish()
		}

	case protocolCopyOut, protocolCopyIn:
		switch typ {
		case 'H', 'G': // CopyOutResponse, CopyInResponse
			if (typ == 'H') != (p.state == protocolCopyOut) {
				break
			}
			if !p.setState(ts, p.state+1) {
				return false
			}
			b.finish()
		case 'E', 'Z':
			return p.parseEnd(ts, typ)
		}

	case protocolCopyOutData, protocolCopyOutDone:
		switch typ {
		case 'd': // CopyData
			return p.parseCopyData(ts)
		case 'c': // CopyDone
			b.finish()
			return p.setState(ts, protocolCopyOutDone)
		case 'C': // CommandComplete
			return p.parseCommandComplete(ts)
		case 'E', 'Z':
			return p.parseEnd(ts, typ)
		}

	case protocolCopyInData:
		switch typ {
		case 'C': // CommandComplete
			return p.parseCommandComplete(ts)
		case 'E', 'Z':
			return p.parseEnd(ts, typ)
		}

	case protocolCancelled:
		// discard all messages until the sync message
		switch typ {
		case 'E', 'Z':
			return p.parseEnd(ts, typ)
		}
		b.finish()

	case protocolErrorConsume:
		// Error in protocol (on asyncpg side); discard all messages until sync
		// message
		if typ != 'Z' {
			b.finish()
			break
		}
		// Sync point, self to push the result
		if p.resultType != resultFailed {
			exc := newError(ts, strInternalClientError, str("unknown error in protocol implementation"))
			if exc.IsNULL() {
				return false
			}
			p.resultType, p.result = resultFailed, exc
		}
		return p.parseEnd(ts, typ)

	case protocolTerminating:
		// The connection is being terminated. Discard all messages until
		// connection termination.
		b.finish()

	default:
		c := vm.PyUnicode_FromOrdinal(ts, rune(typ))
		if c.IsNULL() {
			return false
		}
		return internalError(ts, "cannot process message %R: protocol is in an unexpected state %d.", c, int(p.state))
	}
	return true
}

// parseEnd handles ErrorResponse and ReadyForQuery.
func (p *coreProtocol) parseEnd(ts *TS, typ byte) bool {
	if typ == 'E' {
		return p.parseError(ts)
	}
	return p.parseReadyForQuery(ts) && p.pushResult(ts)
}

func (p *coreProtocol) processAuth(ts *TS, typ byte) bool {
	switch typ {
	case 'R': // Authentication...
		return callOK(ts, p.value(), strProcessAuthentication)
	case 'K': // BackendKeyData
		var ok bool
		if p.backendPID, ok = p.buffer.int32(ts); ok {
			p.backendSecret, ok = p.buffer.int32(ts)
		}
		return ok
	case 'E': // ErrorResponse
		p.conStatus = connectionBad
		return p.parseError(ts) && p.pushResult(ts)
	case 'Z': // ReadyForQuery
		if !p.parseReadyForQuery(ts) {
			return false
		}
		p.conStatus = connectionOK
		return p.pushResult(ts)
	}
	return true
}

func (p *coreProtocol) parseCommandComplete(ts *TS) bool {
	b := p.buffer.consumeMessage()
	if len(b) == 0 {
		p.buffer.short = true
		bufferError(ts, "read_null_str: buffer overread")
		return false
	}
	p.resultStatusMsg = vm.PyBytes_FromStringAndSize(string(b[:len(b)-1]))
	return true
}

// parseCopyData is _parse_copy_data_msgs.
func (p *coreProtocol) parseCopyData(ts *TS) bool {
	data := p.buffer.consumeMessages(ts, 'd')
	if data.IsNULL() {
		return false
	}
	p.result = data
	// By this point we have consumed all CopyData messages in the inbound
	// buffer. If there are no messages left in the buffer, we need to push the
	// accumulated data out to the caller in anticipation of the new CopyData
	// batch. If there _are_ non-CopyData messages left, we must not push the
	// result here and let the next message do the job.
	there, ok := p.buffer.takeMessage(ts)
	if !ok {
		return false
	}
	if there {
		p.buffer.putMessage()
		return true
	}
	if !callOK(ts, p.value(), strOnResult) {
		return false
	}
	p.result = vm.Py_None
	return true
}

// parseData is _parse_data_msgs: all the rows that are there.
func (p *coreProtocol) parseData(ts *TS) bool {
	b := p.buffer
	if !p.discardData && !vm.PyList_CheckExact(p.result) {
		typeError(ts, "Expected list, got %s", typeName(p.result))
		return false
	}
	rows := p.result
	for {
		there, ok := b.takeMessageType(ts, 'D')
		if !ok {
			return false
		}
		if !there {
			return true
		}
		data := b.consumeMessage()
		if vm.X_Py_CheckVisit(ts) {
			return false
		}
		if p.discardData {
			continue
		}
		if p.statement == nil {
			return internalError(ts, "_decode_row: statement is None")
		}
		row := p.statement.decodeRow(ts, data)
		if row.IsNULL() || vm.PyList_Append(ts, rows, row) < 0 {
			b.short = len(data) < 2 // not even the number of columns
			return false
		}
	}
}

// text reads a string of the message.
func (p *coreProtocol) text(ts *TS) Value {
	s, ok := p.buffer.zstring(ts)
	if !ok {
		return vm.NULL
	}
	return p.decodeText(ts, s)
}

func (p *coreProtocol) decodeText(ts *TS, s string) Value {
	if p.encoding == utf8Name {
		return vm.PyUnicode_DecodeUTF8(ts, s, vm.CString{})
	}
	return call(ts, vm.PyBytes_FromStringAndSize(s), strDecode, str(p.encoding))
}

func (p *coreProtocol) parseParameterStatus(ts *TS) bool {
	name := p.text(ts)
	if name.IsNULL() {
		return false
	}
	val := p.text(ts)
	return !val.IsNULL() && callOK(ts, p.value(), strSetServerParameter, name, val)
}

func (p *coreProtocol) parseNotification(ts *TS) bool {
	pid, ok := p.buffer.int32(ts)
	if !ok {
		return false
	}
	channel := p.text(ts)
	if channel.IsNULL() {
		return false
	}
	payload := p.text(ts)
	return !payload.IsNULL() && callOK(ts, p.value(), strOnNotification, vm.MakeInt(int64(pid)), channel, payload)
}

func (p *coreProtocol) parseReadyForQuery(ts *TS) bool {
	status, ok := p.buffer.byte(ts)
	if !ok {
		return false
	}
	switch status {
	case 'I':
		p.xactStatus = xactIdle
	case 'T':
		p.xactStatus = xactIntrans
	case 'E':
		p.xactStatus = xactInerror
	default:
		p.xactStatus = xactUnknown
	}
	return true
}

// parseFields is _parse_msg_error_response: a dict of the fields.
func (p *coreProtocol) parseFields(ts *TS) Value {
	parsed := vm.PyDict_New()
	for {
		code, ok := p.buffer.byte(ts)
		if !ok {
			return vm.NULL
		}
		if code == 0 {
			return parsed
		}
		s, ok := p.buffer.zstring(ts)
		if !ok {
			return vm.NULL
		}
		message := vm.PyUnicode_DecodeUTF8(ts, s, vm.CString{})
		if message.IsNULL() {
			return vm.NULL
		}
		if code >= 0x80 {
			// chr() of a negative char.
			valueError(ts, "chr() arg not in range(0x110000)")
			return vm.NULL
		}
		if vm.PyDict_SetItem(ts, parsed, str(string(rune(code))), message) < 0 {
			return vm.NULL
		}
	}
}

func (p *coreProtocol) parseError(ts *TS) bool {
	parsed := p.parseFields(ts)
	if parsed.IsNULL() {
		return false
	}
	p.resultType, p.result = resultFailed, parsed
	return true
}

// pushResult is _push_result.
func (p *coreProtocol) pushResult(ts *TS) bool {
	ok := callOK(ts, p.value(), strOnResult)
	// The finally clause.
	exc := vm.PyErr_GetRaisedException(ts)
	if !p.setState(ts, protocolIdle) {
		if !ok {
			raiseWithin(ts, exc, vm.NULL)
		}
		return false
	}
	p.resetResult()
	if !ok {
		vm.PyErr_SetRaisedException(ts, exc)
	}
	return ok
}

func (p *coreProtocol) setState(ts *TS, state int32) bool {
	switch state {
	case protocolIdle:
		if p.state == protocolFailed {
			return internalError(ts, `cannot switch to "idle" state; protocol is in the "failed" state`)
		}
	case protocolFailed, protocolCancelled, protocolTerminating:
	default:
		switch {
		case p.state == protocolIdle,
			p.state == protocolCopyOut && state == protocolCopyOutData,
			p.state == protocolCopyOutData && state == protocolCopyOutDone,
			p.state == protocolCopyIn && state == protocolCopyInData:
		case p.state == protocolFailed:
			return internalError(ts, `cannot switch to state %d; protocol is in the "failed" state`, int(state))
		default:
			return internalError(ts, "cannot switch to state %d; another operation (%d) is in progress", int(state), int(p.state))
		}
	}
	p.state = state
	return true
}

func (p *coreProtocol) ensureConnected(ts *TS) bool {
	return p.conStatus == connectionOK || internalError(ts, "not connected")
}

/* ----- the messages of the client */

// write is _write: transport.write(memoryview(buf)).
func (p *coreProtocol) write(ts *TS, buf *writeBuffer) bool {
	view := vm.PyMemoryView_FromObject(ts, vm.ValueOf(buf))
	return !view.IsNULL() && callOK(ts, p.transport, strWrite, view)
}

func (p *coreProtocol) writeString(ts *TS, data string) bool {
	view := vm.PyMemoryView_FromObject(ts, vm.PyBytes_FromStringAndSize(data))
	return !view.IsNULL() && callOK(ts, p.transport, strWrite, view)
}

// str writes s, a str, as write_str does.
func (p *coreProtocol) str(ts *TS, buf *writeBuffer, s Value) bool {
	if !vm.PyUnicode_Check(s) {
		if vm.Is(s, vm.Py_None) {
			vm.PyErr_SetString(ts, vm.PyExc_AttributeError, "'NoneType' object has no attribute 'encode'")
		} else {
			typeError(ts, "Expected str, got %s", typeName(s))
		}
		return false
	}
	return buf.str(ts, s, p.encoding)
}

// message writes a message with strings in it.
func (p *coreProtocol) message(ts *TS, buf *writeBuffer, typ byte, prefix string, strs ...Value) bool {
	start := buf.startMessage(typ)
	buf.buf = append(buf.buf, prefix...)
	for _, s := range strs {
		if !p.str(ts, buf, s) {
			return false
		}
	}
	return buf.endMessage(ts, start)
}

func (p *coreProtocol) parseMessage(ts *TS, buf *writeBuffer, name, query Value) bool {
	start := buf.startMessage('P')
	if !p.str(ts, buf, name) || !p.str(ts, buf, query) {
		return false
	}
	buf.int16(0)
	return buf.endMessage(ts, start)
}

func (p *coreProtocol) bindMessage(ts *TS, buf *writeBuffer, portal, name Value, data []byte) bool {
	start := buf.startMessage('B')
	return p.str(ts, buf, portal) && p.str(ts, buf, name) && buf.writeBytes(ts, data) && buf.endMessage(ts, start)
}

func (p *coreProtocol) executeMessage(ts *TS, buf *writeBuffer, portal Value, limit int32) bool {
	start := buf.startMessage('E')
	if !p.str(ts, buf, portal) { // name of the portal
		return false
	}
	buf.int32(limit) // number of rows to return; 0 - all
	return buf.endMessage(ts, start)
}

// begin checks the connection and begins an operation.
func (p *coreProtocol) begin(ts *TS, state int32) bool {
	return p.ensureConnected(ts) && p.setState(ts, state)
}

// sync ends the messages in buf and sends them.
func (p *coreProtocol) sync(ts *TS, buf *writeBuffer) bool {
	buf.buf = append(buf.buf, syncMessage...)
	return p.write(ts, buf)
}

func asBindData(ts *TS, v Value) *writeBuffer {
	if !vm.Py_IS_TYPE(v, stateOf(ts).writeBufferClass) {
		typeError(ts, "Cannot convert %s to asyncpg.pgproto.pgproto.WriteBuffer", typeName(v))
		return nil
	}
	return vm.ObjectOf[writeBuffer](v)
}

func (p *coreProtocol) bindExecute(ts *TS, portal, name Value, data *writeBuffer, limit int32) bool {
	if !p.begin(ts, protocolBindExecute) {
		return false
	}
	p.result = vm.PyList_FromSlice(nil)
	buf := newWriteBuffer(ts)
	return p.bindMessage(ts, buf, portal, name, data.buf) && p.executeMessage(ts, buf, portal, limit) && p.sync(ts, buf)
}

// bindExecuteManyMore is _bind_execute_many_more: whether there is more to send.
func (p *coreProtocol) bindExecuteManyMore(ts *TS, first bool) (more, ok bool) {
	// as we keep sending, the server may return an error early
	if p.resultType == resultFailed {
		return false, p.writeString(ts, syncMessage)
	}
	// collect up to four 32KB buffers to send
	// https://github.com/MagicStack/asyncpg/pull/289#issuecomment-391215051
	var buffers []Value
	add := func(buf *writeBuffer) bool {
		view := vm.PyMemoryView_FromObject(ts, vm.ValueOf(buf))
		buffers = append(buffers, view)
		return !view.IsNULL()
	}
	send := func() bool {
		return callOK(ts, p.transport, strWritelines, vm.PyList_FromSlice(buffers))
	}
	for len(buffers) < executeManyBufNum {
		packet := newWriteBuffer(ts)
		// fill one 32KB buffer
		for len(packet.buf) < executeManyBufSize {
			if vm.X_Py_CheckVisit(ts) {
				return false, false
			}
			if !vm.PyIter_Check(p.executeIter) {
				typeError(ts, "%R object is not an iterator", str(typeName(p.executeIter)))
				return false, false
			}
			// grab one item from the input
			v := vm.PyIter_Next(ts, p.executeIter)
			if v.IsNULL() && vm.PyErr_Occurred(ts) == nil {
				// reached the end of the input
				if first {
					// if we never send anything, simply set the result
					return false, p.pushResult(ts)
				}
				// otherwise, append SYNC and send the buffers
				packet.buf = append(packet.buf, syncMessage...)
				return false, add(packet) && send()
			}
			if v.IsNULL() {
				// error in input, give up the buffers and cleanup
				exc, caught := catch(ts, vm.PyExc_Exception)
				if caught && !callOK(ts, p.value(), strBindExecuteManyFail, exc, vm.PyBool_FromLong(first)) {
					raiseWithin(ts, exc, vm.NULL)
					return false, false
				}
				return false, caught
			}
			data := asBindData(ts, v)
			if data == nil {
				return false, false
			}
			// all good, write to the buffer
			first = false
			if !p.bindMessage(ts, packet, p.executePortalName, p.executeStmtName, data.buf) || !p.executeMessage(ts, packet, p.executePortalName, 0) {
				return false, false
			}
		}
		// collected one buffer
		if !add(packet) {
			return false, false
		}
	}
	// write to the wire, and signal the caller for more to send
	return true, send()
}

// done is the result of a method that returns None.
func done(ok bool) Value {
	if !ok {
		return vm.NULL
	}
	return vm.Py_None
}

func moreOrDone(more, ok bool) Value {
	if !ok {
		return vm.NULL
	}
	return vm.PyBool_FromLong(more)
}

func coreMethod(name string, params []string, f func(ts *TS, p *coreProtocol, a []Value) Value) vm.PyMethodDef {
	return withArgs(name, params, len(params), func(ts *TS, self Value, a []Value) Value {
		return f(ts, vm.ObjectOf[coreProtocol](self), a)
	})
}

func coreProtocolSlots(t *vm.TypeObject) {
	t.TpNew = func(ts *TS, t *vm.TypeObject, _ *vm.TupleObject, _ *vm.DictObject) Value {
		v := vm.PyType_GenericAlloc(ts, t, 0)
		if v.IsNULL() {
			return vm.NULL
		}
		p := vm.ObjectOf[coreProtocol](v)
		p.buffer = &readBuffer{Object: vm.Object{ObType: stateOf(ts).readBufferClass}}
		p.encoding, p.transport = utf8Name, vm.Py_None
		p.conStatus = connectionBad
		p.resetResult()
		return v
	}
	t.TpMethods = []vm.PyMethodDef{
		oneArg("data_received", func(ts *TS, self, data Value) Value {
			p := vm.ObjectOf[coreProtocol](self)
			return done(p.buffer.feed(ts, data) && p.readServerMessages(ts))
		}),
		noargs("is_in_transaction", func(_ *TS, self Value) Value {
			s := vm.ObjectOf[coreProtocol](self).xactStatus
			return vm.PyBool_FromLong(s == xactIntrans || s == xactInerror)
		}),
		noargs("_push_result", func(ts *TS, self Value) Value { return done(vm.ObjectOf[coreProtocol](self).pushResult(ts)) }),
		oneArg("_set_state", func(ts *TS, self, arg Value) Value {
			state, ok := asInt32(ts, arg)
			return done(ok && vm.ObjectOf[coreProtocol](self).setState(ts, state))
		}),
		// Sends bytes, a WriteBuffer or None.
		oneArg("_write", func(ts *TS, self, data Value) Value {
			view := vm.PyMemoryView_FromObject(ts, data)
			return done(!view.IsNULL() && callOK(ts, vm.ObjectOf[coreProtocol](self).transport, strWrite, view))
		}),
		// The messages.
		coreMethod("_send_parse_message", []string{"stmt_name", "query"}, func(ts *TS, p *coreProtocol, a []Value) Value {
			if !p.ensureConnected(ts) {
				return vm.NULL
			}
			buf := newWriteBuffer(ts)
			return done(p.parseMessage(ts, buf, a[0], a[1]) && p.write(ts, buf))
		}),
		coreMethod("_prepare_and_describe", []string{"stmt_name", "query"}, func(ts *TS, p *coreProtocol, a []Value) Value {
			if !strOrNone(ts, a[0]) || !strOrNone(ts, a[1]) || !p.begin(ts, protocolPrepare) {
				return vm.NULL
			}
			buf := newWriteBuffer(ts)
			if !p.parseMessage(ts, buf, a[0], a[1]) || !p.message(ts, buf, 'D', "S", a[0]) {
				return vm.NULL
			}
			buf.buf = append(buf.buf, flushMessage...)
			return done(p.write(ts, buf))
		}),
		coreMethod("_bind_execute", []string{"portal_name", "stmt_name", "bind_data", "limit"}, func(ts *TS, p *coreProtocol, a []Value) Value {
			data := asBindData(ts, a[2])
			if data == nil {
				return vm.NULL
			}
			limit, ok := asInt32(ts, a[3])
			return done(ok && p.bindExecute(ts, a[0], a[1], data, limit))
		}),
		coreMethod("_bind_execute_many", []string{"portal_name", "stmt_name", "bind_data", "return_rows"}, func(ts *TS, p *coreProtocol, a []Value) Value {
			rows := vm.PyObject_IsTrue(ts, a[3])
			if rows < 0 || !p.begin(ts, protocolBindExecuteMany) {
				return vm.NULL
			}
			p.result = vm.Py_None
			if rows > 0 {
				p.result = vm.PyList_FromSlice(nil)
			}
			p.discardData = rows == 0
			p.executeIter, p.executePortalName, p.executeStmtName = a[2], a[0], a[1]
			return moreOrDone(p.bindExecuteManyMore(ts, true))
		}),
		noargs("_bind_execute_many_more", func(ts *TS, self Value) Value {
			return moreOrDone(vm.ObjectOf[coreProtocol](self).bindExecuteManyMore(ts, false))
		}),
		noargs("_send_rollback", func(ts *TS, self Value) Value {
			p := vm.ObjectOf[coreProtocol](self)
			buf, empty := newWriteBuffer(ts), str("")
			// No parameter format codes, no parameter values and no
			// result-column format codes.
			return done(p.parseMessage(ts, buf, empty, str("ROLLBACK")) && p.bindMessage(ts, buf, empty, empty, make([]byte, 6)) &&
				p.executeMessage(ts, buf, empty, 0) && p.sync(ts, buf))
		}),
		coreMethod("_execute", []string{"portal_name", "limit"}, func(ts *TS, p *coreProtocol, a []Value) Value {
			limit, ok := asInt32(ts, a[1])
			if !ok || !p.begin(ts, protocolExecute) {
				return vm.NULL
			}
			p.result = vm.PyList_FromSlice(nil)
			buf := newWriteBuffer(ts)
			return done(p.executeMessage(ts, buf, a[0], limit) && p.sync(ts, buf))
		}),
		coreMethod("_bind", []string{"portal_name", "stmt_name", "bind_data"}, func(ts *TS, p *coreProtocol, a []Value) Value {
			data := asBindData(ts, a[2])
			if data == nil || !p.begin(ts, protocolBind) {
				return vm.NULL
			}
			buf := newWriteBuffer(ts)
			return done(p.bindMessage(ts, buf, a[0], a[1], data.buf) && p.sync(ts, buf))
		}),
		coreMethod("_close", []string{"name", "is_portal"}, func(ts *TS, p *coreProtocol, a []Value) Value {
			portal := vm.PyObject_IsTrue(ts, a[1])
			if portal < 0 || !p.begin(ts, protocolCloseStmtPortal) {
				return vm.NULL
			}
			kind := "S"
			if portal > 0 {
				kind = "P"
			}
			buf := newWriteBuffer(ts)
			return done(p.message(ts, buf, 'C', kind, a[0]) && p.sync(ts, buf))
		}),
		queryMethod("_simple_query", protocolSimpleQuery),
		// Send the COPY using the SimpleQuery protocol.
		queryMethod("_copy_out", protocolCopyOut),
		queryMethod("_copy_in", protocolCopyIn),
		noargs("_terminate", func(ts *TS, self Value) Value {
			p := vm.ObjectOf[coreProtocol](self)
			buf := newWriteBuffer(ts)
			return done(p.begin(ts, protocolTerminating) && p.message(ts, buf, 'X', "") && p.write(ts, buf))
		}),
		oneArg("_write_copy_data_msg", func(ts *TS, self, data Value) Value {
			p := vm.ObjectOf[coreProtocol](self)
			view := vm.PyMemoryView_GetContiguous(ts, data, vm.PyBUF_READ, 'C')
			if view.IsNULL() {
				return vm.NULL
			}
			b := vm.PyMemoryView_GET_BUFFER(view)
			buf := newWriteBuffer(ts)
			start := buf.startMessage('d')
			ok := buf.writeBytes(ts, b.Buf[:b.Len]) && buf.endMessage(ts, start)
			exc := vm.PyErr_GetRaisedException(ts)
			if !callOK(ts, view, strRelease) {
				return vm.NULL
			}
			if !ok {
				vm.PyErr_SetRaisedException(ts, exc)
				return vm.NULL
			}
			return done(p.write(ts, buf))
		}),
		noargs("_write_copy_done_msg", func(ts *TS, self Value) Value {
			p := vm.ObjectOf[coreProtocol](self)
			buf := newWriteBuffer(ts)
			return done(p.message(ts, buf, 'c', "") && p.write(ts, buf))
		}),
		oneArg("_write_copy_fail_msg", func(ts *TS, self, cause Value) Value {
			p := vm.ObjectOf[coreProtocol](self)
			buf := newWriteBuffer(ts)
			return done(p.message(ts, buf, 'f', "", cause) && p.write(ts, buf))
		}),
	}
	t.TpGetset = append(coreProtocolFields(), getter("backend_pid", func(_ *TS, p *coreProtocol) Value { return vm.MakeInt(int64(p.backendPID)) }),
		getter("backend_secret", func(_ *TS, p *coreProtocol) Value { return vm.MakeInt(int64(p.backendSecret)) }),
		getter("_buffer", func(_ *TS, p *coreProtocol) Value { return vm.ValueOf(p.buffer) }),
		getter("_encoding", func(_ *TS, p *coreProtocol) Value { return str(p.encoding) }))
}

func queryMethod(name string, state int32) vm.PyMethodDef {
	return oneArg(name, func(ts *TS, self, query Value) Value {
		p := vm.ObjectOf[coreProtocol](self)
		if !strOrNone(ts, query) || !p.begin(ts, state) {
			return vm.NULL
		}
		buf := newWriteBuffer(ts)
		return done(p.message(ts, buf, 'Q', "", query) && p.write(ts, buf))
	})
}

// coreProtocolFields are the fields that the Python code reads and sets.
func coreProtocolFields() []vm.PyGetSetDef {
	number := func(name string, field func(p *coreProtocol) *int32) vm.PyGetSetDef {
		return vm.PyGetSetDef{Name: name, Get: func(_ *TS, self Value, _ any) Value {
			return vm.MakeInt(int64(*field(vm.ObjectOf[coreProtocol](self))))
		}, Set: func(ts *TS, self, v Value, _ any) int {
			if v.IsNULL() {
				typeError(ts, "cannot delete the attribute")
				return -1
			}
			n, ok := asInt32(ts, v)
			if !ok {
				return -1
			}
			*field(vm.ObjectOf[coreProtocol](self)) = n
			return 0
		}}
	}
	object := func(name string, field func(p *coreProtocol) *Value) vm.PyGetSetDef {
		return vm.PyGetSetDef{Name: name, Get: func(_ *TS, self Value, _ any) Value {
			return *field(vm.ObjectOf[coreProtocol](self))
		}, Set: func(_ *TS, self, v Value, _ any) int {
			*field(vm.ObjectOf[coreProtocol](self)) = orNone(v)
			return 0
		}}
	}
	return []vm.PyGetSetDef{
		number("_con_status", func(p *coreProtocol) *int32 { return &p.conStatus }),
		number("_state", func(p *coreProtocol) *int32 { return &p.state }),
		number("_result_type", func(p *coreProtocol) *int32 { return &p.resultType }),
		object("_result", func(p *coreProtocol) *Value { return &p.result }),
		object("_transport", func(p *coreProtocol) *Value { return &p.transport }),
		getter("_result_param_desc", func(_ *TS, p *coreProtocol) Value { return p.resultParamDesc }),
		getter("_result_row_desc", func(_ *TS, p *coreProtocol) Value { return p.resultRowDesc }),
		getter("_result_status_msg", func(_ *TS, p *coreProtocol) Value { return p.resultStatusMsg }),
		getter("_result_execute_completed", func(_ *TS, p *coreProtocol) Value { return vm.PyBool_FromLong(p.resultExecuteCompleted) }),
		{Name: "_statement", Get: func(_ *TS, self Value, _ any) Value {
			if s := vm.ObjectOf[coreProtocol](self).statement; s != nil {
				return vm.ValueOf(s)
			}
			return vm.Py_None
		}, Set: func(ts *TS, self, v Value, _ any) int {
			p := vm.ObjectOf[coreProtocol](self)
			switch {
			case v.IsNULL() || vm.Is(v, vm.Py_None):
				p.statement = nil
			case vm.PyObject_TypeCheck(v, stateOf(ts).statementClass):
				p.statement = vm.ObjectOf[statementState](v)
			default:
				typeError(ts, "Cannot convert %s to asyncpg.protocol.protocol.PreparedStatementState", typeName(v))
				return -1
			}
			return 0
		}},
	}
}

/* ----- the exceptions of asyncpg */

// newError makes an instance of a class of asyncpg.exceptions.
func newError(ts *TS, name internedString, message Value, kws ...keyword) Value {
	class := attr(ts, stateOf(ts).exceptions, name)
	if class.IsNULL() || message.IsNULL() {
		return vm.NULL
	}
	return callKw(ts, class, []Value{message}, kws...)
}

func raiseErrorWith(ts *TS, name internedString, message Value, kws ...keyword) {
	exc := newError(ts, name, message, kws...)
	if exc.IsNULL() {
		return
	}
	if !vm.PyExceptionInstance_Check(exc) {
		typeError(ts, "exceptions must derive from BaseException")
		return
	}
	vm.PyErr_SetObject(ts, vm.Py_TYPE(exc), exc)
}

func raiseError(ts *TS, name internedString, format string, args ...any) {
	message := str(format)
	if len(args) > 0 || strings.Contains(format, "%") {
		message = vm.PyUnicode_FromFormat(ts, format, args...)
	}
	raiseErrorWith(ts, name, message)
}
