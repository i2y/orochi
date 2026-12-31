// Package progfiles collects the files of a Python program that go into one
// executable with it: its .py files, the data files that it reads, and the
// folders of its packages, with the bytecode of the Python files. The command
// orochi-compile and orochi.bundle of the orochi command share it.
package progfiles

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/i2y/orochi/internal/stdlibzip"
	"github.com/i2y/orochi/internal/workers"
	"github.com/i2y/orochi/stdlib"
)

// A Collector collects the files for one command. When the context of one of
// its methods ends, the method stops, before the next file or MB of one, and
// returns the error of the context.
type Collector struct {
	Name string // the command, as its messages name it
	Dash string // what its long options begin with: "-" or "--"
	Log  io.Writer

	// Environment are the folders of packages of the environment in which the
	// command runs. They go in without having been asked for.
	Environment []string
}

// logf writes a line.
func (c *Collector) logf(format string, args ...any) {
	fmt.Fprintf(c.Log, c.Name+": "+format+"\n", args...)
}

// Program returns the files of the program that the executable has: every .py
// file under root, but none of a directory whose name starts with "." or is
// __pycache__, of a virtual environment or of one of folders, by its path
// relative to root, and the sum of their sizes. It writes the virtual
// environments that it leaves out to the log, but for the one whose packages
// go in (Collector.Environment).
// A symbolic link to a file is embedded as the file, as zipapp's
// create_archive adds it; a link to a directory is not followed, as
// create_archive does not follow it, and a .py name that is not a regular
// file (a FIFO, a device) is left out.
func (c *Collector) Program(ctx context.Context, root string, folders []*Folder) ([]stdlibzip.File, int, error) {
	var files []stdlibzip.File
	size := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "__pycache__") {
				return filepath.SkipDir
			}
			if path == root {
				return nil
			}
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil {
				return err
			}
			if isVirtualEnv(path) {
				if !slices.ContainsFunc(folders, func(f *Folder) bool { return f.environment && within(resolved, f.Source) }) {
					c.logf("left out the virtual environment %s", path)
				}
				return filepath.SkipDir
			}
			if slices.ContainsFunc(folders, func(f *Folder) bool { return f.Source == resolved }) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".py") {
			return nil
		}
		data, info, err := ReadFile(ctx, path)
		if errors.Is(err, errNotRegular) {
			return nil
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, stdlibzip.File{Name: filepath.ToSlash(rel), Data: data, ModTime: info.ModTime()})
		size += len(data)
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return files, size, nil
}

// within reports whether path is dir or below it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// WithBytecode returns files and the bytecode of the .py files among them,
// which the importer runs in place of compiling them at each start. A file
// that does not compile has none: its import raises the SyntaxError. The
// bytecode is stored without compression: the executable is larger, but its
// interpreters share the strs and tables in it (stdlib.OpenZip).
//
// Several interpreters compile at the same time. The bytecode of a file does
// not depend on the interpreter, nor on what it has compiled before. When ctx
// ends, they stop after the file that they are at.
func WithBytecode(ctx context.Context, files []stdlibzip.File) ([]stdlibzip.File, error) {
	var order []int // the .py files, the large ones first
	size := 0
	for i, f := range files {
		if strings.HasSuffix(f.Name, ".py") {
			order = append(order, i)
			size += len(f.Data)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(len(files[b].Data), len(files[a].Data)) })
	pycs := make([][]byte, len(files))
	errs := make([]error, min(runtime.GOMAXPROCS(0), len(order), 1+size/compilerSize))
	var next atomic.Int64
	var wg workers.Group
	for k := range errs {
		wg.Go(func() {
			c, err := stdlibzip.NewCompiler(stdlib.FS)
			if err != nil {
				errs[k] = err
				return
			}
			defer c.Close()
			for n := next.Add(1) - 1; n < int64(len(order)); n = next.Add(1) - 1 {
				if errs[k] = ctx.Err(); errs[k] != nil {
					return
				}
				i := order[n]
				if pyc, err := c.Pyc(files[i].Name, files[i].Data); err == nil {
					pycs[i] = pyc
				}
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	out := slices.Clone(files)
	for i, f := range files {
		if pycs[i] != nil {
			out = append(out, stdlibzip.File{Name: stdlibzip.PycName(f.Name), Data: pycs[i], Stored: true, ModTime: f.ModTime})
		}
	}
	return out, nil
}

// compilerSize is the size of the sources, in bytes, for which one more
// interpreter compiles: it takes as long to start as to compile that much.
const compilerSize = 64 << 10

// Zip returns the zip of files with their bytecode (WithBytecode) and of data,
// the files of Collector.Data, which have none, even one that is a .py file.
func Zip(ctx context.Context, files, data []stdlibzip.File) ([]byte, error) {
	files, err := WithBytecode(ctx, files)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := stdlibzip.Write(ctx, &b, append(files, data...)); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// absPath returns the absolute, cleaned form of path.
func absPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}
