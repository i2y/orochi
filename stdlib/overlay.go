package stdlib

import (
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"
)

// overlay is an fs.FS of upper's files over lower's: a name that upper has
// is upper's, except that a directory of both lists the entries of both.
// FS is lib-pyc.zip over lib.zip.
type overlay struct {
	upper, lower fs.FS
}

func (o overlay) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	upper, err := o.upper.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return o.lower.Open(name)
	}
	if err != nil {
		return nil, err
	}
	info, err := upper.Stat()
	if err != nil {
		upper.Close()
		return nil, err
	}
	if !info.IsDir() {
		return upper, nil
	}
	lower, err := o.lower.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return upper, nil
	}
	if err != nil {
		upper.Close()
		return nil, err
	}
	lowerInfo, err := lower.Stat()
	if err != nil {
		upper.Close()
		lower.Close()
		return nil, err
	}
	if !lowerInfo.IsDir() {
		lower.Close()
		return upper, nil
	}
	upperDir, ok1 := upper.(fs.ReadDirFile)
	lowerDir, ok2 := lower.(fs.ReadDirFile)
	if !ok1 || !ok2 {
		upper.Close()
		lower.Close()
		return nil, &fs.PathError{Op: "open", Path: name, Err: errors.New("directory does not implement ReadDir")}
	}
	return &mergedDir{name: name, info: info, upper: upperDir, lower: lowerDir}, nil
}

// mergedDir is a directory of both layers of an overlay. Its information
// is upper's, as its parent's listing has it.
type mergedDir struct {
	name         string
	info         fs.FileInfo
	upper, lower fs.ReadDirFile
	entries      []fs.DirEntry // made by the first ReadDir
	read         bool
	offset       int
}

func (d *mergedDir) Stat() (fs.FileInfo, error) { return d.info, nil }

func (d *mergedDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.name, Err: errors.New("is a directory")}
}

func (d *mergedDir) Close() error {
	return errors.Join(d.upper.Close(), d.lower.Close())
}

// ReadDir lists the entries of both layers, sorted by name, with upper's
// entry where both have a name.
func (d *mergedDir) ReadDir(count int) ([]fs.DirEntry, error) {
	if !d.read {
		upper, err := d.upper.ReadDir(-1)
		if err != nil {
			return nil, err
		}
		lower, err := d.lower.ReadDir(-1)
		if err != nil {
			return nil, err
		}
		entries := slices.Concat(upper, lower)
		slices.SortStableFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		d.entries = slices.CompactFunc(entries, func(a, b fs.DirEntry) bool { return a.Name() == b.Name() })
		d.read = true
	}
	rest := d.entries[d.offset:]
	if count > 0 {
		if len(rest) == 0 {
			return nil, io.EOF
		}
		rest = rest[:min(count, len(rest))]
	}
	d.offset += len(rest)
	return rest, nil
}

// Stat is fs.Stat without opening the file: the information of the upper
// layer's name when it has one, else of the lower layer's.
func (o overlay) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	info, err := fs.Stat(o.upper, name)
	if errors.Is(err, fs.ErrNotExist) {
		return fs.Stat(o.lower, name)
	}
	return info, err
}

// EmbeddedKind is zipFS.EmbeddedKind of both layers: 1 for a file, 2 for a
// directory and 0 for an error of Stat.
func (o overlay) EmbeddedKind(name string) int {
	upper, ok1 := o.upper.(*zipFS)
	lower, ok2 := o.lower.(*zipFS)
	if ok1 && ok2 && upper.trusted {
		if k := upper.EmbeddedKind(name); k != 0 {
			return k
		}
		return lower.EmbeddedKind(name)
	}
	info, err := o.Stat(name)
	switch {
	case err != nil:
		return 0
	case info.IsDir():
		return 2
	}
	return 1
}

// ReadString returns the data of the file name as a string in memory that is
// not a copy, when the layer that has the file can (zipFS.ReadString), or
// false.
func (o overlay) ReadString(name string) (string, bool) {
	type stringReader interface{ ReadString(string) (string, bool) }
	if r, ok := o.upper.(stringReader); ok {
		if data, ok := r.ReadString(name); ok {
			return data, true
		}
	}
	if _, err := fs.Stat(o.upper, name); !errors.Is(err, fs.ErrNotExist) {
		return "", false
	}
	if r, ok := o.lower.(stringReader); ok {
		return r.ReadString(name)
	}
	return "", false
}

// OwnsString reports whether data is a part of the memory of one of the zips
// that this package embeds (zipFS.OwnsString).
func (o overlay) OwnsString(data string) bool {
	for _, layer := range [...]fs.FS{o.upper, o.lower} {
		if l, ok := layer.(interface{ OwnsString(string) bool }); ok && l.OwnsString(data) {
			return true
		}
	}
	return false
}
