package asgi

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// TestThreads compares what functions in threads do for the loop of the server
// (run_in_executor, asyncio.to_thread) with what they do for CPython's, which
// testdata/threads.txt has: results, exceptions and their tracebacks, context
// variables, cancellations, the threads and executors of all kinds.
func TestThreads(t *testing.T) {
	want, err := os.ReadFile("testdata/threads.txt")
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := testConfig(t, "threads:app") // what a failed initializer writes goes to stderr
	cfg.Lifespan = "off"
	_, srv := serve(t, cfg)
	status, got := get(t, srv.URL)
	if status != 200 {
		t.Fatalf("status %d: %s", status, got)
	}
	compareLines(t, got, string(want))
}

// TestThreadsReference looks that testdata/threads.txt is what CPython writes.
func TestThreadsReference(t *testing.T) {
	want, err := os.ReadFile("testdata/threads.txt")
	if err != nil {
		t.Fatal(err)
	}
	cmd := cpytest.Child(t, cpytest.Path(t), "-B", "testdata/threads.py")
	got, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	compareLines(t, string(got), string(want))
}

func compareLines(t *testing.T, got, want string) {
	t.Helper()
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := range max(len(g), len(w)) {
		a, b := "(no line)", "(no line)"
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			t.Errorf("line %d:\n got %s\nwant %s", i+1, a, b)
		}
	}
}

// TestAnyIOThreads compares what AnyIO's functions in threads do on the loop of the
// server with what they do on CPython's: results, exceptions, limiters, cancellation of
// both kinds, and functions that call back into the loop. $OROCHI_ASGI_SITE has
// AnyIO, as for TestUvicornFastAPI; $OROCHI_ASGI_SITES are more of such
// directories, with other versions.
func TestAnyIOThreads(t *testing.T) {
	sites := filepath.SplitList(os.Getenv("OROCHI_ASGI_SITES"))
	if site := os.Getenv("OROCHI_ASGI_SITE"); site != "" {
		sites = append(sites, site)
	}
	if len(sites) == 0 {
		t.Skip("OROCHI_ASGI_SITE names no directory with AnyIO")
	}
	for _, site := range sites {
		found, _ := filepath.Glob(filepath.Join(site, "anyio-*.dist-info"))
		if len(found) != 1 {
			t.Fatalf("%s: AnyIO is there %d times", site, len(found))
		}
		version := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(found[0]), "anyio-"), ".dist-info")
		t.Run(version, func(t *testing.T) {
			cmd := cpytest.Child(t, cpytest.Path(t), "-B", "testdata/anyio_threads.py")
			cmd.Env = append(cpytest.Env(), "PYTHONPATH="+site)
			want, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			cfg, l := testConfig(t, "anyio_threads:app")
			cfg.Lifespan = "off"
			cfg.Options.Path = append(cfg.Options.Path, site)
			_, srv := serve(t, cfg)
			file := "_asyncio.py" // AnyIO's own function
			if strings.HasPrefix(version, "4.16.") || strings.HasPrefix(version, "4.17.") {
				file = "orochi._anyio>"
			}
			for path, want := range map[string]string{"/": string(want), "/fair": "[True, True, True]\n", "/replaced": file + "\n"} {
				if status, got := get(t, srv.URL+path); status != 200 {
					t.Errorf("%s: status %d: %s\n%s", path, status, got, l.take())
				} else {
					got = strings.Replace(got, "<frozen ", "", 1)
					compareLines(t, got, want)
				}
			}

			// A function that runs when the server ends comes to its end: the threads of
			// AnyIO 4.16 are no daemons, and the cancelled call of 4.17 waits.
			cfg, l = testConfig(t, "anyio_threads:app")
			cfg.Lifespan = "off"
			cfg.Options.Path = append(cfg.Options.Path, site)
			app, srv := serve(t, cfg)
			mark := filepath.Join(t.TempDir(), "mark")
			if status, got := get(t, srv.URL+"/leaves?"+mark); status != 200 {
				t.Fatalf("/leaves: status %d: %s\n%s", status, got, l.take())
			}
			endsWell(t, "/leaves", app)
			got, _ := os.ReadFile(mark)
			if want := map[bool]string{true: "ended False", false: "ended True"}[strings.HasPrefix(version, "4.16.")]; string(got) != want {
				t.Errorf("the function that runs at the end of the server: %q, want %q", got, want)
			}
		})
	}
}

// TestHandOver: functions that need the loop, or that take their time, do not hold
// it up, tasks that only call functions leave the others their turns, and wrong calls of
// the parts raise.
func TestHandOver(t *testing.T) {
	const callTypes = "TypeError: call() takes a tuple with a function and its arguments, and a function that starts a thread"
	cfg, l := testConfig(t, "handover:app")
	cfg.Lifespan = "off"
	_, srv := serve(t, cfg)
	for path, want := range map[string]string{
		"/holds": "wait\nacquire\n<lambda>\ncomputes\nsleeps\nhashes\nqueries\nmany_queries\nasks",
		"/fair":  "True\nTrue\nTrue",
		"/misuse": strings.Join([]string{
			"TypeError: hand_over() takes a job of the worker", "TypeError: hand_over() takes a job of the worker",
			"TypeError: hand_over() takes a job of the worker", "TypeError: hand_over() takes a job of the worker",
			"TypeError: Worker.hand_over() takes exactly one argument (0 given)",
			"TypeError: keep() takes a job of the worker", "False",
			"TypeError: cannot create 'orochi._asgi.Job' instances",
			"False", "None", "True", "RuntimeError: Future in unexpected state", "False", "False",
			"TypeError: 'NoneType' object is not callable", "RuntimeError: Future in unexpected state",
			"RuntimeError: Future in unexpected state", "(True, False, 1, None)", "True",
			"True", "True", "False", "(True, True, None, None)", "True",
			"False", "True", "8"}, "\n"),
		"/shared": "hand_over\nkeep\nhand_over\nhand_over\nhand_over\nhand_over",
		"/crew": strings.Join([]string{
			callTypes, callTypes, callTypes, callTypes,
			"ValueError: idle() takes a positive number", "ValueError: idle() takes a positive number",
			"TypeError: must be real number, not str", "3", "1 1",
			"TypeError: cannot create 'orochi._asgi.Hand' instances", "RuntimeError: next() is for the thread itself",
			"ZeroDivisionError: division by zero", "RuntimeError: the job has no result", "8 8", "True",
			"RuntimeError: the thread of the function has ended", "RuntimeError: no thread", "True",
			"RuntimeError: the event loop is closed"}, "\n"),
	} {
		if status, got := get(t, srv.URL+path); status != 200 {
			t.Errorf("%s: status %d: %s", path, status, got)
		} else {
			compareLines(t, got, want)
		}
	}
	// A call in the first step of a request is over at once, but for a thread that
	// the system has made wait.
	for i := 0; ; i++ {
		status, got := get(t, srv.URL+"/first")
		if status == 200 && got == "False" && i < 1000 {
			continue
		}
		if status != 200 || got != "True" {
			t.Errorf("/first: status %d: %s", status, got)
		}
		break
	}
	if got := l.take(); got != "" {
		t.Errorf("log: %s", got)
	}
}

// TestHandOverEnds ends servers while their loops hand the GIL over all the
// time, to functions of all kinds.
func TestHandOverEnds(t *testing.T) {
	for i := range 6 {
		cfg, l := testConfig(t, "handover:ending")
		cfg.Lifespan = "off"
		app, err := New(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(app)
		for range 2 {
			path := "/start"
			if i%2 == 1 {
				path = "/blocked" // a function that never ends
			}
			if status, body := get(t, srv.URL+path); status != 200 {
				t.Fatalf("status %d: %s", status, body)
			}
		}
		if i%2 == 1 {
			// Not the shutdown's time, but the end of the context of the interpreters.
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			app.Shutdown(ctx)
		}
		endsWell(t, fmt.Sprint("round ", i), app)
		srv.Close()
		if got := l.take(); got != "" && i%2 == 0 {
			t.Errorf("log: %s", got)
		}
	}
}
