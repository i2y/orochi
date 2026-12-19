package orochi

import "github.com/i2y/orochi/internal/vm"

// Sandbox is an allow-list of the files, network hosts and subprocesses
// that the Python code of an interpreter may reach (Options.Sandbox), as
// Deno's --allow-read, --allow-write, --allow-net and --allow-run are. It
// is enforced inside orochi's own code that touches the operating system:
// posix, _io, socket, ssl, sqlite3, subprocess and the operations that
// change the whole process. An operation it refuses raises PermissionError
// (errno EACCES, or EPERM for what is never allowed) whose strerror says
// that the sandbox refused. See docs/go-api.md, "Sandbox", for each rule
// and for what it does not cover.
//
// New resolves each Read and Write entry once (absolute, with its
// symbolic links evaluated) and fails for an entry that does not exist,
// for a Net entry it cannot parse, and on a platform where the sandbox is
// not implemented (Windows): it never runs code with a sandbox that it
// does not enforce.
type Sandbox struct {
	// Read are the files and directories (with their trees) that the code
	// may read.
	Read []string
	// Write are the files and directories that the code may write;
	// writing implies reading. Where a path is under several entries,
	// the longest decides: Write: /data with Read: /data/ro makes
	// /data/ro read-only.
	Write []string
	// Net are the hosts that the code may reach: "host", "host:port",
	// "*.example.com" (its subdomains), "ip", "ip:port", "[ipv6]:port",
	// "cidr" and "cidr:port". A port restricts the entry to it. A name
	// entry allows the addresses that the name resolves to when they are
	// global, as Python's ipaddress says (is_global, and not
	// is_multicast): an address of the loopback interface or of a
	// private, link-local or other special network needs an entry of its
	// own, such as "127.0.0.1:8080", so that a name cannot lead the code
	// to a local service or to the metadata service of a cloud.
	Net []string
	// Exec allows subprocesses and exec. A child process is outside the
	// sandbox.
	Exec bool
	// FDs are descriptors of the process that the code may use, besides
	// those that it opens and the standard streams when they are
	// descriptors (Options.Stdin, Stdout and Stderr nil or *os.File): a
	// pipe or a socket to the host, for example. The code may use no other
	// descriptor of the process: any other number is, for it, a
	// descriptor that is not open (EBADF). The host keeps these: when the
	// code closes one, it only stops using it, and it cannot dup2 another
	// descriptor over one.
	FDs []int
}

// newSandbox resolves s for an interpreter.
func newSandbox(s *Sandbox) (*vm.Sandbox, error) {
	if s == nil {
		return nil, nil
	}
	return vm.NewSandbox(vm.SandboxConfig{
		Read:  append([]string(nil), s.Read...),
		Write: append([]string(nil), s.Write...),
		Net:   append([]string(nil), s.Net...),
		Exec:  s.Exec,
		FDs:   append([]int(nil), s.FDs...),
	})
}
