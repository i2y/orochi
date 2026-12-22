package asgi

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"io"
	"math/bits"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"
)

// The frames of the WebSocket protocol, version 13 (RFC 6455), as a server
// reads and writes them.

// The opcodes (5.2).
const (
	opContinuation = 0x0
	opText         = 0x1
	opBinary       = 0x2
	opClose        = 0x8
	opPing         = 0x9
	opPong         = 0xa
)

// The codes of the Close frame that the server uses itself (7.4.1).
const (
	closeNormal        = 1000
	closeProtocolError = 1002
	closeNoStatus      = 1005 // no code came: never sent
	closeAbnormal      = 1006 // the connection ended without Close: never sent
	closeInvalidData   = 1007
	closeTooLarge      = 1009
	closeInternalError = 1011
	closeRestart       = 1012
)

// maxControl is the size of the largest payload of a control frame.
const maxControl = 125

// closeError is the reason why the server ends a websocket: code goes into
// its Close frame.
type closeError struct {
	code   int
	reason string
}

func (e *closeError) Error() string { return e.reason }

func protocolError(reason string) error { return &closeError{closeProtocolError, reason} }

// frameReader reads the messages of a client.
type frameReader struct {
	r *bufio.Reader
	// max is the size of the largest message.
	max int64

	// op and data are the message whose fragments come, or 0.
	op   byte
	data []byte
}

// next returns the next message, put together from its fragments, or a
// control frame that came between them. A client that breaks the protocol
// gives a *closeError. The memory for a message grows with what comes, not
// with what a frame says that it has.
func (f *frameReader) next() (op byte, data []byte, err error) {
	for {
		var b [8]byte
		if _, err := io.ReadFull(f.r, b[:2]); err != nil {
			return 0, nil, err
		}
		first, second := b[0], b[1]
		fin := first&0x80 != 0
		op := first & 0x0f
		size := int64(second & 0x7f)
		if first&0x70 != 0 {
			return 0, nil, protocolError("a reserved bit is set")
		}
		control := op&0x8 != 0
		switch op {
		case opContinuation:
			if f.op == 0 {
				return 0, nil, protocolError("a continuation without a message")
			}
		case opText, opBinary:
			if f.op != 0 {
				return 0, nil, protocolError("a message before the end of the last one")
			}
			f.op = op
		case opClose, opPing, opPong:
			if !fin || size > maxControl {
				return 0, nil, protocolError("a control frame is fragmented or too long")
			}
		default:
			return 0, nil, protocolError("an unknown opcode")
		}
		if second&0x80 == 0 {
			return 0, nil, protocolError("a frame of the client is not masked")
		}
		switch size {
		case 126:
			if _, err := io.ReadFull(f.r, b[:2]); err != nil {
				return 0, nil, err
			}
			size = int64(binary.BigEndian.Uint16(b[:2]))
		case 127:
			if _, err := io.ReadFull(f.r, b[:8]); err != nil {
				return 0, nil, err
			}
			if size = int64(binary.BigEndian.Uint64(b[:8])); size < 0 {
				return 0, nil, protocolError("the length of a frame has its first bit set")
			}
		}
		var key [4]byte
		if _, err := io.ReadFull(f.r, key[:]); err != nil {
			return 0, nil, err
		}
		if control {
			data := make([]byte, size)
			if _, err := io.ReadFull(f.r, data); err != nil {
				return 0, nil, err
			}
			unmask(data, key, 0)
			return op, data, nil
		}
		if size > f.max-int64(len(f.data)) {
			return 0, nil, &closeError{closeTooLarge, "the message is too large"}
		}
		for done := int64(0); done < size; {
			n := int(min(size-done, int64(max(4096, len(f.data)))))
			start := len(f.data)
			f.data = slices.Grow(f.data, n)[:start+n]
			if _, err := io.ReadFull(f.r, f.data[start:]); err != nil {
				return 0, nil, err
			}
			unmask(f.data[start:], key, int(done&3))
			done += int64(n)
		}
		if !fin {
			continue
		}
		op, data := f.op, f.data
		f.op, f.data = 0, nil
		if op == opText && !utf8.Valid(data) {
			return 0, nil, &closeError{closeInvalidData, "a text message is not UTF-8"}
		}
		return op, data, nil
	}
}

// unmask takes the mask off b (5.3), whose first byte is byte pos (from 0 to
// 3) of the mask.
func unmask(b []byte, key [4]byte, pos int) {
	k := bits.RotateLeft32(binary.LittleEndian.Uint32(key[:]), -8*pos)
	k8 := uint64(k)<<32 | uint64(k)
	for len(b) >= 8 {
		binary.LittleEndian.PutUint64(b, binary.LittleEndian.Uint64(b)^k8)
		b = b[8:]
	}
	for i := range b {
		b[i] ^= byte(k8 >> (8 * i))
	}
}

// parseClose returns the code and the reason of the payload of a Close frame
// (5.5.1).
func parseClose(data []byte) (code int, reason string, err error) {
	switch len(data) {
	case 0:
		return closeNoStatus, "", nil
	case 1:
		return 0, "", protocolError("half a code in a Close frame")
	}
	code = int(binary.BigEndian.Uint16(data))
	if !validCloseCode(code) {
		return 0, "", protocolError("an invalid code in a Close frame")
	}
	if !utf8.Valid(data[2:]) {
		return 0, "", &closeError{closeInvalidData, "the reason in a Close frame is not UTF-8"}
	}
	return code, string(data[2:]), nil
}

// validCloseCode reports whether code can be in a Close frame (7.4, and the
// registry of IANA).
func validCloseCode(code int) bool {
	return code >= 1000 && code <= 1003 || code >= 1007 && code <= 1014 || code >= 3000 && code <= 4999
}

// closePayload returns the payload of a Close frame. A reason that is too
// long is cut after a character.
func closePayload(code int, reason string) []byte {
	if code == closeNoStatus {
		return nil
	}
	if len(reason) > maxControl-2 {
		n := maxControl - 2
		for !utf8.RuneStart(reason[n]) {
			n--
		}
		reason = reason[:n]
	}
	return append(binary.BigEndian.AppendUint16(nil, uint16(code)), reason...)
}

// appendFrameHeader appends the header of a frame of the server, which is not
// masked, and is all of its message.
func appendFrameHeader(b []byte, op byte, size int) []byte {
	b = append(b, 0x80|op)
	switch {
	case size <= 125:
		return append(b, byte(size))
	case size <= 0xffff:
		return binary.BigEndian.AppendUint16(append(b, 126), uint16(size))
	default:
		return binary.BigEndian.AppendUint64(append(b, 127), uint64(size))
	}
}

/* ----- the handshake (4.2) */

// isWebSocket reports whether r asks for a websocket.
func isWebSocket(r *http.Request) bool {
	return r.Method == http.MethodGet && r.ProtoMajor == 1 && r.ProtoMinor >= 1 &&
		hasToken(r.Header["Upgrade"], "websocket") && hasToken(r.Header["Connection"], "upgrade")
}

// tokens returns the items of the lists in values.
func tokens(values []string) []string {
	var all []string
	for _, value := range values {
		for item := range strings.SplitSeq(value, ",") {
			if item = strings.Trim(item, " \t"); item != "" {
				all = append(all, item)
			}
		}
	}
	return all
}

func hasToken(values []string, token string) bool {
	return slices.ContainsFunc(tokens(values), func(s string) bool { return strings.EqualFold(s, token) })
}

// acceptKey returns Sec-WebSocket-Accept for the key of a client, or "" for a
// key that is none.
func acceptKey(keys []string) string {
	if len(keys) != 1 {
		return ""
	}
	if nonce, err := base64.StdEncoding.DecodeString(keys[0]); err != nil || len(nonce) != 16 {
		return ""
	}
	sum := sha1.Sum([]byte(keys[0] + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(sum[:])
}
