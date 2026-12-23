//go:build darwin || linux

package asgi

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/web/webtest"
)

// interruptApp is the environment variable that makes TestInterrupt the
// program that it interrupts.
const interruptApp = "OROCHI_TEST_INTERRUPT_APP"

// TestInterrupt sends SIGINT to a Go program that ends its App on Ctrl-C: the
// signal is the program's, so the request that runs gets its answer and the
// application its shutdown.
func TestInterrupt(t *testing.T) {
	if name := os.Getenv(interruptApp); name != "" {
		interruptedProgram(t, name)
		return
	}
	for _, c := range []struct {
		name, app    string
		interpreters int
		want         string
	}{
		{"one", "interrupt:app", 1, "running\nsrv.Shutdown: <nil>\nshutdown\napp.Shutdown: <nil>\n"},
		{"four", "interrupt:app", 4, "running\nsrv.Shutdown: <nil>\n" + strings.Repeat("shutdown\n", 4) + "app.Shutdown: <nil>\n"},
		{"own handler", "interrupt:own", 1, "running\nown handler\nsrv.Shutdown: <nil>\nshutdown\napp.Shutdown: <nil>\n"},
		// A handler that raises ends the interpreter, but not after the
		// whole time that Shutdown has.
		{"handler that raises", "interrupt:raising", 1, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestInterrupt$")
			cmd.Env = append(os.Environ(), interruptApp+"="+c.app, "INTERPRETERS="+strconv.Itoa(c.interpreters), "CACHE="+cacheDir)
			answer, output := webtest.RunInterrupted(t, cmd, "/slow")
			output = strings.TrimSuffix(output, "PASS\n")
			if c.want == "" {
				if answer != "500 Internal Server Error" || !strings.Contains(output, "app.Shutdown: <nil>\n") || strings.Contains(output, "the end took") {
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
	cfg.Options.Stdout, cfg.Options.Stderr = os.Stdout, os.Stderr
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
		want := "SIGINT: None\nshutdown\n"
		if site {
			want = "site: None\n" + want
		}
		if got := out.String(); got != want {
			t.Errorf("site %v: got %q, want %q", site, got, want)
		}
	}
}

// TestSigintAfterShutdown: SIGINT comes to the program's channel after
// Shutdown, whatever the application has set.
func TestSigintAfterShutdown(t *testing.T) {
	name := os.Getenv(interruptApp)
	if name == "" {
		for _, name := range []string{"interrupt:own", "interrupt:raising", "interrupt:ignoring", "interrupt:default"} {
			cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestSigintAfterShutdown$", "-test.timeout=60s")
			cmd.Env = append(os.Environ(), interruptApp+"="+name, "CACHE="+cacheDir)
			if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "it came twice") {
				t.Errorf("%s: %v\n%s", name, err, out)
			}
		}
		return
	}
	cacheDir = os.Getenv("CACHE")
	first, second := make(chan os.Signal, 1), make(chan os.Signal, 1)
	signal.Notify(first, os.Interrupt)
	cfg, _ := testConfig(t, name)
	cfg.Factory = true
	app, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	signal.Notify(second, os.Interrupt)
	if err := app.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	self.Signal(os.Interrupt)
	for _, c := range []chan os.Signal{first, second} {
		select {
		case <-c:
		case <-time.After(5 * time.Second):
			t.Fatal("SIGINT did not come")
		}
	}
	os.Stdout.WriteString("it came twice\n")
}

// TestLostTask: a task whose next step an exception took from the loop does
// not hold up the end of the interpreter.
func TestLostTask(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	var out bytes.Buffer
	cfg.Options.Stdout = &out
	app, srv := serve(t, cfg)
	if status, _ := get(t, srv.URL+"/lose"); status != 500 {
		t.Errorf("/lose: got %d", status)
	}
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Get(srv.URL + "/plain") // of the next interpreter
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	begin := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := app.Shutdown(ctx); err != nil || time.Since(begin) > 5*time.Second {
		t.Errorf("Shutdown: %v after %v", err, time.Since(begin))
	}
	if got := out.String(); got != "events lost waiting\n" {
		t.Errorf("output %q", got)
	}
	if got := l.take(); !strings.HasSuffix(got, "KeyboardInterrupt; a new one starts") {
		t.Errorf("log: %s", got)
	}
}
