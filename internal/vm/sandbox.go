// orochi's allow-list sandbox: the files, network hosts and subprocesses
// that the Python code of an interpreter may reach (the root package's
// Options.Sandbox). CPython has nothing like it; it is enforced inside
// orochi's own code that touches the operating system, at each operation,
// and not with audit hooks, which some operations do not raise (os.stat)
// and whose path strings a symbolic link can change between the check and
// the use.
//
// The sandbox is the interpreter's (Interpreter.sandbox), set before its
// first Python code runs. Each checked point of the modules reads it once:
// an interpreter without a sandbox pays a nil check and nothing more. A
// subinterpreter made from a sandboxed interpreter shares its sandbox
// (Retain), which is immutable but for the addresses that allowed names
// resolved to (sandboxNet).
//
// What each part enforces, and where:
//   - files (sandbox_unix.go): the paths of posix, _io, sqlite3, ssl and
//     socket's AF_UNIX are resolved inside an entry with the openat and
//     O_NOFOLLOW walk of Go's os.Root, so that a symbolic link or ".."
//     cannot lead out of it, and a change to a file through a descriptor
//     needs a Write entry for the file's current path;
//   - SQLite (sqlite3sandbox.go, sqlite3sandbox_unix.go): the system
//     calls of SQLite's unix VFS are replaced, so that each file it opens,
//     makes, looks at or removes goes through the same walk, and an
//     authorizer that Python code cannot remove checks ATTACH and VACUUM
//     INTO and the pragmas that change the process;
//   - network (sandbox_net.go, sandbox_socket.go): the addresses of
//     socket's methods, the names that are resolved, and the families and
//     types of sockets;
//   - processes: Exec allows exec, system and fork_exec; the operations
//     that change the whole process (signals to processes, ids, limits,
//     the working directory, umask, the clock, the host name) are always
//     refused (sandboxForbid).
//
// Denials raise PermissionError: errno EACCES for what the allow-list
// refuses and EPERM for what is never allowed, with the path as filename
// where there is one, and a strerror that says the sandbox refused
// (sandboxErrnoFlag).

package vm

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
)

// SandboxConfig is the allow-list of a sandbox (the root package's
// Sandbox): the paths that may be read, those that may be written (and
// read), the hosts that may be reached, and whether subprocesses may be
// started.
type SandboxConfig struct {
	Read  []string
	Write []string
	Net   []string
	Exec  bool
	// FDs are descriptors of the host that the code may use
	// (sandbox_fds.go).
	FDs []int

	// The rest is for the orochi command (sandbox_command.go), whose
	// process runs one program.

	// Code are directories of which the code may import modules: it may
	// list them, ask about their files, and read the files whose names end
	// in .py or .pyc. The files of settings and secrets that lie beside a
	// program (.env) need a Read entry.
	Code []string
	// OwnProcess says that the process is the code's and not a host's: the
	// code may handle its signals, change its working directory and its
	// terminal, and end it (sandboxOwnProcess).
	OwnProcess bool
	// PrivateNames lets a Net entry that is a name without a wildcard, with
	// a port, lead to the addresses of private networks (sandboxLocal).
	PrivateNames bool
	// HostFiles are the contents of files that Go code of orochi reads for the
	// code, by the names that the command line gives them, and that the code
	// may not read itself (SandboxReadFile): the key of a server's certificate.
	HostFiles map[string][]byte
	// Refused, when it is not nil, is told what the sandbox refuses. Any
	// thread may call it, with or without the GIL.
	Refused func(SandboxRefusal)
}

// SandboxRefusal is an operation that a sandbox has refused
// (SandboxConfig.Refused).
type SandboxRefusal struct {
	Kind SandboxRefusalKind
	// What is the path, the name or address with the port, or "".
	What string
}

// SandboxRefusalKind is what an operation needed.
type SandboxRefusalKind int

const (
	SandboxRefusedRead  SandboxRefusalKind = iota // a Read entry for What
	SandboxRefusedWrite                           // a Write entry for What
	SandboxRefusedNet                             // a Net entry for What
	SandboxRefusedExec                            // Exec; What is the program, if it is known
	SandboxRefusedNever                           // nothing: a sandbox never allows it
)

// Sandbox is the resolved allow-list of an interpreter. Its methods are
// safe for concurrent use: the interpreters that share it run in parallel,
// and its file operations run without the GIL.
type Sandbox struct {
	files sandboxFiles
	net   sandboxNet
	fds   sandboxFds
	exec  bool
	own   bool // SandboxConfig.OwnProcess
	// hostFiles is SandboxConfig.HostFiles.
	hostFiles map[string][]byte
	// refused is SandboxConfig.Refused.
	refused func(SandboxRefusal)

	// refs counts the interpreters that use the sandbox (NewSandbox's
	// caller and the subinterpreters that Retain it). The last Release
	// closes its directories.
	refs atomic.Int32

	// record is for tests: it takes the place of the system calls of
	// fcntl.fcntl, fcntl.ioctl and the mmap module, which then fail
	// (sandboxRecords).
	record func(command uint64)
}

// NewSandbox resolves cfg: each Read and Write entry is made absolute,
// its symbolic links evaluated, and opened; each Net entry is parsed. It
// fails for an entry that does not exist or cannot be parsed, and on a
// platform where a part of the sandbox is not implemented.
func NewSandbox(cfg SandboxConfig) (*Sandbox, error) {
	sb := &Sandbox{exec: cfg.Exec, own: cfg.OwnProcess, hostFiles: cfg.HostFiles, refused: cfg.Refused}
	sb.net.private = cfg.PrivateNames
	sb.fds.m = make(map[int]*sandboxFd)
	made := false
	defer func() {
		if !made { // also after a panic
			sb.files.close()
		}
	}()
	for _, fd := range cfg.FDs {
		if err := sbValidFd(fd); err != nil {
			return nil, fmt.Errorf("orochi: sandbox descriptor %d: %w", fd, err)
		}
		sb.fds.addShared(fd)
	}
	if err := sb.files.init(cfg.Code, cfg.Read, cfg.Write); err != nil {
		return nil, err
	}
	if err := sb.net.init(cfg.Net); err != nil {
		return nil, err
	}
	sb.refs.Store(1)
	sandboxMade.Store(true)
	made = true
	return sb, nil
}

// sandboxMade is set once the process has made a sandbox: the hooks that every
// interpreter passes through (SQLite's system calls, sqlite3sandbox_unix.go)
// look for the caller's sandbox only then. It stays set after the last Release:
// a thread of the interpreter can still be in SQLite.
var sandboxMade atomic.Bool

// sandboxSQLiteDenial is a refusal of the sandbox's SQLite authorizer
// (sqlite3sandbox.go), which the error of the statement reports.
type sandboxSQLiteDenial struct {
	err  error
	name string // the file, or ""
}

// Retain adds a user of sb: a subinterpreter made from an interpreter
// with this sandbox shares it, and calls Release when it ends.
func (sb *Sandbox) Retain() { sb.refs.Add(1) }

// Release ends a use of sb; the last closes its directories and the
// descriptors that the code left open, which the process of the host would
// keep for good. An operation still in progress keeps them open until it
// ends, and any later one is refused, but for those of SQLite in the threads
// that it is still in (run_keep_files).
func (sb *Sandbox) Release() {
	if sb.refs.Add(-1) == 0 {
		defer sb.fds.closeAll()
		sb.files.close()
	}
}

// sandboxErrnoFlag marks an errno that the sandbox set (ts.errno): the
// OSError that PyErr_SetFromErrnoWithFilenameObjects raises for it has
// the errno without the flag and says that the sandbox refused. No
// positive errno of the operating system has this bit, so a comparison
// with one (EINTR, ENOENT) fails, as it should; a negative one, which
// glibc's getlogin sets, has it and is not the sandbox's.
const sandboxErrnoFlag = 1 << 24

// sandboxDenial is the error of an operation that the sandbox refuses:
// EACCES for what the allow-list does not cover, EPERM for what is never
// allowed. posix_errno turns it into its errno with sandboxErrnoFlag.
type sandboxDenial syscall.Errno

func (e sandboxDenial) Error() string { return sandboxStrerror(int(e)) }

// Is makes errors.Is(err, fs.ErrPermission) and the like hold for a
// denial, as for the errno of the operating system.
func (e sandboxDenial) Is(target error) bool { return syscall.Errno(e).Is(target) }

var (
	// errSandboxDenied is the denial of the allow-list.
	errSandboxDenied error = sandboxDenial(syscall.EACCES)
	// errSandboxForbidden is the denial of what is never allowed.
	errSandboxForbidden error = sandboxDenial(syscall.EPERM)
)

// sandboxStrerror is the strerror of an errno of the sandbox.
func sandboxStrerror(errno int) string {
	switch errno {
	case int(syscall.EPERM):
		return "Operation not permitted by the sandbox"
	case int(syscall.EBADF):
		return "Bad file descriptor: not a descriptor of the sandbox"
	}
	return "Permission denied by the sandbox"
}

// GrantStdio puts the standard streams of the interpreter in the table of
// descriptors of sb when they are the host's descriptors (*os.File), as
// create_stdio opens them: they are the code's to use, and the host's. In a
// process that is the code's own (sandboxOwnProcess) they are its own: it may
// close them, and put other files in their place (dup2).
func (sb *Sandbox) GrantStdio(streams ...any) {
	for _, f := range streams {
		if file, ok := f.(*os.File); ok && file != nil {
			if sb.own {
				sb.fds.add(int(file.Fd()))
			} else {
				sb.fds.addShared(int(file.Fd()))
			}
		}
	}
}

// GrantFiles makes the descriptors fds the code's to use, as those that it
// opens: another program gave them to the process for the code.
func (sb *Sandbox) GrantFiles(fds []int) {
	for _, fd := range fds {
		sb.fds.add(fd)
	}
}

// sandboxErrno returns the errno of err with sandboxErrnoFlag when the
// sandbox refused, as posix_errno does.
func sandboxErrno(err error) (int, bool) {
	var d sandboxDenial
	if errors.As(err, &d) {
		return int(d) | sandboxErrnoFlag, true
	}
	return 0, false
}

// sandboxRaise raises the PermissionError of err, a denial of the
// sandbox, with the file name filename (NULL for none), and returns NULL.
// Another error of a check (a walk's ENOENT) raises its OSError.
func sandboxRaise(ts *ThreadState, err error, filename Value) Value {
	errno, ok := sandboxErrno(err)
	if !ok {
		var en syscall.Errno
		if errors.As(err, &en) {
			errno = int(en)
		} else {
			errno = int(syscall.EACCES) | sandboxErrnoFlag
		}
	}
	return PyErr_SetFromErrnoWithFilenameObjects(ts, PyExc_OSError, errno, filename, NULL)
}

// sandboxForbid raises the PermissionError (EPERM) of an operation that a
// sandboxed interpreter never allows, and returns NULL.
func sandboxForbid(ts *ThreadState) Value {
	ts.interp.sandbox.note(SandboxRefusedNever, "")
	return sandboxRaise(ts, errSandboxForbidden, NULL)
}

// sandboxOwnProcess reports whether the sandbox of the interpreter of ts, if
// it has one, leaves the code what concerns its process alone: the actions of
// its signals, its timers, its working directory, its umask and its end. It
// does when no host shares the process (SandboxConfig.OwnProcess): the worst
// that the code can do with these is to end itself. What reaches other
// processes, the terminal's session or the machine stays refused.
func sandboxOwnProcess(ts *ThreadState) bool {
	sb := ts.interp.sandbox
	return sb == nil || sb.own
}

// sandboxDeniesKill raises the PermissionError (EPERM) of a signal to the
// process pid (0 and the negative numbers are groups) that the sandbox of ts,
// if it has one, refuses. The processes are the host's, but for a process that
// is the code's (sandboxOwnProcess): it may signal itself. With Exec it may
// signal others, as it could start /bin/kill, and must end the programs that it
// has started (Popen.terminate): how far that reaches is the operating
// system's to confine, as it is for those programs.
func sandboxDeniesKill(ts *ThreadState, pid int) bool {
	sb := ts.interp.sandbox
	if sb == nil || sb.own && (sb.exec || pid == os.Getpid()) {
		return false
	}
	sandboxForbid(ts)
	return true
}

// note tells SandboxConfig.Refused of a refusal.
func (sb *Sandbox) note(kind SandboxRefusalKind, what string) {
	if sb != nil && sb.refused != nil {
		sb.refused(SandboxRefusal{Kind: kind, What: what})
	}
}

// sandboxNoted is a denial that note has told of, so that a check around the
// one that refused does not tell of it again.
type sandboxNoted struct{ error }

func (e sandboxNoted) Unwrap() error { return e.error }

// sandboxDeniesFlags reports whether flags, an argument of a system call,
// has a bit that is not one of known, which a sandbox does not let through:
// it raises the PermissionError then. Without a sandbox the system decides.
func sandboxDeniesFlags(ts *ThreadState, flags, known int) bool {
	return ts.interp.sandbox != nil && sandboxDeniesTheFlags(ts, flags, known)
}

// sandboxDeniesTheFlags is sandboxDeniesFlags in a sandbox.
func sandboxDeniesTheFlags(ts *ThreadState, flags, known int) bool {
	if flags&^known != 0 {
		sandboxForbid(ts)
		return true
	}
	return sandboxRecordsValue(ts, flags)
}

// sandboxDeniesValue reports whether value, an argument of a system call, is
// not one of known, which a sandbox does not let through: it raises the
// PermissionError then. Without a sandbox the system decides.
func sandboxDeniesValue(ts *ThreadState, value int, known ...int) bool {
	return ts.interp.sandbox != nil && sandboxDeniesTheValue(ts, value, known)
}

// sandboxDeniesTheValue is sandboxDeniesValue in a sandbox.
func sandboxDeniesTheValue(ts *ThreadState, value int, known []int) bool {
	if !slices.Contains(known, value) {
		sandboxForbid(ts)
		return true
	}
	return sandboxRecordsValue(ts, value)
}

// sandboxRecordsValue is sandboxRecords for an argument that the checks let
// through: it raises the OSError of EINVAL when a test records it.
func sandboxRecordsValue(ts *ThreadState, value int) bool {
	if !sandboxRecords(ts, uint64(value)) {
		return false
	}
	PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	return true
}

// posix_COPYFILE_DATA is <copyfile.h>'s COPYFILE_DATA (posix._COPYFILE_DATA):
// a copy of the data only, which _fcopyfile makes without the metadata.
const posix_COPYFILE_DATA = 1 << 3

// The other flags of _fcopyfile that the module has names for
// (posix._COPYFILE_ACL, _COPYFILE_STAT and _COPYFILE_XATTR).
const (
	posix_COPYFILE_ACL   = 1 << 0
	posix_COPYFILE_STAT  = 1 << 1
	posix_COPYFILE_XATTR = 1 << 2
)

// sandbox_at_functions are the *at functions of posix._have_functions,
// which an interpreter with a sandbox does not have: os.supports_dir_fd is
// empty, and dir_fd raises NotImplementedError (dir_fd_converter).
var sandbox_at_functions = map[string]bool{
	"HAVE_FACCESSAT":  true,
	"HAVE_FCHMODAT":   true,
	"HAVE_FCHOWNAT":   true,
	"HAVE_FSTATAT":    true,
	"HAVE_FUTIMESAT":  true,
	"HAVE_LINKAT":     true,
	"HAVE_MKDIRAT":    true,
	"HAVE_MKFIFOAT":   true,
	"HAVE_MKNODAT":    true,
	"HAVE_OPENAT":     true,
	"HAVE_READLINKAT": true,
	"HAVE_RENAMEAT":   true,
	"HAVE_SYMLINKAT":  true,
	"HAVE_UNLINKAT":   true,
	"HAVE_UTIMENSAT":  true,
}

// sandboxReadFile reads the file at path as os.ReadFile does, in the
// sandbox of the interpreter of ts when it has one (a Read entry): only a
// regular file then. It releases the GIL while it reads.
func sandboxReadFile(ts *ThreadState, path string) ([]byte, error) {
	if data, err, ours := programReadFile(ts, path); ours { // program_files.go
		return data, err
	}
	sb := ts.interp.sandbox
	if sb == nil {
		return read_file(ts, path)
	}
	_save := PyEval_SaveThread(ts)
	defer PyEval_RestoreThread(_save)
	return sb.readFile(path)
}

// readSourceFile is sandboxReadFile for the source lines of SyntaxErrors,
// which name any file. On the thread of a Run that can be cancelled it reads
// regular files only: the exception is made after the cancellation too, when
// nothing interrupts a wait at once.
func readSourceFile(ts *ThreadState, path string) ([]byte, error) {
	if ts.cancel == nil {
		return sandboxReadFile(ts, path)
	}
	_save := PyEval_SaveThread(ts)
	defer PyEval_RestoreThread(_save)
	return readRegularFile(ts, path, math.MaxInt64-1)
}

// The classes of the fcntl commands and ioctl requests in a sandbox
// (sandboxFcntl, sandboxIoctl).
const (
	sbFdForbidden = iota // never, as every command that the sandbox does not know
	sbFdAllowed          // the descriptor's own state, a query or a lock
	sbFdChange           // a change of the file: a Write entry for its path
)

// sbCommand is what a sandbox knows of an fcntl command or an ioctl request;
// the zero value stands for those that it does not know.
type sbCommand struct {
	class int
	// arg is the size of the argument, or sbArgNumber or sbArgFd.
	arg int
}

const (
	sbArgNumber = -1 // a number, or nothing
	sbArgFd     = -2 // the number of a second descriptor
)

// sandboxRecords reports whether a test records the command of fcntl or
// ioctl, the flags or the advice for mmap, msync or madvise, or the flags or
// the option of another call, instead of the system call, which no unknown
// one must reach.
func sandboxRecords(ts *ThreadState, command uint64) bool {
	sb := ts.interp.sandbox
	if sb == nil || sb.record == nil {
		return false
	}
	sb.record(command)
	ts.errno = int(syscall.EINVAL)
	return true
}

// sandboxDeniesFdChange raises the PermissionError of a change of a file
// through the descriptor fd and returns true when the interpreter of ts
// has a sandbox that refuses it (CheckFdChange), or a sandbox and class
// sbFdForbidden; it returns false when the change is allowed. class is
// sbFdChange, or the class of an fcntl command or ioctl request.
func sandboxDeniesFdChange(ts *ThreadState, fd int, class int) bool {
	sb := ts.interp.sandbox
	if sb == nil || class == sbFdAllowed {
		return false
	}
	if class != sbFdChange {
		sandboxForbid(ts)
		return true
	}
	if sb.own && sb.fds.has(fd) && descriptorIsTerminal(fd) {
		// orochi: the terminal that the program was started in, which the
		// prompt and getpass set, or one that it has made (openpty).
		// TIOCSTI and the change of the process group are of sbFdForbidden.
		return false
	}
	_save := PyEval_SaveThread(ts)
	err := sb.CheckFdChange(fd)
	PyEval_RestoreThread(_save)
	if err != nil {
		sandboxRaise(ts, err, NULL)
		return true
	}
	return false
}

// SandboxRefuses raises the PermissionError (EPERM) of an operation that a
// sandboxed interpreter never allows, and returns true, when the
// interpreter of ts has a sandbox: for the built-in modules of other
// packages that reach the system without these checks (the installer of
// the orochi command).
func SandboxRefuses(ts *ThreadState) bool {
	if ts.interp.sandbox == nil {
		return false
	}
	sandboxForbid(ts)
	return true
}

// sandboxDeniesExec raises the PermissionError of a subprocess, an exec or
// a wait for a child when the interpreter of ts has a sandbox without
// Exec, and returns true; it returns false when they are allowed. A wait
// is refused with them: an interpreter without children would reap the
// host's.
func sandboxDeniesExec(ts *ThreadState, filename Value) bool {
	if sb := ts.interp.sandbox; sb != nil && !sb.exec {
		sb.note(SandboxRefusedExec, sandboxProgramName(filename))
		sandboxRaise(ts, errSandboxDenied, filename)
		return true
	}
	return false
}

// sandboxProgramName is filename, that of a program, when it is a str or a
// bytes object.
func sandboxProgramName(filename Value) string {
	switch {
	case filename.IsNULL():
	case PyUnicode_Check(filename):
		return PyUnicode_AsUTF8(asStr(filename))
	case PyBytes_Check(filename):
		return PyBytes_AS_STRING(filename)
	}
	return ""
}

// sandboxDeniesPid raises the PermissionError (EPERM) of a question about
// the process pid when the interpreter of ts has a sandbox without Exec,
// and returns true; it returns false when it is allowed. Without Exec the
// code may only ask about its own process, by pid 0 or by number: the
// answer for another number, or its error, tells which processes the host
// runs.
func sandboxDeniesPid(ts *ThreadState, pid int) bool {
	if sb := ts.interp.sandbox; sb != nil && !sb.exec && pid != 0 && pid != os.Getpid() {
		sandboxForbid(ts)
		return true
	}
	return false
}

// sandboxEntryError is the error of an entry that NewSandbox cannot use.
func sandboxEntryError(kind, entry string, err error) error {
	return fmt.Errorf("orochi: sandbox %s entry %q: %w", kind, entry, err)
}

// readCache reads the file name of the embedded standard library's
// bytecode cache, the host's directory dir (_embedded_cache_read). The
// code of the interpreter can call that function with any name: only the
// files below dir are read, without leaving it. (Writing the cache is
// refused: other interpreters run what it holds.)
func (sb *Sandbox) readCache(dir, name string) ([]byte, error) {
	if dir == "" || !strings.HasPrefix(name, dir+string(filepath.Separator)) {
		return nil, errSandboxDenied
	}
	rel := name[len(dir)+1:]
	if !filepath.IsLocal(rel) {
		return nil, errSandboxDenied
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.ReadFile(rel)
}
