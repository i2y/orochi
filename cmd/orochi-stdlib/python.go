package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/stdlib"
)

//go:embed recorder.py
var recorderSource string

//go:embed imports.py
var importsSource string

// execSource runs source in a new namespace and returns the namespace.
func execSource(t *orochi.Thread, source, filename string) (orochi.Object, error) {
	code, err := t.Compile(source, filename, "exec")
	if err != nil {
		return orochi.Object{}, err
	}
	builtins, err := t.Import("builtins")
	if err != nil {
		return orochi.Object{}, err
	}
	exec, err := t.Attr(builtins, "exec")
	if err != nil {
		return orochi.Object{}, err
	}
	namespace := t.NewDict()
	if _, err := t.Call(exec, code, namespace); err != nil {
		return orochi.Object{}, err
	}
	return namespace, nil
}

// callIn calls the function name of namespace with args.
func callIn(t *orochi.Thread, namespace orochi.Object, name string, args ...orochi.Object) (orochi.Object, error) {
	fn, err := t.Item(namespace, t.NewStr(name))
	if err != nil {
		return orochi.Object{}, err
	}
	return t.Call(fn, args...)
}

// startupFiles returns the files of the standard library that an
// interpreter made with the whole library imports before it runs any
// code, with the site module if site is true.
func startupFiles(site bool, stderr io.Writer) ([]string, error) {
	interp, err := orochi.New(orochi.Options{
		Stdlib: stdlib.FS,
		Site:   site,
		Stdin:  strings.NewReader(""),
		Stdout: stderr,
		Stderr: stderr,
	})
	if err != nil {
		return nil, err
	}
	var files []string
	err = interp.Run(context.Background(), func(t *orochi.Thread) error {
		namespace, err := execSource(t, recorderSource, "<orochi-stdlib recorder.py>")
		if err != nil {
			return err
		}
		result, err := callIn(t, namespace, "library_files")
		if err != nil {
			return err
		}
		return t.ToGo(result, &files)
	})
	if closeErr := interp.Close(); err == nil {
		err = closeErr
	}
	return files, err
}

// runFiles runs the program of a -run flag, file.py and its arguments
// split at spaces, under an interpreter made with the whole library, and
// returns the files of the library that the modules in sys.modules came
// from when the interpreter exited.
func runFiles(run string, cfg *config) ([]string, error) {
	args := strings.Fields(run)
	if len(args) == 0 {
		return nil, errors.New("-run: no program")
	}
	var files []string
	recorded := false
	host := orochi.NewModule("_orochi_stdlib", orochi.Members{
		"record": orochi.FuncOf("record", func(names []string) {
			files, recorded = names, true
		}),
	})
	interp, err := orochi.New(orochi.Options{
		Stdlib:  stdlib.FS,
		Site:    cfg.site,
		Args:    args,
		Env:     os.Environ(),
		Stdin:   cfg.stdin,
		Stdout:  cfg.stdout,
		Stderr:  cfg.stderr,
		Modules: []*orochi.Module{host},
	})
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	err = interp.Run(ctx, func(t *orochi.Thread) error {
		namespace, err := execSource(t, recorderSource, "<orochi-stdlib recorder.py>")
		if err != nil {
			return err
		}
		_, err = callIn(t, namespace, "record_at_exit")
		return err
	})
	if err == nil {
		err = interp.RunFile(ctx, args[0])
		var exc *orochi.Exception
		if errors.As(err, &exc) {
			if exc.Type == "SystemExit" {
				err = nil
			} else {
				err = fmt.Errorf("%w\n%s", err, strings.TrimRight(exc.Traceback, "\n"))
			}
		}
	}
	if closeErr := interp.Close(); err == nil {
		err = closeErr
	}
	if err == nil && !recorded {
		err = errors.New("its modules were not recorded at exit")
	}
	if err != nil {
		return nil, fmt.Errorf("-run %s: %w", run, err)
	}
	return files, nil
}

// An analyzer finds the imports of Python sources with imports.py, in an
// interpreter of its own.
type analyzer struct {
	interp  *orochi.Interpreter
	imports orochi.Object
}

func newAnalyzer(stderr io.Writer) (*analyzer, error) {
	interp, err := orochi.New(orochi.Options{
		Stdlib: stdlib.FS,
		Stdin:  strings.NewReader(""),
		Stdout: stderr,
		Stderr: stderr,
	})
	if err != nil {
		return nil, err
	}
	a := &analyzer{interp: interp}
	err = interp.Run(context.Background(), func(t *orochi.Thread) error {
		namespace, err := execSource(t, importsSource, "<orochi-stdlib imports.py>")
		if err != nil {
			return err
		}
		a.imports, err = t.Item(namespace, t.NewStr("imports"))
		return err
	})
	if err != nil {
		interp.Close()
		return nil, err
	}
	return a, nil
}

// importsOf returns the names that source, the file filename of the
// module named module, may import; module is "" for a program's file. main
// says that the file runs as __main__, so that the bodies of its
// if __name__ == "__main__" blocks run too.
func (a *analyzer) importsOf(source []byte, filename, module string, pkg, main bool) ([]string, error) {
	var names []string
	err := a.interp.Run(context.Background(), func(t *orochi.Thread) error {
		isPackage, err := t.FromGo(pkg)
		if err != nil {
			return err
		}
		isMain, err := t.FromGo(main)
		if err != nil {
			return err
		}
		result, err := t.Call(a.imports, t.NewBytes(source), t.NewStr(filename), t.NewStr(module), isPackage, isMain)
		if err != nil {
			return err
		}
		return t.ToGo(result, &names)
	})
	return names, err
}

func (a *analyzer) close() error {
	return a.interp.Close()
}
