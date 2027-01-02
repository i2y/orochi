//go:build darwin || linux

// The files of the sandbox (sandbox.go) on darwin and linux.
//
// Each Read and Write entry is resolved once, by NewSandbox: made
// absolute, its symbolic links evaluated, and opened, a directory as the
// root of its tree (as Go's os.OpenRoot opens one) and a file through the
// directory that holds it. A path that Python code gives is made absolute
// against the process's working directory, which the code cannot change.
// The longest entry whose components begin it chooses the root, and the
// rest of the path, not cleaned lexically, is resolved inside that root by
// the walk of Go's os.Root (root_openat.go's doInRoot): each directory is
// opened with openat and O_NOFOLLOW from the one before; a symbolic link
// is read and its target spliced into the rest of the path; ".." starts
// over from the root with the components it removes gone. A link or ".."
// that leads out of the root, and an absolute link, ends the walk there:
// the path it leads to is resolved again from the start, as a path of its
// own, and so is refused unless an entry holds it (walk). The
// operation itself is the *at function of the last component, relative to
// the descriptor of the directory that holds it, with AT_SYMLINK_NOFOLLOW
// (or O_NOFOLLOW) wherever the function takes it: a link put in place of
// the component between the walk and the operation is then acted on
// itself, inside the root, and not followed out of it.
//
// When no entry begins a path, the components before the first entry are
// resolved as the kernel would, with lstat and readlink, the targets of
// links spliced into the path, so that a path through a link outside the
// entries (/tmp is /private/tmp on darwin) reaches its entry. This only
// chooses the root; the use is the walk inside it.
//
// When the entries are of both kinds, a path may pass through an entry
// below the root that the walk started from (Write: /data, Read: /data/ro,
// and a path through a renamed parent or a "..": /data/x/../ro/f): the
// walk compares the device and inode of each directory it opens, and of
// the last component, with those of the entries, and the deepest entry it
// passes through decides.

package vm

import (
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

// sbPerm is what the sandbox allows at a path.
type sbPerm uint8

const (
	sbNone sbPerm = iota
	// sbCode is to import modules (SandboxConfig.Code): to list directories,
	// to stat, and to read the files whose names say that they are code
	// (sbCodeName).
	sbCode
	sbRead
	sbWrite
)

// sbCodeName reports whether name, the last component of a path without links,
// is that of a file of code. A link to another file with such a name does not
// help: the walk has followed it, and name is the name of what it leads to.
func sbCodeName(name string) bool {
	return strings.HasSuffix(name, ".py") || strings.HasSuffix(name, ".pyc")
}

// sandboxID identifies a file: its device and inode.
type sandboxID struct{ dev, ino uint64 }

func sandboxStatID(st *unix.Stat_t) sandboxID {
	return sandboxID{dev: uint64(st.Dev), ino: uint64(st.Ino)}
}

// sandboxEntry is a Code, Read or Write entry, opened by NewSandbox.
type sandboxEntry struct {
	path  string   // absolute, symbolic links evaluated, clean
	parts []string // the components of path; none for /
	perm  sbPerm
	dir   bool
	// fd is the directory (dir entries), open as a root; -1 for a file.
	fd int
	// parent is the directory that holds the entry, -1 for /; name is the
	// entry's last component.
	parent int
	name   string
	id     sandboxID
}

// sandboxFiles is the file part of a sandbox.
type sandboxFiles struct {
	entries []*sandboxEntry // the longest path first
	// mixed is set when there are entries of several kinds: the walk then
	// compares what it passes through with the entries (byID).
	mixed bool
	byID  map[sandboxID]*sandboxEntry

	// mu guards refs, kept and closed: an operation holds a reference to the
	// descriptors of the entries while it runs (as Go's os.Root does),
	// and the last one after close closes them. kept counts the calls of keep.
	mu     sync.Mutex
	refs   int
	kept   int
	closed bool
}

// init opens the entries of code, read and write.
func (f *sandboxFiles) init(code, read, write []string) error {
	type want struct {
		path  string
		perm  sbPerm
		input string
		kind  string
	}
	var wants []want
	for _, list := range []struct {
		paths []string
		perm  sbPerm
		kind  string
	}{{code, sbCode, "Code"}, {read, sbRead, "Read"}, {write, sbWrite, "Write"}} {
		for _, p := range list.paths {
			if p == "" {
				return sandboxEntryError(list.kind, p, unix.ENOENT)
			}
			abs, err := filepath.Abs(p)
			if err != nil {
				return sandboxEntryError(list.kind, p, err)
			}
			real, err := filepath.EvalSymlinks(abs)
			if err != nil {
				return sandboxEntryError(list.kind, p, err)
			}
			wants = append(wants, want{path: filepath.Clean(real), perm: list.perm, input: p, kind: list.kind})
		}
	}
	byPath := map[string]*sandboxEntry{}
	for _, w := range wants {
		if e := byPath[w.path]; e != nil {
			// The same path in several: writing implies reading, and reading
			// importing.
			e.perm = max(e.perm, w.perm)
			continue
		}
		e, err := openSandboxEntry(w.path, w.perm)
		if err != nil {
			f.closeEntries()
			return sandboxEntryError(w.kind, w.input, err)
		}
		byPath[w.path] = e
		f.entries = append(f.entries, e)
	}
	sort.SliceStable(f.entries, func(i, j int) bool {
		return len(f.entries[i].parts) > len(f.entries[j].parts)
	})
	perms := map[sbPerm]bool{}
	f.byID = map[sandboxID]*sandboxEntry{}
	for _, e := range f.entries {
		perms[e.perm] = true
		f.byID[e.id] = e
	}
	f.mixed = len(perms) > 1
	return nil
}

// openSandboxEntry opens the entry at path, which is absolute, clean and
// has no symbolic links.
func openSandboxEntry(path string, perm sbPerm) (*sandboxEntry, error) {
	e := &sandboxEntry{path: path, perm: perm, fd: -1, parent: -1}
	if path != "/" {
		e.parts = strings.Split(path[1:], "/")
		e.name = e.parts[len(e.parts)-1]
		parent, err := sbOpenDirPath(filepath.Dir(path))
		if err != nil {
			return nil, err
		}
		e.parent = parent
	}
	var st unix.Stat_t
	var err error
	if e.parent < 0 {
		err = sbRetry(func() error { return unix.Stat("/", &st) })
	} else {
		err = sbRetry(func() error { return unix.Fstatat(e.parent, e.name, &st, unix.AT_SYMLINK_NOFOLLOW) })
	}
	if err != nil {
		e.closeFds()
		return nil, err
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFLNK:
		// The entry became a link after it was resolved.
		e.closeFds()
		return nil, unix.ELOOP
	case unix.S_IFDIR:
		e.dir = true
		var fd int
		if e.parent < 0 {
			fd, err = sbOpenDirPath("/")
		} else {
			fd, err = sbOpenat(e.parent, e.name, sbDirFlags, 0)
		}
		if err != nil {
			e.closeFds()
			return nil, err
		}
		e.fd = fd
		var st2 unix.Stat_t
		if err := unix.Fstat(fd, &st2); err != nil || sandboxStatID(&st2) != sandboxStatID(&st) {
			e.closeFds()
			if err == nil {
				err = unix.ENOENT
			}
			return nil, err
		}
	}
	e.id = sandboxStatID(&st)
	return e, nil
}

func (e *sandboxEntry) closeFds() {
	if e.fd >= 0 {
		unix.Close(e.fd)
		e.fd = -1
	}
	if e.parent >= 0 {
		unix.Close(e.parent)
		e.parent = -1
	}
}

func (f *sandboxFiles) closeEntries() {
	for _, e := range f.entries {
		e.closeFds()
	}
}

// close closes the entries once no operation uses them.
func (f *sandboxFiles) close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	f.closeUnused()
}

// closeUnused closes the entries when nothing uses them any more. The caller
// holds f.mu.
func (f *sandboxFiles) closeUnused() {
	if f.closed && f.refs == 0 && f.kept == 0 {
		f.closeEntries()
	}
}

// keep lets operations begin after close too, until unkeep (run_keep_files). It
// reports false when the entries are closed.
func (f *sandboxFiles) keep() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed && f.kept == 0 {
		return false
	}
	f.kept++
	return true
}

func (f *sandboxFiles) unkeep() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kept--
	f.closeUnused()
}

func (f *sandboxFiles) incref() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed && f.kept == 0 {
		return errSandboxDenied
	}
	f.refs++
	return nil
}

func (f *sandboxFiles) decref() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refs--
	f.closeUnused()
}

// sbRetry calls fn until it does not fail with EINTR.
func sbRetry(fn func() error) error {
	for {
		err := fn()
		if err != unix.EINTR {
			return err
		}
	}
}

// sbOpenat is openat, retried on EINTR.
func sbOpenat(dirfd int, name string, flags int, mode uint32) (int, error) {
	for {
		fd, err := unix.Openat(dirfd, name, flags, mode)
		if err != unix.EINTR {
			return fd, err
		}
	}
}

// sbCloseFd closes fd (the table of descriptors, sandbox_fds.go) without
// waiting: the last operation that held the descriptor may close it, on any
// thread. The kernel sends what a socket with SO_LINGER has left by itself.
func sbCloseFd(fd int) error {
	if close_lingers(fd) {
		close_linger_off(fd)
	}
	return unix.Close(fd)
}

// sbValidFd checks that fd, a descriptor that the host grants, is open.
func sbValidFd(fd int) error {
	if fd < 0 {
		return unix.EBADF
	}
	var st unix.Stat_t
	return unix.Fstat(fd, &st)
}

// sbSearchOnly reports whether err, of the open of a directory for reading,
// says that it may only be searched: EACCES of its permissions, or of
// Landlock, or EPERM of macOS's Seatbelt, under the confinement of the
// child process of an Executor (the root package's confine_darwin.go),
// which lets the directories above an entry be searched but not read.
func sbSearchOnly(err error) bool {
	return (err == unix.EACCES || err == unix.EPERM) && sbSearchFlags != 0
}

// sbOpenDirPath opens the directory at the absolute path, for the walk,
// following its links (NewSandbox has evaluated them).
func sbOpenDirPath(path string) (int, error) {
	fd, err := sbOpenat(unix.AT_FDCWD, path, sbDirFlags, 0)
	if sbSearchOnly(err) {
		fd, err = sbOpenat(unix.AT_FDCWD, path, sbSearchFlags, 0)
	}
	return fd, err
}

// sbOpenDir opens the directory name of dirfd for the walk, without
// following a link: an errSymlink with the link's target when name is
// one.
func sbOpenDir(dirfd int, name string) (int, error) {
	fd, err := sbOpenat(dirfd, name, sbDirFlags, 0)
	if sbSearchOnly(err) {
		// A directory that may be searched but not read, as the kernel's
		// own walk allows.
		fd, err = sbOpenat(dirfd, name, sbSearchFlags, 0)
	}
	switch err {
	case nil:
		return fd, nil
	case unix.ELOOP, unix.ENOTDIR:
		return -1, sbCheckSymlink(dirfd, name, err)
	case unix.ENOTSUP:
		return -1, unix.ENOTDIR
	}
	return -1, err
}

// errSymlink reports that the last component is a symbolic link to be
// followed, and holds its target (Go's os.errSymlink).
type errSymlink string

func (errSymlink) Error() string { return "symbolic link" }

// sbCheckSymlink returns errSymlink with the target of name when it is a
// symbolic link, and origErr otherwise.
func sbCheckSymlink(dirfd int, name string, origErr error) error {
	target, err := sbReadlinkat(dirfd, name)
	if err != nil {
		return origErr
	}
	return errSymlink(target)
}

// sbReadlinkat is readlinkat, its buffer grown until the target fits.
func sbReadlinkat(dirfd int, name string) (string, error) {
	for n := 256; ; n *= 2 {
		b := make([]byte, n)
		var r int
		err := sbRetry(func() error {
			var e error
			r, e = unix.Readlinkat(dirfd, name, b)
			return e
		})
		if err != nil {
			return "", err
		}
		if r < n {
			return string(b[:r]), nil
		}
	}
}

// sbSplit splits the absolute path p into its components, dropping the
// empty ones and the "." ones but a last, and reports whether p ends in
// a slash (Go's splitPathInRoot).
func sbSplit(p string) (parts []string, endsInSlash bool) {
	for i := 0; i < len(p); {
		for i < len(p) && p[i] == '/' {
			i++
		}
		if i == len(p) {
			break
		}
		j := i
		for j < len(p) && p[j] != '/' {
			j++
		}
		if len(parts) > 0 && parts[len(parts)-1] == "." {
			parts = parts[:len(parts)-1]
		}
		parts = append(parts, p[i:j])
		i = j
	}
	endsInSlash = len(parts) > 0 && strings.HasSuffix(p, "/")
	return parts, endsInSlash
}

// sbSplitLink splits the target of a link spliced between prefix and
// suffix, as sbSplit and Go's splitPathInRoot do.
func sbSplitLink(target string, prefix, suffix []string) ([]string, bool) {
	parts, endsInSlash := sbSplit(target)
	out := slices.Clone(prefix)
	if len(suffix) > 0 && len(parts) > 0 && parts[len(parts)-1] == "." {
		parts = parts[:len(parts)-1]
	}
	out = append(out, parts...)
	out = append(out, suffix...)
	return out, endsInSlash
}

// absolute returns path made absolute against the process's working
// directory.
func sbAbsolute(path string) (string, error) {
	if strings.HasPrefix(path, "/") {
		return path, nil
	}
	wd, err := unix.Getwd()
	if err != nil {
		return "", err
	}
	if path == "" {
		return wd, nil
	}
	return wd + "/" + path, nil
}

// match returns the longest entry whose components begin parts, and the
// rest of parts.
func (f *sandboxFiles) match(parts []string) (*sandboxEntry, []string) {
	for _, e := range f.entries {
		if len(e.parts) <= len(parts) && slices.Equal(e.parts, parts[:len(e.parts)]) {
			return e, parts[len(e.parts):]
		}
	}
	return nil, nil
}

// sbMaxSymlinks is the number of symbolic links a path may pass through
// (Linux's limit; darwin's MAXSYMLINKS is 32).
const sbMaxSymlinks = 40

// locate returns the entry whose root parts lie in, and the rest of
// parts, resolving the links of the components outside the entries. The
// first wd components are the working directory.
func (f *sandboxFiles) locate(parts []string, wd int, follow bool) (*sandboxEntry, []string, error) {
	if e, rest := f.match(parts); e != nil {
		return e, rest, nil
	}
	parts, err := f.resolve(parts, wd, follow)
	if err != nil {
		return nil, nil, err
	}
	if e, rest := f.match(parts); e != nil {
		return e, rest, nil
	}
	return nil, nil, errSandboxDenied
}

// sbWayBack is the denial of a path that goes back with ".." from the
// directory dir, of which the code may not know whether it is there. walk
// makes it the denial that it holds.
type sbWayBack struct {
	error
	dir string
}

// above reports whether the directory parts is above an entry, or one.
func (f *sandboxFiles) above(parts []string) bool {
	return slices.ContainsFunc(f.entries, func(e *sandboxEntry) bool {
		return len(parts) <= len(e.parts) && slices.Equal(parts, e.parts[:len(parts)])
	})
}

// holds reports whether parts, which locate has refused, lead to a directory
// above an entry, or by a link to an entry itself. They exist, and the code
// may know it: it has the entry.
func (f *sandboxFiles) holds(parts []string, wd int) bool {
	parts, err := f.resolve(parts, wd, true)
	return err == nil && f.above(parts)
}

// resolve resolves the links of parts, whose first wd components are the
// working directory, up to the first entry, or to the end when the path leads
// to a directory outside the entries. It returns errSandboxDenied for what is
// not there, for a file, and for a link in the last component without follow.
//
// A ".." of the code goes back only from a directory above an entry and from
// the working directory and those above it. From any other it is refused, there
// or not: the path would tell the code which directories there are. A ".." in
// the target of a link is the host's.
func (f *sandboxFiles) resolve(parts []string, wd int, follow bool) ([]string, error) {
	parts = slices.Clone(parts)
	links := 0
	given := len(parts) // the components at the end that are not of a link
	// deny is the denial of a path that stops at its component i.
	deny := func(i int) error {
		if slices.Contains(parts[max(i, len(parts)-given):], "..") {
			return &sbWayBack{errSandboxDenied, "/" + strings.Join(parts[:i], "/")}
		}
		return errSandboxDenied
	}
	for i := 0; i < len(parts); {
		if e, _ := f.match(parts); e != nil {
			return parts, nil
		}
		switch parts[i] {
		case ".":
			parts = slices.Delete(parts, i, i+1)
			continue
		case "..":
			if i == 0 {
				parts = slices.Delete(parts, 0, 1)
				continue
			}
			if len(parts)-i <= given && i > wd && !f.above(parts[:i]) {
				return nil, deny(i)
			}
			parts = slices.Delete(parts, i-1, i+1)
			i--
			wd = min(wd, i)
			continue
		}
		last := i == len(parts)-1
		p := "/" + strings.Join(parts[:i+1], "/")
		var st unix.Stat_t
		if err := sbRetry(func() error { return unix.Lstat(p, &st) }); err != nil {
			return nil, deny(i + 1)
		}
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFLNK:
			if last && !follow {
				return nil, deny(i + 1)
			}
			links++
			if links > sbMaxSymlinks {
				return nil, deny(i + 1)
			}
			target, err := sbReadlinkat(unix.AT_FDCWD, p)
			if err != nil {
				return nil, deny(i + 1)
			}
			given = min(given, len(parts)-i-1)
			wd = min(wd, i)
			if strings.HasPrefix(target, "/") {
				parts, _ = sbSplitLink(target, nil, parts[i+1:])
				i = 0
			} else {
				parts, _ = sbSplitLink(target, parts[:i], parts[i+1:])
			}
		case unix.S_IFDIR:
			i++
		default:
			return nil, deny(i + 1)
		}
	}
	return parts, nil
}

// The flags of a walk.
const (
	// sbFollow follows a symbolic link in the last component.
	sbFollow = 1 << iota
	// sbOnName is an operation on the name of the last component, in the
	// directory that holds it (unlink, rmdir, rename, link): for an entry
	// itself, it is the name in the entry's parent, which must still be
	// the entry.
	sbOnName
	// sbCreatingDir is mkdir: a path that ends in a slash may name a
	// directory that does not exist yet.
	sbCreatingDir
	// sbNoTerminalSlash leaves a slash at the end to the operation.
	sbNoTerminalSlash
	// sbWriting is an operation that needs a Write entry, and sbQuiet one
	// whose refusal nobody is told of: both for SandboxConfig.Refused only.
	sbWriting
	sbQuiet
	// sbExisting answers EEXIST, not a refusal, for a directory above an
	// entry (mkdir).
	sbExisting
)

// sbAt is the last component of a path that a walk has resolved: its name
// in the directory dirfd, what the sandbox allows there, and whether the
// path ends in a slash.
type sbAt struct {
	dirfd       int
	name        string
	perm        sbPerm
	endsInSlash bool

	// root and parts give the path of the component (physical): the
	// directory the walk started from and the components below it.
	root  string
	parts []string
}

// physical returns the absolute path of the component as the walk
// resolved it, without links or "..".
func (a *sbAt) physical() string {
	p := a.root
	for _, part := range a.parts {
		if part == "." {
			continue
		}
		if p != "/" {
			p += "/"
		}
		p += part
	}
	return p
}

// sbFunc is an operation on the last component of a path. It may return
// an errSymlink to have the walk follow the link that the component is.
type sbFunc func(at *sbAt) error

// walk resolves path in the sandbox and calls fn on its last component.
// It returns fn's error, an error of the walk, or errSandboxDenied.
func (sb *Sandbox) walk(path string, flags int, fn sbFunc) error {
	err := sb.walkPath(path, flags, fn)
	if back, ok := err.(*sbWayBack); ok {
		// What the code lacks is the directory from which the path goes back.
		err, path, flags = back.error, back.dir, flags&^sbWriting
	}
	if err == nil || sb.refused == nil || flags&sbQuiet != 0 {
		return err
	}
	return sb.noteWalk(path, flags, err)
}

// noteWalk tells of the refusal of path, if err is one. A question about a
// file that is not there, as each import asks many, is no refusal that
// anybody could want to change.
func (sb *Sandbox) noteWalk(path string, flags int, err error) error {
	var denial sandboxDenial
	if _, noted := err.(sandboxNoted); noted || !errors.As(err, &denial) {
		return err
	}
	path, aerr := sbAbsolute(strings.Clone(path))
	if aerr != nil {
		return err
	}
	path = filepath.Clean(path)
	kind := SandboxRefusedRead
	if flags&sbWriting != 0 {
		kind = SandboxRefusedWrite
	} else {
		// The operating system may refuse this question too (Seatbelt).
		var st unix.Stat_t
		if serr := unix.Lstat(path, &st); serr == unix.ENOENT || serr == unix.ENOTDIR {
			return err
		}
	}
	sb.note(kind, path)
	return sandboxNoted{err}
}

// walkPath is walk without a word about a refusal.
func (sb *Sandbox) walkPath(path string, flags int, fn sbFunc) error {
	f := &sb.files
	if err := f.incref(); err != nil {
		return err
	}
	defer f.decref()
	if path == "" {
		return unix.ENOENT
	}
	// path can be the memory of a bytes object. The walk reads it more than once:
	// what it has checked is what it gives to the system.
	abs, err := sbAbsolute(strings.Clone(path))
	if err != nil {
		return err
	}
	parts, endsInSlash := sbSplit(abs)
	wd := 0
	if len(abs) > len(path) {
		dir, _ := sbSplit(abs[:len(abs)-len(path)])
		wd = len(dir)
	}
	w := sbWalk{flags: flags, fn: fn}
	for relocations := 0; ; relocations++ {
		if relocations > sbMaxSymlinks {
			return unix.ELOOP
		}
		e, rest, err := f.locate(parts, wd, flags&sbFollow != 0 || endsInSlash)
		if err != nil {
			if flags&sbExisting != 0 && f.holds(parts, wd) {
				return unix.EEXIST
			}
			return err
		}
		err = f.walkIn(&w, e, rest, endsInSlash)
		if rel, ok := err.(*sbRelocate); ok {
			// The path leaves the entry: an absolute link, or "..". Its
			// rest is resolved from the start, as a path of its own.
			parts, endsInSlash, wd = rel.parts, rel.endsInSlash, 0
			continue
		}
		return err
	}
}

// sbWalk is the state of a walk that goes on through the entries it
// leaves: its flags and operation, and the links it has followed.
type sbWalk struct {
	flags    int
	fn       sbFunc
	symlinks int
}

// sbRelocate is the error of walkIn for a path that leaves its entry, with
// the absolute path where it goes on.
type sbRelocate struct {
	parts       []string
	endsInSlash bool
}

func (*sbRelocate) Error() string { return "orochi: the path leaves the sandbox entry" }

// sbJoinParts returns the components of the directory root (an absolute
// path without links) followed by parts.
func sbJoinParts(root string, parts []string) []string {
	out, _ := sbSplit(root)
	return append(slices.Clone(out), parts...)
}

// walkIn resolves rest below the entry e and calls the operation of w
// (Go's doInRoot). A path that leaves e returns an *sbRelocate.
func (f *sandboxFiles) walkIn(w *sbWalk, e *sandboxEntry, rest []string, endsInSlash bool) error {
	flags, fn := w.flags, w.fn
	rootfd, rootPath := e.fd, e.path
	var parts []string
	fixed := 0 // the leading components that must stay as they are
	checkEntry := false
	switch {
	case e.dir && len(rest) == 0 && flags&sbOnName != 0:
		if e.parent < 0 {
			return errSandboxDenied // / itself
		}
		rootfd, rootPath, parts, fixed, checkEntry = e.parent, filepath.Dir(e.path), []string{e.name}, 1, true
	case e.dir && len(rest) == 0:
		return fn(&sbAt{dirfd: e.fd, name: ".", perm: e.perm, endsInSlash: endsInSlash, root: e.path})
	case e.dir:
		parts = slices.Clone(rest)
	default:
		rootfd, rootPath, parts, fixed = e.parent, filepath.Dir(e.path), append([]string{e.name}, rest...), 1
	}

	dirfd := rootfd
	defer func() {
		if dirfd != rootfd {
			unix.Close(dirfd)
		}
	}()
	restart := func() {
		if dirfd != rootfd {
			unix.Close(dirfd)
		}
		dirfd = rootfd
	}
	perm := e.perm

	const maxSteps = 255
	const maxRestarts = 8
	i, steps, restarts := 0, 0, 0
	for {
		steps++
		if steps > maxSteps && restarts > maxRestarts {
			return unix.ENAMETOOLONG
		}

		if parts[i] == ".." {
			// Start over from the root without the components that the
			// ".." components remove.
			restarts++
			end := i + 1
			for end < len(parts) && parts[end] == ".." {
				end++
			}
			count := end - i
			if count > i-fixed {
				// Out of the entry: parts[:i] are the directories the walk
				// opened, without links, so ".." removes them.
				up := sbJoinParts(rootPath, parts[:i])
				if count > len(up) {
					count = len(up) // "/.." is "/"
				}
				up = append(up[:len(up)-count], parts[end:]...)
				return &sbRelocate{parts: up, endsInSlash: endsInSlash}
			}
			parts = slices.Delete(parts, i-count, end)
			if len(parts) == 0 {
				parts = []string{"."}
			}
			i = 0
			restart()
			perm = e.perm
			continue
		}

		var err error
		if i == len(parts)-1 {
			name := parts[i]
			if endsInSlash && flags&sbNoTerminalSlash == 0 {
				var st unix.Stat_t
				err = sbRetry(func() error { return unix.Fstatat(dirfd, name, &st, unix.AT_SYMLINK_NOFOLLOW) })
				switch {
				case err == unix.ENOENT && flags&sbCreatingDir != 0:
					err = nil
				case err != nil:
				case st.Mode&unix.S_IFMT == unix.S_IFDIR:
				case st.Mode&unix.S_IFMT == unix.S_IFLNK:
					err = sbCheckSymlink(dirfd, name, unix.ENOTDIR)
				default:
					err = unix.ENOTDIR
				}
			}
			if err == nil {
				lastPerm := perm
				if checkEntry || f.mixed {
					var st unix.Stat_t
					serr := sbRetry(func() error { return unix.Fstatat(dirfd, name, &st, unix.AT_SYMLINK_NOFOLLOW) })
					if checkEntry && i == 0 && (serr != nil || sandboxStatID(&st) != e.id) {
						// The name in the parent is not the entry any more.
						return errSandboxDenied
					}
					if serr == nil && f.mixed {
						if e2 := f.byID[sandboxStatID(&st)]; e2 != nil {
							lastPerm = e2.perm
						}
					}
				}
				err = fn(&sbAt{dirfd: dirfd, name: name, perm: lastPerm, endsInSlash: endsInSlash, root: rootPath, parts: parts})
				if err == nil {
					return nil
				}
			}
		} else {
			var fd int
			fd, err = sbOpenDir(dirfd, parts[i])
			if err == nil {
				if dirfd != rootfd {
					unix.Close(dirfd)
				}
				dirfd = fd
				if f.mixed {
					var st unix.Stat_t
					if serr := unix.Fstat(fd, &st); serr != nil {
						return serr
					}
					if e2 := f.byID[sandboxStatID(&st)]; e2 != nil {
						perm = e2.perm
					}
				}
			}
		}

		switch target := err.(type) {
		case nil:
		case errSymlink:
			if i < fixed {
				return errSandboxDenied // the entry itself became a link
			}
			w.symlinks++
			if w.symlinks > sbMaxSymlinks {
				return unix.ELOOP
			}
			if string(target) == "" {
				return unix.ENOENT
			}
			lastPart := i == len(parts)-1
			if strings.HasPrefix(string(target), "/") {
				// An absolute link: the path goes on from it.
				newparts, newEndsInSlash := sbSplitLink(string(target), nil, parts[i+1:])
				return &sbRelocate{parts: newparts, endsInSlash: endsInSlash || (lastPart && newEndsInSlash)}
			}
			newparts, newEndsInSlash := sbSplitLink(string(target), parts[:i], parts[i+1:])
			if lastPart && newEndsInSlash {
				endsInSlash = true
			}
			if len(newparts) < i || !slices.Equal(parts[:i], newparts[:i]) {
				i = 0
				restart()
				perm = e.perm
			}
			parts = newparts
			if len(parts) == 0 {
				parts = []string{"."}
			}
			continue
		default:
			return err
		}
		i++
	}
}

// sbDirFlags are the flags of the directories of the walk.
const sbDirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

// sbNeed is the check of the permission an operation needs.
func sbNeed(perm, need sbPerm) error {
	if perm < need {
		return errSandboxDenied
	}
	return nil
}

// sandboxDevNull is os.devnull, which may be opened for reading and
// writing, and stat'ed, without an entry.
const sandboxDevNull = "/dev/null"

// sbOpenDevNull opens os.devnull, which must be the character device.
func sbOpenDevNull(flags int, mode uint32) (int, error) {
	if flags&(unix.O_CREAT|unix.O_EXCL) == unix.O_CREAT|unix.O_EXCL || flags&sbOpenNoFollowFlags != 0 {
		return -1, errSandboxDenied
	}
	fd, err := sbOpenat(unix.AT_FDCWD, sandboxDevNull, flags|unix.O_NOFOLLOW, mode)
	if err != nil {
		return -1, err
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFCHR {
		unix.Close(fd)
		return -1, errSandboxDenied
	}
	return fd, nil
}

// sbWriteFlags are the flags of open that need a Write entry.
const sbWriteFlags = unix.O_WRONLY | unix.O_RDWR | unix.O_CREAT | unix.O_TRUNC | unix.O_APPEND

// Open is open(2) of path in the sandbox: a Write entry for the flags that
// write or create, a Read entry otherwise. A link in the last component is
// followed, inside the root, unless flags has O_NOFOLLOW (or darwin's
// O_SYMLINK), or O_CREAT with O_EXCL. The descriptor is the caller's.
func (sb *Sandbox) Open(path string, flags int, mode uint32) (int, error) {
	return sb.openWith(path, flags, mode, sbOpenat)
}

// openWith is Open with openat for the system call that opens the file.
func (sb *Sandbox) openWith(path string, flags int, mode uint32,
	openat func(dirfd int, name string, flags int, mode uint32) (int, error)) (int, error) {
	if path == sandboxDevNull {
		return sbOpenDevNull(flags, mode)
	}
	need := sbCode // and more for a file, below
	if flags&sbWriteFlags != 0 {
		need = sbWrite
	}
	userNoFollow := flags&sbOpenNoFollowFlags != 0
	createExcl := flags&(unix.O_CREAT|unix.O_EXCL) == unix.O_CREAT|unix.O_EXCL
	follow := !userNoFollow && !createExcl
	wflags := 0
	if follow {
		wflags |= sbFollow
	}
	if need == sbWrite {
		wflags |= sbWriting
	}
	fd := -1
	err := sb.walk(path, wflags, func(at *sbAt) error {
		if err := sbNeed(at.perm, need); err != nil {
			return err
		}
		// Where only code may be read, anything else that opens is a
		// directory.
		dirOnly := at.perm == sbCode && !sbCodeName(at.name)
		oflags := flags
		if dirOnly {
			oflags |= unix.O_DIRECTORY
		}
		// A terminal does not become the one of the process (O_NOCTTY).
		nfd, err := openat(at.dirfd, at.name, oflags|unix.O_NOFOLLOW|unix.O_NOCTTY, mode)
		if err != nil {
			if follow && (err == unix.ELOOP || err == unix.ENOTDIR) {
				if dirOnly && err == unix.ENOTDIR && flags&unix.O_DIRECTORY == 0 {
					err = errSandboxDenied // unless it is a link
				}
				return sbCheckSymlink(at.dirfd, at.name, err)
			}
			if dirOnly && err == unix.ENOTDIR && flags&unix.O_DIRECTORY == 0 {
				return errSandboxDenied
			}
			if createExcl && err == unix.ELOOP {
				err = unix.EEXIST
			}
			return err
		}
		if sbOpenPathFlag != 0 && flags&sbOpenPathFlag != 0 && follow {
			// O_PATH with O_NOFOLLOW opens a link itself.
			var st unix.Stat_t
			if unix.Fstat(nfd, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK {
				unix.Close(nfd)
				return sbCheckSymlink(at.dirfd, at.name, unix.ELOOP)
			}
		}
		fd = nfd
		return nil
	})
	return fd, err
}

// sandbox_open_intr is sb.Open for the thread of ts, which waits for the
// other end when path is a FIFO: the signals and the cancellation of e
// interrupt it (intr_call), and the error is EINTR then.
func sandbox_open_intr(ts *ThreadState, e eintr, sb *Sandbox, path string, flags int, mode uint32) (int, error) {
	return sb.openWith(path, flags, mode, func(dirfd int, name string, flags int, mode uint32) (int, error) {
		fd := intr_call(ts, e, intr_again, func() int {
			return posix_result_n[int](ts)(unix.Openat(dirfd, name, flags, mode))
		})
		if fd < 0 {
			return -1, unix.Errno(ts.errno)
		}
		return fd, nil
	})
}

// sbResolveLast returns an errSymlink when follow is set and the last
// component is a symbolic link, so that the walk follows it before an
// operation that does not follow links itself.
func sbResolveLast(at *sbAt, follow bool) error {
	if !follow {
		return nil
	}
	var st unix.Stat_t
	if err := sbRetry(func() error { return unix.Fstatat(at.dirfd, at.name, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		return sbCheckSymlink(at.dirfd, at.name, unix.ELOOP)
	}
	return nil
}

func sbWalkFlags(follow bool) int {
	if follow {
		return sbFollow
	}
	return 0
}

// Stat is stat(2) (follow) or lstat(2) of path in the sandbox: a Read
// entry.
func (sb *Sandbox) Stat(path string, follow bool, st *unix.Stat_t) error {
	if path == sandboxDevNull {
		return sbRetry(func() error { return unix.Stat(path, st) })
	}
	return sb.walk(path, sbWalkFlags(follow), func(at *sbAt) error {
		if err := sbNeed(at.perm, sbCode); err != nil {
			return err
		}
		if err := sbRetry(func() error { return unix.Fstatat(at.dirfd, at.name, st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
			return err
		}
		if follow && st.Mode&unix.S_IFMT == unix.S_IFLNK {
			return sbCheckSymlink(at.dirfd, at.name, unix.ELOOP)
		}
		return nil
	})
}

// Access is access(2) or faccessat(2) of path in the sandbox: a Read
// entry, and W_OK is refused where the sandbox does not allow writing.
func (sb *Sandbox) Access(path string, mode uint32, follow, effective bool) error {
	flags := unix.AT_SYMLINK_NOFOLLOW
	if effective {
		flags |= unix.AT_EACCESS
	}
	if path == sandboxDevNull {
		return sbRetry(func() error { return unix.Faccessat(unix.AT_FDCWD, path, mode, flags&^unix.AT_SYMLINK_NOFOLLOW) })
	}
	return sb.walk(path, sbWalkFlags(follow), func(at *sbAt) error {
		if err := sbNeed(at.perm, sbCode); err != nil {
			return err
		}
		if err := sbResolveLast(at, follow); err != nil {
			return err
		}
		if mode&unix.W_OK != 0 && at.perm < sbWrite {
			return errSandboxDenied
		}
		return sbRetry(func() error { return unix.Faccessat(at.dirfd, at.name, mode, flags) })
	})
}

// Readlink is readlink(2) of path in the sandbox: a Read entry.
func (sb *Sandbox) Readlink(path string) (string, error) {
	var target string
	err := sb.walk(path, 0, func(at *sbAt) error {
		if err := sbNeed(at.perm, sbCode); err != nil {
			return err
		}
		t, err := sbReadlinkat(at.dirfd, at.name)
		target = t
		return err
	})
	return target, err
}

// sbNames orders the changes of names that the code of a sandbox makes
// (Mkdir, Unlink, Rename, Link: read) before or after an AF_UNIX bind
// (BindUnix: write), whose path the kernel resolves again after the walk,
// which cannot hand it a directory: so no link or directory that the code
// of any sandbox of the process renames, links or removes changes the
// path between the check and the bind. (It cannot make a link: os.symlink
// is refused.)
var sbNames sync.RWMutex

// BindUnix is bind(2) of the AF_UNIX socket fd to addr, of length addrlen,
// whose path is path: UnixAddr's check of path and the bind are made
// while the code of no sandbox changes a name (sbNames). bind is the
// function that makes the call. The socket address stays the path that
// the code gave, as getsockname reports it: a bind through
// /proc/self/fd, as for connect, would make that the address, which
// getsockname returns and peers see.
func (sb *Sandbox) BindUnix(path string, bind func() error) error {
	sbNames.Lock()
	defer sbNames.Unlock()
	if _, err := sb.UnixAddr(path, true); err != nil {
		return err
	}
	return bind()
}

// Mkdir is mkdir(2) of path in the sandbox: a Write entry. For a directory
// above an entry it fails with EEXIST, as without a sandbox: os.makedirs of an
// entry finds with os.path.exists that its parent is not there, as the code may
// not stat it, tries to make it, and goes on only after FileExistsError.
func (sb *Sandbox) Mkdir(path string, mode uint32) error {
	sbNames.RLock()
	defer sbNames.RUnlock()
	flags := sbCreatingDir | sbWriting | sbExisting
	if sbMkdirNoTerminalSlash {
		flags |= sbNoTerminalSlash
	}
	return sb.walk(path, flags, func(at *sbAt) error {
		if err := sbNeed(at.perm, sbWrite); err != nil {
			return err
		}
		return sbRetry(func() error { return unix.Mkdirat(at.dirfd, at.name, mode) })
	})
}

// Unlink is unlink(2) or, with dir, rmdir(2) of path in the sandbox: a
// Write entry.
func (sb *Sandbox) Unlink(path string, dir bool) error {
	sbNames.RLock()
	defer sbNames.RUnlock()
	uflags := 0
	if dir {
		uflags = unix.AT_REMOVEDIR
	}
	return sb.walk(path, sbOnName|sbWriting, func(at *sbAt) error {
		if err := sbNeed(at.perm, sbWrite); err != nil {
			return err
		}
		if at.name == "." {
			return unix.EINVAL
		}
		return sbRetry(func() error { return unix.Unlinkat(at.dirfd, at.name, uflags) })
	})
}

// Rename is rename(2) of src to dst in the sandbox: Write entries for both.
func (sb *Sandbox) Rename(src, dst string) error {
	sbNames.RLock()
	defer sbNames.RUnlock()
	return sb.walk(src, sbOnName|sbWriting, func(s *sbAt) error {
		if err := sbNeed(s.perm, sbWrite); err != nil {
			return err
		}
		return sb.walk(dst, sbOnName|sbCreatingDir|sbWriting, func(d *sbAt) error {
			if err := sbNeed(d.perm, sbWrite); err != nil {
				return err
			}
			if d.endsInSlash {
				var st unix.Stat_t
				if err := unix.Fstatat(s.dirfd, s.name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
					return err
				}
				if st.Mode&unix.S_IFMT != unix.S_IFDIR {
					return unix.ENOTDIR
				}
			}
			return sbRetry(func() error { return unix.Renameat(s.dirfd, s.name, d.dirfd, d.name) })
		})
	})
}

// Link is link(2) of src to dst in the sandbox: Write entries for both,
// since writing through the new name changes the file of src. follow
// follows a link in the last component of src, inside its root.
func (sb *Sandbox) Link(src, dst string, follow bool) error {
	sbNames.RLock()
	defer sbNames.RUnlock()
	return sb.walk(src, sbOnName|sbWalkFlags(follow)|sbWriting, func(s *sbAt) error {
		if err := sbNeed(s.perm, sbWrite); err != nil {
			return err
		}
		if err := sbResolveLast(s, follow); err != nil {
			return err
		}
		return sb.walk(dst, sbOnName|sbWriting, func(d *sbAt) error {
			if err := sbNeed(d.perm, sbWrite); err != nil {
				return err
			}
			return sbRetry(func() error { return unix.Linkat(s.dirfd, s.name, d.dirfd, d.name, 0) })
		})
	})
}

// sandboxDeniesSetID reports whether mode has S_ISUID or S_ISGID, which a
// sandbox does not give a file: another user who runs the program of the
// file would run it as the user or the group of the host. It raises the
// PermissionError then, with the file name filename (NULL for none). A
// directory may have S_ISGID, which gives its group to the files made in it
// (sbChmod).
func sandboxDeniesSetID(ts *ThreadState, mode int, filename Value) bool {
	if ts.interp.sandbox == nil || mode&(unix.S_ISUID|unix.S_ISGID) == 0 {
		return false
	}
	sandboxRaise(ts, errSandboxForbidden, filename)
	return true
}

// sbChmod changes the mode of name in dirfd, never through a link, by the
// rule of sandboxDeniesSetID.
func sbChmod(dirfd int, name string, mode uint32) error {
	if mode&(unix.S_ISUID|unix.S_ISGID) == 0 {
		return sbChmodNoFollow(dirfd, name, mode)
	}
	return sbChmodSetGID(dirfd, name, mode, nil)
}

// sbChmodSetGID changes the mode of the directory name in dirfd to one with
// S_ISGID. It opens the directory, so that what it changes is one whatever
// the name becomes meanwhile, and calls check, if there is one, with the
// descriptor before the change.
func sbChmodSetGID(dirfd int, name string, mode uint32, check func(fd int) error) error {
	if mode&unix.S_ISUID != 0 {
		return errSandboxForbidden
	}
	var fd int
	err := sbRetry(func() (err error) {
		fd, err = unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		return err
	})
	if err == unix.ENOTDIR || err == unix.ELOOP {
		return errSandboxForbidden
	}
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if check != nil {
		if err := check(fd); err != nil {
			return err
		}
	}
	return sbRetry(func() error { return unix.Fchmod(fd, mode) })
}

// Fchmod is fchmod(2) of the descriptor fd in the sandbox: CheckFdChange,
// and the rule of sandboxDeniesSetID.
func (sb *Sandbox) Fchmod(fd int, mode uint32) error {
	if mode&(unix.S_ISUID|unix.S_ISGID) != 0 {
		return sbChmodSetGID(fd, ".", mode, sb.CheckFdChange)
	}
	if err := sb.CheckFdChange(fd); err != nil {
		return err
	}
	return sbRetry(func() error { return unix.Fchmod(fd, mode) })
}

// Chmod is chmod(2) (follow) or lchmod of path in the sandbox: a Write
// entry. The change itself never follows a link (sbChmodNoFollow).
func (sb *Sandbox) Chmod(path string, mode uint32, follow bool) error {
	return sb.walk(path, sbWalkFlags(follow)|sbWriting, func(at *sbAt) error {
		if err := sbNeed(at.perm, sbWrite); err != nil {
			return err
		}
		if err := sbResolveLast(at, follow); err != nil {
			return err
		}
		return sbChmod(at.dirfd, at.name, mode)
	})
}

// Chown is chown(2) (follow) or lchown(2) of path in the sandbox: a Write
// entry.
func (sb *Sandbox) Chown(path string, uid, gid int, follow bool) error {
	return sb.walk(path, sbWalkFlags(follow)|sbWriting, func(at *sbAt) error {
		if err := sbNeed(at.perm, sbWrite); err != nil {
			return err
		}
		if err := sbResolveLast(at, follow); err != nil {
			return err
		}
		return sbRetry(func() error { return unix.Fchownat(at.dirfd, at.name, uid, gid, unix.AT_SYMLINK_NOFOLLOW) })
	})
}

// Utime is utimensat(2) of path in the sandbox: a Write entry. times nil
// is now.
func (sb *Sandbox) Utime(path string, times *[2]unix.Timespec, follow bool) error {
	var ts []unix.Timespec // nil: now
	if times != nil {
		ts = times[:]
	}
	return sb.walk(path, sbWalkFlags(follow)|sbWriting, func(at *sbAt) error {
		if err := sbNeed(at.perm, sbWrite); err != nil {
			return err
		}
		if err := sbResolveLast(at, follow); err != nil {
			return err
		}
		return sbRetry(func() error { return unix.UtimesNanoAt(at.dirfd, at.name, ts, unix.AT_SYMLINK_NOFOLLOW) })
	})
}

// Truncate is truncate(2) of path in the sandbox: a Write entry. The file
// is opened for writing (without blocking on a FIFO) and ftruncate'd.
func (sb *Sandbox) Truncate(path string, length int64) error {
	fd, err := sb.Open(path, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		if err == unix.ENXIO {
			err = unix.EINVAL // a FIFO without a reader
		}
		return err
	}
	defer unix.Close(fd)
	return sbRetry(func() error { return unix.Ftruncate(fd, length) })
}

// WithFile calls fn with a descriptor of the file of path in the sandbox,
// for a function of os that has no form with a directory descriptor
// (statvfs, pathconf, the extended attributes): follow is false
// for a symbolic link itself. It is a Write entry when write is true, and
// a Read entry when not. The descriptor is one that only names the file
// where the system has such descriptors (O_PATH on linux); on darwin the
// file is opened for reading, so one that the user cannot read is refused
// (EACCES) here, and a socket too (EOPNOTSUPP), where the functions take
// them by path.
func (sb *Sandbox) WithFile(path string, follow, write bool, fn func(fd int) error) error {
	const flags = unix.O_RDONLY | unix.O_NONBLOCK | unix.O_NOCTTY | unix.O_CLOEXEC | sbOpenLinkFlags
	need, wflags := sbRead, sbWalkFlags(follow)
	if write {
		need = sbWrite
		wflags |= sbWriting
	} else if path == sandboxDevNull {
		fd, err := sbOpenDevNull(unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		defer unix.Close(fd)
		return fn(fd)
	}
	return sb.walk(path, wflags, func(at *sbAt) error {
		if err := sbNeed(at.perm, need); err != nil {
			return err
		}
		if err := sbResolveLast(at, follow); err != nil {
			return err
		}
		fd, err := sbOpenat(at.dirfd, at.name, flags, 0)
		if err != nil {
			return err
		}
		defer unix.Close(fd)
		return fn(fd)
	})
}

// CheckFdChange is the check of a change to the file of the descriptor fd
// (fchmod, fchown, futimens, ftruncate): the file's current path must be
// in a Write entry and name that file still. It fails when the path
// cannot be found.
func (sb *Sandbox) CheckFdChange(fd int) error { return sb.checkFd(fd, sbWrite) }

// CheckFdRead is the check of a listing of the directory of the
// descriptor fd (listdir and scandir of a descriptor): its current path
// must be in a Read entry and name that directory still, as for a listing
// by path. The descriptor may be one that the code did not open: the
// host's, or the sandbox's own of the directory that holds an entry.
func (sb *Sandbox) CheckFdRead(fd int) error { return sb.checkFd(fd, sbCode) }

// checkFd checks that the current path of the file of fd is where the
// sandbox allows need.
func (sb *Sandbox) checkFd(fd int, need sbPerm) error {
	var fst unix.Stat_t
	if err := unix.Fstat(fd, &fst); err != nil {
		return err
	}
	path, ok := sbFdPath(fd)
	if !ok || !strings.HasPrefix(path, "/") {
		return errSandboxDenied
	}
	err := sb.walk(path, sbQuiet, func(at *sbAt) error {
		if err := sbNeed(at.perm, need); err != nil {
			return err
		}
		var st unix.Stat_t
		if err := sbRetry(func() error { return unix.Fstatat(at.dirfd, at.name, &st, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
			return err
		}
		if sandboxStatID(&st) != sandboxStatID(&fst) {
			return errSandboxDenied
		}
		return nil
	})
	if err != nil {
		return errSandboxDenied
	}
	return nil
}

// Chdir is chdir(2) of path in the sandbox: a directory that the code may
// list. It is for a process that is the code's (sandboxOwnProcess). A relative
// path that another thread resolves meanwhile starts at one of the two
// directories, and is walked in the entries like any other. The path of the
// working directory changes nothing: a helper process of multiprocessing goes
// to that of its program, where it is.
func (sb *Sandbox) Chdir(path string) error {
	if wd, err := unix.Getwd(); err == nil && path == wd {
		return nil
	}
	fd, err := sb.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return sbRetry(func() error { return unix.Fchdir(fd) })
}

// Fchdir is fchdir(2) of fd in the sandbox, as Chdir.
func (sb *Sandbox) Fchdir(fd int) error {
	if err := sb.CheckFdRead(fd); err != nil {
		return err
	}
	return sbRetry(func() error { return unix.Fchdir(fd) })
}

// readFile reads the file at path in the sandbox: a Read entry.
func (sb *Sandbox) readFile(path string) ([]byte, error) {
	fd, err := sb.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	return readRegularFd(fd, path, math.MaxInt64-1)
}

// readRegularFd reads the file of fd, whose path is path, and closes it. It
// refuses a file larger than limit and one that is not a regular file, such
// as a FIFO or a device, whose read could block or have no end.
func readRegularFd(fd int, path string, limit int64) ([]byte, error) {
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, unix.EINVAL
	}
	if st.Size > limit {
		return nil, unix.EFBIG
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, unix.EFBIG
	}
	return data, err
}

// readRegularFile reads the regular file at path, of limit bytes at most,
// in the sandbox of the interpreter of ts when it has one: a source line
// that PyErr_FormatExceptionNoCode shows. It does not block.
func readRegularFile(ts *ThreadState, path string, limit int64) ([]byte, error) {
	if data, err, ours := programReadFile(ts, path); ours { // program_files.go
		if err == nil && int64(len(data)) > limit {
			return nil, unix.EFBIG
		}
		return data, err
	}
	const flags = unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NONBLOCK | unix.O_NOCTTY
	var fd int
	var err error
	if sb := ts.interp.sandbox; sb != nil {
		fd, err = sb.Open(path, flags, 0)
	} else {
		fd, err = unix.Open(path, flags, 0)
	}
	if err != nil {
		return nil, err
	}
	return readRegularFd(fd, path, limit)
}

// sandboxDeniesWhence is sandboxDeniesValue for the whence of lseek(2).
func sandboxDeniesWhence(ts *ThreadState, whence int) bool {
	return sandboxDeniesValue(ts, whence, unix.SEEK_SET, unix.SEEK_CUR, unix.SEEK_END, unix.SEEK_DATA, unix.SEEK_HOLE)
}

// sandboxFcntl returns what is known of the fcntl command cmd.
func sandboxFcntl(cmd int) sbCommand { return sbFcntlCommands[cmd] }

// sandboxIoctl returns what is known of the ioctl request req. The kernels
// read the request as 32 bits; one with other bits set is not known.
func sandboxIoctl(req uint64) sbCommand {
	if req>>32 != 0 {
		return sbCommand{}
	}
	return sbIoctlCommands[uint32(req)]
}

// sandboxArgument reports whether a sandboxed interpreter may give the
// command cmd an argument of size bytes, or a number (sbArgNumber), and
// raises the PermissionError if not. It allows everything without a
// sandbox.
func sandboxArgument(ts *ThreadState, cmd sbCommand, size int) bool {
	if ts.interp.sandbox == nil || size == sbArgNumber && cmd.arg < 0 || size >= cmd.arg && cmd.arg > 0 {
		return true
	}
	sandboxForbid(ts)
	return false
}

// UnixAddr checks the AF_UNIX path of a socket call: bind needs a Write
// entry for the directory that is to hold the socket; connect, sendto and
// sendmsg need one for the socket, whose links the walk follows in the
// sandbox. It returns a descriptor of the socket that the call must name
// instead of path (sbUnixPin, linux), to be closed after the call, or -1
// when the call names path itself: the kernel resolves path again then.
// For bind, the check and the call are made while the code of no sandbox
// changes a name (BindUnix); for connect on darwin, a link that is
// renamed into the path in between is followed (see docs/go-api.md).
func (sb *Sandbox) UnixAddr(path string, bind bool) (int, error) {
	pinned := -1
	flags := sbFollow | sbWriting
	if bind {
		flags = sbWriting
	}
	err := sb.walk(path, flags, func(at *sbAt) error {
		if err := sbNeed(at.perm, sbWrite); err != nil {
			return err
		}
		if bind {
			return nil
		}
		fd, err := sbUnixPin(at.dirfd, at.name)
		if err != nil {
			return err
		}
		pinned = fd
		return nil
	})
	if err != nil && pinned >= 0 {
		unix.Close(pinned)
		pinned = -1
	}
	return pinned, err
}

// openFile opens the file at path for reading in the sandbox (a Read
// entry).
func (sb *Sandbox) openFile(path string) (*os.File, error) {
	fd, err := sb.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

// exists is stat (follow) or lstat of path in the sandbox, for its error.
func (sb *Sandbox) exists(path string, follow bool) error {
	var st unix.Stat_t
	return sb.Stat(path, follow, &st)
}

// CheckPath checks path for Go code of the host that is to open it itself: a
// Write entry when write is true, else what the code may read or list. Links are
// followed, as Open follows them. What is not there has the permission of the
// directory that is to hold it. An error that is no refusal is the one that an
// open would have: a ".." after a directory that is not there, a link into one, a
// file where a directory should be.
func (sb *Sandbox) CheckPath(path string, write bool) error {
	if path == sandboxDevNull {
		return nil
	}
	need, flags := sbCode, sbFollow|sbNoTerminalSlash
	if write {
		need = sbWrite
		flags |= sbWriting
	}
	onlyCode := false // the path ends where only code may be read
	check := func(at *sbAt) error {
		if err := sbNeed(at.perm, need); err != nil {
			return err
		}
		onlyCode = at.perm == sbCode
		var st unix.Stat_t
		err := sbRetry(func() error { return unix.Fstatat(at.dirfd, at.name, &st, unix.AT_SYMLINK_NOFOLLOW) })
		switch {
		case err == unix.ENOENT && !onlyCode:
			return nil
		case err != nil:
			return err
		case st.Mode&unix.S_IFMT == unix.S_IFLNK:
			return sbCheckSymlink(at.dirfd, at.name, unix.ELOOP)
		case onlyCode && st.Mode&unix.S_IFMT != unix.S_IFDIR && !sbCodeName(at.name):
			return errSandboxDenied
		}
		return nil
	}
	lstat := func(at *sbAt) error {
		var st unix.Stat_t
		return sbRetry(func() error { return unix.Fstatat(at.dirfd, at.name, &st, unix.AT_SYMLINK_NOFOLLOW) })
	}
	for {
		err := sb.walk(path, flags, check)
		if err != unix.ENOENT || onlyCode {
			return err
		}
		// A directory of the path is not there: ask for that one. But a link at
		// the end, to what is not there, could lead anywhere later.
		p := strings.TrimRight(path, "/")
		i := strings.LastIndexByte(p, '/')
		if i <= 0 || p[i+1:] == ".." || sb.walk(p, sbQuiet, lstat) != unix.ENOENT {
			return err
		}
		path = p[:i]
	}
}

// SQLiteFile checks a database file before SQLite opens it for a
// connection, ATTACH or VACUUM INTO (sqlite3sandbox.go): a Read entry for
// the file when write is false (mode=ro), else a Write entry for the file
// and for the directory that holds it, where SQLite makes its journals.
// Links are followed in the sandbox, as SQLite resolves them.
func (sb *Sandbox) SQLiteFile(path string, write bool) error {
	need, flags := sbRead, sbFollow
	if write {
		need = sbWrite
		flags |= sbWriting
	}
	dir := ""
	err := sb.walk(path, flags, func(at *sbAt) error {
		if err := sbNeed(at.perm, need); err != nil {
			return err
		}
		if err := sbResolveLast(at, true); err != nil && err != unix.ENOENT {
			return err
		}
		dir = filepath.Dir(at.physical())
		return nil
	})
	if err != nil || !write {
		return err
	}
	return sb.walk(dir, flags, func(at *sbAt) error {
		return sbNeed(at.perm, sbWrite)
	})
}
