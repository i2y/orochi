package asyncpg_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i2y/orochi"
	_ "github.com/i2y/orochi/asyncpg"
	"github.com/i2y/orochi/stdlib"
)

// cacheDir keeps the compiled standard library for the interpreters of the
// tests.
var cacheDir string

func TestMain(m *testing.M) {
	cacheDir, _ = os.MkdirTemp("", "orochi-asyncpg-")
	status := m.Run()
	os.RemoveAll(cacheDir)
	os.Exit(status)
}

// open returns an interpreter that finds the programs of the tests of
// internal/asyncpg, and what it writes.
func open(t testing.TB, sandbox *orochi.Sandbox) (*orochi.Interpreter, *bytes.Buffer) {
	t.Helper()
	return openEnv(t, sandbox, nil)
}

// openEnv is open with an environment, unless env is nil.
func openEnv(t testing.TB, sandbox *orochi.Sandbox, env []string) (*orochi.Interpreter, *bytes.Buffer) {
	t.Helper()
	dir, err := filepath.Abs("../internal/asyncpg/testdata")
	if err != nil {
		t.Fatal(err)
	}
	if sandbox != nil {
		sandbox.Read = append(sandbox.Read, dir)
	}
	var out bytes.Buffer
	it, err := orochi.New(orochi.Options{Path: []string{dir}, Stdlib: stdlib.FS, StdlibCacheDir: cacheDir, Args: []string{"test"}, Stdout: &out, Stderr: &out, Sandbox: sandbox, Env: env})
	if err != nil {
		t.Fatal(err)
	}
	return it, &out
}

func exec(t testing.TB, it *orochi.Interpreter, out *bytes.Buffer, src string) {
	t.Helper()
	if err := it.Exec(context.Background(), src); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

const prelude = `
import asyncio, struct
import asyncpg
from wire import *

def el(b): return struct.pack('!i', len(b)) + b
def i4(*n): return struct.pack('!%di' % len(n), *n)

async def decode(oid, *values, types=()):
    link = Link()
    link.connect()
    link.p.get_settings().register_data_types([*types, *CATALOG])
    state = await link.prepare([], [('a', oid)])
    return await link.decode(state, *[[v] for v in values])
`

// TestInterpreters runs interpreters at the same time.
func TestInterpreters(t *testing.T) {
	var wg sync.WaitGroup
	for n := range 6 {
		wg.Go(func() {
			it, out := open(t, nil)
			defer it.Close()
			for range 3 {
				exec(t, it, out, prelude+fmt.Sprintf(`
for _ in range(20):
    rows = asyncio.run(decode(1007, *[i4(1, 0, 23, 2, 1) + el(i4(%d)) + i4(-1)] * 50))
    assert rows == [([%d, None],)] * 50, rows
`, n, n))
			}
		})
	}
	wg.Wait()
}

// TestSandbox: with its default settings asyncpg reaches the server that the
// host allows and no other. The files that it looks for by itself in the home
// directory count as not there; one that the program names is refused.
func TestSandbox(t *testing.T) {
	home := t.TempDir()
	folder := filepath.Join(home, ".postgresql")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"postgresql.crt", "postgresql.key", "root.crt", "root.crl"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("no certificate"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	server, out := open(t, nil)
	defer server.Close()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	done := make(chan error, 1)
	ctx, stop := context.WithCancel(context.Background())
	go func() {
		defer w.Close()
		done <- server.Exec(ctx, prelude+fmt.Sprintf(`
import os
from server import Server
async def main():
    async with Server() as s:
        os.write(%d, b'%%d\n' %% s.port)
        await asyncio.sleep(600)
asyncio.run(main())
`, w.Fd()))
	}()
	defer func() { stop(); <-done }()
	port, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		t.Fatalf("no server: %v\n%s", err, out)
	}
	port = strings.TrimSpace(port)

	for name, env := range map[string][]string{"files": {"HOME=" + home}, "empty": {"HOME=" + t.TempDir()}, "no home": {}} {
		t.Run(name, func(t *testing.T) {
			it, out := openEnv(t, &orochi.Sandbox{Net: []string{"127.0.0.1:" + port}}, env)
			defer it.Close()
			exec(t, it, out, prelude+fmt.Sprintf(`
port, folder = %s, %q
assert asyncio.run(decode(23, i4(7))) == [(7,)]

async def ask(**kw):
    con = await asyncpg.connect(**dict(host='127.0.0.1', port=port, user='me', database='db', timeout=30) | kw)
    try:
        return await con.fetchval('echo int4 -> a:int4', 5)
    finally:
        await con.close()

def fails(kind, **kw):
    try:
        asyncio.run(ask(**kw))
    except kind as e:
        return str(e)
    raise AssertionError(kw)

assert asyncio.run(ask()) == 5
assert asyncio.run(ask(dsn='postgresql://me@/db?sslmode=allow')) == 5
# The text names what was refused: the address, and not a file.
for kw, name in (dict(port=1), "('127.0.0.1', 1)"), (dict(host='/tmp', port=1), '/tmp/.s.PGSQL.1'):
    text = fails(PermissionError, **kw)
    assert 'by the sandbox' in text and name in text, text
for option in 'sslcert', 'sslrootcert', 'sslcrl':
    mode = 'prefer' if option == 'sslcert' else 'require'
    text = fails(PermissionError, dsn=f'postgresql://me@/db?sslmode={mode}&{option}={folder}/postgresql.crt')
    assert 'by the sandbox' in text and '127.0.0.1' not in text, text
# Without the authority's certificate there is no server that can be trusted.
fails(asyncpg.ClientConfigurationError, dsn='postgresql://me@/db?sslmode=verify-full')

# A home directory that cannot be found, neither by HOME nor by the user's entry.
import pathlib
def home():
    raise RuntimeError('Could not determine home directory.')
pathlib.Path.home = home
assert asyncio.run(ask()) == 5
`, port, folder))
		})
	}

	// Without a sandbox such a file is read, as ever.
	it, out := openEnv(t, nil, []string{"HOME=" + home})
	defer it.Close()
	exec(t, it, out, prelude+fmt.Sprintf(`
import ssl
try:
    asyncio.run(asyncpg.connect(host='127.0.0.1', port=%s, user='me', database='db', timeout=30))
except ssl.SSLError:
    pass
else:
    raise AssertionError('the certificate was not read')
`, port))
}

// TestBrokenAnswers feeds the protocol with answers that are broken at random.
// It must not panic, whatever they are.
func TestBrokenAnswers(t *testing.T) {
	n := 1500
	if os.Getenv("OROCHI_LONG") != "" {
		n = 200000
	}
	for k := range 4 {
		t.Run(fmt.Sprint(k), func(t *testing.T) {
			t.Parallel()
			it, out := open(t, nil)
			exec(t, it, out, fmt.Sprintf(`
import runpy, sys
sys.argv = ['fuzz.py', %q, %q, 'wild', 'quiet']
runpy.run_module('fuzz', run_name='__main__')
`, fmt.Sprint(k*n), fmt.Sprint(n)))
			it.Close() // writes what is buffered
			if got := out.String(); got != "done\n" {
				t.Errorf("%q", got)
			}
		})
	}
}

// TestDeepValues: a value nests as deep as its bytes allow.
func TestDeepValues(t *testing.T) {
	it, out := open(t, nil)
	defer it.Close()
	exec(t, it, out, prelude+`
def nested(n):
    data = b'x'
    for k in range(n):
        data = i4(1, 25 if k == 0 else 2249) + el(data)
    return data

v = asyncio.run(decode(2249, nested(50)))[0][0]
for _ in range(50):
    v = v[0]
assert v == 'x'
try:
    asyncio.run(decode(2249, nested(100_000)))
    raise AssertionError
except RecursionError:
    pass
`)
}

// TestCountsOfTheServer: a count in a message makes no room before the items
// are there.
func TestCountsOfTheServer(t *testing.T) {
	it, out := open(t, nil)
	defer it.Close()
	exec(t, it, out, prelude+"asyncio.run(decode(23, i4(1)))")
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	exec(t, it, out, prelude+`
most = 2**31 - 1
for oid, data in ((1007, i4(1, 0, 23, most, 1)), (1007, i4(6, 0, 23) + i4(1000, 1) * 6), (1009, i4(1, 0, 25, most, 1, 0)), (4451, i4(most)), (2249, i4(most)), (602, b'\0' + i4(most)), (604, i4(most)), (2970, i4(most) + bytes(16)), (1560, i4(most) + b'x'),
                  (3802, b'\1'), (1700, struct.pack('!hhHHh', -1, 32767, 0, 65535, 1)), (20005, b'[1:2000000000]={a}'), (1114, b''), (20006, i4(most))):
    for _ in range(100):
        try:
            asyncio.run(decode(oid, data, types=[typ(20001, 'strange', b'b'), typ(20005, '_strange', b'b', elemtype=20001, elemtype_name='strange'), typ(20006, 'h', b'b')]))
        except (asyncpg.InternalClientError, AssertionError, ValueError, asyncpg.ProtocolError, IndexError):
            pass
`)
	runtime.ReadMemStats(&after)
	n := (after.TotalAlloc - before.TotalAlloc) >> 20
	t.Logf("%d MB", n)
	if n > 600 {
		t.Errorf("%d MB allocated", n)
	}
}

// TestMemoryLimit: what the server sends and what the program encodes ends in
// MemoryError at the limit.
func TestMemoryLimit(t *testing.T) {
	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	goLimit := debug.SetMemoryLimit(-1)
	prev := orochi.SetMemoryLimit(300<<20 + int64(before.Sys-before.HeapIdle))
	defer func() {
		orochi.SetMemoryLimit(prev)
		debug.SetMemoryLimit(goLimit)
	}()
	it, out := open(t, nil)
	defer it.Close()
	exec(t, it, out, prelude+`
part = b'x' * (8 << 20)

async def long_message():
    link = Link()
    link.connect()
    state = await link.prepare([], [('a', 25)])
    task = asyncio.ensure_future(link.p.bind_execute(state, (), '', 0, False, None))
    await turn()
    link.p.data_received(BOUND + b'D' + i4(2**31 - 1))
    for _ in range(255):
        link.p.data_received(bytes(bytearray(part)))

async def long_argument():
    link = Link()
    link.connect()
    state = await link.prepare([1009], [])
    await link.p.bind_execute(state, ([part.decode()] * 100,), '', 0, False, None)

for f in long_message, long_argument:
    try:
        asyncio.run(f())
        raise AssertionError(f)
    except MemoryError:
        pass
    except asyncpg.DataError as e:
        assert isinstance(e.__cause__, MemoryError), e.__cause__
assert asyncio.run(decode(23, i4(7))) == [(7,)]
`)
}

// TestStop: long work ends when the context of the run is done.
func TestStop(t *testing.T) {
	it, out := open(t, nil)
	defer it.Close()
	exec(t, it, out, prelude+`
n = 1_000_000
array = i4(1, 0, 23, n, 1) + el(i4(7)) * n
text = b'{' + b'abc,' * n + b'x}'
types = [typ(20001, 'strange', b'b'), typ(20002, '_strange', b'b', elemtype=20001, elemtype_name='strange')]
ints = [5] * n

async def encode(oid, v):
    link = Link()
    link.connect()
    link.p.get_settings().register_data_types(CATALOG)
    state = await link.prepare([oid], [])
    await link.p.bind_execute(state, (v,), '', 0, False, None)

async def rows():
    link = Link()
    link.connect()
    state = await link.prepare([], [('a', 23)])
    task = asyncio.ensure_future(link.p.bind_execute(state, (), '', 0, False, None))
    await turn()
    link.p.data_received(BOUND + data_row(i4(5)) * n)

async def many():
    link = Link()
    link.connect()
    state = await link.prepare([], [])
    await link.p.bind_execute_many(state, (() for _ in iter(int, 1)), '', None, False)
`)
	for _, src := range []string{
		"while True: asyncio.run(decode(1007, array))", "while True: asyncio.run(decode(20002, text, types=types))", "while True: asyncio.run(encode(1007, ints))",
		"while True: asyncio.run(rows())", "asyncio.run(many())",
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		start := time.Now()
		err := it.Exec(ctx, src)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: %v", src, err)
		}
		if took := time.Since(start); took > 3*time.Second && !raceEnabled {
			t.Errorf("%s took %v", src, took)
		}
	}
	if strings.Contains(out.String(), "panic") {
		t.Error(out)
	}
}

// TestInterpretersFreed: nothing of an interpreter stays when it is closed.
func TestInterpretersFreed(t *testing.T) {
	heap := func() int {
		for range 3 {
			runtime.GC()
		}
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int(m.HeapAlloc >> 10)
	}
	run := func(n int) {
		for range n {
			it, out := open(t, nil)
			exec(t, it, out, prelude+"asyncio.run(decode(23, i4(1)))")
			if err := it.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
	run(3)
	before := heap()
	run(10)
	if after := heap(); after > before+2000 {
		t.Errorf("the heap grew from %d to %d KiB in 10 interpreters", before, after)
	}
}

// TestShortMessage: a message that ends before what it must have closes the
// connection, as the bytes of such a server mean nothing.
func TestShortMessage(t *testing.T) {
	it, out := open(t, nil)
	defer it.Close()
	exec(t, it, out, prelude+`
from server import Server

async def main():
    async with Server() as server:
        con = await asyncpg.connect(host='127.0.0.1', port=server.port, user='me', database='db', timeout=30)
        asyncio.get_running_loop().set_exception_handler(lambda loop, context: None)
        try:
            await con.execute('short', timeout=30)
        except asyncpg.ConnectionDoesNotExistError as e:
            assert type(e.__cause__).__name__ == 'BufferError', repr(e.__cause__)
        else:
            raise AssertionError('no error')
        assert con.is_closed()
asyncio.run(main())
`)
}
