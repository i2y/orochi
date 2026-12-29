//go:build darwin

package orochi

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/i2y/orochi/internal/hostapi"
	"github.com/i2y/orochi/internal/vm"
)

// On macOS the host starts the child under a Seatbelt profile that it makes
// from the Sandbox: /usr/bin/sandbox-exec -p <profile> -- <the child command>.
// The profile starts from (deny default); the kernel applies it before the
// child's program is executed, and every process that the child starts
// inherits it.

// sandboxExecPath is the program that applies the profile; a variable for the
// tests of its absence.
var sandboxExecPath = "/usr/bin/sandbox-exec"

// confineTestProfile, when it is set, is appended to the profile: for the
// test of a profile that sandbox-exec rejects.
var confineTestProfile string

func confineHost(c *childConfig, sandbox *Sandbox, init *childInit) error {
	if _, err := os.Stat(sandboxExecPath); err != nil {
		return fmt.Errorf("orochi: cannot confine the child process (ExecOptions.Confine): %s: %w; set Confine to ConfineNone to rely on orochi's own checks", sandboxExecPath, err)
	}
	// The Sandbox's own errors first, with the text that the child's
	// NewExecutor would give.
	sb, err := newSandbox(sandbox)
	if err != nil {
		return err
	}
	sb.Release()
	// sandbox-exec looks for the program in its PATH, which the child's
	// environment does not have; the profile names it by its real path.
	prog, err := exec.LookPath(c.command[0])
	if err != nil {
		return fmt.Errorf("orochi: cannot start the child process %q: %w", c.command[0], err)
	}
	if prog, err = filepath.Abs(prog); err != nil {
		return fmt.Errorf("orochi: cannot start the child process %q: %w", c.command[0], err)
	}
	profile, err := seatbeltProfile(confinePolicy{
		read: sandbox.Read, write: sandbox.Write, net: len(sandbox.Net) != 0, exec: sandbox.Exec,
	}, prog)
	if err != nil {
		return fmt.Errorf("orochi: cannot confine the child process (ExecOptions.Confine): %w", err)
	}
	c.command = append([]string{prog}, c.command[1:]...)
	c.wrap = []string{sandboxExecPath, "-p", profile + confineTestProfile, "--"}
	return nil
}

func confineSelf(p confinePolicy, carry *confineCarry) (*childConfined, error) {
	return nil, fmt.Errorf("on macOS the host confines the child process")
}

// sbQuote is s as a string of the profile's language: only '"' and '\' are
// special in it.
func sbQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		if s[i] == '"' || s[i] == '\\' {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	b.WriteByte('"')
	return b.String()
}

// sbPaths resolves the paths of a rule: each that exists, by its real path,
// which is what Seatbelt compares. A path that does not exist is left out
// when it is optional, and an error otherwise.
func sbPaths(paths []string, optional bool) ([]string, error) {
	var out []string
	for _, p := range paths {
		r, err := resolvePath(p)
		if err != nil {
			if optional {
				continue
			}
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// sbFilters returns the filters of paths: subpath, the path and its tree.
func sbFilters(paths []string) string {
	var b strings.Builder
	for _, p := range paths {
		b.WriteString(" (subpath ")
		b.WriteString(sbQuote(p))
		b.WriteString(")")
	}
	return b.String()
}

func sbLiterals(paths []string) string {
	var b strings.Builder
	for _, p := range paths {
		b.WriteString(" (literal ")
		b.WriteString(sbQuote(p))
		b.WriteString(")")
	}
	return b.String()
}

// sbMeta is the set of paths whose metadata the profile allows: the
// directories above the paths that the child walks to, and the links on the
// way, which the Sandbox evaluates in its entries, by their real paths
// (Seatbelt compares those: /etc is /private/etc).
type sbMeta map[string]bool

func (m sbMeta) add(path string) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return
	}
	for _, d := range append(pathAncestors(abs), abs) {
		p := sbLinkPath(d)
		if target, err := os.Readlink(p); err == nil && !m[p] {
			// It can name another link, as python in a virtual environment
			// names orochi beside it, which is a link to the program.
			m[p] = true
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(p), target)
			}
			m.add(target)
		}
		m[p] = true
		if r, err := filepath.EvalSymlinks(d); err == nil {
			m[r] = true
			for _, a := range pathAncestors(r) {
				m[a] = true
			}
		}
	}
}

// sbLinkPath is the real path of p itself, a link or not: its directory's
// real path and its name.
func sbLinkPath(p string) string {
	if p == "/" {
		return p
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		return filepath.Join(dir, filepath.Base(p))
	}
	return p
}

func (m sbMeta) filters() string {
	var paths []string
	for p := range m {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return sbLiterals(paths)
}

// seatbeltProfile returns the profile of p for the child program prog.
func seatbeltProfile(p confinePolicy, prog string) (string, error) {
	reads := append(append([]string(nil), p.read...), p.extraRead...)
	read, err := sbPaths(reads, false)
	if err != nil {
		return "", err
	}
	write, err := sbPaths(p.write, false)
	if err != nil {
		return "", err
	}
	realProg, err := resolvePath(prog)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	rule := func(format string, args ...any) {
		fmt.Fprintf(&b, format, args...)
		b.WriteByte('\n')
	}
	meta := sbMeta{}
	rule("(version 1)")
	rule("(deny default)")

	// The child's program, which sandbox-exec executes under the profile.
	rule("(allow process-exec (literal %s))", sbQuote(realProg))
	rule("(allow file-read* file-map-executable (literal %s))", sbQuote(realProg))
	meta.add(prog)
	// What any program needs: dyld, the system's libraries and frameworks
	// and their shared cache; dyld reads the root directory when it looks
	// for the cache.
	systemPaths := []string{"/usr/lib", "/System/Library", "/System/Cryptexes/OS", "/private/var/db/dyld"}
	system, _ := sbPaths(systemPaths, true)
	rule("(allow file-read* file-map-executable%s)", sbFilters(system))
	rule("(allow file-read-data (literal \"/\"))")
	for _, path := range append(systemPaths, "/System/Cryptexes/Rosetta", "/tmp", "/var", "/etc") {
		meta.add(path)
	}
	rule("(allow sysctl-read)")
	rule("(allow process-info* (target self))")
	rule("(allow signal (target self))")
	// The devices (/dev/null comes again after the entries).
	rule("(allow file-read* (literal \"/dev/zero\") (literal \"/dev/random\") (literal \"/dev/urandom\"))")
	// The time zone, and the information about the system that the Sandbox
	// allows: the files, and the Mach services of the directory service (pwd,
	// grp), of the system's configuration (_scproxy), and of the
	// notifications (of the time zone).
	infoPaths := []string{"/etc/localtime", "/usr/share/zoneinfo", "/var/db/timezone",
		"/etc/passwd", "/etc/group", "/etc/services", "/etc/protocols"}
	info, _ := sbPaths(infoPaths, true)
	rule("(allow file-read*%s)", sbFilters(info))
	for _, path := range infoPaths {
		meta.add(path)
	}
	rule("(allow mach-lookup (global-name \"com.apple.system.opendirectoryd.libinfo\") (global-name \"com.apple.SystemConfiguration.configd\") (global-name \"com.apple.system.notification_center\"))")
	rule("(allow ipc-posix-shm-read-data (ipc-posix-name \"apple.shm.notification_center\"))")
	if p.net {
		// IP sockets to any host and port: which hosts is orochi's check.
		rule("(allow network-outbound network-bind network-inbound (remote ip) (local ip))")
		// DNS through mDNSResponder, and the trust of certificates.
		rule("(allow network-outbound (literal \"/private/var/run/mDNSResponder\"))")
		rule("(allow mach-lookup (global-name \"com.apple.dnssd.service\") (global-name \"com.apple.trustd\") (global-name \"com.apple.trustd.agent\"))")
		certPaths := []string{"/etc/ssl", "/opt/homebrew/etc/openssl@3", "/opt/homebrew/etc/ca-certificates",
			"/usr/local/etc/openssl@3", "/usr/local/etc/ca-certificates", "/etc/hosts", "/etc/resolv.conf"}
		certs, _ := sbPaths(certPaths, true)
		rule("(allow file-read*%s)", sbFilters(certs))
		for _, path := range certPaths {
			meta.add(path)
		}
	}
	if p.exec {
		// Subprocesses, the system's programs, and the entries' programs.
		rule("(allow process-fork)")
		rule("(allow process-exec)")
		rule("(allow signal (target same-sandbox))")
		rule("(allow process-info* (target same-sandbox))")
		// The list of the descriptors of a process, which a child of
		// subprocess reads to close them.
		rule("(allow file-read-data (literal \"/dev/fd\"))")
		// The link by which /bin/sh finds the shell that it is.
		rule("(allow file-read* (literal \"/private/var/select/sh\"))")
		progPaths := []string{"/bin", "/sbin", "/usr/bin", "/usr/sbin", "/usr/libexec"}
		progs, _ := sbPaths(progPaths, true)
		rule("(allow file-read* file-map-executable%s)", sbFilters(progs))
		for _, path := range progPaths {
			meta.add(path)
		}
		if len(read)+len(write) != 0 {
			rule("(allow file-map-executable%s)", sbFilters(append(append([]string(nil), read...), write...)))
		}
	}

	// The entries, shorter paths first: the last rule that matches decides,
	// so that the longest entry does, as in the Sandbox, and a Read entry
	// under a Write entry stays read-only.
	type entry struct {
		path  string
		write bool
	}
	var entries []entry
	for _, r := range read {
		entries = append(entries, entry{r, false})
	}
	for _, w := range write {
		entries = append(entries, entry{w, true})
	}
	sort.SliceStable(entries, func(i, j int) bool { return len(entries[i].path) < len(entries[j].path) })
	for _, e := range entries {
		if e.write {
			rule("(allow file-read* file-write*%s)", sbFilters([]string{e.path}))
			// AF_UNIX sockets, by their paths, in the Write entries only.
			rule("(allow network-bind network-outbound network-inbound%s)", sbUnixFilters(e.path))
			continue
		}
		rule("(allow file-read*%s)", sbFilters([]string{e.path}))
		for _, w := range write {
			if len(e.path) > len(w) && strings.HasPrefix(e.path, w+"/") {
				rule("(deny file-write*%s)", sbFilters([]string{e.path}))
				rule("(deny network-bind network-outbound network-inbound%s)", sbUnixFilters(e.path))
				break
			}
		}
	}
	for _, path := range append(reads, p.write...) {
		meta.add(path)
	}
	// The directories of code: their listing, the metadata of all that is in
	// them, and the files whose names are those of code (the names after the
	// links: sbCodeName of internal/vm).
	code, err := sbPaths(p.code, false)
	if err != nil {
		return "", err
	}
	for _, c := range code {
		rule("(allow file-read-metadata%s)", sbFilters([]string{c}))
		rule("(allow file-read-data (require-all%s (require-any (vnode-type DIRECTORY) (regex #\"\\.pyc?$\"))))", sbFilters([]string{c}))
		meta.add(c)
	}
	// The interpreter's own files.
	own, _ := sbPaths(p.own, true)
	if len(own) != 0 {
		rule("(allow file-read*%s)", sbFilters(own))
		for _, path := range p.own {
			meta.add(path)
		}
	}
	if p.temp != "" && !strings.Contains(p.temp, `"`) {
		rule("(allow file-read* file-write* (regex #\"%s\"))", vm.AOTTempFiles(p.temp))
	}
	// The working directory, which the child inherits, and whose listing
	// the getcwd of macOS's C library reads.
	if wd, err := os.Getwd(); err == nil {
		meta.add(wd)
		if r, err := resolvePath(wd); err == nil {
			rule("(allow file-read-data (literal %s))", sbQuote(r))
		}
	}
	rule("(allow file-read-metadata%s)", meta.filters())
	rule("(allow file-read* file-write-data file-ioctl (literal \"/dev/null\"))")
	if p.command {
		// The terminal that the command was started in, whose descriptors it
		// has. The profile refuses TIOCSTI all the same: it is no
		// file-ioctl to Seatbelt.
		rule("(allow file-ioctl (regex #\"^/dev/ttys[0-9]+$\"))")
		if p.exec {
			// The locks of multiprocessing, by the names that it gives them.
			rule("(allow ipc-posix-sem* (ipc-posix-name-regex #\"^/mp-\"))")
		}
		// What the new process sees by whether the profile is in effect
		// (checkCommandConfined).
		rule("(deny file-read-data (literal %s))", sbQuote(sandboxExecPath))
	}
	return b.String(), nil
}

// sbUnixFilters returns the filters of the AF_UNIX sockets of the paths
// under the directory dir.
func sbUnixFilters(dir string) string {
	return fmt.Sprintf(" (local unix-socket (subpath %s)) (remote unix-socket (subpath %s))", sbQuote(dir), sbQuote(dir))
}

// confineResumeCarry is the second stage of Linux's confinement, which
// this system does not have.
func confineResumeCarry() (*confineCarry, error) { return nil, nil }

// confineCommand is hostapi.ConfineCommand.
func confineCommand(c hostapi.CommandConfinement) error {
	prog, err := os.Executable()
	if err != nil {
		return err
	}
	policy := commandPolicy(c)
	if inheritsConfinement(&c, policy) {
		return execCommandStage(prog, os.Args, c, true)
	}
	if vm.ProcessIsSandboxed() {
		return fmt.Errorf("the process is in a sandbox of macOS already, which can add no other")
	}
	if _, err := os.Stat(sandboxExecPath); err != nil {
		return err
	}
	profile, err := seatbeltProfile(policy, prog)
	if err != nil {
		return err
	}
	args := append([]string{sandboxExecPath, "-p", profile + confineTestProfile, "--", prog}, os.Args[1:]...)
	return execCommandStage(sandboxExecPath, args, c, true)
}

// checkCommandConfined checks that a profile of confineCommand is in effect:
// it refuses to read sandbox-exec, which any other process may.
func checkCommandConfined() error {
	fd, err := unix.Open(sandboxExecPath, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err == nil {
		unix.Close(fd)
	}
	if err != unix.EPERM || !vm.ProcessIsSandboxed() {
		return fmt.Errorf("the profile of the first process is not in effect")
	}
	return nil
}
