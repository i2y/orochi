package asgi

import (
	"net/http"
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

// TestInternalError ends an interpreter by a mistake of orochi's own: the requests that
// it has get 500, those that wait for it and the next ones a new interpreter, and the log
// says so once, with the stack.
func TestInternalError(t *testing.T) {
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	app := `
import asyncio, _mistake
held = 0
async def app(scope, receive, send):
    global held
    if scope['type'] == 'lifespan':
        await receive()
        with open(` + "r'" + started + "'" + `, 'a') as f: f.write('s')
        await send({'type': 'lifespan.startup.complete'})
        await receive()
        with open(` + "r'" + started + "'" + `, 'a') as f: f.write('e')
        await send({'type': 'lifespan.shutdown.complete'})
        return
    if scope['path'] == '/hold':
        held += 1
        await asyncio.sleep(3600)
    if scope['path'] == '/held':
        while held < 3: await asyncio.sleep(0.001)
    if scope['path'] == '/begun':
        await send({'type': 'http.response.start', 'status': 200, 'headers': []})
        await send({'type': 'http.response.body', 'body': b'part', 'more_body': True})
        await asyncio.sleep(3600)
    if scope['path'] == '/mistake': _mistake.pointer()
    if scope['path'] == '/mistake in a thread': await asyncio.to_thread(_mistake.pointer)
    await send({'type': 'http.response.start', 'status': 200, 'headers': []})
    await send({'type': 'http.response.body', 'body': b'fine'})
`
	if err := os.WriteFile(filepath.Join(dir, "mistakes.py"), []byte(app), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, l := testConfig(t, "mistakes:app")
	cfg.Options.Path = append(cfg.Options.Path, dir)
	served, srv := serve(t, cfg)
	for _, path := range []string{"/mistake", "/mistake%20in%20a%20thread"} {
		held := make(chan int)
		for range 3 {
			go func() {
				status, _ := get(t, srv.URL+"/hold")
				held <- status
			}()
		}
		if status, body := get(t, srv.URL+"/held"); status != 200 || body != "fine" {
			t.Fatalf("/held: got %d %q", status, body)
		}
		begun, err := http.Get(srv.URL + "/begun") // has the head of its response
		if err != nil {
			t.Fatal(err)
		}
		if status, body := get(t, srv.URL+path); status != 500 || body != "Internal Server Error" {
			t.Errorf("%s: got %d %q", path, status, body)
		}
		for range 3 {
			if status := <-held; status != 500 {
				t.Errorf("a request of the interpreter that ended: got %d", status)
			}
		}
		if _, err := begun.Body.Read(make([]byte, 100)); err == nil {
			_, err = begun.Body.Read(make([]byte, 100))
			if err == nil || err.Error() == "EOF" {
				t.Errorf("a response that had begun ends with %v", err)
			}
		}
		begun.Body.Close()
		for range 5 {
			if status, body := get(t, srv.URL+"/"); status != 200 || body != "fine" {
				t.Errorf("after %s: got %d %q", path, status, body)
			}
		}
		if got := l.take(); strings.Count(got, "a new one starts") != 1 || !strings.HasPrefix(got, "asgi: interpreter 0 ended: orochi: the interpreter has ended: an internal error in vm.") ||
			!strings.Contains(got, "internal/vm.PyErr_Clear") || strings.Count(got, "[running]") != 1 {
			t.Errorf("log: %s", got)
		}
	}
	endsWell(t, "after the mistakes", served)
	// No end of the lifespan for those that ended in the middle.
	if got, err := os.ReadFile(started); string(got) != "ssse" {
		t.Errorf("lifespan events %q, %v", got, err)
	}
}
