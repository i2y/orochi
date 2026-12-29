//go:build darwin || linux

package vm

// The system calls of program_files.go.

import (
	"io/fs"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// A programOpened is a descriptor that programFiles.open gave: the file of
// the program that it has, and the anonymous file behind it.
type programOpened struct {
	file     string
	dev, ino uint64
}

// fileDevice returns the device that the file at path is on, or 0.
func fileDevice(path string) uint64 {
	var st unix.Stat_t
	unix.Stat(path, &st)
	return uint64(st.Dev)
}

// programStat is stat and lstat, which are the same as the program has no
// symbolic links, of the path name. ours is false when the path is the
// system's.
func programStat(ts *ThreadState, name string, st *unix.Stat_t) (err error, ours bool) {
	p := ts.interp.programFiles
	if p == nil {
		return nil, false
	}
	file, info, err, ours := p.find(name)
	if !ours {
		return nil, false
	}
	if err != nil {
		return programErrno(err), true
	}
	p.fillStat(st, file, info)
	return nil, true
}

func (p *programFiles) fillStat(st *unix.Stat_t, file string, info fs.FileInfo) {
	*st = unix.Stat_t{Dev: dev_t(p.dev), Ino: programInode(file), Uid: uint32(os.Geteuid()), Gid: uint32(os.Getegid())}
	st.Mode, st.Nlink, st.Blksize = unix.S_IFREG|0o644, 1, 4096
	if info.IsDir() {
		st.Mode, st.Nlink = unix.S_IFDIR|0o755, 2
	} else {
		st.Size = info.Size()
		st.Blocks = (st.Size + 511) / 512
	}
	t := unix.NsecToTimespec(info.ModTime().UnixNano())
	st.Atim, st.Mtim, st.Ctim = t, t, t
	setBirthtimespec(st, t)
}

// programFstat gives st, what fstat says of the descriptor fd, the values of
// the program's file that open gave fd for, in place of those of the
// anonymous file: the inode number and the device then are those of stat. A
// duplicate of the descriptor (os.dup) has the anonymous file's, with the
// size, the mode and the time of the program's.
func programFstat(ts *ThreadState, fd int, st *unix.Stat_t) {
	p := ts.interp.programFiles
	if p == nil || st.Nlink != 0 {
		return
	}
	p.mu.Lock()
	o, ok := p.opened[fd]
	p.mu.Unlock()
	if !ok || o.dev != uint64(st.Dev) || o.ino != uint64(st.Ino) {
		return
	}
	if info, err := fs.Stat(p.fsys, o.file); err == nil && info.Size() == st.Size {
		p.fillStat(st, o.file, info)
	}
}

// programAccess is access of the path name.
func programAccess(ts *ThreadState, name string, mode uint32) (err error, ours bool) {
	var st unix.Stat_t
	if err, ours = programStat(ts, name, &st); !ours || err != nil {
		return err, ours
	}
	switch {
	case mode&unix.W_OK != 0:
		return unix.EROFS, true
	case mode&unix.X_OK != 0 && st.Mode&unix.S_IFMT != unix.S_IFDIR:
		return unix.EACCES, true
	}
	return nil, true
}

// programNoLink is the error of readlink for the path name.
func programNoLink(ts *ThreadState, name string) (err error, ours bool) {
	var st unix.Stat_t
	if err, ours = programStat(ts, name, &st); ours && err == nil {
		err = unix.EINVAL
	}
	return err, ours
}

// programReadDir returns the entries of the directory name.
func programReadDir(ts *ThreadState, name string) (entries []posix_dirent, err error, ours bool) {
	p := ts.interp.programFiles
	if p == nil {
		return nil, nil, false
	}
	if p.isRoot(name) {
		name += "/"
	}
	file, info, err, ours := p.find(name)
	switch {
	case !ours:
		return nil, nil, false
	case err != nil:
		return nil, programErrno(err), true
	case !info.IsDir():
		return nil, unix.ENOTDIR, true
	}
	list, err := fs.ReadDir(p.fsys, file)
	if err != nil {
		return nil, unix.EIO, true
	}
	entries = make([]posix_dirent, len(list))
	for i, d := range list {
		child := d.Name()
		if file != "." {
			child = file + "/" + child
		}
		entries[i] = posix_dirent{d_ino: programInode(child), d_type: unix.DT_REG, d_name: d.Name()}
		if d.IsDir() {
			entries[i].d_type = unix.DT_DIR
		}
	}
	return entries, nil, true
}

// programOpen opens the path name with the flags of open(2).
func programOpen(ts *ThreadState, name string, flags int) (fd int, err error, ours bool) {
	p := ts.interp.programFiles
	if p == nil {
		return -1, nil, false
	}
	file, info, err, ours := p.find(name)
	if !ours {
		return -1, nil, false
	}
	if err != nil {
		if err == errProgramNotExist && flags&unix.O_CREAT != 0 && p.hasParent(name) {
			return -1, unix.EROFS, true
		}
		return -1, programErrno(err), true
	}
	writes := flags&unix.O_ACCMODE != unix.O_RDONLY || flags&(unix.O_CREAT|unix.O_TRUNC) != 0
	switch {
	case flags&unix.O_CREAT != 0 && flags&unix.O_EXCL != 0:
		return -1, unix.EEXIST, true
	case flags&unix.O_DIRECTORY != 0 || flags&programWatchFlag != 0:
		// No descriptor of a directory, and none to watch a file with.
		return -1, unix.ENOTDIR, true
	case info.IsDir():
		return -1, unix.EISDIR, true
	case writes:
		return -1, unix.EROFS, true
	}
	fd, err = p.open(file, info)
	return fd, err, true
}

// hasParent reports whether the directory of the path name, of a file that
// does not exist, does.
func (p *programFiles) hasParent(name string) bool {
	end := len(name)
	for end > 0 && name[end-1] == '/' {
		end--
	}
	for end > 0 && name[end-1] != '/' {
		end--
	}
	_, info, err, ours := p.find(name[:end])
	return ours && err == nil && info.IsDir()
}

// open returns a descriptor for reading of an anonymous file with the data
// of file. Each call makes a file of its own: descriptors of one file that
// the system made from one another share their position.
func (p *programFiles) open(file string, info fs.FileInfo) (int, error) {
	var data []byte
	if r, ok := p.fsys.(stringReader); ok {
		if s, ok := r.ReadString(file); ok {
			// Only write(2) reads the slice.
			data = unsafe.Slice(unsafe.StringData(s), len(s))
		}
	}
	if data == nil {
		var err error
		if data, err = fs.ReadFile(p.fsys, file); err != nil {
			return -1, unix.EIO
		}
	}
	fd, err := anonymousFile(p.temp, data, info.ModTime())
	if err != nil {
		return -1, err
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) == nil {
		p.mu.Lock()
		p.opened[fd] = programOpened{file: file, dev: uint64(st.Dev), ino: uint64(st.Ino)}
		p.mu.Unlock()
	}
	return fd, nil
}

// writeAll writes data to fd.
func writeAll(fd int, data []byte) error {
	for len(data) > 0 {
		n, err := unix.Write(fd, data)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}
