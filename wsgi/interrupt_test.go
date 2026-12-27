//go:build darwin || linux

package wsgi

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/web/webtest"
)

// interruptApp is the environment variable that makes TestInterrupt the
// program that it interrupts.
const interruptApp = "OROCHI_TEST_INTERRUPT_APP"

// TestInterrupt sends SIGINT to a Go program that ends its App on Ctrl-C: the
// signal is the program's, so the request that runs gets its answer and the
// application ends in order.
func TestInterrupt(t *testing.T) {
	if name := os.Getenv(interruptApp); name != "" {
		interruptedProgram(t, name)
		return
	}
	for _, c := range []struct {
		name, app             string
		interpreters, threads int
		want                  string
	}{
		{"one", "interrupt:app", 1, 1, "running\nsrv.Shutdown: <nil>\natexit\napp.Shutdown: <nil>\n"},
		{"four", "interrupt:app", 4, 2, "running\nsrv.Shutdown: <nil>\n" + strings.Repeat("atexit\n", 4) + "app.Shutdown: <nil>\n"},
		{"own handler", "interrupt:own", 1, 1, "running\nown handler\nsrv.Shutdown: <nil>\natexit\napp.Shutdown: <nil>\n"},
		{"own handler and threads", "interrupt:own", 1, 2, "running\nown handler\nsrv.Shutdown: <nil>\natexit\napp.Shutdown: <nil>\n"},
		// A handler that raises ends the interpreter, and with it the
		// request, which has no other end.
		{"handler that raises", "interrupt:raising", 1, 1, ""},
		{"handler that raises and threads", "interrupt:raising", 1, 2, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestInterrupt$")
			cmd.Env = append(os.Environ(), interruptApp+"="+c.app, "INTERPRETERS="+strconv.Itoa(c.interpreters), "THREADS="+strconv.Itoa(c.threads), "CACHE="+cacheDir)
			answer, output := webtest.RunInterrupted(t, cmd, "/slow")
			output = strings.TrimSuffix(output, "PASS\n")
			if c.want == "" {
				if answer != "500 Internal Server Error" || !strings.Contains(output, "srv.Shutdown: <nil>\n") || !strings.Contains(output, "app.Shutdown: <nil>\n") {
					t.Errorf("answer %q, output\n%s", answer, output)
				}
				return
			}
			if answer != "200 done" || output != c.want {
				t.Errorf("answer %q, output\n%s\nwant\n%s", answer, output, c.want)
			}
		})
	}
}

func interruptedProgram(t *testing.T, name string) {
	cacheDir = os.Getenv("CACHE")
	cfg, _ := testConfig(t, name)
	cfg.Factory = name != "interrupt:app"
	cfg.Interpreters, _ = strconv.Atoi(os.Getenv("INTERPRETERS"))
	cfg.Threads, _ = strconv.Atoi(os.Getenv("THREADS"))
	cfg.Options.Stdout, cfg.Options.Stderr = os.Stdout, os.Stderr
	cfg.Options.Env = []string{webtest.Stopping + "=" + os.Getenv(webtest.Stopping)}
	cfg.Logf = nil
	webtest.RunProgram(func(ctx context.Context) (http.Handler, func(context.Context) error, error) {
		app, err := New(ctx, cfg)
		if err != nil {
			return nil, nil, err
		}
		return app, app.Shutdown, nil
	})
}

// TestSigintHandler: signal.getsignal(SIGINT) is None in the interpreters of
// an App, also where the site module imports signal.
func TestSigintHandler(t *testing.T) {
	for _, site := range []bool{false, true} {
		cfg, _ := testConfig(t, "interrupt:app")
		var out bytes.Buffer
		cfg.Options.Stdout = &out
		if site {
			dir := t.TempDir()
			text := "import signal\nprint('site:', signal.getsignal(signal.SIGINT))\n"
			if err := os.WriteFile(filepath.Join(dir, "sitecustomize.py"), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg.Options.Site = true
			cfg.Options.Path = append(cfg.Options.Path, dir)
		}
		app, err := New(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := app.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
		want := "SIGINT: None\natexit\n"
		if site {
			want = "site: None\n" + want
		}
		if got := out.String(); got != want {
			t.Errorf("site %v: got %q, want %q", site, got, want)
		}
	}
}
