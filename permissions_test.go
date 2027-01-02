//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
)

// permissionsModule has functions that ask the Permissions of their Thread.
func permissionsModule() *Module {
	with := func(name string, fn func(p *Permissions, arg string) error) *HostFunction {
		return Func(name, func(t *Thread, args Args) (Object, error) {
			var arg string
			if err := args.Unpack(name, &arg); err != nil {
				return Object{}, err
			}
			return t.NewInt(0), fn(t.Permissions(), arg)
		})
	}
	open := func(flag int) func(p *Permissions, path string) error {
		return func(p *Permissions, path string) error {
			f, err := p.OpenFile(path, flag, 0o666)
			if err != nil {
				return err
			}
			return f.Close()
		}
	}
	return NewModule("perms", Members{
		"may_read":    with("may_read", (*Permissions).MayRead),
		"may_write":   with("may_write", (*Permissions).MayWrite),
		"may_connect": with("may_connect", (*Permissions).MayConnect),
		"open_read":   with("open_read", open(os.O_RDONLY)),
		"open_append": with("open_append", open(os.O_WRONLY|os.O_APPEND)),
		"open_create": with("open_create", open(os.O_RDWR|os.O_CREATE)),
		"wrapped": with("wrapped", func(p *Permissions, path string) error {
			return fmt.Errorf("cannot load the table: %w", p.MayRead(path))
		}),
		"dial": with("dial", func(p *Permissions, address string) error {
			c, err := p.DialContext(context.Background(), "tcp", address)
			if err != nil {
				return err
			}
			return c.Close()
		}),
	})
}

// permissionsPrelude defines result, which returns what a call raised.
const permissionsPrelude = `
import errno, os, perms, socket
def result(f, *args):
    try:
        f(*args)
    except OSError as e:
        return type(e).__name__, e.errno, e.strerror, e.filename
    return 'ok'
def opens(flags):
    return lambda path: os.close(os.open(path, flags, 0o666))
`

// TestPermissionsFiles compares the answers of Permissions with what the Python
// code can do itself: every path is opened by both.
func TestPermissionsFiles(t *testing.T) {
	ro, rw, out := sandboxDirs(t)
	dir := filepath.Dir(ro)
	for _, d := range []string{ro + "/sub", rw + "/sub", rw + "/fixed"} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{rw + "/f", rw + "/fixed/f"} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		"to_ro": ro + "/a.txt", "to_out": out + "/secret", "to_rw": rw + "/f", "near": "f",
		"up_out": "../out/secret", "up_ro": "../ro/a.txt", "dir_out": out, "dir_ro": "../ro", "loop": "loop",
		"gone_out": out + "/none", "gone_in": "none", "gone_deep": "none/none", "gone_far": "none/../../out/secret",
	} {
		if err := os.Symlink(target, filepath.Join(rw, link)); err != nil {
			t.Fatal(err)
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(wd, testLib(t))
	if err != nil {
		t.Fatal(err)
	}
	it := startTestInterpreter(t, func(o *Options) {
		o.Sandbox = &Sandbox{Read: []string{testLib(t), ro, rw + "/fixed"}, Write: []string{rw}}
		o.Modules = []*Module{permissionsModule()}
	})
	defer closeTestInterpreter(t, it)
	err = it.Exec(context.Background(), permissionsPrelude+fmt.Sprintf(`
D, LIB = %s, %s
there = [D + p for p in '''
    /ro /ro/ /ro/. /ro/a.txt /ro/sub/../a.txt /ro/a.txt/x /ro/a.txt/ /ro/../ro/a.txt /ro/../rw/f /ro/../out/secret
    /rw /rw/f /rw/sub/../f /rw/sub/../../out/secret /rw/fixed /rw/fixed/f /rw/fixed/../f
    /rw/to_ro /rw/to_out /rw/to_rw /rw/near /rw/up_out /rw/up_ro /rw/dir_out /rw/dir_out/secret /rw/dir_ro /rw/dir_ro/a.txt
    /rw/dir_ro/../f /rw/dir_ro/../rw/f /rw/loop /rw/loop/x /rw/gone_out /rw/gone_deep
    /rw/gone_deep/x /rw/gone_far /rw/gone_far/ /rw/gone_far/x/y
    /out /out/secret /out/none /out/none/x /out/none/../../ro/a.txt /out/../ro/a.txt / /. /none
    /ro/none/../a.txt /ro/none/x/../../a.txt /rw/none/../f
'''.split()] + [LIB, LIB + '/os.py', '/dev/null', '/etc/passwd', '/', '', '.', 'none']
missing = [D + p for p in '''
    /ro/none /ro/none/ /ro/none/x /ro/none/x/y.csv /ro/*.csv /ro/**/*.csv /rw/none /rw/none/x/y /rw/fixed/none /rw/fixed/none/x
    /rw/gone_in /rw/dir_ro/none
'''.split()] + [LIB + '/none/x']
faults = []
def check(what, path, got, want):
    if got != want:
        faults.append(f'{what} {path!r}: {got}, want {want}')
refused = lambda path: ('PermissionError', errno.EACCES, 'Permission denied by the sandbox', path)
for path in there + missing:
    reads, writes = result(opens(os.O_RDONLY), path), result(opens(os.O_WRONLY | os.O_APPEND), path)
    check('open_read', path, result(perms.open_read, path), reads)
    check('open_append', path, result(perms.open_append, path), writes)
    if path in missing:
        check('os.open', path, reads[1], errno.ENOENT)
        reads = 'ok'
        writes = 'ok' if path.startswith(D + '/rw') and 'fixed' not in path and 'dir_ro' not in path else refused(path)
    elif writes[1] == errno.EISDIR:
        writes = 'ok'
    elif path.endswith('a.txt/') and reads[1] == errno.ENOTDIR:
        reads, writes = 'ok', refused(path) # the open tells that it is a file
    check('may_read', path, result(perms.may_read, path), reads)
    check('may_write', path, result(perms.may_write, path), writes)
# A new file.
for path in D + '/rw/new', D + '/ro/new', D + '/out/new', D + '/rw/fixed/new':
    want = 'ok' if path == D + '/rw/new' else refused(path)
    check('open_create', path, result(perms.open_create, path), want)
    check('created', path, os.path.exists(path), want == 'ok')
try:
    perms.wrapped(D + '/out/secret')
except PermissionError as e:
    check('wrapped', 'secret', str(e), f'cannot load the table: open {D}/out/secret: Permission denied by the sandbox')
else:
    faults.append('wrapped: no exception')
assert not faults, '\n'.join(faults)
`, pyStr(dir), pyStr(relative)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(out + "/new"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file outside of the sandbox: %v", err)
	}
}

// TestPermissionsGoroutines uses the Permissions of one Thread in many goroutines
// without the GIL, and after the interpreter is closed.
func TestPermissionsGoroutines(t *testing.T) {
	ro, rw, out := sandboxDirs(t)
	it := startTestInterpreter(t, func(o *Options) {
		o.Sandbox = &Sandbox{Read: []string{testLib(t), ro}, Write: []string{rw}, Net: []string{"192.0.2.1:80"}}
	})
	var p *Permissions
	err := it.Run(context.Background(), func(th *Thread) error {
		p = th.Permissions()
		th.Detach(func() {
			var wg sync.WaitGroup
			for g := range 16 {
				wg.Go(func() {
					for i := range 50 {
						f, err := p.Open(ro + "/a.txt")
						if err != nil {
							t.Error(err)
							return
						}
						data, err := io.ReadAll(f)
						f.Close()
						if string(data) != "hello" || err != nil {
							t.Errorf("read %q, %v", data, err)
						}
						name := filepath.Join(rw, strconv.Itoa(g))
						if f, err = p.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err != nil {
							t.Error(err)
							return
						}
						fmt.Fprint(f, i)
						f.Close()
						if err := p.MayRead(out + "/secret"); !errors.Is(err, fs.ErrPermission) || !errors.Is(err, PermissionError) {
							t.Errorf("MayRead: %v", err)
						}
						if _, err := p.Open(out + "/secret"); !errors.Is(err, PermissionError) {
							t.Errorf("Open: %v", err)
						}
					}
				})
			}
			wg.Wait()
		})
		dir, err := p.Open(rw)
		if err != nil {
			return err
		}
		defer dir.Close()
		names, err := dir.Readdirnames(-1)
		if len(names) != 16 || err != nil {
			t.Errorf("the directory has %q, %v", names, err)
		}
		if st, err := os.Stat(rw + "/3"); err != nil || st.Mode() != 0o600 {
			t.Errorf("a new file: %v, %v", st, err)
		}
		return p.MayConnect("192.0.2.1:80")
	})
	if err != nil {
		t.Fatal(err)
	}
	closeTestInterpreter(t, it)
	for what, err := range map[string]error{
		"MayRead": p.MayRead(ro + "/a.txt"), "MayWrite": p.MayWrite(rw + "/x"), "MayConnect": p.MayConnect("192.0.2.1:80"),
	} {
		if !errors.Is(err, PermissionError) {
			t.Errorf("%s after Close: %v", what, err)
		}
	}
	if _, err := p.Open(ro + "/a.txt"); !errors.Is(err, PermissionError) {
		t.Errorf("Open after Close: %v", err)
	}
}

// TestPermissionsSwappedFile opens a file in whose place another goroutine puts a
// link to a file outside of the sandbox, again and again.
func TestPermissionsSwappedFile(t *testing.T) {
	_, rw, out := sandboxDirs(t)
	it := startTestInterpreter(t, func(o *Options) { o.Sandbox = &Sandbox{Read: []string{testLib(t)}, Write: []string{rw}} })
	defer closeTestInterpreter(t, it)
	var p *Permissions
	if err := it.Run(context.Background(), func(th *Thread) error { p = th.Permissions(); return nil }); err != nil {
		t.Fatal(err)
	}
	path := rw + "/x"
	if err := os.WriteFile(path, []byte("inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stop atomic.Bool
	swapped := make(chan error, 1)
	go func() {
		for !stop.Load() {
			err := errors.Join(os.Symlink(out+"/secret", rw+"/link"), os.Rename(rw+"/link", path),
				os.WriteFile(rw+"/file", []byte("inside"), 0o644), os.Rename(rw+"/file", path))
			if err != nil {
				swapped <- err
				return
			}
		}
		swapped <- nil
	}()
	for opened, refused := 0, 0; opened < 300 || refused < 300; {
		f, err := p.Open(path)
		if err != nil {
			if errors.Is(err, PermissionError) {
				refused++
			} else if !errors.Is(err, syscall.ELOOP) { // the link was gone before it was read
				t.Errorf("Open: %v", err)
				break
			}
			continue
		}
		data, err := io.ReadAll(f)
		f.Close()
		if string(data) != "inside" || err != nil {
			t.Errorf("read %q, %v", data, err)
			break
		}
		opened++
	}
	stop.Store(true)
	if err := <-swapped; err != nil {
		t.Error(err)
	}
}

// TestPermissionsNet checks MayConnect and DialContext, also against what the
// Python code can connect to itself.
func TestPermissionsNet(t *testing.T) {
	var connections atomic.Int64
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "served") }))
	server.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			connections.Add(1)
		}
	}
	server.Start()
	defer server.Close()
	at := server.Listener.Addr().String()
	_, port, _ := net.SplitHostPort(at)
	local := "localhost:" + port
	const no = "('PermissionError', 13, 'Permission denied by the sandbox', '%s')"
	for _, c := range []struct {
		net                []string
		address, may, dial string
		python             bool // the code connects to the address too, with the result dial
	}{
		{nil, at, no, no, true},
		{nil, local, no, no, true},
		{[]string{at}, at, "ok", "ok", true},
		{[]string{"127.0.0.1"}, at, "ok", "ok", true},
		{[]string{"127.0.0.1:1"}, at, no, no, true},
		{[]string{at}, local, no, no, true},
		// A name leads to no address of the loopback interface by itself.
		{[]string{local}, local, "ok", "refused", true},
		{[]string{"localhost"}, local, "ok", "refused", true},
		{[]string{"localhost:1", "127.0.0.0/8:2"}, local, no, no, true},
		{[]string{"localhost", at, "[::1]:" + port}, local, "ok", "ok", false},
		{[]string{"*.example.com:443"}, "api.example.com:443", "ok", "", false},
		{[]string{"*.example.com:443"}, "API.example.com.:https", "ok", "", false},
		{[]string{"*.example.com:443"}, "api.example.com:80", no, no, false},
		{[]string{"*.example.com:443"}, "example.com:443", no, no, false},
		{[]string{"192.0.2.0/24"}, "192.0.2.7:5", "ok", "", false},
		{[]string{"192.0.2.0/24"}, "[::ffff:192.0.2.7]:5", "ok", "", false},
		{[]string{"192.0.2.0/24"}, "[2001:db8::1]:5", no, no, false},
	} {
		it := startTestInterpreter(t, func(o *Options) {
			o.Sandbox = &Sandbox{Read: []string{testLib(t)}, Net: c.net}
			o.Modules = []*Module{permissionsModule()}
		})
		before := connections.Load()
		want := func(s string) string { return strings.Replace(s, "%s", c.address, 1) }
		err := it.Exec(context.Background(), permissionsPrelude+fmt.Sprintf(`
address, want = %s, %s
got = str(result(perms.may_connect, address))
assert got == %s, f'may_connect: {got}'
if want:
    got = result(perms.dial, address)
    assert str(got) == want or want == 'refused' and got[:3] == ('PermissionError', 13, 'Permission denied by the sandbox'), f'dial: {got}'
if %s:
    host, _, port = address.rpartition(':')
    python = result(lambda: socket.create_connection((host, int(port))).close())
    assert (python == 'ok') == (got == 'ok') and python[:3] == got[:3], f'dial: {got}, Python: {python}'
`, pyStr(c.address), pyStr(want(c.dial)), pyStr(want(c.may)), map[bool]string{true: "True", false: "False"}[c.python]))
		if err != nil {
			t.Errorf("Net %q, %s: %v", c.net, c.address, err)
		}
		if n := connections.Load() - before; c.dial != "ok" && n != 0 {
			t.Errorf("Net %q, %s: %d connections", c.net, c.address, n)
		}
		err = it.Run(context.Background(), func(th *Thread) error {
			p := th.Permissions()
			if _, err := p.DialContext(context.Background(), "unix", "/x"); err == nil || !strings.Contains(err.Error(), "only tcp and udp") {
				t.Errorf("a Unix socket: %v", err)
			}
			if err := p.MayConnect("192.0.2.1"); err == nil || !strings.Contains(err.Error(), "missing port") {
				t.Errorf("no port: %v", err)
			}
			if c.dial == "" {
				return nil
			}
			client := &http.Client{Transport: &http.Transport{DialContext: p.DialContext, DisableKeepAlives: true}}
			res, err := client.Get("http://" + c.address)
			if c.dial != "ok" {
				if !errors.Is(err, PermissionError) {
					t.Errorf("Net %q, GET %s: %v", c.net, c.address, err)
				}
				return nil
			}
			if err != nil {
				return err
			}
			defer res.Body.Close()
			if data, err := io.ReadAll(res.Body); string(data) != "served" || err != nil {
				t.Errorf("GET: %q, %v", data, err)
			}
			return nil
		})
		if err != nil {
			t.Errorf("Net %q, %s: %v", c.net, c.address, err)
		}
		closeTestInterpreter(t, it)
	}
}

// TestPermissionsWithoutSandbox checks that everything is allowed without a sandbox,
// and that the errors of files are the exceptions that open raises.
func TestPermissionsWithoutSandbox(t *testing.T) {
	_, _, out := sandboxDirs(t)
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{permissionsModule()} })
	defer closeTestInterpreter(t, it)
	err := it.Exec(context.Background(), permissionsPrelude+fmt.Sprintf(`
out, server = %s, %s
for f in perms.may_read, perms.may_write:
    for path in out + '/secret', out + '/none/x', '/', '':
        assert result(f, path) == 'ok', (f, path)
for address in server, 'example.com:80', 'example.com':
    assert result(perms.may_connect, address) == 'ok'
perms.dial(server)
perms.open_create(out + '/new')
for path in out + '/secret', out + '/new', out + '/none', out + '/none/x', out + '/secret/x', out, '':
    for f, flags in (perms.open_read, os.O_RDONLY), (perms.open_append, os.O_WRONLY | os.O_APPEND):
        got, want = result(f, path), result(opens(flags), path)
        assert got == want, f'{f} {path}: {got}, want {want}'
`, pyStr(out), pyStr(server.Listener.Addr().String())))
	if err != nil {
		t.Fatal(err)
	}
}
