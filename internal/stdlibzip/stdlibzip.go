// Package stdlibzip makes the zip files that hold orochi's embedded
// standard library: package stdlib's lib.zip and bytecode/lib-pyc.zip,
// which tools/gen-stdlib-code writes, and the stdlib.zip of the packages
// that cmd/orochi-stdlib writes. It compiles the sources into the pyc files
// that the importer reads, and writes zips whose bytes depend only on the
// files given and on the compress/flate of the Go version.
package stdlibzip

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/i2y/orochi/internal/vm"
)

// A File is a file of a zip: its slash-separated name, relative to the
// root of the library ("json/__init__.py"), and its contents. A Stored file
// is written uncompressed (zip.Store), so that reading it is a copy. ModTime
// is its modification time, of which the zip keeps whole seconds between 1980
// and 2106; the zero time stands for modTime.
type File struct {
	Name    string
	Data    []byte
	Stored  bool
	ModTime time.Time
}

// modTime is the modification time of every entry: the earliest that the
// MS-DOS date of a zip header can hold. The importer does not read it.
var modTime = time.Date(1980, time.January, 1, 0, 0, 0, 0, time.UTC)

// zipTime returns the time of f in the zip.
func (f *File) zipTime() time.Time {
	if f.ModTime.Before(modTime) {
		return modTime
	}
	if last := time.Unix(1<<32-1, 0); f.ModTime.After(last) {
		return last.UTC()
	}
	return f.ModTime.UTC().Truncate(time.Second)
}

// Write writes files to w as a zip in which every file is deflated at
// flate.BestCompression, unless it is Stored. A directory has the time of the
// newest file below it. The zip has an entry for every directory of the files' names,
// and its entries are sorted by directory, then by name, which is the
// order of the index that archive/zip's fs.FS sorts at the first Open.
// fs.Stat and fs.ReadDir do not need the directory entries, since
// archive/zip makes the directories of the names; with them the index is
// sorted already, which took 0.3 ms off the start-up of the orochi command
// (darwin/arm64, 2026-12-16).
func Write(w io.Writer, files []File) error {
	entries := slices.Clone(files)
	dirs := make(map[string]time.Time)
	for _, f := range files {
		if !fs.ValidPath(f.Name) || f.Name == "." {
			return fmt.Errorf("stdlibzip: invalid file name %q", f.Name)
		}
		for dir := path.Dir(f.Name); dir != "."; dir = path.Dir(dir) {
			t, ok := dirs[dir]
			if ok && !f.ModTime.After(t) {
				break // nor is it newer than the directories above
			}
			dirs[dir] = f.ModTime
		}
	}
	for dir, t := range dirs {
		entries = append(entries, File{Name: dir + "/", ModTime: t})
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
	deflated, err := deflate(entries)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(w)
	var next []byte // the deflated data of the entry
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return &deflatedWriter{out, next}, nil
	})
	for i, f := range entries {
		next = deflated[i]
		header := &zip.FileHeader{
			Name:     f.Name,
			Method:   zip.Deflate,
			Modified: f.zipTime(),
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

// deflate returns the data of the entries that Write deflates, in the order of
// entries. Several goroutines deflate at the same time.
func deflate(entries []File) ([][]byte, error) {
	var order []int // the large ones first
	for i, f := range entries {
		if !f.Stored && !strings.HasSuffix(f.Name, "/") {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return len(entries[b].Data) - len(entries[a].Data) })
	deflated := make([][]byte, len(entries))
	errs := make([]error, min(runtime.GOMAXPROCS(0), len(order)))
	var next atomic.Int64
	var wg sync.WaitGroup
	for k := range errs {
		wg.Go(func() {
			var b bytes.Buffer
			fw, err := flate.NewWriter(&b, flate.BestCompression)
			for err == nil {
				n := next.Add(1) - 1
				if n >= int64(len(order)) {
					return
				}
				b.Reset()
				fw.Reset(&b)
				if _, err = fw.Write(entries[order[n]].Data); err == nil {
					err = fw.Close()
				}
				deflated[order[n]] = bytes.Clone(b.Bytes())
			}
			errs[k] = err
		})
	}
	wg.Wait()
	return deflated, errors.Join(errs...)
}

// deflatedWriter stands for the compressor of an entry whose data is deflated
// already.
type deflatedWriter struct {
	out  io.Writer
	data []byte
}

func (w *deflatedWriter) Write(p []byte) (int, error) { return len(p), nil }

func (w *deflatedWriter) Close() error {
	_, err := w.out.Write(w.data)
	return err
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
const CacheTag = "orochi-315"

// PycName returns the name of the pyc file of the source file name, as
// the importer looks for it at optimization level 0: "json/__init__.py"
// has "json/__pycache__/__init__.orochi-315.pyc".
func PycName(name string) string {
	dir, file := path.Split(name)
	return path.Join(dir, "__pycache__", strings.TrimSuffix(file, ".py")+"."+CacheTag+".pyc")
}

// A Compiler compiles sources into pyc files in an interpreter of its own,
// which Close finalizes.
type Compiler struct {
	ts             *vm.ThreadState
	stdout, stderr bytes.Buffer
}

// NewCompiler starts the interpreter of a Compiler, isolated, with library
// as its standard library and a fixed hash seed, so that the marshaled
// sets and frozensets are the same at every run.
func NewCompiler(library fs.FS) (*Compiler, error) {
	c := new(Compiler)
	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = &c.stdout
	config.Stderr = &c.stderr
	config.WriteBytecode = 0
	config.UseHashSeed = 1
	config.HashSeed = 0
	config.ModuleSearchPathsSet = 1
	config.EmbeddedStdlib = library
	ts, status := vm.Py_InitializeFromConfig(&config)
	if status.ErrMsg != "" {
		return nil, fmt.Errorf("stdlibzip: starting the compiler's interpreter: %s: %s\n%s", status.Func, status.ErrMsg, c.stderr.String())
	}
	c.ts = ts
	return c, nil
}

// Close finalizes the Compiler's interpreter.
func (c *Compiler) Close() {
	vm.Py_FinalizeEx(c.ts)
}

// Pyc compiles source, the file name of the library, and returns its pyc
// file: Header(source), then the marshaled code. The code's file name is
// "<embedded stdlib>/" and name; the importer gives it the module's path.
// A source that compile() refuses is an error, so that its import raises the
// exception.
func (c *Compiler) Pyc(name string, source []byte) ([]byte, error) {
	if bytes.IndexByte(source, 0) >= 0 {
		// compile() looks for null bytes. Py_CompileStringObject has a C string,
		// which ends at the first one.
		return nil, fmt.Errorf("compiling %s: source code string cannot contain null bytes", name)
	}
	ts := c.ts
	filename := vm.PyUnicode_FromString("<embedded stdlib>/" + name)
	co := vm.Py_CompileStringObject(ts, source, filename, vm.Py_file_input, nil, 0)
	if co.IsNULL() {
		return nil, fmt.Errorf("compiling %s: %s", name, raisedText(ts))
	}
	marshaled := vm.PyMarshal_WriteObjectToString(ts, co, vm.Py_MARSHAL_VERSION)
	if marshaled.IsNULL() {
		return nil, fmt.Errorf("marshaling %s: %s", name, raisedText(ts))
	}
	return append(Header(source), vm.PyBytes_AS_STRING(marshaled)...), nil
}

// Header returns the header of the pyc file of source: an unchecked
// hash-based pyc file (PEP 552), since an embedded source cannot change
// apart from its pyc, so the importer need not read the source, and
// --check-hash-based-pycs=always still checks it.
func Header(source []byte) []byte {
	header := make([]byte, 16)
	binary.LittleEndian.PutUint32(header[0:4], vm.PYC_MAGIC_NUMBER_TOKEN)
	binary.LittleEndian.PutUint32(header[4:8], 0b1) // hash-based, unchecked
	binary.LittleEndian.PutUint64(header[8:16], vm.PyKeyedHash(uint64(vm.PYC_MAGIC_NUMBER_TOKEN), string(source)))
	return header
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
