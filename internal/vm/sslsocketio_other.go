//go:build !darwin && !linux && !orochi_nossl

package vm

import "errors"

// Minimal socket-module stand-ins for platforms where socketmodule.go is
// not built. socket_get_state is nil there, so _wrap_socket rejects every
// object before touching a file descriptor.
type PySocketSockObject struct{ Object }

type socket_state struct{ sock_type *TypeObject }

func socket_get_state(ts *ThreadState) *socket_state { return nil }

// INVALID_SOCKET, get_sock_fd and socketObject answer sslengine.go, which
// asks for the socket of a connection: no connection has one here.
const INVALID_SOCKET = -1

func get_sock_fd(s *PySocketSockObject) int { return INVALID_SOCKET }

func (e *sslEngine) socketObject() (*PySocketSockObject, bool) { return nil, false }

var errSSLPumpRaised = errors.New("SSL socket pump error already raised")

// sslTestHookPumpWrite has no hook to call: no pump runs here.
func sslTestHookPumpWrite(e *sslEngine) {}

// Windows does not have orochi's socket module yet, so a socket-backed SSL
// object cannot be created there. This stub keeps _ssl itself portable.
func (e *sslEngine) waitForSocketOp(ts *ThreadState, op *sslPendingOp, watchInput, sends bool) (sslOpResult, bool) {
	PyErr_SetString(ts, PyExc_NotImplementedError, "socket-backed SSL is not supported on this platform")
	return sslOpResult{err: errSSLPumpRaised}, true
}

func (e *sslEngine) socketBlocks() bool { return false }
