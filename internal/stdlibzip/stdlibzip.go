// Package stdlibzip makes the zip files that hold orochi's embedded
// standard library: package stdlib's lib.zip and bytecode/lib-pyc.zip,
// which tools/gen-stdlib-code writes. It compiles the sources into the pyc
// files that the importer reads, and writes zips whose bytes depend only
// on the files given and on the compress/flate of the Go version.
package stdlibzip

import (
	"archive/zip"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/i2y/orochi/internal/vm"
)

// A File is a file of a zip: its slash-separated name, relative to the
// root of the library ("json/__init__.py"), and its contents. A Stored file
// is written uncompressed (zip.Store), so that reading it is a copy.
type File struct {
	Name   string
	Data   []byte
	Stored bool
}

// modTime is the modification time of every entry: the earliest that the
// MS-DOS date of a zip header can hold. The importer does not read it.
var modTime = time.Date(1980, time.January, 1, 0, 0, 0, 0, time.UTC)

// Write writes files to w as a zip in which every file has the same
// modification time and is deflated at flate.BestCompression, unless it is
// Stored. The zip has an entry for every directory of the files' names,
// and its entries are sorted by directory, then by name, which is the
// order of the index that archive/zip's fs.FS sorts at the first Open.
// fs.Stat and fs.ReadDir do not need the directory entries, since
// archive/zip makes the directories of the names; with them the index is
// sorted already, which took 0.3 ms off the start-up of the orochi command
// (darwin/arm64, 2026-12-16).
func Write(w io.Writer, files []File) error {
	entries := slices.Clone(files)
	dirs := make(map[string]bool)
	for _, f := range files {
		if !fs.ValidPath(f.Name) || f.Name == "." {
			return fmt.Errorf("stdlibzip: invalid file name %q", f.Name)
		}
		for dir := path.Dir(f.Name); dir != "." && !dirs[dir]; dir = path.Dir(dir) {
			dirs[dir] = true
			entries = append(entries, File{Name: dir + "/"})
		}
	}
	slices.SortFunc(entries, func(a, b File) int {
		adir, aname := splitName(a.Name)
		bdir, bname := splitName(b.Name)
		if c := strings.Compare(adir, bdir); c != 0 {
			return c
		}
		return strings.Compare(aname, bname)
	})
	for i := 1; i < len(entries); i++ {
		if strings.TrimSuffix(entries[i-1].Name, "/") == strings.TrimSuffix(entries[i].Name, "/") {
			return fmt.Errorf("stdlibzip: %s is given twice, or as a file and a directory", entries[i].Name)
		}
	}
	zw := zip.NewWriter(w)
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestCompression)
	})
	for _, f := range entries {
		header := &zip.FileHeader{
			Name:     f.Name,
			Method:   zip.Deflate,
			Modified: modTime,
		}
		switch {
		case strings.HasSuffix(f.Name, "/"):
			header.Method = zip.Store
			header.SetMode(fs.ModeDir | 0o755)
		case f.Stored:
			header.Method = zip.Store
			header.SetMode(0o644)
		default:
			header.SetMode(0o644)
		}
		fw, err := zw.CreateHeader(header)
		if err != nil {
			return err
		}
		if _, err := fw.Write(f.Data); err != nil {
			return err
		}
	}
	return zw.Close()
}

// splitName splits the name of a zip entry into its directory, "." for
// the root, and its last element, as archive/zip's fs.FS does.
func splitName(name string) (dir, elem string) {
	name = strings.TrimSuffix(name, "/")
	i := strings.LastIndexByte(name, '/')
	if i < 0 {
		return ".", name
	}
	return name[:i], name[i+1:]
}

// CacheTag is the cache tag of orochi's pyc files
// (sys.implementation.cache_tag).
const CacheTag = "orochi-314"

// PycName returns the name of the pyc file of the source file name, as
// the importer looks for it at optimization level 0: "json/__init__.py"
// has "json/__pycache__/__init__.orochi-314.pyc".
func PycName(name string) string {
	dir, file := path.Split(name)
	return path.Join(dir, "__pycache__", strings.TrimSuffix(file, ".py")+"."+CacheTag+".pyc")
}

// Pyc compiles source, the file name of the library, with the interpreter
// of ts and returns an unchecked hash-based pyc file of it (PEP 552): an
// embedded source cannot change apart from its pyc, so the importer need
// not read the source, and --check-hash-based-pycs=always still checks it.
// The code's file name is "<embedded stdlib>/" and name; the importer
// gives it the module's path. The interpreter must have a fixed hash seed,
// for the marshaled sets and frozensets to be the same at every run.
func Pyc(ts *vm.ThreadState, name string, source []byte) ([]byte, error) {
	filename := vm.PyUnicode_FromString("<embedded stdlib>/" + name)
	co := vm.Py_CompileStringObject(ts, source, filename, vm.Py_file_input, nil, 0)
	if co.IsNULL() {
		return nil, fmt.Errorf("compiling %s: %s", name, raisedText(ts))
	}
	marshaled := vm.PyMarshal_WriteObjectToString(ts, co, vm.Py_MARSHAL_VERSION)
	if marshaled.IsNULL() {
		return nil, fmt.Errorf("marshaling %s: %s", name, raisedText(ts))
	}
	body := vm.PyBytes_AS_STRING(marshaled)
	data := make([]byte, 16+len(body))
	binary.LittleEndian.PutUint32(data[0:4], vm.PYC_MAGIC_NUMBER_TOKEN)
	binary.LittleEndian.PutUint32(data[4:8], 0b1) // hash-based, unchecked
	binary.LittleEndian.PutUint64(data[8:16], vm.PyKeyedHash(uint64(vm.PYC_MAGIC_NUMBER_TOKEN), string(source)))
	copy(data[16:], body)
	return data, nil
}

// raisedText takes the raised exception and returns its str.
func raisedText(ts *vm.ThreadState) string {
	exc := vm.PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		return "no exception was set"
	}
	s := vm.PyObject_Str(ts, exc)
	if s.IsNULL() {
		vm.PyErr_Clear(ts)
		return "an exception that has no str"
	}
	text, _ := vm.PyUnicode_AsGoString(s)
	return text
}
