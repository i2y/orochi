package wsgi

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/vm"
)

// The binary of the tests has a built-in module _mistake, whose function makes a mistake
// in the code of internal/vm, with what it never gets from Python code.
func init() {
	def := &vm.PyModuleDef{MName: "_mistake",
		MMethods: []vm.PyMethodDef{{MlName: "pointer", MlFlags: vm.METH_FASTCALL,
			MlMeth: func(*vm.ThreadState, vm.Value, []vm.Value) vm.Value { vm.PyErr_Clear(nil); return vm.Py_None }}},
	}
	vm.PyImport_AppendInittab("_mistake", func(ts *vm.ThreadState) vm.Value { return vm.PyModule_FromDef(ts, def) })
}

// TestInternalError ends an interpreter by a mistake of orochi's own: its requests get
// 500, those that wait for a thread a new interpreter, and the log says so once, with the
// stack.
func TestInternalError(t *testing.T) {
	dir := t.TempDir()
	app := `
import threading, _mistake
held = threading.Semaphore(0)
def app(environ, start_response):
    path = environ['PATH_INFO']
    if path == '/hold': held.release(); threading.Event().wait()
    if path == '/mistake': held.acquire(); held.acquire(); _mistake.pointer()
    start_response('200 OK', [])
    return [b'fine']
`
	if err := os.WriteFile(filepath.Join(dir, "mistakes.py"), []byte(app), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, l := testConfig(t, "mistakes:app")
	cfg.Options.Path = append(cfg.Options.Path, dir)
	cfg.Threads = 3
	_, srv := serve(t, cfg)
	for range 3 {
		held := make(chan int)
		for range 2 {
			go func() {
				status, _ := get(t, srv.URL+"/hold")
				held <- status
			}()
		}
		if status, body := get(t, srv.URL+"/mistake"); status != 500 || body != "Internal Server Error" {
			t.Errorf("/mistake: got %d %q", status, body)
		}
		for range 2 {
			if status := <-held; status != 500 {
				t.Errorf("a request of the interpreter that ended: got %d", status)
			}
		}
		for range 5 {
			if status, body := get(t, srv.URL+"/"); status != 200 || body != "fine" {
				t.Errorf("after /mistake: got %d %q", status, body)
			}
		}
		if got := l.take(); strings.Count(got, "a new one starts") != 1 || !strings.HasPrefix(got, "wsgi: interpreter 0 ended: orochi: the interpreter has ended: an internal error in vm.") ||
			!strings.Contains(got, "internal/vm.PyErr_Clear") || strings.Count(got, "[running]") != 1 {
			t.Errorf("log: %s", got)
		}
	}
}

// TestInternalErrorOfThreads: the same where the application runs in the main thread, and
// in another one that has nothing beside it.
func TestInternalErrorOfThreads(t *testing.T) {
	dir := t.TempDir()
	app := `
import _mistake
served = 0
def app(environ, start_response):
    global served
    served += 1
    if environ['PATH_INFO'] == '/mistake': _mistake.pointer()
    start_response('200 OK', [])
    return [b'%d' % served]
`
	if err := os.WriteFile(filepath.Join(dir, "mistakes.py"), []byte(app), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, threads := range []int{1, 2} {
		cfg, l := testConfig(t, "mistakes:app")
		cfg.Options.Path = append(cfg.Options.Path, dir)
		cfg.Threads = threads
		_, srv := serve(t, cfg)
		for range 2 {
			for i, path := range []string{"/", "/mistake"} {
				want, code := fmt.Sprint(i+1), 200
				if path == "/mistake" {
					want, code = "Internal Server Error", 500
				}
				if status, body := get(t, srv.URL+path); status != code || body != want {
					t.Errorf("%d threads: %s: got %d %q", threads, path, status, body)
				}
			}
			if got := l.take(); strings.Count(got, "a new one starts") != 1 || !strings.HasPrefix(got, "wsgi: interpreter 0 ended: orochi: the interpreter has ended: an internal error in vm.") ||
				!strings.Contains(got, "internal/vm.PyErr_Clear") || strings.Count(got, "[running]") != 1 {
				t.Errorf("%d threads: log: %s", threads, got)
			}
		}
	}
}
