package orochi

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"strconv"
	"syscall"

	"github.com/i2y/orochi/internal/vm"
)

// Permissions are what the Python code of an interpreter may reach
// (Options.Sandbox), for the Go functions that it calls. The sandbox checks
// Python code only: a Go function that opens a file or a connection which the
// code has named asks here.
//
//	func load(t *orochi.Thread, path string) ([]byte, error) {
//		f, err := t.Permissions().Open(path)
//		if err != nil {
//			return nil, err // PermissionError in Python, as from open(path)
//		}
//		defer f.Close()
//		return io.ReadAll(f)
//	}
//
// Thread.Permissions returns them. They need no Thread and no GIL: any number of
// goroutines may use them at once, also inside Thread.Detach and after the call.
// Without a sandbox they allow everything. Those of a sandbox refuse everything once
// its interpreter is closed.
//
// Open, OpenFile and DialContext open in the sandbox themselves, which is the safe
// way: between a check (MayRead, MayWrite, MayConnect) and an open of your own,
// the Python code can put another file or a link in the place of the one that was
// checked, and a name can get another address.
//
// The errors of files, and the refusals, are raised as the exceptions of Python's
// own open and connect when a Go function returns them: PermissionError with
// errno, strerror and filename, FileNotFoundError and so on. One that an error of
// yours wraps keeps the type, with the message of the whole error, as that of an
// ErrorType does. errors.Is(err, PermissionError) and errors.Is(err,
// fs.ErrPermission) report a refusal, which a file that the system refuses is too.
type Permissions struct {
	sandbox *vm.Sandbox // nil: everything is allowed
}

// Permissions returns what the code of the interpreter of t may reach.
func (t *Thread) Permissions() *Permissions {
	t.check()
	return &Permissions{sandbox: vm.PyThreadState_Sandbox(t.ts)}
}

// MayRead returns nil when the Python code may read the file or list the directory
// at path, and otherwise the error that its open would raise. Links are followed,
// and a relative path starts at the working directory of the process, as for open.
// It is nil for a file that is not there in a directory that may be read.
func (p *Permissions) MayRead(path string) error { return p.may(path, false) }

// MayWrite returns nil when the Python code may write or create the file at path,
// and otherwise the error that its open would raise. The directories that are to
// hold the file need not be there. It follows a link at the end of path, as a write
// does: to remove or rename what has the name path, ask for its directory.
func (p *Permissions) MayWrite(path string) error { return p.may(path, true) }

func (p *Permissions) may(path string, write bool) error {
	if p.sandbox == nil {
		return nil
	}
	return newFileError(p.sandbox.CheckPath(path, write), "open", path)
}

// Open is OpenFile for reading. It opens directories too (os.File.ReadDir).
func (p *Permissions) Open(path string) (*os.File, error) { return p.OpenFile(path, os.O_RDONLY, 0) }

// OpenFile is os.OpenFile for a file that the Python code may open so. The file is
// that of the caller, and the Python code cannot use its descriptor. Of perm only
// the permission bits count.
func (p *Permissions) OpenFile(path string, flag int, perm fs.FileMode) (*os.File, error) {
	if p.sandbox == nil {
		f, err := os.OpenFile(path, flag, perm.Perm())
		if err != nil {
			return nil, newFileError(err, "open", path)
		}
		return f, nil
	}
	fd, err := p.sandbox.Open(path, flag|syscall.O_CLOEXEC, uint32(perm.Perm()))
	if err != nil {
		return nil, newFileError(err, "open", path)
	}
	return os.NewFile(uintptr(fd), path), nil
}

// MayConnect returns nil when the Python code may connect to address, "host:port"
// as for net.Dial, and otherwise a refusal. It looks no name up: for a name, nil
// means that the code may look it up and that an entry of Sandbox.Net allows the
// port. Whether the address that the name has may be reached shows when the
// connection is made, with DialContext.
func (p *Permissions) MayConnect(address string) error {
	if p.sandbox == nil {
		return nil
	}
	host, port, err := splitAddress(address)
	if err != nil {
		return err
	}
	return newFileError(p.sandbox.CheckHost(host, port), "connect", address)
}

// DialContext is the DialContext of a net.Dialer, for TCP and UDP, that connects only
// where the Python code may: it checks the name before it is looked up, and the
// address that it leads to right before the connection. It fits http.Transport:
//
//	client := &http.Client{Transport: &http.Transport{DialContext: t.Permissions().DialContext}}
//
// Without a sandbox it takes every network. An error that is no refusal is that of
// the net package, and raised as RuntimeError.
func (p *Permissions) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	var d net.Dialer
	if p.sandbox == nil {
		return d.DialContext(ctx, network, address)
	}
	switch network {
	case "tcp", "tcp4", "tcp6", "udp", "udp4", "udp6":
	default:
		return nil, &net.OpError{Op: "dial", Net: network, Err: errors.New("a sandbox allows only tcp and udp")}
	}
	host, port, err := splitAddress(address)
	if err != nil {
		return nil, err
	}
	name := ""
	if _, err := netip.ParseAddr(host); err != nil && host != "" {
		name = host
		if err := p.MayConnect(address); err != nil {
			return nil, err
		}
	}
	d.ControlContext = func(_ context.Context, _, at string, _ syscall.RawConn) error {
		addr, err := netip.ParseAddrPort(at)
		if err != nil {
			return err
		}
		return newFileError(p.sandbox.CheckDial(name, addr.Addr(), int(addr.Port())), "connect", at)
	}
	conn, err := d.DialContext(ctx, network, net.JoinHostPort(host, strconv.Itoa(port)))
	if refused, ok := errors.AsType[*fileError](err); ok {
		return nil, refused
	}
	return conn, err
}

// splitAddress splits "host:port", whose port may be the name of a service.
func splitAddress(address string) (host string, port int, err error) {
	host, service, err := net.SplitHostPort(address)
	if err != nil {
		return "", 0, err
	}
	port, err = net.LookupPort("tcp", service)
	return host, port, err
}

// fileError is an error of Permissions: a refusal of the sandbox or an error of the
// system. raiseHostError raises it as the OSError that Python's own operation
// raises. The path of the error is a path, or the address of a connection.
type fileError struct{ err *fs.PathError }

// newFileError returns err, if it is not nil, as a *fileError.
func newFileError(err error, op, path string) error {
	if err == nil {
		return nil
	}
	if e, ok := err.(*fs.PathError); ok {
		err = e.Err
	}
	return &fileError{&fs.PathError{Op: op, Path: path, Err: err}}
}

func (e *fileError) Error() string { return e.err.Error() }

func (e *fileError) Unwrap() error { return e.err }

// Is makes errors.Is(err, PermissionError) and the like hold, as for the errors of
// an ErrorType.
func (e *fileError) Is(target error) bool { return e.errorType().Is(target) }

// errorType makes *fileError an errorOfType, for an error that wraps one.
func (e *fileError) errorType() *ErrorType {
	switch {
	case errors.Is(e.err, fs.ErrPermission):
		return PermissionError
	case errors.Is(e.err, fs.ErrNotExist):
		return FileNotFoundError
	case errors.Is(e.err, fs.ErrExist):
		return FileExistsError
	}
	return OSError
}
