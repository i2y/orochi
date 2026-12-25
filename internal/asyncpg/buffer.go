// Translates asyncpg/pgproto/buffer.pyx, frb.pxd, frb.pyx and hton.pxd.
//
// orochi: a WriteBuffer is a Go slice that grows. A ReadBuffer holds the bytes
// objects that came from the transport, and the message that is read is one
// slice: a part of such an object, or a copy when it lies in two of them. So
// the methods that read (read_int32 ...) are those of messageReader, which
// knows the end of the message; the original moves pointers through all that
// has arrived. A message whose length field is less than 4, the length of the
// field itself, is an error here.

package asyncpg

import (
	"encoding/binary"
	"math"
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
)

const maxInt32 = math.MaxInt32

// bytesOf returns the bytes of s, which nobody may change.
func bytesOf(s string) []byte { return unsafe.Slice(unsafe.StringData(s), len(s)) }

func int16At(b []byte) int16 { return int16(binary.BigEndian.Uint16(b)) }
func int32At(b []byte) int32 { return int32(binary.BigEndian.Uint32(b)) }
func int64At(b []byte) int64 { return int64(binary.BigEndian.Uint64(b)) }

/* ----- FRBuffer */

// frBuffer is FRBuffer: what is left to read of a value or a row. It is a part
// of a message, so what a codec keeps of it must be a copy.
type frBuffer struct{ b []byte }

// check is frb_check.
func (f *frBuffer) check(ts *TS, n int) bool {
	// The second comparison is for a negative length, for which the original
	// moves its pointer back.
	if n > len(f.b) || n < 0 {
		vm.PyErr_Format(ts, vm.PyExc_AssertionError, "insufficient data in buffer: requested %d remaining %d", n, len(f.b))
		return false
	}
	return true
}

// read is frb_read, and frb_slice_from: nil with an exception set when there
// are fewer than n bytes.
func (f *frBuffer) read(ts *TS, n int) []byte {
	if !f.check(ts, n) {
		return nil
	}
	b := f.b[:n:n]
	f.b = f.b[n:]
	if b == nil {
		b = []byte{}
	}
	return b
}

// readAll is frb_read_all.
func (f *frBuffer) readAll() []byte {
	b := f.b
	f.b = nil
	return b
}

func (f *frBuffer) int16(ts *TS) (int16, bool) {
	b := f.read(ts, 2)
	if b == nil {
		return 0, false
	}
	return int16At(b), true
}

func (f *frBuffer) int32(ts *TS) (int32, bool) {
	b := f.read(ts, 4)
	if b == nil {
		return 0, false
	}
	return int32At(b), true
}

func (f *frBuffer) int64(ts *TS) (int64, bool) {
	b := f.read(ts, 8)
	if b == nil {
		return 0, false
	}
	return int64At(b), true
}

func (f *frBuffer) double(ts *TS) (float64, bool) {
	n, ok := f.int64(ts)
	return math.Float64frombits(uint64(n)), ok
}

func (f *frBuffer) byte(ts *TS) (byte, bool) {
	b := f.read(ts, 1)
	if b == nil {
		return 0, false
	}
	return b[0], true
}

// holds refuses a count of items that take size bytes each at least when they
// cannot be in what is left. It is asked before room is made for them: a
// message of a few bytes can announce 2**31 items, for which the original
// allocates before it reads the first one.
func (f *frBuffer) holds(ts *TS, count int64, size int) bool {
	if count >= 0 && count <= int64(len(f.b)/size) {
		// The room for them, against the limit of the memory.
		if !vm.X_PyMem_Fits(int(count) * 16) {
			vm.PyErr_NoMemory(ts)
			return false
		}
		return true
	}
	vm.PyErr_Format(ts, vm.PyExc_AssertionError, "insufficient data in buffer: %d items announced, remaining %d", count, len(f.b))
	return false
}

/* ----- WriteBuffer */

// writeBuffer is WriteBuffer. One that no Python code sees has no class.
type writeBuffer struct {
	vm.Object
	buf []byte
	// views is the number of memoryviews of the buffer (_view_count). The
	// protocol does not write to a buffer after it has given it away.
	views int
}

const writeBufferRoom = 1024 // _BUFFER_INITIAL_SIZE

// newWriteBuffer is WriteBuffer.new.
func newWriteBuffer(ts *TS) *writeBuffer {
	return &writeBuffer{Object: vm.Object{ObType: stateOf(ts).writeBufferClass}, buf: make([]byte, 0, writeBufferRoom)}
}

// newMessage is WriteBuffer.new_message, with start_message.
func newMessage(ts *TS, typ byte) *writeBuffer {
	b := newWriteBuffer(ts)
	b.buf = append(b.buf, typ, 0, 0, 0, 0)
	return b
}

// startMessage begins a message after the others in b, and returns the place
// for end.
func (b *writeBuffer) startMessage(typ byte) int {
	b.buf = append(b.buf, typ, 0, 0, 0, 0)
	return len(b.buf) - 5
}

// endMessage is end_message for the message that begins at start.
func (b *writeBuffer) endMessage(ts *TS, start int) bool {
	// "-1" to exclude the message type byte
	size := len(b.buf) - start - 1
	if size > maxInt32 {
		bufferError(ts, "end_message: message is too large")
		return false
	}
	binary.BigEndian.PutUint32(b.buf[start+1:], uint32(size))
	return true
}

func (b *writeBuffer) byte(c byte)      { b.buf = append(b.buf, c) }
func (b *writeBuffer) int16(n int16)    { b.buf = binary.BigEndian.AppendUint16(b.buf, uint16(n)) }
func (b *writeBuffer) int32(n int32)    { b.buf = binary.BigEndian.AppendUint32(b.buf, uint32(n)) }
func (b *writeBuffer) int64(n int64)    { b.buf = binary.BigEndian.AppendUint64(b.buf, uint64(n)) }
func (b *writeBuffer) double(f float64) { b.int64(int64(math.Float64bits(f))) }

// write is write_cstr. It fails with MemoryError past the limit of the
// interpreter's memory.
func (b *writeBuffer) write(ts *TS, data string) bool {
	if n := len(b.buf) + len(data); n > cap(b.buf) && !vm.X_PyMem_Fits(n) {
		vm.PyErr_NoMemory(ts)
		return false
	}
	b.buf = append(b.buf, data...)
	return true
}

// writeBytes is write for bytes that may change later.
func (b *writeBuffer) writeBytes(ts *TS, data []byte) bool {
	return b.write(ts, unsafe.String(unsafe.SliceData(data), len(data)))
}

// zstring is write_bytestring: data and a NUL.
func (b *writeBuffer) zstring(ts *TS, data string) bool {
	if !b.write(ts, data) {
		return false
	}
	b.byte(0)
	return true
}

// str is write_str.
func (b *writeBuffer) str(ts *TS, s Value, encoding string) bool {
	data, ok := encodeText(ts, s, encoding)
	return ok && b.zstring(ts, data)
}

// encodeText is s.encode(encoding).
func encodeText(ts *TS, s Value, encoding string) (string, bool) {
	if encoding == utf8Name {
		return vm.PyUnicode_AsUTF8AndCheck(ts, vm.ObjectOf[vm.StrObject](s))
	}
	b := call(ts, s, strEncode, str(encoding))
	if b.IsNULL() {
		return "", false
	}
	return vm.PyBytes_AsString(ts, b)
}

const utf8Name = "utf-8"

// lengthMark leaves room for the length of what follows, and setLength fills
// it: the original writes that to a buffer of its own first.
func (b *writeBuffer) lengthMark() int {
	b.int32(0)
	return len(b.buf)
}

func (b *writeBuffer) setLength(ts *TS, mark int) bool {
	size := len(b.buf) - mark
	if size > maxInt32 {
		bufferError(ts, "string is too large")
		return false
	}
	binary.BigEndian.PutUint32(b.buf[mark-4:], uint32(size))
	return true
}

func bufferError(ts *TS, format string, args ...any) {
	vm.PyErr_Format(ts, stateOf(ts).bufferErrorClass, format, args...)
}

func writeBufferSlots(t *vm.TypeObject) {
	t.TpNew = func(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
		if !tupleArgs(ts, "__cinit__", nil, 0, args, kwds, nil) {
			return vm.NULL
		}
		return vm.ValueOf(newWriteBuffer(ts))
	}
	t.OwnSlots().BfGetbuffer = func(ts *TS, self Value, view *vm.Py_buffer, flags int) int {
		b := vm.ObjectOf[writeBuffer](self)
		if vm.PyBuffer_FillInfo(ts, view, self, b.buf, 1, flags) < 0 {
			return -1
		}
		b.views++
		return 0
	}
	t.TpMethods = []vm.PyMethodDef{oneArg("_write_bytes", func(ts *TS, self, data Value) Value {
		b := vm.ObjectOf[writeBuffer](self)
		s, ok := vm.PyBytes_AsString(ts, data)
		return done(ok && b.writable(ts) && b.write(ts, s))
	})}
	t.OwnSlots().BfReleasebuffer = func(_ *TS, self Value, _ *vm.Py_buffer) { vm.ObjectOf[writeBuffer](self).views-- }
}

/* ----- ReadBuffer */

// messageReader reads the body of one message.
type messageReader struct {
	b []byte
	// after is how much there is after the message. The original tells three
	// errors apart by it.
	after int
	// short says that a read went past the end of the message.
	short bool
}

// read is read_bytes, and the original's _try_read_bytes with it.
func (r *messageReader) read(ts *TS, n int) []byte {
	if n <= len(r.b) {
		b := r.b[:n:n]
		r.b = r.b[n:]
		return b
	}
	r.short = true
	switch all := len(r.b) + r.after; {
	case all == 0:
		vm.PyErr_SetString(ts, vm.PyExc_IndexError, "deque index out of range")
	case n > all && n != 1:
		bufferError(ts, "not enough data to read %d bytes", n)
	case n != 1:
		bufferError(ts, "buffer overread")
	default:
		bufferError(ts, "not enough data to read one byte")
	}
	return nil
}

func (r *messageReader) int16(ts *TS) (int16, bool) {
	b := r.read(ts, 2)
	if b == nil {
		return 0, false
	}
	return int16At(b), true
}

func (r *messageReader) int32(ts *TS) (int32, bool) {
	b := r.read(ts, 4)
	if b == nil {
		return 0, false
	}
	return int32At(b), true
}

func (r *messageReader) byte(ts *TS) (byte, bool) {
	b := r.read(ts, 1)
	if b == nil {
		return 0, false
	}
	return b[0], true
}

// zstring is read_null_str: the bytes up to the next NUL.
func (r *messageReader) zstring(ts *TS) (string, bool) {
	for i, c := range r.b {
		if c == 0 {
			s := string(r.b[:i])
			r.b = r.b[i+1:]
			return s, true
		}
	}
	r.short = true
	bufferError(ts, "read_null_str: buffer overread")
	return "", false
}

// readBuffer is ReadBuffer.
type readBuffer struct {
	vm.Object
	// first is the object that is read, from pos on, and rest those that came
	// after it.
	first string
	pos   int
	rest  []string
	// length is the number of bytes that no message has taken.
	length int

	// The message that is read (_current_message_...). put says that
	// put_message was called: the next take_message takes it again.
	typ        byte
	ready, put bool
	messageReader
}

// feed is feed_data.
func (r *readBuffer) feed(ts *TS, data Value) bool {
	if !vm.PyBytes_CheckExact(data) {
		if !vm.PyByteArray_CheckExact(data) {
			bufferError(ts, "feed_data: a bytes or bytearray object expected")
			return false
		}
		if data = vm.PyBytes_FromObject(ts, data); data.IsNULL() {
			return false
		}
	}
	s := vm.PyBytes_AS_STRING(data)
	if s == "" {
		// EOF?
		return true
	}
	if r.next(); r.pos == len(r.first) {
		r.first, r.pos = s, 0
	} else {
		r.rest = append(r.rest, s)
	}
	r.length += len(s)
	return true
}

// next is _switch_to_next_buf, when first is read to its end.
func (r *readBuffer) next() {
	for r.pos == len(r.first) && len(r.rest) > 0 {
		r.first, r.pos = r.rest[0], 0
		r.rest[0] = ""
		if r.rest = r.rest[1:]; len(r.rest) == 0 {
			r.rest = nil
		}
	}
}

// take returns the next n of the length bytes: a part of first, or a copy.
func (r *readBuffer) take(ts *TS, n int) ([]byte, bool) {
	r.next()
	r.length -= n
	if n <= len(r.first)-r.pos {
		b := bytesOf(r.first)[r.pos : r.pos+n : r.pos+n]
		r.pos += n
		return b, true
	}
	if !vm.X_PyMem_Fits(n) {
		vm.PyErr_NoMemory(ts)
		return nil, false
	}
	b := make([]byte, 0, n)
	for len(b) < n {
		k := min(n-len(b), len(r.first)-r.pos)
		b = append(b, r.first[r.pos:r.pos+k]...)
		r.pos += k
		r.next()
	}
	return b, true
}

// header returns the type and the length field of the next message, of which
// at least five bytes are there.
func (r *readBuffer) header() (byte, int32) {
	r.next()
	var h [5]byte
	if s := r.first[r.pos:]; len(s) >= len(h) {
		copy(h[:], s)
	} else {
		n := copy(h[:], s)
		for _, s := range r.rest {
			if n += copy(h[n:], s); n == len(h) {
				break
			}
		}
	}
	return h[0], int32At(h[1:])
}

// takeMessage is take_message: whether the next message is there as a whole.
// ok is false when an exception is set.
func (r *readBuffer) takeMessage(ts *TS) (there, ok bool) {
	if r.ready || r.put {
		r.ready, r.put = true, false
		return true, true
	}
	if r.length < 5 {
		return false, true
	}
	typ, size := r.header()
	if size < 4 {
		bufferError(ts, "invalid message length: %d", int(size))
		return false, false
	}
	if r.length-1 < int(size) {
		return false, true
	}
	if _, ok := r.take(ts, 5); !ok {
		return false, false
	}
	b, ok := r.take(ts, int(size)-4)
	if !ok {
		return false, false
	}
	r.typ, r.ready = typ, true
	r.messageReader = messageReader{b: b, after: r.length}
	return true, true
}

// takeMessageType is take_message_type: whether the next message is of the
// type typ and there as a whole.
func (r *readBuffer) takeMessageType(ts *TS, typ byte) (there, ok bool) {
	if r.ready || r.put {
		if r.typ != typ {
			return false, true
		}
		return r.takeMessage(ts)
	}
	if r.length < 1 {
		return false, true
	}
	r.next()
	if r.first[r.pos] != typ {
		return false, true
	}
	return r.takeMessage(ts)
}

// putMessage is put_message.
func (r *readBuffer) putMessage() { r.ready, r.put = false, true }

// consumeMessage is consume_message: the rest of the message.
func (r *readBuffer) consumeMessage() []byte {
	b := r.b
	r.finish()
	return b
}

// finish is finish_message, and discard_message with it. After put_message it
// does nothing.
func (r *readBuffer) finish() {
	if r.ready {
		r.ready = false
		r.messageReader = messageReader{}
	}
}

// consumeMessages is consume_messages: a bytearray with the bodies of the
// messages of the type typ that are there. One of them is taken already.
func (r *readBuffer) consumeMessages(ts *TS, typ byte) Value {
	if there, ok := r.takeMessageType(ts, typ); !ok {
		return vm.NULL
	} else if !there {
		return vm.Py_None
	}
	size := len(r.b) + r.length
	if !vm.X_PyMem_Fits(size) {
		return vm.PyErr_NoMemory(ts)
	}
	result := vm.PyByteArray_FromStringAndSize(ts, nil, size)
	if result.IsNULL() {
		return vm.NULL
	}
	all := vm.PyByteArray_AS_STRING(result)[:0]
	for {
		there, ok := r.takeMessageType(ts, typ)
		if !ok || vm.X_Py_CheckVisit(ts) {
			return vm.NULL
		}
		if !there {
			// Clamp the result to an actual size read.
			if vm.PyByteArray_Resize(ts, result, len(all)) < 0 {
				return vm.NULL
			}
			return result
		}
		all = append(all, r.b...)
		r.finish()
	}
}

func readBufferSlots(t *vm.TypeObject) {
	t.TpNew = func(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
		if !tupleArgs(ts, "__cinit__", nil, 0, args, kwds, nil) {
			return vm.NULL
		}
		return vm.PyType_GenericAlloc(ts, t, 0)
	}
	bytesOrNull := func(b []byte, ok bool) Value {
		if !ok {
			return vm.NULL
		}
		return vm.PyBytes_FromStringAndSize(string(b))
	}
	t.TpMethods = []vm.PyMethodDef{
		noargs("_read_int32", func(ts *TS, self Value) Value {
			n, ok := vm.ObjectOf[readBuffer](self).int32(ts)
			return intOrNull(int64(n), ok)
		}),
		oneArg("_read_bytes", func(ts *TS, self, arg Value) Value {
			n, ok := asSsize(ts, arg)
			if ok && n < 0 {
				valueError(ts, "negative count")
				ok = false
			}
			if !ok {
				return vm.NULL
			}
			b := vm.ObjectOf[readBuffer](self).read(ts, n)
			return bytesOrNull(b, b != nil || vm.PyErr_Occurred(ts) == nil)
		}),
		noargs("_read_null_str", func(ts *TS, self Value) Value {
			s, ok := vm.ObjectOf[readBuffer](self).zstring(ts)
			return bytesOrNull([]byte(s), ok)
		}),
		noargs("_consume_message", func(_ *TS, self Value) Value {
			return bytesOrNull(vm.ObjectOf[readBuffer](self).consumeMessage(), true)
		}),
		noargs("_discard_message", func(_ *TS, self Value) Value {
			vm.ObjectOf[readBuffer](self).finish()
			return vm.Py_None
		}),
	}
}

/* ----- the methods that asyncpg/protocol/protocol.py calls */

// writable says whether Python code may write to b: it must not move under a
// memoryview (_check_readonly).
func (b *writeBuffer) writable(ts *TS) bool {
	if b.views != 0 {
		bufferError(ts, "the buffer is in read-only mode")
		return false
	}
	return true
}
