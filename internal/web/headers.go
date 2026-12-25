package web

import (
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

// ValidHeaderName reports whether name is a token (RFC 9110, 5.6.2).
func ValidHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := range len(name) {
		if !tokenByte[name[i]] {
			return false
		}
	}
	return true
}

// tokenByte says which bytes are in a token.
var tokenByte = func() (t [256]bool) {
	for c := '0'; c <= '9'; c++ {
		t[c] = true
	}
	for c := 'a'; c <= 'z'; c++ {
		t[c], t[c-'a'+'A'] = true, true
	}
	for _, c := range "!#$%&'*+-.^_`|~" {
		t[c] = true
	}
	return t
}()

// ValidHeaderValue reports whether value has no control character but the
// tab (RFC 9110, 5.5): one with a line feed would end the header.
func ValidHeaderValue(value string) bool {
	for i := range len(value) {
		if c := value[i]; c < ' ' && c != '\t' || c == 0x7f {
			return false
		}
	}
	return true
}

// LowerName returns the header name in lower case.
func LowerName(name string) string {
	for i := range len(name) {
		if c := name[i]; 'A' <= c && c <= 'Z' {
			b := []byte(name)
			for ; i < len(b); i++ {
				if 'A' <= b[i] && b[i] <= 'Z' {
					b[i] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return name
}

// Framing takes the headers that say how the body of a response ends out of
// pairs, but for one Content-Length, whose value it returns, or -1. The
// framing is the server's: Transfer-Encoding can only say that it is chunked,
// which the server decides. It returns false with an exception set for
// headers that contradict one another or have no meaning.
func Framing(ts *vm.ThreadState, pairs []string) (rest []string, length int64, ok bool) {
	length = -1
	chunked := false
	rest = pairs[:0]
	for i := 0; i+1 < len(pairs); i += 2 {
		name, value := pairs[i], strings.Trim(pairs[i+1], " \t")
		switch {
		case strings.EqualFold(name, "Content-Length"):
			// No sign: ParseUint takes none.
			n, err := strconv.ParseUint(value, 10, 63)
			if err != nil {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError, "invalid Content-Length header")
				return nil, 0, false
			}
			if length >= 0 {
				if length != int64(n) {
					vm.PyErr_SetString(ts, vm.PyExc_ValueError, "conflicting Content-Length headers")
					return nil, 0, false
				}
				continue
			}
			length = int64(n)
		case strings.EqualFold(name, "Transfer-Encoding"):
			if !strings.EqualFold(value, "chunked") {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError, "a Transfer-Encoding other than chunked is not supported")
				return nil, 0, false
			}
			chunked = true
			continue
		}
		rest = append(rest, name, value)
	}
	if chunked && length >= 0 {
		// Transfer-Encoding overrides it (RFC 9112, 6.3).
		for i := 0; i < len(rest); i += 2 {
			if strings.EqualFold(rest[i], "Content-Length") {
				rest = append(rest[:i], rest[i+2:]...)
				break
			}
		}
		length = -1
	}
	return rest, length, true
}

// SetHeaders makes h the headers of a response, given as pairs of a name and
// a value, in the order of the pairs for each name.
func SetHeaders(h http.Header, pairs []string) {
	for i := 0; i+1 < len(pairs); i += 2 {
		name := http.CanonicalHeaderKey(pairs[i])
		h[name] = append(h[name], pairs[i+1])
	}
	if _, ok := h["Content-Type"]; !ok {
		// net/http would guess one from the first bytes of the body.
		h["Content-Type"] = nil
	}
}

// maxUnread is how much of a request's body net/http reads after the handler,
// to use the connection again; with more left, it closes the connection.
const maxUnread = 256 << 10

// CloseUnread says in header, that of a response to r, that the connection
// closes, when net/http is going to close it because of what is left of the
// body, of which n bytes were read. net/http says so itself only without
// EnableFullDuplex: a client that does not know it can send its next request
// to a connection that is closing. Nobody knows what is left of a body
// without a Content-Length.
func CloseUnread(header http.Header, r *http.Request, n int64) {
	if r.ProtoMajor == 1 && r.ContentLength-n > maxUnread {
		header["Connection"] = []string{"close"}
	}
}

// Addr returns the tuple (host, port) of a network address of net/http, or
// None for one that is no host and port.
func Addr(addr string) vm.Value {
	if a, err := netip.ParseAddrPort(addr); err == nil {
		return vm.PyTuple_Pack(vm.PyUnicode_FromString(a.Addr().Unmap().String()), vm.PyLong_FromLong(int64(a.Port())))
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return vm.Py_None
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return vm.Py_None
	}
	return vm.PyTuple_Pack(vm.PyUnicode_FromString(host), vm.PyLong_FromLong(int64(n)))
}

// LocalAddr returns the address of the server that r came to, or "", and whether it is that
// of a Unix socket. The handler calls it: the context and the address can be the host's, and
// their panic is to go out of ServeHTTP.
func LocalAddr(r *http.Request) (addr string, unix bool) {
	if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		return a.String(), a.Network() == "unix"
	}
	return "", false
}
