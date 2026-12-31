// Package bundler is the Go half of orochi.bundle: it makes one executable of
// a Python program. It collects the program's files and its packages (package
// progfiles), and puts them into a copy of the orochi command's executable
// (package embedprog), which finds them when it starts (package command). No
// compiler and no linker runs.
package bundler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/embedprog"
	"github.com/i2y/orochi/internal/frozen"
	"github.com/i2y/orochi/internal/progfiles"
	"github.com/i2y/orochi/internal/pyimports"
	"github.com/i2y/orochi/internal/stdlibzip"
	"github.com/i2y/orochi/internal/version"
	"github.com/i2y/orochi/internal/workers"
	"github.com/i2y/orochi/stdlib"
)

// pieceSize is how much of a file is read or written between two looks at the
// context.
const pieceSize = 1 << 20

// Name is the command, as its messages name it.
const Name = "orochi.bundle"

// A Request is what the command line asks for.
type Request struct {
	Output  string   `json:"output"`
	Script  string   `json:"script"` // the program's script, or "" with Module
	Module  string   `json:"module"`
	Args    []string `json:"args"`    // in front of the arguments of the executable's command line
	Paths   []string `json:"paths"`   // --path
	Data    []string `json:"data"`    // --data
	Runtime string   `json:"runtime"` // --runtime, or "" for the running command

	// Environment are the folders of packages of the running environment.
	Environment []string `json:"environment"`

	// Sandbox are the sandbox flags, or nil.
	Sandbox *embedprog.Sandbox `json:"sandbox"`
}

// Run builds the executable of req, and writes to log what goes into it. When
// ctx ends before the executable has its name, Run stops within a few files or
// some MB, leaves no file behind and returns an error that is that of ctx.
func Run(ctx context.Context, req *Request, log io.Writer) error {
	if runtime.GOOS == "windows" {
		return errors.New("the command does not work on Windows yet: orochi-compile -o builds an executable there")
	}
	output, err := filepath.Abs(req.Output)
	if err != nil {
		return err
	}
	if strings.HasSuffix(req.Output, "/") {
		return fmt.Errorf("-o %s: give a file, not a directory", req.Output)
	}
	if info, err := os.Stat(output); err == nil && info.IsDir() {
		return fmt.Errorf("-o %s: this is a directory", req.Output)
	}
	if info, err := os.Stat(filepath.Dir(output)); err != nil {
		return fmt.Errorf("-o %s: %w", req.Output, err)
	} else if !info.IsDir() {
		return fmt.Errorf("-o %s: %s is not a directory", req.Output, filepath.Dir(output))
	}

	// The runtime is read while the files are collected.
	var (
		reading workers.Group
		rt      *orochi
		readErr error
	)
	reading.Go(func() { rt, readErr = readRuntime(ctx, req.Runtime) })
	defer reading.Wait() // when collect panics
	program, needs, err := collect(ctx, req, output, log)
	reading.Wait()
	if readErr != nil {
		return readErr
	}
	if err != nil {
		return err
	}
	if err := rt.check(output, req, needs, log); err != nil {
		return err
	}
	exe, err := embedprog.Embed(ctx, rt.exe, program)
	if err != nil {
		return rt.error(err)
	}
	if err := writeFile(ctx, output, exe); err != nil {
		return fmt.Errorf("-o %s: %w", req.Output, err)
	}
	target := ""
	if rt.goos != runtime.GOOS || rt.goarch != runtime.GOARCH {
		target = " for " + rt.goos + "/" + rt.goarch
	}
	fmt.Fprintf(log, "%s: wrote %s%s, %d bytes\n", Name, output, target, len(exe))
	return nil
}

// A need is a part of orochi that a program uses and that an orochi command
// can be built without.
type need struct {
	module string // whose import fails without it
	tag    string // the build tag that leaves it out
}

// collect returns the program of req with its files.
func collect(ctx context.Context, req *Request, output string, log io.Writer) (*embedprog.Program, []need, error) {
	p := &embedprog.Program{Module: req.Module, Args: req.Args, Sandbox: req.Sandbox}
	root, err := os.Getwd()
	if err != nil {
		return nil, nil, err
	}
	if req.Module == "" {
		if root, p.Entry, err = findScript(req.Script); err != nil {
			return nil, nil, err
		}
	}
	c := &progfiles.Collector{Name: Name, Dash: "--", Log: log, Environment: req.Environment}
	folders, err := c.Folders(ctx, req.Paths, root)
	if err != nil {
		return nil, nil, err
	}
	files, size, err := c.Program(ctx, root, folders)
	if err != nil {
		return nil, nil, err
	}
	if req.Module == "" && !slices.ContainsFunc(files, func(f stdlibzip.File) bool { return f.Name == p.Entry }) {
		// A script may have any name.
		data, info, err := progfiles.ReadFile(ctx, filepath.Join(root, p.Entry))
		if err != nil {
			return nil, nil, err
		}
		files = append(files, stdlibzip.File{Name: p.Entry, Data: data, ModTime: info.ModTime()})
		size += len(data)
	}
	for _, f := range files {
		if filepath.Join(root, filepath.FromSlash(f.Name)) == output {
			return nil, nil, fmt.Errorf("-o %s: this is a file of the program", req.Output)
		}
	}
	if req.Module != "" {
		if p.Entry, err = findModule(req.Module, root, files, folders); err != nil {
			return nil, nil, err
		}
	}
	data, dataSize, err := c.Data(ctx, req.Data, root, output, files)
	if err != nil {
		return nil, nil, err
	}
	all := slices.Clone(files)
	for _, f := range folders {
		all = append(all, f.Files...)
		p.Packages = append(p.Packages, f.Dir)
	}
	zip, err := progfiles.Zip(ctx, all, data)
	if err != nil {
		return nil, nil, err
	}
	p.Zip = string(zip)
	fmt.Fprintf(log, "%s: embedded %d .py files under %s, %d bytes\n", Name, len(files), root, size)
	if len(req.Data) != 0 {
		fmt.Fprintf(log, "%s: embedded %d data files, %d bytes\n", Name, len(data), dataSize)
	}
	c.LogFolders(folders)

	var needs []need
	for _, g := range progfiles.NeededGoPackages(all, folders) {
		needs = append(needs, need{g.Name, g.Tag})
	}
	if req.Module == "orochi.serve" && !slices.ContainsFunc(needs, func(n need) bool { return n.module == req.Module }) {
		needs = append(needs, need{req.Module, "orochi_noserve"})
	}
	for _, n := range []need{{"sqlite3", "orochi_nosqlite"}, {"ssl", "orochi_nossl"}} {
		// Only the program's own files: packages import these for what the
		// program may not use.
		if slices.ContainsFunc(files, func(f stdlibzip.File) bool {
			return bytes.Contains(f.Data, []byte(n.module)) && pyimports.Imports(f.Name, f.Data, n.module)
		}) {
			needs = append(needs, n)
		}
	}
	return p, needs, nil
}

// findScript returns the directory of a script, which is the program's root,
// and the name of its file. A symbolic link stands for its file, as python
// takes the directory of that for sys.path[0].
func findScript(script string) (root, entry string, err error) {
	info, err := os.Stat(script)
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return "", "", fmt.Errorf("can't open file %s: %w", script, err)
	}
	if info.IsDir() {
		return "", "", fmt.Errorf("%s is a directory: give the script in it, %s, or a module with -m", script, filepath.Join(script, "__main__.py"))
	}
	if !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("%s is not a regular file", script)
	}
	f, _, err := progfiles.Open(script)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	var magic [4]byte
	if n, _ := io.ReadFull(f, magic[:]); n == 4 && string(magic[:]) == "PK\x03\x04" {
		return "", "", fmt.Errorf("%s is an archive, not a script: give the script in it", script)
	}
	real, err := filepath.EvalSymlinks(script)
	if err != nil {
		return "", "", err
	}
	if real, err = filepath.Abs(real); err != nil {
		return "", "", err
	}
	return filepath.Dir(real), filepath.Base(real), nil
}

// findModule returns the file of the module name that -m runs, among the files
// of the program and of its packages, or "" when the standard library or
// orochi has the module. It looks at the files alone, as no code of the program
// runs in a build.
func findModule(name, root string, files []stdlibzip.File, folders []*progfiles.Folder) (string, error) {
	for part := range strings.SplitSeq(name, ".") {
		if part == "" || strings.ContainsAny(part, "/\\") {
			return "", fmt.Errorf("-m %s: this is no name of a module", name)
		}
	}
	file := strings.ReplaceAll(name, ".", "/")
	if strings.HasPrefix(file, "orochi/") && frozen.Has(file+".py") {
		return "", nil
	}
	names := make(map[string]bool, len(files))
	for _, f := range files {
		names[f.Name] = true
	}
	for _, folder := range folders {
		for _, f := range folder.Files {
			names[f.Name] = true
		}
	}
	program := func(name string) bool { return names[name] }
	library := func(name string) bool {
		info, err := fs.Stat(stdlib.FS, name)
		return err == nil && !info.IsDir()
	}
	entry, err := moduleFile(file, program)
	if entry == "" && err == nil {
		var found string
		if found, err = moduleFile(file, library); found != "" {
			return "", nil
		}
	}
	for _, f := range folders {
		if entry == "" && err == nil {
			entry, err = moduleFile(f.Dir+"/"+file, program)
		}
	}
	if err != nil {
		return "", fmt.Errorf("-m %s: %w", name, err)
	}
	if entry != "" {
		return entry, nil
	}
	message := fmt.Sprintf("-m %s: there is no such module in the current directory %s, in the packages or in the standard library", name, root)
	for _, f := range folders {
		if links := f.Links(); len(links) != 0 {
			message += fmt.Sprintf(" (the links %s of %s are not followed: give the folder that has the module with --path)", strings.Join(links, ", "), f.Source)
		}
	}
	return "", errors.New(message)
}

// moduleFile returns the file that runs for the module whose path without .py
// is file, or "" when has knows none.
func moduleFile(file string, has func(name string) bool) (string, error) {
	main := file + "/__main__.py"
	switch {
	case has(main):
		if !has(file+"/__init__.py") && has(file+".py") {
			break
		}
		return main, nil
	case has(file + "/__init__.py"):
		return "", errors.New("this is a package without a module __main__, which cannot be run")
	}
	if has(file + ".py") {
		return file + ".py", nil
	}
	return "", nil
}

// orochi is an orochi command that gets a program.
type orochi struct {
	name string // how messages name it
	file string // its file
	exe  []byte

	goos, goarch string
	tags         []string
}

func (rt *orochi) error(err error) error { return fmt.Errorf("%s: %w", rt.name, err) }

// targets are the systems for which a program can be put into an executable.
var targets = []string{"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64"}

// readRuntime reads the orochi command in file, or the running one for "".
func readRuntime(ctx context.Context, file string) (*orochi, error) {
	rt := &orochi{name: "--runtime " + file, file: file}
	var info *debug.BuildInfo
	if file == "" {
		var err error
		if rt.file, err = os.Executable(); err != nil {
			return nil, err
		}
		rt.name = "the running command " + rt.file
		file = rt.file
		if runtime.GOOS == "linux" {
			// The file itself, also when an update has replaced it.
			if _, err := os.Stat("/proc/self/exe"); err == nil {
				file = "/proc/self/exe"
			}
		}
		info, _ = debug.ReadBuildInfo()
	}
	f, st, err := progfiles.Open(file)
	if err != nil {
		return nil, rt.error(unwrapPath(err))
	}
	defer f.Close()
	// The room is for the program: Embed writes it behind the content.
	rt.exe = make([]byte, st.Size(), st.Size()+st.Size()/2)
	for piece := range slices.Chunk(rt.exe, pieceSize) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, err := io.ReadFull(f, piece); err != nil {
			return nil, rt.error(err)
		}
	}
	if info == nil {
		if info = readBuildInfo(rt.exe); info == nil {
			return nil, rt.error(errors.New("this is no orochi command: it has no build information of Go"))
		}
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "GOOS":
			rt.goos = s.Value
		case "GOARCH":
			rt.goarch = s.Value
		case "-tags":
			rt.tags = strings.Split(s.Value, ",")
		}
	}
	if target := rt.goos + "/" + rt.goarch; !slices.Contains(targets, target) {
		return nil, rt.error(fmt.Errorf("it is one for %s, and a program can be put into those for %s", target, strings.Join(targets, ", ")))
	}
	mod := version.Find(info)
	if mod == nil {
		return nil, rt.error(errors.New("this is no orochi command"))
	}
	if theirs := version.Describe(mod); theirs != version.String() {
		return nil, rt.error(fmt.Errorf("it is orochi %s, and this command is orochi %s, which compiles the program for its own version: give the command of that version", theirs, version.String()))
	}
	has, err := embedprog.HasProgram(rt.exe)
	if err != nil {
		return nil, rt.error(err)
	}
	if has {
		return nil, rt.error(errors.New("there is a program in it already: give an orochi command with --runtime"))
	}
	return rt, nil
}

// check checks that the runtime goes with output and with what the program
// needs.
func (rt *orochi) check(output string, req *Request, needs []need, log io.Writer) error {
	if out, err := os.Stat(output); err == nil {
		running, _ := os.Executable()
		for _, file := range []string{rt.file, running} {
			if own, err := os.Stat(file); err == nil && os.SameFile(out, own) {
				return fmt.Errorf("-o %s: this is the orochi command %s itself", req.Output, file)
			}
		}
	}
	for _, n := range needs {
		if !slices.Contains(rt.tags, n.tag) {
			continue
		}
		if n.module == req.Module {
			return rt.error(fmt.Errorf("it was built without %s (the build tag %s)", n.module, n.tag))
		}
		fmt.Fprintf(log, "%s: the program uses %s, which this orochi command was built without (the build tag %s): its import will fail\n", Name, n.module, n.tag)
	}
	return nil
}

// unwrapPath returns the error of the system in an error that names a path.
func unwrapPath(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// writeFile writes the executable file with content data. It is complete when
// it gets its name: a file of that name stays as it is until then, and a
// process that runs it keeps the old one.
func writeFile(ctx context.Context, file string, data []byte) error {
	var f *os.File
	for n := 0; ; n++ {
		var err error
		// The kernel applies the umask to the mode, as for a linker's output.
		f, err = os.OpenFile(filepath.Join(filepath.Dir(file), fmt.Sprintf(".%s.%d-%d", filepath.Base(file), os.Getpid(), n)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) || n == 100 {
			return unwrapPath(err)
		}
	}
	renamed := false
	defer func() {
		if !renamed { // also after a panic
			f.Close()
			os.Remove(f.Name())
		}
	}()
	for piece := range slices.Chunk(data, pieceSize) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := f.Write(piece); err != nil {
			return unwrapPath(err)
		}
	}
	if err := f.Close(); err != nil {
		return unwrapPath(err)
	}
	if err := ctx.Err(); err != nil { // the last look: the new name ends the build
		return err
	}
	if err := os.Rename(f.Name(), file); err != nil {
		var le *os.LinkError
		if errors.As(err, &le) {
			return le.Err
		}
		return err
	}
	renamed = true
	return nil
}
