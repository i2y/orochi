package serve_test

import (
	"context"
	"strings"
	"testing"

	"github.com/i2y/orochi"
	_ "github.com/i2y/orochi/serve"
	"github.com/i2y/orochi/stdlib"
)

func errorOf(t *testing.T, opts orochi.Options, code string) string {
	t.Helper()
	opts.Stdlib = stdlib.FS
	interp, err := orochi.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer interp.Close()
	err = interp.Run(context.Background(), func(th *orochi.Thread) error { return th.Exec(code) })
	if err == nil {
		return ""
	}
	return err.Error()
}

// The interpreters of a Go program, and those in a sandbox, have no server.
func TestRefused(t *testing.T) {
	const code = "import orochi.serve\norochi.serve.run('main:app', port=0)"
	if got := errorOf(t, orochi.Options{}, code); !strings.Contains(got, "RuntimeError: orochi.serve does not run in the interpreters of a server") {
		t.Errorf("got %s", got)
	}
	if got := errorOf(t, orochi.Options{Sandbox: &orochi.Sandbox{}}, code); !strings.Contains(got, "PermissionError: ") {
		t.Errorf("sandbox: got %s", got)
	}
}

// Without the Go package, the module says what is missing.
func TestMissing(t *testing.T) {
	got := errorOf(t, orochi.Options{}, "import sys\nsys.modules['_orochi_serve'] = None\nimport orochi.serve")
	if !strings.Contains(got, `ImportError: this program has no web server: a Go program gets it with import _ "github.com/i2y/orochi/serve"`) {
		t.Errorf("got %s", got)
	}
}
