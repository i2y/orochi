package progfiles

// The files of --data: the program's files that are not Python, such as
// templates, which go into the executable at their place under the root.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/stdlibzip"
)

// Data returns the files that args, the values of --data, name, but not
// those of embedded, the program's .py files, and the sum of their sizes.
// An argument is a file, a folder, which stands for all files in it, or a
// pattern of filepath.Glob for them, under the program's root. binary is the
// file that the build writes.
func (c *Collector) Data(ctx context.Context, args []string, root, binary string, embedded []stdlibzip.File) ([]stdlibzip.File, int, error) {
	if len(args) == 0 {
		return nil, 0, nil
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, 0, err
	}
	d := &dataCollector{root: root, real: real, binary: binary, dash: c.Dash, seen: make(map[string]bool)}
	for _, f := range embedded {
		d.seen[f.Name] = true
	}
	for _, arg := range args {
		if err := d.argument(ctx, arg); err != nil {
			return nil, 0, fmt.Errorf("%sdata %s: %w", c.Dash, arg, err)
		}
	}
	return d.files, d.size, nil
}

type dataCollector struct {
	root   string // the program's root
	real   string // the root without symbolic links
	binary string
	dash   string          // Collector.Dash
	seen   map[string]bool // the names in the binary
	files  []stdlibzip.File
	size   int
}

func (c *dataCollector) argument(ctx context.Context, arg string) error {
	abs, err := absPath(arg)
	if err != nil {
		return err
	}
	matches := []string{abs}
	if _, err := os.Lstat(abs); err != nil {
		// Not a file of this name: a pattern, if it has the characters of one.
		if !errors.Is(err, fs.ErrNotExist) || !strings.ContainsAny(arg, "*?[") {
			return err
		}
		if matches, err = filepath.Glob(abs); err != nil {
			return err
		}
		if len(matches) == 0 {
			return errors.New("no file matches the pattern")
		}
	}
	for _, path := range matches {
		rel, err := filepath.Rel(c.root, path)
		if err != nil || !filepath.IsLocal(rel) {
			return fmt.Errorf("%s is outside the program's root, %s", path, c.root)
		}
		if rel == "." {
			return errors.New("this is the program's root: name the files and folders in it that the program reads, so that no other file, such as one with passwords, goes into the binary")
		}
		if first, _, _ := strings.Cut(filepath.ToSlash(rel), "/"); strings.HasPrefix(first, packagesDir) {
			return fmt.Errorf("the directory %s of the binary is for the packages of %spath", first, c.dash)
		}
		if err := c.add(ctx, path, nil); err != nil {
			return err
		}
	}
	return nil
}

// add adds the file at path, or the files of the folder there. parents are
// the folders that led to it, without symbolic links.
func (c *dataCollector) add(ctx context.Context, path string, parents []string) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(c.real, resolved); err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("the symbolic link %s leads out of the program's root, to %s", path, resolved)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if slices.Contains(parents, resolved) {
			return fmt.Errorf("the symbolic link %s leads to a folder that it is in", path)
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		parents = append(slices.Clip(parents), resolved)
		for _, e := range entries {
			if e.Name() == "__pycache__" || e.Name() == ".DS_Store" {
				continue
			}
			if err := c.add(ctx, filepath.Join(path, e.Name()), parents); err != nil {
				return err
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	if path == c.binary {
		return fmt.Errorf("%s is the binary that -o writes", path)
	}
	rel, err := filepath.Rel(c.root, path)
	if err != nil {
		return err
	}
	name := filepath.ToSlash(rel)
	if c.seen[name] {
		return nil
	}
	data, info, err := ReadFile(ctx, path)
	if err != nil {
		return err
	}
	c.seen[name] = true
	c.files = append(c.files, stdlibzip.File{Name: name, Data: data, ModTime: info.ModTime(), Stored: true})
	c.size += len(data)
	return nil
}
