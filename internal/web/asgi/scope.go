package asgi

import (
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/internal/web"
)

// scope returns the scope of a request.
func (h *httpSession) scope(ts *vm.ThreadState) vm.Value {
	n := &h.w.names
	scheme := n.http
	if h.r.TLS != nil {
		scheme = n.https
	}
	d := h.commonScope(ts, n.http, n.httpASGI, scheme)
	if d.IsNULL() {
		return vm.NULL
	}
	method, ok := n.methods[h.r.Method]
	if !ok {
		method = vm.PyUnicode_FromString(h.r.Method)
	}
	ext := vm.PyDict_New()
	if !setItems(ts, ext, n.trailersExt, vm.PyDict_New()) ||
		!setItems(ts, d, n.method, method, n.extensions, ext) {
		return vm.NULL
	}
	return d
}

// commonScope returns a new scope with what those of requests and websockets
// have in common.
func (s *session) commonScope(ts *vm.ThreadState, typ, versions, scheme vm.Value) vm.Value {
	w, n, r := s.w, &s.w.names, s.r

	version := n.http11
	switch {
	case r.ProtoMajor == 1 && r.ProtoMinor == 0:
		version = n.http10
	case r.ProtoMajor > 1:
		version = n.http2
	}

	// The path includes the root path, as SCRIPT_NAME + PATH_INFO is the
	// path in WSGI.
	root := w.app.cfg.RootPath
	path := vm.PyUnicode_DecodeUTF8(ts, root+r.URL.Path, vm.Cstr("replace"))
	if path.IsNULL() {
		return vm.NULL
	}

	server := vm.Py_None
	if addr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		if server = web.Addr(addr.String()); vm.Is(server, vm.Py_None) && addr.Network() == "unix" {
			server = vm.PyTuple_Pack(vm.PyUnicode_FromString(addr.String()), vm.Py_None)
		}
	}

	asgi := vm.PyDict_Copy(ts, versions)
	if asgi.IsNULL() {
		return vm.NULL
	}
	state := vm.PyDict_Copy(ts, w.state)
	if state.IsNULL() {
		return vm.NULL
	}
	d := vm.PyDict_New()
	if !setItems(ts, d,
		n.typ, typ,
		n.asgi, asgi,
		n.httpVersion, version,
		n.server, server,
		n.client, web.Addr(r.RemoteAddr),
		n.scheme, scheme,
		n.rootPath, vm.PyUnicode_FromString(root),
		n.path, path,
		n.rawPath, vm.PyBytes_FromStringAndSize(root+rawPath(r.URL)),
		n.queryString, vm.PyBytes_FromStringAndSize(r.URL.RawQuery),
		n.headers, n.requestHeaders(r),
		n.state, state,
	) {
		return vm.NULL
	}
	return d
}

// rawPath returns the path as the client sent it. EscapedPath makes it anew
// when it has a byte that a path should have escaped, such as "|", and then
// loses the difference between "/" and "%2F".
func rawPath(u *url.URL) string {
	if u.RawPath != "" {
		if path, err := url.PathUnescape(u.RawPath); err == nil && path == u.Path {
			return u.RawPath
		}
	}
	return u.EscapedPath()
}

func setItems(ts *vm.ThreadState, d vm.Value, pairs ...vm.Value) bool {
	for i := 0; i < len(pairs); i += 2 {
		if vm.PyDict_SetItem(ts, d, pairs[i], pairs[i+1]) < 0 {
			return false
		}
	}
	return true
}

// requestHeaders returns the headers of r as a list of pairs of bytes,
// sorted by their names: net/http does not keep the order in which different
// names came. It keeps two headers apart, which are put back.
func (n *names) requestHeaders(r *http.Request) vm.Value {
	type header struct {
		name   headerName
		values []string
	}
	var few [24]header
	all := few[:0]
	count := 0
	for name, values := range r.Header {
		all = append(all, header{n.headerName(name), values})
		count += len(values)
	}
	host := [1]string{r.Host}
	if r.Host != "" {
		all = append(all, header{n.headerName("Host"), host[:]})
		count++
	}
	if len(r.TransferEncoding) > 0 {
		all = append(all, header{n.headerName("Transfer-Encoding"), r.TransferEncoding})
		count += len(r.TransferEncoding)
	}
	slices.SortFunc(all, func(a, b header) int { return strings.Compare(a.name.lower, b.name.lower) })
	list := make([]vm.Value, 0, count)
	for _, h := range all {
		for _, value := range h.values {
			list = append(list, vm.PyTuple_Pack(h.name.bytes, vm.PyBytes_FromStringAndSize(value)))
		}
	}
	return vm.PyList_Pack(list...)
}
