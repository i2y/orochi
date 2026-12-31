//go:build darwin || linux

package orochi

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// The classes of the functions and methods of the built-in modules for the
// sandbox (docs/go-api.md). TestSandboxClasses fails for one that has
// none, and calls each one of a class the sandbox checks, in a sandbox, to
// show the refusal.

type sbClass int

const (
	sbPure      sbClass = iota // uses nothing outside the interpreter
	sbInfo                     // reads information about the system: allowed
	sbFDObject                 // uses the descriptors of its objects, or opens new ones: each use checked
	sbFD                       // takes a descriptor: one of the code's
	sbPathRead                 // names a file: a Read entry
	sbPathWrite                // names a file to change: a Write entry
	sbFDChange                 // changes the file of a descriptor: a Write entry for it
	sbNet                      // the network: a Net entry
	sbExec                     // subprocesses: Exec
	sbProcess                  // changes the whole process: never
)

var sbClassNames = [...]string{"pure", "info", "fd-object", "fd", "path-read", "path-write", "fd-change", "net", "exec", "process"}

func (c sbClass) String() string { return sbClassNames[c] }

// checked reports whether the sandbox checks the functions of class c.
func (c sbClass) checked() bool { return c >= sbFD }

// want is what a check of a function of class c prints.
func (c sbClass) want() string {
	switch c {
	case sbFD:
		return sbWantFD
	case sbProcess:
		return "PermissionError 1"
	}
	return "PermissionError 13"
}

// sbWantFD is what a function prints for a descriptor that is not the
// code's: EBADF, as for one that is not open.
const sbWantFD = "OSError 9"

// sbEntry classifies a function, a method, or all of a type or module.
// call is Python code that uses a function of a checked class as the
// sandbox refuses it, and want what it gives if not the refusal of the
// class. fd, for a function of another class that also takes a
// descriptor, uses it with HOST, a descriptor of the host, and fdWant is
// what it gives if not sbWantFD.
type sbEntry struct {
	class  sbClass
	call   string
	want   string
	fd     string
	fdWant string
}

// sandboxClassTable classifies everything: an entry for "module" or
// "module.Type" covers all of it unless a longer name has its own.
var sandboxClassTable = map[string]sbEntry{
	// Modules without access to the system.
	"_datetime":    {class: sbInfo}, // the clock and the local zone, as time's
	"_elementtree": {class: sbPure},
	"_abc":         {class: sbPure}, "_ast": {class: sbPure}, "_asyncio": {class: sbPure},
	"_bisect": {class: sbPure}, "_blake2": {class: sbPure}, "_bz2": {class: sbPure},
	"_codecs": {class: sbPure}, "_codecs_cn": {class: sbPure}, "_codecs_hk": {class: sbPure},
	"_codecs_iso2022": {class: sbPure}, "_codecs_jp": {class: sbPure}, "_codecs_kr": {class: sbPure},
	"_codecs_tw": {class: sbPure}, "_collections": {class: sbPure}, "_contextvars": {class: sbPure},
	"_csv": {class: sbPure}, "_decimal": {class: sbPure}, "_functools": {class: sbPure},
	"_hashlib": {class: sbPure}, "_heapq": {class: sbPure}, "_hmac": {class: sbPure}, "_imp": {class: sbPure},
	"_json": {class: sbPure}, "_lsprof": {class: sbPure}, "_lzma": {class: sbPure}, "_math_integer": {class: sbPure}, "_md5": {class: sbPure},
	"_missing_stdlib_info": {class: sbPure}, "_multibytecodec": {class: sbPure}, "_opcode": {class: sbPure}, "_operator": {class: sbPure},
	"_pickle": {class: sbPure}, "_queue": {class: sbPure}, "_random": {class: sbPure}, "_remote_debugging": {class: sbPure}, // reads no process
	"_sha1": {class: sbPure}, "_sha2": {class: sbPure}, "_sha3": {class: sbPure},
	"_sre": {class: sbPure}, "_stat": {class: sbPure}, "_statistics": {class: sbPure},
	"_string": {class: sbPure}, "_struct": {class: sbPure}, "_suggestions": {class: sbPure},
	"_symtable": {class: sbPure}, "_sysconfig": {class: sbPure}, "_tokenize": {class: sbPure}, "_tracemalloc": {class: sbPure},
	"_types":  {class: sbPure},
	"_typing": {class: sbPure}, "_warnings": {class: sbPure}, "_weakref": {class: sbPure}, "_zstd": {class: sbPure},
	"array": {class: sbPure}, "atexit": {class: sbPure}, "binascii": {class: sbPure},
	"cmath": {class: sbPure}, "errno": {class: sbPure}, "gc": {class: sbPure},
	"itertools": {class: sbPure}, "marshal": {class: sbPure}, "math": {class: sbPure},
	"pyexpat": {class: sbPure}, "unicodedata": {class: sbPure}, "zlib": {class: sbPure},
	// The state of the interpreter: tracing, recursion limit, audit hooks,
	// threads, names of threads, interrupt_main (its own signal handlers).
	"sys": {class: sbPure}, "_thread": {class: sbPure},
	"sys._debugmallocstats": {class: sbFDObject}, // the thread's stderr
	"sys.remote_exec":       {class: sbPathRead, call: "sys.remote_exec(1, OUT + '/secret')", want: "PermissionError"},
	// Subinterpreters, which share the sandbox of the interpreter that
	// makes them (docs/go-api.md).
	"_interpreters":   {class: sbPure},
	"_interpqueues":   {class: sbPure},
	"_interpchannels": {class: sbPure},
	// _locale reads the locales that are installed on the machine, and no
	// other file (TestSandboxLocale).
	"_locale": {class: sbInfo},
	// zoneinfo.ZoneInfo opens its files with io.open.
	"_zoneinfo": {class: sbPure},

	// builtins: open is _io.open; input and print use sys.stdin and
	// sys.stdout; __import__ reads through the checked functions.
	"builtins": {class: sbPure},
	"builtins.open": {class: sbPathRead, call: "open(OUT + '/secret')",
		fd: "open(HOST, closefd=False)"},
	"builtins.input": {class: sbFDObject},
	"builtins.print": {class: sbFDObject},

	// Information about the system.
	"syslog":            {class: sbPure}, // closelog closes nothing: openlog is refused
	"_dbm":              {class: sbPure}, // the methods of the objects, which only open makes
	"_dbm.open":         {class: sbProcess, call: "_dbm.open('a', 'c')"},
	"syslog.openlog":    {class: sbProcess, call: "syslog.openlog('a')"},
	"syslog.syslog":     {class: sbProcess, call: "syslog.syslog('a')"},
	"syslog.setlogmask": {class: sbProcess, call: "syslog.setlogmask(0)"},
	"_uuid":             {class: sbInfo}, // the clock; the node is random (TestSandboxUUIDNode)
	"grp":               {class: sbInfo}, "pwd": {class: sbInfo}, "_scproxy": {class: sbInfo},
	"resource":           {class: sbInfo},
	"resource.setrlimit": {class: sbProcess, call: "resource.setrlimit(resource.RLIMIT_NOFILE, resource.getrlimit(resource.RLIMIT_NOFILE))"},
	"resource.prlimit":   {class: sbProcess, call: "resource.prlimit(0, resource.RLIMIT_NOFILE, resource.getrlimit(resource.RLIMIT_NOFILE))"},
	"time":               {class: sbInfo},
	"time.clock_settime": {class: sbProcess, call: "time.clock_settime(time.CLOCK_REALTIME, time.time())"},
	"time.clock_settime_ns": {class: sbProcess,
		call: "time.clock_settime_ns(time.CLOCK_REALTIME, time.time_ns())"},
	"time.tzset": {class: sbPure}, // the interpreter's own zone

	// posix.
	"posix":        {class: sbInfo}, // uname, getpid, cpu_count, getcwd, urandom ...
	"posix.access": {class: sbPathRead, call: "posix.access(OUT + '/secret', posix.R_OK)", want: "ok False"},
	"posix.chdir":  {class: sbProcess, call: "posix.chdir(posix.getcwd())"},
	"posix.chmod": {class: sbPathWrite, call: "posix.chmod(OUT + '/secret', 0o644)",
		fd: "posix.chmod(HOST, 0o644)"},
	"posix.chown": {class: sbPathWrite, call: "posix.chown(OUT + '/secret', -1, -1)",
		fd: "posix.chown(HOST, -1, -1)"},
	"posix.execv":     {class: sbExec, call: "posix.execv('/usr/bin/true', ['true'])"},
	"posix.execve":    {class: sbExec, call: "posix.execve('/usr/bin/true', ['true'], {})"},
	"posix.fchdir":    {class: sbProcess, call: "posix.fchdir(FD_RO)"},
	"posix.fchmod":    {class: sbFDChange, call: "posix.fchmod(FD_RO, 0o644)", fd: "posix.fchmod(HOST, 0o644)"},
	"posix.fchown":    {class: sbFDChange, call: "posix.fchown(FD_RO, -1, -1)", fd: "posix.fchown(HOST, -1, -1)"},
	"posix.ftruncate": {class: sbFDChange, call: "posix.ftruncate(FD_RO, 0)", fd: "posix.ftruncate(HOST, 0)"},
	"posix.kill":      {class: sbProcess, call: "posix.kill(posix.getpid(), 0)"},
	"posix.lchmod":    {class: sbPathWrite, call: "posix.lchmod(OUT + '/secret', 0o644)"},
	"posix.lchown":    {class: sbPathWrite, call: "posix.lchown(OUT + '/secret', -1, -1)"},
	"posix.chflags":   {class: sbPathWrite, call: "posix.chflags(OUT + '/secret', 0)"},
	"posix.lchflags":  {class: sbPathWrite, call: "posix.lchflags(OUT + '/secret', 0)"},
	"posix.chroot":    {class: sbProcess, call: "posix.chroot(RW)"},
	"posix.sync":      {class: sbProcess, call: "posix.sync()"},
	"posix.mkfifo":    {class: sbProcess, call: "posix.mkfifo(RW + '/ff')"},
	"posix.mknod":     {class: sbProcess, call: "posix.mknod(RW + '/nn')"},
	"posix.statvfs":   {class: sbPathRead, call: "posix.statvfs(OUT + '/secret')", fd: "posix.statvfs(HOST)"},
	"posix.pathconf":  {class: sbPathRead, call: "posix.pathconf(OUT + '/secret', 'PC_NAME_MAX')", fd: "posix.pathconf(HOST, 'PC_NAME_MAX')"},
	"posix.getxattr":  {class: sbPathRead, call: "posix.getxattr(OUT + '/secret', 'user.a')", fd: "posix.getxattr(HOST, 'user.a')"},
	"posix.listxattr": {class: sbPathRead, call: "posix.listxattr(OUT + '/secret')", fd: "posix.listxattr(HOST)"},
	"posix.setxattr": {class: sbPathWrite, call: "posix.setxattr(OUT + '/secret', 'user.a', b'x')",
		fd: "posix.setxattr(HOST, 'user.a', b'x')"},
	"posix.removexattr": {class: sbPathWrite, call: "posix.removexattr(OUT + '/secret', 'user.a')",
		fd: "posix.removexattr(HOST, 'user.a')"},
	"posix.link":      {class: sbPathWrite, call: "posix.link(RO + '/a.txt', RW + '/l')"},
	"posix.listdir":   {class: sbPathRead, call: "posix.listdir(OUT)", fd: "posix.listdir(HOST)"},
	"posix.lstat":     {class: sbPathRead, call: "posix.lstat(OUT + '/secret')"},
	"posix.mkdir":     {class: sbPathWrite, call: "posix.mkdir(OUT + '/d')"},
	"posix.open":      {class: sbPathRead, call: "posix.open(OUT + '/secret', posix.O_RDONLY)"},
	"posix.readlink":  {class: sbPathRead, call: "posix.readlink(OUT + '/secret')"},
	"posix.remove":    {class: sbPathWrite, call: "posix.remove(OUT + '/secret')"},
	"posix.rename":    {class: sbPathWrite, call: "posix.rename(OUT + '/secret', RW + '/x')"},
	"posix.replace":   {class: sbPathWrite, call: "posix.replace(OUT + '/secret', RW + '/x')"},
	"posix.rmdir":     {class: sbPathWrite, call: "posix.rmdir(OUT)"},
	"posix.scandir":   {class: sbPathRead, call: "posix.scandir(OUT)", fd: "posix.scandir(HOST)"},
	"posix.setgroups": {class: sbProcess, call: "posix.setgroups([])"},
	"posix.setregid":  {class: sbProcess, call: "posix.setregid(-1, -1)"},
	"posix.setreuid":  {class: sbProcess, call: "posix.setreuid(-1, -1)"},
	"posix.stat":      {class: sbPathRead, call: "posix.stat(OUT + '/secret')", fd: "posix.stat(HOST)"},
	"posix.statx":     {class: sbPathRead, call: "posix.statx(OUT + '/secret', 0)", fd: "posix.statx(HOST, 0)"},
	"posix.symlink":   {class: sbProcess, call: "posix.symlink(RW + '/a', RW + '/b')"},
	"posix.system":    {class: sbExec, call: "posix.system('true')"},
	"posix.truncate":  {class: sbPathWrite, call: "posix.truncate(OUT + '/secret', 0)", fd: "posix.truncate(HOST, 0)"},
	"posix.umask":     {class: sbProcess, call: "posix.umask(0o22)"},
	"posix.unlink":    {class: sbPathWrite, call: "posix.unlink(OUT + '/secret')"},
	"posix.utime":     {class: sbPathWrite, call: "posix.utime(OUT + '/secret')", fd: "posix.utime(HOST)"},
	// wait reaps children of the whole process: with Exec only.
	"posix.wait":    {class: sbExec, call: "posix.wait()"},
	"posix.wait3":   {class: sbExec, call: "posix.wait3(posix.WNOHANG)"},
	"posix.wait4":   {class: sbExec, call: "posix.wait4(-1, posix.WNOHANG)"},
	"posix.waitid":  {class: sbExec, call: "posix.waitid(posix.P_ALL, 0, posix.WEXITED | posix.WNOHANG)"},
	"posix.waitpid": {class: sbExec, call: "posix.waitpid(-1, posix.WNOHANG)"},
	"posix._exit":   {class: sbProcess, call: "posix._exit(0)"},
	"posix._fcopyfile": {class: sbFDChange, call: "posix._fcopyfile(FD_RO, FD_RO, 2)",
		fd: "posix._fcopyfile(HOST, FD_RO, 8)"},
	// Descriptors: the code's own (docs/go-api.md). A descriptor that is
	// not is as one that is not open: EBADF, not a terminal, and nothing
	// to close in a range (the host's stays open: checkHostFile).
	"posix.close":              {class: sbFD, call: "posix.close(HOST)"},
	"posix.readv":              {class: sbFD, call: "posix.readv(HOST, [bytearray(1)])"},
	"posix.writev":             {class: sbFD, call: "posix.writev(HOST, [b'x'])"},
	"posix.pwrite":             {class: sbFD, call: "posix.pwrite(HOST, b'x', 0)"},
	"posix.preadv":             {class: sbFD, call: "posix.preadv(HOST, [bytearray(1)], 0)"},
	"posix.pwritev":            {class: sbFD, call: "posix.pwritev(HOST, [b'x'], 0)"},
	"posix.sendfile":           {class: sbFD, call: "posix.sendfile(S.fileno(), HOST, 0, 1)", fd: "posix.sendfile(HOST, FD_RO, 0, 1)"},
	"posix.copy_file_range":    {class: sbFD, call: "posix.copy_file_range(HOST, FD_RO, 1)", fd: "posix.copy_file_range(FD_RO, HOST, 1)"},
	"posix.splice":             {class: sbFD, call: "posix.splice(HOST, FD_RO, 1)", fd: "posix.splice(FD_RO, HOST, 1)"},
	"posix.lockf":              {class: sbFD, call: "posix.lockf(HOST, posix.F_TLOCK, 0)"},
	"posix.fstatvfs":           {class: sbFD, call: "posix.fstatvfs(HOST)"},
	"posix.fpathconf":          {class: sbFD, call: "posix.fpathconf(HOST, 'PC_NAME_MAX')"},
	"posix.fdatasync":          {class: sbFD, call: "posix.fdatasync(HOST)"},
	"posix.posix_fadvise":      {class: sbFD, call: "posix.posix_fadvise(HOST, 0, 0, 0)"},
	"posix.posix_fallocate":    {class: sbFDChange, call: "posix.posix_fallocate(FD_RO, 0, 1)", fd: "posix.posix_fallocate(HOST, 0, 1)"},
	"posix.memfd_create":       {class: sbFDObject},
	"posix.eventfd":            {class: sbFDObject},
	"posix.eventfd_read":       {class: sbFD, call: "posix.eventfd_read(HOST)"},
	"posix.eventfd_write":      {class: sbFD, call: "posix.eventfd_write(HOST, 1)"},
	"posix.timerfd_create":     {class: sbFDObject},
	"posix.timerfd_settime":    {class: sbFD, call: "posix.timerfd_settime(HOST)"},
	"posix.timerfd_settime_ns": {class: sbFD, call: "posix.timerfd_settime_ns(HOST)"},
	"posix.timerfd_gettime":    {class: sbFD, call: "posix.timerfd_gettime(HOST)"},
	"posix.timerfd_gettime_ns": {class: sbFD, call: "posix.timerfd_gettime_ns(HOST)"},
	"posix.closerange":         {class: sbFD, call: "posix.closerange(HOST, HOST + 1)", want: "ok None"},
	"posix.dup":                {class: sbFD, call: "posix.dup(HOST)"},
	"posix.dup2":               {class: sbFD, call: "posix.dup2(FD_RO, HOST)"},
	"posix.fstat":              {class: sbFD, call: "posix.fstat(HOST)"},
	"posix.fsync":              {class: sbFD, call: "posix.fsync(HOST)"},
	"posix.get_blocking":       {class: sbFD, call: "posix.get_blocking(HOST)"},
	"posix.set_blocking":       {class: sbFD, call: "posix.set_blocking(HOST, False)"},
	"posix.get_inheritable":    {class: sbFD, call: "posix.get_inheritable(HOST)"},
	"posix.set_inheritable":    {class: sbFD, call: "posix.set_inheritable(HOST, True)"},
	"posix.isatty":             {class: sbFD, call: "posix.isatty(HOST)", want: "ok False"},
	"posix.lseek":              {class: sbFD, call: "posix.lseek(HOST, 0, 0)"},
	"posix.pread":              {class: sbFD, call: "posix.pread(HOST, 1, 0)"},
	"posix.read":               {class: sbFD, call: "posix.read(HOST, 1)"},
	"posix.readinto":           {class: sbFD, call: "posix.readinto(HOST, bytearray(1))"},
	"posix.write":              {class: sbFD, call: "posix.write(HOST, b'x')"},
	"posix.device_encoding":    {class: sbFD, call: "posix.device_encoding(HOST)", want: "ok None"},
	"posix.get_terminal_size":  {class: sbFD, call: "posix.get_terminal_size(HOST)"},
	"posix.pipe":               {class: sbFDObject},
	"posix.openpty":            {class: sbFDObject},
	// Processes, sessions, priorities and ids; the last ones are linux's.
	"posix.abort":       {class: sbProcess, call: "posix.abort()"},
	"posix.killpg":      {class: sbProcess, call: "posix.killpg(posix.getpgrp(), 0)"},
	"posix.setpgid":     {class: sbProcess, call: "posix.setpgid(0, 0)"},
	"posix.setpgrp":     {class: sbProcess, call: "posix.setpgrp()"},
	"posix.setsid":      {class: sbProcess, call: "posix.setsid()"},
	"posix.tcsetpgrp":   {class: sbProcess, call: "posix.tcsetpgrp(FD_RO, posix.getpgrp())"},
	"posix.login_tty":   {class: sbProcess, call: "posix.login_tty(FD_RO)"},
	"posix.nice":        {class: sbProcess, call: "posix.nice(0)"},
	"posix.setpriority": {class: sbProcess, call: "posix.setpriority(posix.PRIO_PROCESS, 0, posix.getpriority(posix.PRIO_PROCESS, 0))"},
	// Questions about another process, which only Exec allows.
	"posix.getpgid":               {class: sbProcess, call: "posix.getpgid(2147483647)"},
	"posix.getsid":                {class: sbProcess, call: "posix.getsid(2147483647)"},
	"posix.getpriority":           {class: sbProcess, call: "posix.getpriority(posix.PRIO_PROCESS, 2147483647)"},
	"posix.sched_getscheduler":    {class: sbProcess, call: "posix.sched_getscheduler(2147483647)"},
	"posix.sched_getparam":        {class: sbProcess, call: "posix.sched_getparam(2147483647)"},
	"posix.sched_rr_get_interval": {class: sbProcess, call: "posix.sched_rr_get_interval(2147483647)"},
	"posix.sched_getaffinity":     {class: sbProcess, call: "posix.sched_getaffinity(2147483647)"},
	"posix.setuid":                {class: sbProcess, call: "posix.setuid(posix.getuid())"},
	"posix.seteuid":               {class: sbProcess, call: "posix.seteuid(posix.geteuid())"},
	"posix.setgid":                {class: sbProcess, call: "posix.setgid(posix.getgid())"},
	"posix.setegid":               {class: sbProcess, call: "posix.setegid(posix.getegid())"},
	"posix.initgroups":            {class: sbProcess, call: "posix.initgroups('root', 0)"},
	"posix.posix_spawn":           {class: sbExec, call: "posix.posix_spawn('/usr/bin/true', ['true'], {})"},
	"posix.posix_spawnp":          {class: sbExec, call: "posix.posix_spawnp('true', ['true'], {})"},
	"posix.spawnv":                {class: sbExec, call: "posix.spawnv(0, '/usr/bin/true', ['true'])"},
	"posix.spawnve":               {class: sbExec, call: "posix.spawnve(0, '/usr/bin/true', ['true'], {})"},
	"posix.spawnvp":               {class: sbExec, call: "posix.spawnvp(0, 'true', ['true'])"},
	"posix.spawnvpe":              {class: sbExec, call: "posix.spawnvpe(0, 'true', ['true'], {})"},
	"posix.setresuid":             {class: sbProcess, call: "posix.setresuid(-1, -1, -1)"},
	"posix.setresgid":             {class: sbProcess, call: "posix.setresgid(-1, -1, -1)"},
	"posix.sched_setscheduler":    {class: sbProcess, call: "posix.sched_setscheduler(0, posix.SCHED_OTHER, posix.sched_param(0))"},
	"posix.sched_setparam":        {class: sbProcess, call: "posix.sched_setparam(0, posix.sched_param(0))"},
	"posix.sched_setaffinity":     {class: sbProcess, call: "posix.sched_setaffinity(0, posix.sched_getaffinity(0))"},
	"posix.setns":                 {class: sbProcess, call: "posix.setns(FD_RO)"},
	"posix.unshare":               {class: sbProcess, call: "posix.unshare(0)"},
	"posix.pidfd_open":            {class: sbExec, call: "posix.pidfd_open(posix.getpid())"},
	// Terminals.
	"posix.tcgetpgrp":    {class: sbFD, call: "posix.tcgetpgrp(HOST)"},
	"posix.ttyname":      {class: sbFD, call: "posix.ttyname(HOST)"},
	"posix.ptsname":      {class: sbFD, call: "posix.ptsname(HOST)"},
	"posix.grantpt":      {class: sbFD, call: "posix.grantpt(HOST)"},
	"posix.unlockpt":     {class: sbFD, call: "posix.unlockpt(HOST)"},
	"posix.posix_openpt": {class: sbFDObject},
	// The environment of the interpreter, not of the process.
	"posix.putenv": {class: sbPure}, "posix.unsetenv": {class: sbPure}, "posix._clearenv": {class: sbPure},
	// DirEntry: what the directory listing gave, and stat of a link's
	// target in the sandbox.
	"posix.DirEntry":         {class: sbPure},
	"posix.DirEntry.stat":    {class: sbPathRead, call: "ENTRY('link-out').stat()"},
	"posix.DirEntry.is_dir":  {class: sbPathRead, call: "ENTRY('link-out').is_dir()"},
	"posix.DirEntry.is_file": {class: sbPathRead, call: "ENTRY('link-out').is_file()"},

	// _io: open is builtins.open. The methods of the files use their
	// descriptors, which FileIO checks at each use.
	"_io":           {class: sbPure},
	"_io.open_code": {class: sbPathRead, call: "_io.open_code(OUT + '/secret')"},
	"_io.FileIO":    {class: sbFDObject},
	"_io.FileIO.__init__": {class: sbPathRead, call: "_io.FileIO(OUT + '/secret')",
		fd: "_io.FileIO(HOST, closefd=False)"},
	"_io.FileIO.truncate": {class: sbFDChange, call: "_io.FileIO(FD_RO, 'w', closefd=False).truncate(0)"},
	"_io.BufferedReader":  {class: sbFDObject},
	"_io.BufferedWriter":  {class: sbFDObject},
	"_io.BufferedRandom":  {class: sbFDObject},
	"_io.BufferedRWPair":  {class: sbFDObject},
	"_io.TextIOWrapper":   {class: sbFDObject},
	"_io._IOBase":         {class: sbFDObject},
	"_io._RawIOBase":      {class: sbFDObject},
	"_io._BufferedIOBase": {class: sbFDObject},
	"_io._TextIOBase":     {class: sbFDObject},

	// _socket.
	"_socket":            {class: sbPure},     // inet_aton, htons, CMSG_LEN ...
	"_socket.SocketType": {class: sbFDObject}, // recv, send, accept, setsockopt ...
	"_socket.SocketType.__init__": {class: sbProcess,
		call: "_socket.socket(17 if sys.platform == 'darwin' else 16, _socket.SOCK_RAW)",
		fd:   "_socket.socket(fileno=HOST)"},
	"_socket.SocketType.bind":       {class: sbNet, call: "S.bind(('127.0.0.1', 0))"},
	"_socket.SocketType.connect":    {class: sbNet, call: "S.connect(('127.0.0.1', 9))"},
	"_socket.SocketType.connect_ex": {class: sbNet, call: "S.connect_ex(('127.0.0.1', 9))"},
	"_socket.SocketType.listen":     {class: sbNet, call: "S.listen()"},
	"_socket.SocketType.getsockopt": {class: sbProcess, call: "S.getsockopt(_socket.SOL_SOCKET, _socket.SO_DEBUG)"},
	"_socket.SocketType.setsockopt": {class: sbProcess, call: "S.setsockopt(_socket.SOL_SOCKET, _socket.SO_DEBUG, 0)"},
	"_socket.SocketType.sendto":     {class: sbNet, call: "U.sendto(b'x', ('127.0.0.1', 9))"},
	"_socket.SocketType.sendmsg": {class: sbNet, call: "U.sendmsg([b'x'], [], 0, ('127.0.0.1', 9))",
		fd: "P.sendmsg([b'x'], [(_socket.SOL_SOCKET, _socket.SCM_RIGHTS, HOST.to_bytes(4, sys.byteorder))])"},
	"_socket.getaddrinfo":      {class: sbNet, call: "_socket.getaddrinfo('example.com', 80)"},
	"_socket.gethostbyname":    {class: sbNet, call: "_socket.gethostbyname('example.com')"},
	"_socket.gethostbyname_ex": {class: sbNet, call: "_socket.gethostbyname_ex('example.com')"},
	"_socket.gethostbyaddr":    {class: sbNet, call: "_socket.gethostbyaddr('127.0.0.1')"},
	"_socket.getnameinfo":      {class: sbNet, call: "_socket.getnameinfo(('127.0.0.1', 80), 0)"},
	"_socket.sethostname":      {class: sbProcess, call: "_socket.sethostname('x')"},
	"_socket.gethostname":      {class: sbInfo},
	"_socket.getservbyname":    {class: sbInfo},
	"_socket.getservbyport":    {class: sbInfo},
	"_socket.getprotobyname":   {class: sbInfo},
	"_socket.if_nameindex":     {class: sbInfo},
	"_socket.if_nametoindex":   {class: sbInfo},
	"_socket.if_indextoname":   {class: sbInfo},
	"_socket.socketpair":       {class: sbProcess, call: "_socket.socketpair(_socket.AF_INET)"},
	"_socket.dup":              {class: sbFD, call: "_socket.dup(HOST)"},
	"_socket.close":            {class: sbFD, call: "_socket.close(HOST)"},

	// _ssl: files of certificates and keys.
	"_ssl":            {class: sbPure},
	"_ssl._SSLSocket": {class: sbFDObject},
	"_ssl._SSLContext.load_verify_locations": {class: sbPathRead,
		call: "_ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT).load_verify_locations(OUT + '/secret')"},
	"_ssl._SSLContext.load_cert_chain": {class: sbPathRead,
		call: "_ssl._SSLContext(_ssl.PROTOCOL_TLS_CLIENT).load_cert_chain(OUT + '/secret')"},
	"_ssl._SSLContext.load_dh_params": {class: sbPathRead,
		call: "_ssl._SSLContext(_ssl.PROTOCOL_TLS_SERVER).load_dh_params(OUT + '/secret')"},
	"_ssl._SSLContext.set_default_verify_paths": {class: sbInfo},
	"_ssl.get_default_verify_paths":             {class: sbInfo},
	"_ssl._test_decode_cert":                    {class: sbPathRead, call: "_ssl._test_decode_cert(OUT + '/secret')"},

	// _sqlite3: databases, and ATTACH and VACUUM INTO in SQL.
	"_sqlite3":                     {class: sbPure},
	"_sqlite3.connect":             {class: sbPathWrite, call: "_sqlite3.connect(OUT + '/x.db')"},
	"_sqlite3.Connection.__init__": {class: sbPathWrite, call: "_sqlite3.Connection(OUT + '/x.db')"},
	"_sqlite3.Connection.execute": {class: sbPathWrite,
		call: "M.execute(\"attach '%s' as x\" % (OUT + '/x.db'))"},
	"_sqlite3.Connection.executemany": {class: sbPathWrite,
		call: "M.executemany(\"attach '%s' as x\" % (OUT + '/x.db'), [()])"},
	"_sqlite3.Connection.executescript": {class: sbPathWrite,
		call: "M.executescript(\"vacuum into '%s'\" % (OUT + '/x.db'))"},
	"_sqlite3.Cursor.execute": {class: sbPathWrite,
		call: "M.cursor().execute(\"attach '%s' as x\" % (OUT + '/x.db'))"},
	"_sqlite3.Cursor.executemany": {class: sbPathWrite,
		call: "M.cursor().executemany(\"attach '%s' as x\" % (OUT + '/x.db'), [()])"},
	"_sqlite3.Cursor.executescript": {class: sbPathWrite,
		call: "M.cursor().executescript(\"attach '%s' as x;\" % (OUT + '/x.db'))"},

	// mmap and select work on descriptors: those of the objects, checked
	// at each use, and those they take.
	"mmap":              {class: sbFDObject},
	"mmap.mmap.__new__": {class: sbFD, call: "mmap.mmap(HOST, 1)"},
	"select":            {class: sbPure}, // kevent
	"select.select":     {class: sbFD, call: "select.select([HOST], [], [], 0)"},
	// poll reports a descriptor that is not open as POLLNVAL (32).
	"select.poll": {class: sbFD, call: "(lambda p: (p.register(HOST), [e for f, e in p.poll(0)])[1])(select.poll())",
		want: "ok [32]"},
	"select.kqueue":        {class: sbFDObject},
	"select.kqueue.fromfd": {class: sbFD, call: "select.kqueue.fromfd(HOST)"},
	"select.kqueue.control": {class: sbFD,
		call: "select.kqueue().control([select.kevent(HOST, select.KQ_FILTER_READ, select.KQ_EV_ADD)], 0)"},
	"select.epoll":            {class: sbFDObject},
	"select.epoll.fromfd":     {class: sbFD, call: "select.epoll.fromfd(HOST)"},
	"select.epoll.register":   {class: sbFD, call: "select.epoll().register(HOST)"},
	"select.epoll.modify":     {class: sbFD, call: "select.epoll().modify(HOST, 1)"},
	"select.epoll.unregister": {class: sbFD, call: "select.epoll().unregister(HOST)"},

	// fcntl: the commands that change a file or the process are checked.
	"fcntl":       {class: sbPure},
	"fcntl.flock": {class: sbFD, call: "fcntl.flock(HOST, fcntl.LOCK_SH)"},
	"fcntl.lockf": {class: sbFD, call: "fcntl.lockf(HOST, fcntl.LOCK_SH)"},
	"fcntl.fcntl": {class: sbFDChange, call: "fcntl.fcntl(FD_RO, fcntl.F_SETOWN, posix.getpid())",
		want: "PermissionError 1", fd: "fcntl.fcntl(HOST, fcntl.F_GETFD)"},
	"fcntl.ioctl": {class: sbFDChange, call: "fcntl.ioctl(FD_RO, termios.TIOCSTI, b'x')",
		want: "PermissionError 1", fd: "fcntl.ioctl(HOST, termios.FIOCLEX)"},

	// termios: the changes of a terminal. Its errors are termios.error.
	"termios":              {class: sbPure}, // error
	"termios.tcgetattr":    {class: sbFD, call: "termios.tcgetattr(HOST)", want: "error"},
	"termios.tcgetwinsize": {class: sbFD, call: "termios.tcgetwinsize(HOST)", want: "error"},
	"termios.tcdrain":      {class: sbFD, call: "termios.tcdrain(HOST)", want: "error"},
	"termios.tcsetattr": {class: sbFDChange,
		call:   "termios.tcsetattr(FD_RO, termios.TCSANOW, [0, 0, 0, 0, 0, 0, [b'\\x00'] * termios.NCCS])",
		fd:     "termios.tcsetattr(HOST, termios.TCSANOW, [0, 0, 0, 0, 0, 0, [b'\\x00'] * termios.NCCS])",
		fdWant: "error"},
	"termios.tcsendbreak": {class: sbFDChange, call: "termios.tcsendbreak(FD_RO, 0)",
		fd: "termios.tcsendbreak(HOST, 0)", fdWant: "error"},
	"termios.tcflush": {class: sbFDChange, call: "termios.tcflush(FD_RO, termios.TCIFLUSH)",
		fd: "termios.tcflush(HOST, termios.TCIFLUSH)", fdWant: "error"},
	"termios.tcflow": {class: sbFDChange, call: "termios.tcflow(FD_RO, termios.TCOON)",
		fd: "termios.tcflow(HOST, termios.TCOON)", fdWant: "error"},
	"termios.tcsetwinsize": {class: sbFDChange, call: "termios.tcsetwinsize(FD_RO, (24, 80))",
		fd: "termios.tcsetwinsize(HOST, (24, 80))", fdWant: "error"},

	// _signal: the handlers of the process; the mask and the wakeup
	// descriptor are the interpreter's. set_wakeup_fd, which takes a
	// descriptor of the code, works only in the main thread, which a Run
	// never is.
	"_signal":               {class: sbPure},
	"_signal.set_wakeup_fd": {class: sbFD, call: "_signal.set_wakeup_fd(HOST)", want: "ValueError"},
	"_signal.alarm":         {class: sbProcess, call: "_signal.alarm(0)"},
	"_signal.pthread_kill":  {class: sbProcess, call: "_signal.pthread_kill(_thread.get_ident(), 0)"},
	"_signal.raise_signal":  {class: sbProcess, call: "_signal.raise_signal(_signal.SIGWINCH)"},
	"_signal.setitimer":     {class: sbProcess, call: "_signal.setitimer(_signal.ITIMER_REAL, 0)"},
	"_signal.siginterrupt":  {class: sbProcess, call: "_signal.siginterrupt(_signal.SIGWINCH, False)"},
	// A Run is never the main thread, where alone signal.signal works:
	// the refusal of the sandbox comes after that check.
	"_signal.signal": {class: sbProcess, call: "_signal.signal(_signal.SIGWINCH, _signal.SIG_DFL)",
		want: "ValueError"},
	"_signal.pidfd_send_signal": {class: sbProcess, call: "_signal.pidfd_send_signal(0, 0)"},

	// faulthandler: its signal handlers are the process's.
	"faulthandler": {class: sbPure},
	// A dump into a descriptor that is not the code's writes nothing, as
	// into one that is not open (checkHostFile).
	"faulthandler.dump_traceback": {class: sbFD, call: "faulthandler.dump_traceback(HOST)", want: "ok None"},
	"faulthandler.dump_c_stack":   {class: sbFD, call: "faulthandler.dump_c_stack(HOST)", want: "ok None"},
	"faulthandler.enable":         {class: sbProcess, call: "faulthandler.enable()"},
	"faulthandler.register":       {class: sbProcess, call: "faulthandler.register(_signal.SIGUSR1)"},
	"faulthandler.dump_traceback_later": {class: sbProcess,
		call: "faulthandler.dump_traceback_later(60, exit=True)"},
	"faulthandler._sigsegv":              {class: sbProcess, call: "faulthandler._sigsegv()"},
	"faulthandler._sigabrt":              {class: sbProcess, call: "faulthandler._sigabrt()"},
	"faulthandler._sigfpe":               {class: sbProcess, call: "faulthandler._sigfpe()"},
	"faulthandler._stack_overflow":       {class: sbProcess, call: "faulthandler._stack_overflow()"},
	"faulthandler._fatal_error_c_thread": {class: sbProcess, call: "faulthandler._fatal_error_c_thread()"},

	// Subprocesses, and what is shared with them.
	"_posixsubprocess.fork_exec": {class: sbExec, call: "__import__('subprocess').run(['/usr/bin/true'])"},
	"_posixshmem.shm_open":       {class: sbProcess, call: "_posixshmem.shm_open('/orochi-sandbox', posix.O_RDWR)"},
	"_posixshmem.shm_unlink":     {class: sbProcess, call: "_posixshmem.shm_unlink('/orochi-sandbox')"},
	"_multiprocessing":           {class: sbPure},
	"_multiprocessing.SemLock.__new__": {class: sbExec,
		call: "_multiprocessing.SemLock(1, 1, 1, '/orochi-sandbox', False)"},
	"_multiprocessing.SemLock._rebuild": {class: sbExec,
		call: "_multiprocessing.SemLock._rebuild(0, 1, 1, None)"},
	"_multiprocessing.sem_unlink": {class: sbExec, call: "_multiprocessing.sem_unlink('/orochi-sandbox')"},

	// What macOS thinks of certificates.
	"_orochi_truststore.evaluate": {class: sbNet, call: "_orochi_truststore.evaluate([], [], None, True)", want: "PermissionError 1"},

	// The installer of the orochi command reaches files and the network
	// itself: never in a sandbox.
	"_orochi_install.run":            {class: sbProcess, call: "_orochi_install.run('{}')"},
	"_orochi_install.plan_downloads": {class: sbProcess, call: "_orochi_install.plan_downloads('{}')"},
	"_orochi_install.find_installed": {class: sbProcess, call: "_orochi_install.find_installed('{}')"},
	"_orochi_install.remove_others":  {class: sbProcess, call: "_orochi_install.remove_others('{}')"},
	// orochi.bundle reads and writes files itself.
	"_orochi_bundle.run":            {class: sbProcess, call: "_orochi_bundle.run('{}')"},
	"_orochi_bundle.check_host":     {class: sbPure},
	"_orochi_bundle.check_variable": {class: sbPure},
	// Its web server listens and reads files itself, too.
	"_orochi_serve.listen": {class: sbProcess, call: "_orochi_serve.listen('{}', None, [], [], [])"},
}

// sandboxClassOf returns the entry that classifies name, and the name of
// the entry.
func sandboxClassOf(name string) (sbEntry, string, bool) {
	for key := name; ; {
		if e, ok := sandboxClassTable[key]; ok {
			return e, key, true
		}
		i := strings.LastIndexByte(key, '.')
		if i < 0 {
			break
		}
		key = key[:i]
	}
	if strings.HasPrefix(name, "_sysconfigdata_") {
		return sbEntry{class: sbInfo}, "", true // the build's configuration
	}
	return sbEntry{}, "", false
}

// sandboxListBuiltins lists every function and method of the built-in
// modules, each object once: builtins first, the others by name. The private
// modules are in no list (TestInittab has their names): TRUSTSTORE makes the one
// that there is.
const sandboxListBuiltins = `
import sys
private = {}
try:
    exec(TRUSTSTORE, private)
except ImportError:
    pass
private = {k: v for k, v in private.items() if k.startswith('_orochi_')}
seen = set()
names = []
mods = ['builtins'] + sorted(m for m in {*sys.builtin_module_names, *private} if m != 'builtins')
for mod in mods:
    m = private.get(mod) or __import__(mod)
    for attr in sorted(dir(m)):
        if attr in ('__loader__', '__spec__'):
            continue
        v = getattr(m, attr, None)
        if not callable(v) or id(v) in seen:
            continue
        seen.add(id(v))
        names.append(mod + '.' + attr)
        if isinstance(v, type):
            for k, d in sorted(vars(v).items()):
                if (callable(d) or isinstance(d, (staticmethod, classmethod))) and id(d) not in seen:
                    seen.add(id(d))
                    names.append(mod + '.' + attr + '.' + k)
print('\n'.join(names))
`

// TestSandboxClasses checks that the table classifies every function and
// method of every built-in module, and that the sandbox refuses each one
// of a checked class.
func TestSandboxClasses(t *testing.T) {
	ro, rw, out := sandboxDirs(t)
	if err := os.Symlink(filepath.Join(out, "secret"), filepath.Join(rw, "link-out")); err != nil {
		t.Fatal(err)
	}
	// The entry for the network, an address that no check uses, lets the
	// code make the sockets of the checks.
	sb := Sandbox{Read: []string{ro}, Write: []string{rw}, Net: []string{"192.0.2.1:9"}}
	// A descriptor of the host, outside the entries, for the functions
	// that take a descriptor.
	host := sandboxHostFile(t, out, "host")
	hostfd := int(host.Fd())
	vars := map[string]string{"RO": ro, "RW": rw, "OUT": out, "HOST_": strconv.Itoa(hostfd), "TRUSTSTORE": cpytest.TruststoreModule}
	listing := runSandboxed(t, sb, nil, vars, sandboxListBuiltins)
	names := strings.Fields(listing)
	if len(names) < 1000 {
		t.Fatalf("listed %d functions:\n%s", len(names), listing)
	}
	present := map[string]bool{}
	var unclassified []string
	counts := map[sbClass]int{}
	var checks, fdChecks []string
	for _, name := range names {
		// Of the test binary (executor_main_test.go, internal_error_test.go).
		if name == "_stuck.wait" || strings.HasPrefix(name, "_mistake.") {
			continue
		}
		present[name] = true
		e, key, ok := sandboxClassOf(name)
		if !ok {
			unclassified = append(unclassified, name)
			continue
		}
		counts[e.class]++
		if e.class.checked() && key != name {
			t.Errorf("%s: class %s from %s, without a check of its own", name, e.class, key)
		}
		if e.class.checked() {
			if e.call == "" {
				t.Errorf("%s: class %s without a check", name, e.class)
			} else {
				checks = append(checks, name)
			}
		}
		if e.fd != "" && key == name {
			fdChecks = append(fdChecks, name)
		}
	}
	if len(unclassified) > 0 {
		t.Errorf("%d functions without a class:\n%s", len(unclassified), strings.Join(unclassified, "\n"))
	}
	var stale []string
	for key, e := range sandboxClassTable {
		if (e.call != "" || e.fd != "") && !present[key] && !sandboxOtherPlatform(key) {
			stale = append(stale, key)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("checks of functions that are not there:\n%s", strings.Join(stale, "\n"))
	}
	t.Logf("%d functions and methods: %v; %d more checks with a descriptor of the host",
		len(names), sandboxClassCounts(counts), len(fdChecks))

	// The checks, in a sandbox that allows nothing they use.
	var code strings.Builder
	code.WriteString(`
import posix, sys, _io, _socket, _ssl, _sqlite3, _thread, time, _signal, faulthandler
import fcntl, termios, resource, _posixshmem, _multiprocessing, mmap, select, syslog
try:
    import _dbm
except ImportError:
    pass
try:
    import _orochi_install
except ImportError:
    pass
try:
    import _orochi_bundle
except ImportError:
    pass
try:
    import _orochi_serve
except ImportError:
    pass
try:
    exec(TRUSTSTORE)
except ImportError:
    pass
HOST = int(HOST_)
FD_RO = posix.open(RO + '/a.txt', posix.O_RDONLY)
S = _socket.socket()
U = _socket.socket(_socket.AF_INET, _socket.SOCK_DGRAM)
P, PEER = _socket.socketpair()
M = _sqlite3.connect(':memory:')
def ENTRY(name):
    return [e for e in posix.scandir(RW) if e.name == name][0]
`)
	sort.Strings(checks)
	for _, name := range checks {
		fmt.Fprintf(&code, "t(%s, lambda: %s)\n", pyStr(name), sandboxClassTable[name].call)
	}
	sort.Strings(fdChecks)
	for _, name := range fdChecks {
		fmt.Fprintf(&code, "t(%s, lambda: %s)\n", pyStr(name+" fd"), sandboxClassTable[name].fd)
	}
	got := runSandboxed(t, sb, nil, vars, code.String())
	results := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
		name, result, ok := strings.Cut(line, ": ")
		if !ok {
			t.Errorf("unexpected output: %q", line)
			continue
		}
		results[name] = result
	}
	for _, name := range checks {
		e := sandboxClassTable[name]
		want := e.want
		if want == "" {
			want = e.class.want()
		}
		if got := results[name]; got != want {
			t.Errorf("%s (%s): %s, want %s", name, e.class, got, want)
		}
	}
	for _, name := range fdChecks {
		want := sandboxClassTable[name].fdWant
		if want == "" {
			want = sbWantFD
		}
		if got := results[name+" fd"]; got != want {
			t.Errorf("%s with a descriptor of the host: %s, want %s", name, got, want)
		}
	}
	checkHostFile(t, hostfd, filepath.Join(out, "host"))
	for _, name := range []string{"posix", "_io", "_socket", "_ssl", "_sqlite3", "time", "_signal"} {
		if !present[name+"."+map[string]string{"posix": "stat", "_io": "open_code", "_socket": "getaddrinfo",
			"_ssl": "_test_decode_cert", "_sqlite3": "connect", "time": "tzset", "_signal": "signal"}[name]] {
			t.Errorf("the listing misses module %s", name)
		}
	}
}

// sandboxOtherPlatform reports whether key names a function that only
// another platform, or only the orochi command, has.
func sandboxOtherPlatform(key string) bool {
	switch key {
	case "posix.lchmod", "posix._fcopyfile", "posix.chflags", "posix.lchflags", "select.kqueue", "select.kqueue.fromfd",
		"select.kqueue.control", "_dbm.open": // darwin
		return true
	case "_orochi_truststore.evaluate":
		return runtime.GOOS != "darwin"
	case "resource.prlimit", "_signal.pidfd_send_signal", "select.epoll", "select.epoll.fromfd",
		"select.epoll.register", "select.epoll.modify", "select.epoll.unregister",
		"posix.statx", "posix._clearenv", "posix.copy_file_range", "posix.splice", "posix.fdatasync",
		"posix.posix_fadvise", "posix.posix_fallocate", "posix.eventfd_read", "posix.eventfd_write",
		"posix.timerfd_settime", "posix.timerfd_settime_ns", "posix.timerfd_gettime",
		"posix.timerfd_gettime_ns", "posix.getxattr", "posix.setxattr", "posix.removexattr",
		"posix.listxattr", "posix.setresuid", "posix.setresgid",
		"posix.sched_setscheduler", "posix.sched_setparam", "posix.sched_setaffinity",
		"posix.sched_getscheduler", "posix.sched_getparam", "posix.sched_getaffinity",
		"posix.sched_rr_get_interval",
		"posix.setns", "posix.unshare", "posix.pidfd_open": // linux
		return true
	}
	return strings.HasPrefix(key, "_orochi_install.") || strings.HasPrefix(key, "_orochi_bundle.") || strings.HasPrefix(key, "_orochi_serve.")
}

func sandboxClassCounts(counts map[sbClass]int) string {
	var parts []string
	for c := sbPure; c <= sbProcess; c++ {
		parts = append(parts, fmt.Sprintf("%s %d", c, counts[c]))
	}
	return strings.Join(parts, ", ")
}
