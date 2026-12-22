package asgi

import (
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/internal/web"
)

// names are the strings and other constants of an interpreter that the
// messages of ASGI are made of, so that a request makes none of them.
type names struct {
	// The keys of scopes and messages.
	typ, asgi, version, specVersion, httpVersion, server, client, scheme, method, rootPath, path, rawPath,
	queryString, headers, state, extensions, subprotocols, status, body, moreBody, trailers, moreTrailers,
	text, bytes, code, reason, subprotocol vm.Value

	// Their values.
	http, https, ws, wss, websocket, http10, http11, http2,
	httpRequest, httpDisconnect, wsConnect, wsReceive, wsDisconnect,
	trailersExt, wsResponseExt vm.Value

	// Names of attributes.
	done, setResult, throw, createTask vm.Value

	empty      vm.Value // ()
	emptyBytes vm.Value
	kwLoop     *vm.TupleObject // ("loop",), whose value is in args
	kwTask     *vm.TupleObject // ("loop", "context", "eager_start")
	kwContext  *vm.TupleObject // ("context",)

	httpASGI, wsASGI vm.Value // scope["asgi"], to be copied

	methods map[string]vm.Value // the methods of requests
	header  map[string]headerName
}

// headerName is the name of a header of requests in lower case.
type headerName struct {
	lower string
	bytes vm.Value
}

// The versions of the specifications (scope["asgi"]).
const (
	asgiVersion = "3.0"
	httpSpec    = "2.5"
	wsSpec      = "2.5"
)

// maxHeaderNames is the number of header names that names.header keeps:
// clients can send any.
const maxHeaderNames = 256

// init makes the names in the interpreter of ts. It returns false with an
// exception set on failure.
func (n *names) init(ts *vm.ThreadState) bool {
	for text, v := range map[string]*vm.Value{
		"type": &n.typ, "asgi": &n.asgi, "version": &n.version, "spec_version": &n.specVersion,
		"http_version": &n.httpVersion, "server": &n.server, "client": &n.client, "scheme": &n.scheme,
		"method": &n.method, "root_path": &n.rootPath, "path": &n.path, "raw_path": &n.rawPath,
		"query_string": &n.queryString, "headers": &n.headers, "state": &n.state, "extensions": &n.extensions,
		"subprotocols": &n.subprotocols, "status": &n.status, "body": &n.body, "more_body": &n.moreBody,
		"trailers": &n.trailers, "more_trailers": &n.moreTrailers, "text": &n.text, "bytes": &n.bytes,
		"code": &n.code, "reason": &n.reason, "subprotocol": &n.subprotocol,
		"http": &n.http, "https": &n.https, "ws": &n.ws, "wss": &n.wss, "websocket": &n.websocket,
		"1.0": &n.http10, "1.1": &n.http11, "2": &n.http2,
		"http.request": &n.httpRequest, "http.disconnect": &n.httpDisconnect,
		"websocket.connect": &n.wsConnect, "websocket.receive": &n.wsReceive, "websocket.disconnect": &n.wsDisconnect,
		"http.response.trailers": &n.trailersExt, "websocket.http.response": &n.wsResponseExt,
		"done": &n.done, "set_result": &n.setResult, "throw": &n.throw, "create_task": &n.createTask,
	} {
		*v = intern(ts, text)
	}
	n.empty = vm.PyTuple_Pack()
	n.emptyBytes = vm.PyBytes_FromStringAndSize("")
	n.kwLoop = vm.ObjectOf[vm.TupleObject](vm.PyTuple_Pack(intern(ts, "loop")))
	n.kwTask = vm.ObjectOf[vm.TupleObject](vm.PyTuple_Pack(intern(ts, "loop"), intern(ts, "context"), intern(ts, "eager_start")))
	n.kwContext = vm.ObjectOf[vm.TupleObject](vm.PyTuple_Pack(intern(ts, "context")))
	n.methods = make(map[string]vm.Value)
	for _, m := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "CONNECT", "TRACE"} {
		n.methods[m] = intern(ts, m)
	}
	n.header = make(map[string]headerName)
	n.httpASGI = n.versions(ts, httpSpec)
	n.wsASGI = n.versions(ts, wsSpec)
	return !n.httpASGI.IsNULL() && !n.wsASGI.IsNULL()
}

func (n *names) versions(ts *vm.ThreadState, spec string) vm.Value {
	d := vm.PyDict_New()
	if vm.PyDict_SetItem(ts, d, n.version, intern(ts, asgiVersion)) < 0 ||
		vm.PyDict_SetItem(ts, d, n.specVersion, intern(ts, spec)) < 0 {
		return vm.NULL
	}
	return d
}

func intern(ts *vm.ThreadState, s string) vm.Value {
	return vm.ValueOf(vm.PyUnicode_InternFromString(ts, s))
}

// headerName returns the header name of net/http in lower case.
func (n *names) headerName(name string) headerName {
	if h, ok := n.header[name]; ok {
		return h
	}
	lower := web.LowerName(name)
	h := headerName{lower, vm.PyBytes_FromStringAndSize(lower)}
	if len(n.header) < maxHeaderNames {
		n.header[name] = h
	}
	return h
}
