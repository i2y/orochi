package orochi

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/stdlib"
)

// geoModules are the modules of the tests of ExecOptions.Modules, which the
// test binary also gives to ChildMain (TestMain).
var geoModules = []*Module{
	NewModule("fastgeo", Members{
		"area": FuncOf("area", func(w, h int64) int64 { return w * h }),
		"fail": Func("fail", func(t *Thread, args Args) (Object, error) { return Object{}, errors.New("no such place") }),
	}),
	NewModule("geo._native", Members{"name": "native"}),
	NewModule("unlisted", Members{}),
}

// checkExecutorModules checks a session with fastgeo and geo._native.
func checkExecutorModules(t *testing.T, e *Executor) {
	t.Helper()
	res := execute(t, e, "import fastgeo\nfastgeo.area(6, 7)")
	if res.Stop != StopFinished || res.Value != "42" {
		t.Errorf("fastgeo.area(6, 7):\n%s", resultJSON(res))
	}
	res = execute(t, e, "fastgeo.fail()")
	if res.Stop != StopException || !strings.Contains(res.Exception.Traceback, "no such place") {
		t.Errorf("fastgeo.fail():\n%s", resultJSON(res))
	}
	res = execute(t, e, "import unlisted")
	if res.Stop != StopException || res.Exception.MissingModule != "unlisted" {
		t.Errorf("a module that ExecOptions.Modules does not have:\n%s", resultJSON(res))
	}
	names, err := e.Modules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"fastgeo": true, "geo": true, "unlisted": false} {
		if slices.Contains(names, name) != want {
			t.Errorf("Modules has %s: %v, want %v", name, !want, want)
		}
	}
}

// checkNoHostModules checks Executor.Modules of a session that has neither
// tools nor modules.
func checkNoHostModules(t *testing.T, e *Executor) {
	t.Helper()
	names, err := e.Modules(context.Background())
	if err != nil || !slices.Contains(names, "json") || slices.Contains(names, "fastgeo") || slices.Contains(names, "tools") {
		t.Errorf("Modules without tools and modules: %d names, %v", len(names), err)
	}
}

// TestExecutorHostModules checks ExecOptions.Modules in process.
func TestExecutorHostModules(t *testing.T) {
	tool := Tool{Name: "echo", Call: func(ctx context.Context, args string) (string, error) { return args, nil }}
	e := newTestExecutor(t, ExecOptions{Modules: geoModules[:2], Tools: []Tool{tool}})
	checkExecutorModules(t, e)
	if res := execute(t, e, "import tools\ntools.echo(a=1)"); res.Stop != StopFinished {
		t.Errorf("a tool beside the modules:\n%s", resultJSON(res))
	}
	checkNoHostModules(t, newTestExecutor(t, ExecOptions{}))
	for name, opts := range map[string]ExecOptions{
		"is registered twice":              {Modules: []*Module{geoModules[0], geoModules[0]}},
		"\"tools\" is registered twice":    {Modules: []*Module{NewModule("tools", nil)}, Tools: []Tool{tool}},
		"conflicts with a built-in module": {Modules: []*Module{NewModule("sys", nil)}},
		"nil host module":                  {Modules: []*Module{nil}},
	} {
		for _, backend := range []Backend{InProcess, ChildProcess} {
			opts.Backend = backend
			opts.Stdlib = stdlib.FS
			if backend == ChildProcess {
				opts.Command = []string{"/nonexistent/orochi"}
			}
			e, err := NewExecutor(opts)
			if err == nil {
				e.Close()
			}
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("backend %d: error %v, want one with %q", backend, err, name)
			}
		}
	}
}
