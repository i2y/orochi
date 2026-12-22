package web

import (
	"net"
	"net/http"
	"net/netip"
	"strconv"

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
