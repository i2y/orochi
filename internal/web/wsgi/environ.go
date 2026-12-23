package wsgi

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/internal/web"
)

// names are the strings and other constants of an interpreter that requests
// need. After init they do not change, but header, which the GIL guards.
type names struct {
	requestMethod, pathInfo, queryString, requestURI, serverProtocol, serverName, serverPort, remoteAddr, remotePort,
	contentType, contentLength, httpHost, urlScheme, input, errors, close vm.Value

	base    vm.Value            // what all environ dicts begin with
	empty   vm.Value            // ""
	header  map[string]vm.Value // canonical names of net/http to HTTP_ names
	methods map[string]vm.Value
}

// maxHeaderNames is the number of header names that names.header keeps:
// clients can send any.
const maxHeaderNames = 256

func (n *names) init(ts *vm.ThreadState, cfg *Config, fileWrapper vm.Value) bool {
	for text, v := range map[string]*vm.Value{
		"REQUEST_METHOD": &n.requestMethod, "PATH_INFO": &n.pathInfo, "QUERY_STRING": &n.queryString,
		"REQUEST_URI": &n.requestURI, "SERVER_PROTOCOL": &n.serverProtocol, "SERVER_NAME": &n.serverName,
		"SERVER_PORT": &n.serverPort, "REMOTE_ADDR": &n.remoteAddr, "REMOTE_PORT": &n.remotePort,
		"CONTENT_TYPE": &n.contentType, "CONTENT_LENGTH": &n.contentLength, "HTTP_HOST": &n.httpHost,
		"wsgi.url_scheme": &n.urlScheme, "wsgi.input": &n.input, "wsgi.errors": &n.errors,
		"close": &n.close, "": &n.empty,
	} {
		*v = web.Intern(ts, text)
	}
	n.header = make(map[string]vm.Value)
	n.methods = make(map[string]vm.Value)
	for _, m := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		n.methods[m] = web.Intern(ts, m)
	}
	n.base = vm.PyDict_New()
	for key, value := range map[string]vm.Value{
		"wsgi.version":          vm.PyTuple_Pack(vm.PyLong_FromLong(1), vm.PyLong_FromLong(0)),
		"wsgi.multithread":      vm.PyBool_FromLong(cfg.Threads > 1),
		"wsgi.multiprocess":     vm.PyBool_FromLong(cfg.Interpreters > 1),
		"wsgi.run_once":         vm.Py_False,
		"wsgi.file_wrapper":     fileWrapper,
		"wsgi.input_terminated": vm.Py_True, // net/http ends the body itself
		"SERVER_SOFTWARE":       web.Intern(ts, "orochi"),
		"SCRIPT_NAME":           latin1(ts, cfg.ScriptName),
	} {
		if value.IsNULL() || vm.PyDict_SetItem(ts, n.base, web.Intern(ts, key), value) < 0 {
			return false
		}
	}
	return true
}

// latin1 returns the native string of the bytes s (PEP 3333, "Unicode
// Issues").
func latin1(ts *vm.ThreadState, s string) vm.Value {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return vm.PyUnicode_DecodeLatin1(ts, s, vm.Cstr("strict"))
		}
	}
	return vm.PyUnicode_FromString(s)
}

// environ returns the environ of q.
func (q *request) environ(ts *vm.ThreadState) vm.Value {
	n, r := &q.w.names, q.r
	env := vm.PyDict_Copy(ts, n.base)
	if env.IsNULL() {
		return vm.NULL
	}
	ok := true
	set := func(key, value vm.Value) {
		ok = ok && !value.IsNULL() && vm.PyDict_SetItem(ts, env, key, value) == 0
	}
	method, known := n.methods[r.Method]
	if !known {
		method = vm.PyUnicode_FromString(r.Method)
	}
	set(n.requestMethod, method)
	set(n.pathInfo, latin1(ts, r.URL.Path))
	set(n.queryString, latin1(ts, r.URL.RawQuery))
	set(n.requestURI, latin1(ts, r.RequestURI))
	set(n.serverProtocol, vm.PyUnicode_FromString(r.Proto))

	// These two are never empty (PEP 3333, "environ Variables").
	host, port := "localhost", "80"
	if addr, isAddr := r.Context().Value(http.LocalAddrContextKey).(net.Addr); isAddr {
		if h, p, err := net.SplitHostPort(addr.String()); err == nil {
			host, port = h, p
		}
	}
	set(n.serverName, vm.PyUnicode_FromString(host))
	set(n.serverPort, vm.PyUnicode_FromString(port))
	if h, p, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		set(n.remoteAddr, vm.PyUnicode_FromString(h))
		set(n.remotePort, vm.PyUnicode_FromString(p))
	} else {
		set(n.remoteAddr, n.empty)
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	set(n.urlScheme, vm.PyUnicode_FromString(scheme))
	set(n.input, vm.ValueOf(&q.input))
	if stderr := vm.PySys_GetObject(ts, "stderr"); !stderr.IsNULL() {
		set(n.errors, stderr)
	}

	if r.Host != "" {
		set(n.httpHost, latin1(ts, r.Host))
	}
	if r.ContentLength > 0 || r.ContentLength == 0 && r.Header["Content-Length"] != nil {
		set(n.contentLength, vm.PyUnicode_FromString(strconv.FormatInt(r.ContentLength, 10)))
	}
	if len(r.TransferEncoding) > 0 {
		set(n.headerName(ts, "Transfer-Encoding"), vm.PyUnicode_FromString(strings.Join(r.TransferEncoding, ",")))
	}
	for name, values := range r.Header {
		if name == "Content-Length" || len(values) == 0 {
			continue
		}
		if name == "Content-Type" {
			set(n.contentType, latin1(ts, values[0]))
			continue
		}
		key := n.headerName(ts, name)
		if key.IsNULL() {
			continue
		}
		value := values[0]
		if len(values) > 1 {
			separator := ","
			if name == "Cookie" {
				separator = "; " // RFC 9113, 8.2.3
			}
			value = strings.Join(values, separator)
		}
		set(key, latin1(ts, value))
	}
	if !ok {
		return vm.NULL
	}
	return env
}

// headerName returns the key for a header of net/http, or NULL for one that
// has none: an underscore in its name could make it pass for the header with
// a hyphen there, which a proxy may have set.
func (n *names) headerName(ts *vm.ThreadState, name string) vm.Value {
	if key, ok := n.header[name]; ok {
		return key
	}
	key := vm.NULL
	if !strings.Contains(name, "_") {
		key = web.Intern(ts, "HTTP_"+strings.ReplaceAll(strings.ToUpper(name), "-", "_"))
	}
	if len(n.header) < maxHeaderNames {
		n.header[name] = key
	}
	return key
}
