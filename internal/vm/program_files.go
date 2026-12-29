package vm

// The files of the program of an orochi-compile binary, as files. orochi:
// none of this is CPython's. The program sees its files, and those of its
// packages, at paths below the executable's (embedded_stdlib.go), where the
// system has nothing: the executable is a file, so that any path below it
// fails with ENOTDIR. The functions that open, list and examine files ask
// programFiles before the system for a path that begins with the
// executable's and a slash, so that Path(__file__).parent / "templates" is a
// directory in a binary as it is beside a script:
//
//   - open, os.open, io.FileIO and what is made of them give a real
//     descriptor, of an anonymous file that holds a copy of the data
//     (program_files_unix.go), so that read, seek, mmap, sendfile and the
//     functions of a child process need to know nothing of it. Only reading
//     is possible: with a flag that writes, the error is EROFS.
//   - stat, lstat, fstat, access, listdir, scandir, readlink and, on Linux,
//     getxattr and listxattr answer from the zip. The mode is that of an
//     ordinary file, 0644 (0755 for a directory), so that what shutil copies
//     from the binary can be changed; the time is that of the file when the
//     binary was built, in whole seconds; the device is the executable's, and
//     the inode number a hash of the name, larger than those of real files.
//   - listdir and scandir of the executable's path itself, which for the
//     system is no directory, list the program's root, so that os.walk and
//     glob work from Path(__file__).parent. stat says that it is a file.
//   - All other functions hand the path to the system, whose answer is
//     ENOTDIR: chdir, exec, unlink, mkdir, dir_fd with a descriptor of the
//     directory (which os.open does not give) and so on.
//
// A sandboxed interpreter reads these files without a Read entry, as its
// imports do: they are part of the executable, not of the host's files.
//
// An interpreter without such a program has no programFiles: the functions
// test one pointer and go on.

import (
	"errors"
	"hash/fnv"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
)

// programFiles are the files of the program. All the interpreters of the
// process share one (PyConfig.programFiles).
type programFiles struct {
	fsys fs.FS
	// roots are the ways in which the program may write the executable's
	// path: as sys.path[0] has it, cleaned, and without symbolic links, as
	// os.path.realpath gives it.
	roots []string
	// clean and base are the cleaned path and its last element.
	clean, base string
	dev         uint64 // the device that the executable is on
	temp        string // the directory for unlinkedFile

	mu sync.Mutex
	// opened has the descriptors that open gave, by their numbers, for
	// fstat. An entry stays when its descriptor is closed, until open gives
	// the number again: the file that it names tells (programOpened).
	opened map[int]programOpened
}

func newProgramFiles(fsys fs.FS, root string) *programFiles {
	p := &programFiles{fsys: fsys, clean: filepath.Clean(root), base: "/" + filepath.Base(root) + "/", dev: fileDevice(root), opened: make(map[int]programOpened)}
	p.roots = append(p.roots, root)
	if p.clean != root {
		p.roots = append(p.roots, p.clean)
	}
	if real, err := filepath.EvalSymlinks(root); err == nil && !slices.Contains(p.roots, real) {
		p.roots = append(p.roots, real)
	}
	return p
}

// below returns what follows the executable's path and a slash in name, and
// whether name begins with them.
func (p *programFiles) below(name string) (rest string, ok bool) {
	for _, root := range p.roots {
		if len(name) > len(root) && name[len(root)] == '/' && name[:len(root)] == root {
			return name[len(root)+1:], true
		}
	}
	// The path in another spelling, such as /cwd/./app/x for /cwd/app/x.
	for end := 0; ; {
		i := strings.Index(name[end:], p.base)
		if i < 0 {
			return "", false
		}
		end += i + len(p.base) - 1
		if filepath.Clean(name[:end]) == p.clean {
			return name[end+1:], true
		}
	}
}

// programTempName is the pattern (os.CreateTemp) of the names that the files of
// unlinkedFile have for a moment. The profile of a confined program allows the
// names of this pattern (confine_darwin.go).
const programTempName = "orochi-program-*"

// The errors of find.
var (
	errProgramNotExist = errors.New("no such file or directory")
	errProgramNotDir   = errors.New("not a directory")
)

// isRoot reports whether name is the executable's path.
func (p *programFiles) isRoot(name string) bool {
	return slices.Contains(p.roots, name)
}

// find looks for the file at the path name. ours is false when the path is
// the system's: it does not begin with the executable's, or its ".." lead
// out of it. Otherwise it returns the name of the file in fsys and its info,
// or an error.
func (p *programFiles) find(name string) (file string, info fs.FileInfo, err error, ours bool) {
	rest, ok := p.below(name)
	if !ok {
		return "", nil, nil, false
	}
	if fs.ValidPath(rest) {
		if info, err := fs.Stat(p.fsys, rest); err == nil {
			return rest, info, nil, true
		}
	}
	// Element by element, as the system walks a path.
	file = "."
	if info, err = fs.Stat(p.fsys, file); err != nil {
		return "", nil, errProgramNotExist, true
	}
	for elem := range strings.SplitSeq(rest, "/") {
		if !info.IsDir() {
			return "", nil, errProgramNotDir, true
		}
		switch elem {
		case "", ".":
			continue
		case "..":
			if file == "." {
				return "", nil, nil, false
			}
			file = path.Dir(file)
		default:
			file = path.Join(file, elem)
		}
		if !fs.ValidPath(file) {
			return "", nil, errProgramNotExist, true
		}
		if info, err = fs.Stat(p.fsys, file); err != nil {
			return "", nil, errProgramNotExist, true
		}
	}
	return file, info, nil, true
}

// programReadFile returns the data of the path name, for the files that
// orochi reads itself (the certificates of the ssl module, the source lines
// of a SyntaxError). ours is false when the path is the system's.
func programReadFile(ts *ThreadState, name string) (data []byte, err error, ours bool) {
	p := ts.interp.programFiles
	if p == nil {
		return nil, nil, false
	}
	file, info, err, ours := p.find(name)
	if !ours || err != nil {
		return nil, programErrno(err), ours
	}
	if info.IsDir() {
		return nil, syscall.EISDIR, true
	}
	data, err = fs.ReadFile(p.fsys, file)
	return data, err, true
}

// programErrno returns the error number of an error of find.
func programErrno(err error) error {
	if err == errProgramNotDir {
		return syscall.ENOTDIR
	}
	return syscall.ENOENT
}

// programInode returns the inode number of file: the same in every process and
// interpreter that runs the binary, and in every binary that has the file.
// It is larger than any that a file system gives.
func programInode(file string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(file))
	return h.Sum64()>>2 | 1<<62
}
