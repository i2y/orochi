// Orochi-build builds the orochi command with extension modules written in Go.
//
// Usage:
//
//	go run github.com/i2y/orochi/cmd/orochi-build@<version> -with package... -o orochi
//	go run github.com/i2y/orochi/cmd/orochi-build@<version> -with package... -venv .venv
//	go run github.com/i2y/orochi/cmd/orochi-build@<version> -from-packages -venv .venv
//	go run github.com/i2y/orochi/cmd/orochi-build@<version> -version
//
// An extension module is a Go package with a variable Module, the
// *orochi.Module that Python code imports:
//
//	package fastgeo
//
//	import "github.com/i2y/orochi"
//
//	var Module = orochi.NewModule("fastgeo", orochi.Members{
//		"area": orochi.FuncOf("area", func(w, h float64) float64 { return w * h }),
//	})
//
// The binary is the orochi command in every other respect: it runs scripts, the
// REPL, python -m, orochi --mcp and the rest as orochi does
// (github.com/i2y/orochi/command).
//
// -with names the package: by its import path, with @version or without one for
// the latest version, or by its directory on this machine, which starts with
// ./, ../ or /, as for the go command. The package in a directory is one of the
// module whose go.mod is there or above, and is built as it is on disk. The
// replace directives of that go.mod have no effect on the build, as in every
// build of a module that needs it.
//
// -venv puts the binary into a virtual environment, in the place of the
// interpreter that its bin/python stands for. The commands in the environment,
// and those that find its python, such as uv run, then run with the extension
// modules. The environment must be one of Python 3.15. orochi-build may be run
// again for it.
//
// -from-packages puts in the extension modules that the Python packages installed in
// the environment of -venv ask for. Such a package has a file orochi-extension.toml,
// in the folder of the package, that names a Go package and its version:
//
//	package = "github.com/you/fastgeo"
//	version = "v1.2.0"
//
// orochi-build prints what each package asks for before it builds. A Go package that
// -with gives too is the one of -with. Run orochi-build again after an upgrade of the
// packages.
//
// orochi-build builds with the go command, which must be on PATH, and the
// environment it runs in: GOFLAGS, GOOS, GOARCH, GOPROXY and the others have
// their usual effect. The build is go build -mod=mod -trimpath, in a temporary
// module that it removes afterwards, whose go.mod requires the version of
// github.com/i2y/orochi that orochi-build was built from. When an extension
// requires a later version, orochi-build fails and names it: another version of
// orochi can be another version of Python. An orochi-build built from a checkout
// of orochi has no such version: give the checkout's directory with -orochi.
// The build uses the profile that the orochi command is built with
// (cmd/orochi/default.pgo, for profile-guided optimization).
//
// The flags are:
//
//	-with package
//		put the extension module that the package has into the binary; the
//		flag may be given more than once
//	-from-packages
//		put the extension modules that the packages in the environment of
//		-venv ask for into the binary
//	-o file
//		build the binary file
//	-venv dir
//		build the interpreter of the virtual environment dir
//	-orochi dir
//		build with the checkout of github.com/i2y/orochi in dir, by a
//		replace directive: the checkout that orochi-build was built from
//	-work
//		keep the temporary module, and print its directory
//	-version
//		print the version of orochi-build, which is the version of
//		github.com/i2y/orochi that it was built from and that it builds
//		with, and exit
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/i2y/orochi/internal/gobuild"
)

// config is what the command line asks for.
type config struct {
	with   []*gobuild.Extension // -with, in the order of the command line
	binary string               // -o
	venv   string               // -venv
	from   bool                 // -from-packages
	orochi string               // -orochi
	work   bool

	// printVersion is -version: print the version and do nothing else.
	printVersion bool

	// command is the command line, for the comment of the generated main.go.
	command string

	// version is the version of the module github.com/i2y/orochi that the
	// command was built from (gobuild.Version), and fetchable says whether
	// the go command can fetch the module at that version.
	version   string
	fetchable bool

	// env is the environment of the go command (nil: the process's).
	env []string

	stderr io.Writer
}

// parseArgs reads the command line args.
func parseArgs(args []string, stderr io.Writer) (*config, error) {
	cfg := &config{command: gobuild.CommandLine("orochi-build", args), stderr: stderr}
	var withs []string
	flags := flag.NewFlagSet("orochi-build", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: orochi-build -with package... -o file [-orochi dir] [-work]")
		fmt.Fprintln(stderr, "       orochi-build -with package... -venv dir [-orochi dir] [-work]")
		fmt.Fprintln(stderr, "       orochi-build -from-packages [-with package...] -venv dir [-orochi dir] [-work]")
		fmt.Fprintln(stderr, "       orochi-build -version")
		flags.PrintDefaults()
	}
	flags.Func("with", "put the extension module that the `package` has (its import path, with @version or without, or its directory) into the binary; may be given more than once", func(arg string) error {
		withs = append(withs, arg)
		return nil
	})
	flags.StringVar(&cfg.binary, "o", "", "build the binary `file`")
	flags.StringVar(&cfg.venv, "venv", "", "build the interpreter of the virtual environment `dir`")
	flags.BoolVar(&cfg.from, "from-packages", false, "put the extension modules that the packages in the environment of -venv ask for into the binary")
	flags.StringVar(&cfg.orochi, "orochi", "", "build with the checkout of github.com/i2y/orochi in `dir`")
	flags.BoolVar(&cfg.work, "work", false, "keep the temporary module and print its directory")
	flags.BoolVar(&cfg.printVersion, "version", false, "print the version of orochi-build and exit")
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	if flags.NArg() != 0 {
		return nil, fmt.Errorf("unexpected argument %q: give a package with -with", flags.Arg(0))
	}
	if cfg.printVersion {
		if withs != nil || cfg.binary != "" || cfg.venv != "" || cfg.from || cfg.orochi != "" || cfg.work {
			return nil, errors.New("-version takes no other flags")
		}
		return cfg, nil
	}
	switch {
	case withs == nil && !cfg.from:
		flags.Usage()
		return nil, errors.New("give the packages of the extension modules with -with, or -from-packages")
	case cfg.from && cfg.venv == "":
		flags.Usage()
		return nil, errors.New("-from-packages is for the packages in the environment of -venv")
	case (cfg.binary == "") == (cfg.venv == ""):
		flags.Usage()
		return nil, errors.New("give one of -o and -venv")
	}
	var err error
	cfg.with, err = gobuild.ParseExtensions(withs)
	return cfg, err
}

// build does what cfg asks for.
func build(cfg *config) error {
	var checkout string
	if cfg.orochi != "" {
		var err error
		if checkout, err = gobuild.Checkout(cfg.orochi); err != nil {
			return err
		}
	} else if !cfg.fetchable {
		return fmt.Errorf("this orochi-build was built from github.com/i2y/orochi %s, which the go command cannot fetch: give the checkout of orochi that it was built from with -orochi", cfg.version)
	}
	target := cfg.binary
	var err error
	if cfg.venv != "" {
		if target, err = venvInterpreter(cfg.venv); err != nil {
			return err
		}
	}
	if cfg.from {
		if err := cfg.addPackages(); err != nil {
			return err
		}
	}
	mainSrc, err := mainSource(cfg)
	if err != nil {
		return err
	}
	if target, err = filepath.Abs(target); err != nil {
		return err
	}
	out := target
	if cfg.venv != "" {
		// The environment keeps its interpreter until the new one is there: a
		// build that fails changes nothing, and a program that runs in the
		// environment goes on with the file that it started from.
		dir, err := os.MkdirTemp(filepath.Dir(target), ".orochi-build-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		out = filepath.Join(dir, filepath.Base(target))
	}
	b := &gobuild.Build{
		Tool:       "orochi-build",
		Version:    cfg.version,
		Checkout:   checkout,
		Extensions: cfg.with,
		Files:      []gobuild.File{{Name: "main.go", Data: mainSrc}},
		Out:        out,
		Keep:       cfg.work,
		Env:        cfg.env,
		Log:        cfg.stderr,
	}
	if err := b.Run(); err != nil {
		return err
	}
	if out != target {
		if err := os.Rename(out, target); err != nil {
			return err
		}
	}
	fmt.Fprintf(cfg.stderr, "orochi-build: wrote %s\n", target)
	return nil
}

// mainSource returns main.go of the binary.
func mainSource(cfg *config) ([]byte, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, `// Code generated by orochi-build; DO NOT EDIT.

// The orochi command with extension modules written in Go, which orochi-build
// built with
//
//	%s
//
// for github.com/i2y/orochi %s.
package main

import (
	"github.com/i2y/orochi/command"

%s)

func main() {
	command.Main(
`, cfg.command, cfg.version, gobuild.ExtensionImports(cfg.with))
	for k := range cfg.with {
		fmt.Fprintf(&b, "\t\t%s.Module,\n", gobuild.ExtensionName(k))
	}
	b.WriteString("\t)\n}\n")
	return format.Source(b.Bytes())
}

// run runs the command with the command line args and returns its exit status.
func run(args []string, stdout, stderr io.Writer, env []string) int {
	cfg, err := parseArgs(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, "orochi-build:", err)
		return 2
	}
	cfg.version, cfg.fetchable = gobuild.Version()
	cfg.env = env
	if cfg.printVersion {
		fmt.Fprintln(stdout, "orochi-build", cfg.version)
		return 0
	}
	if err := build(cfg); err != nil {
		fmt.Fprintln(stderr, "orochi-build:", strings.TrimSpace(err.Error()))
		return 1
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, nil))
}
