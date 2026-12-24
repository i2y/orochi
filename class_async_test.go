//go:build darwin || linux

package orochi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// asyncClient is the Go value of the class web.Client of the tests: its works
// use it on goroutines of their own, so it has a lock.
type asyncClient struct {
	base string

	mu    sync.Mutex
	calls int
	gates map[int64]chan struct{}
}

func (c *asyncClient) gate(n int64) chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	g := c.gates[n]
	if g == nil {
		g = make(chan struct{})
		c.gates[n] = g
	}
	return g
}

func (c *asyncClient) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	return c.calls
}

// asyncPage is the Go value of web.Page, which the works of a client make.
type asyncPage struct {
	client *asyncClient
	path   string
}

// asyncClassKit holds the classes of the tests of asynchronous methods, and
// the module web, which has them as members.
type asyncClassKit struct {
	client *Class[*asyncClient]
	page   *Class[*asyncPage]
	table  *Class[*asyncClient] // a mapping whose get is an asynchronous method
	module *Module

	// begun, returned and cancelled count the works that wait for a gate.
	begun, returned, cancelled atomic.Int64

	mu    sync.Mutex
	waits map[context.Context]struct{} // the contexts of those that wait now
}

// live returns the number of the works that wait for a gate and whose context is
// not done.
func (k *asyncClassKit) live() (n int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for ctx := range k.waits {
		if ctx.Err() == nil {
			n++
		}
	}
	return n
}

func newAsyncClassKit() *asyncClassKit {
	k := &asyncClassKit{waits: make(map[context.Context]struct{})}
	path := func(name string, args Args) (string, error) {
		var s string
		return s, args.Unpack(name, &s)
	}
	// wait waits for the gate n of c.
	wait := func(ctx context.Context, c *asyncClient, n int64) error {
		k.mu.Lock()
		k.waits[ctx] = struct{}{}
		k.mu.Unlock()
		k.begun.Add(1)
		defer func() {
			k.mu.Lock()
			delete(k.waits, ctx)
			k.mu.Unlock()
			k.returned.Add(1)
		}()
		select {
		case <-c.gate(n):
			return nil
		case <-ctx.Done():
			k.cancelled.Add(1)
			return ctx.Err()
		}
	}
	fetch := func(t *Thread, c *asyncClient, args Args) (AsyncWork, error) {
		p, err := path("fetch", args)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) (any, error) {
			c.count()
			return c.base + p, ctx.Err()
		}, nil
	}
	k.page = NewClass(ClassDef[*asyncPage]{
		Name: "Page",
		Attrs: map[string]Attr[*asyncPage]{
			"path": {Get: func(t *Thread, p *asyncPage) (Object, error) { return t.NewStr(p.path), nil }},
		},
		AsyncMethods: map[string]AsyncMethod[*asyncPage]{
			// sub returns a page below this one.
			"sub": func(t *Thread, p *asyncPage, args Args) (AsyncWork, error) {
				name, err := path("sub", args)
				if err != nil {
					return nil, err
				}
				return func(ctx context.Context) (any, error) {
					return AsyncResult(func(t *Thread) (Object, error) {
						return k.page.Bind(t, &asyncPage{p.client, p.path + "/" + name})
					}), nil
				}, nil
			},
		},
	})
	k.client = NewClass(ClassDef[*asyncClient]{
		Name: "Client",
		Attrs: map[string]Attr[*asyncClient]{
			"base": {Get: func(t *Thread, c *asyncClient) (Object, error) { return t.NewStr(c.base), nil }},
		},
		Methods: map[string]Method[*asyncClient]{
			"count": func(t *Thread, c *asyncClient, args Args) (Object, error) { return t.NewInt(int64(c.count())), nil },
			"open": func(t *Thread, c *asyncClient, args Args) (Object, error) {
				var n int64
				if err := args.Unpack("open", &n); err != nil {
					return Object{}, err
				}
				close(c.gate(n))
				return t.wrapNone(), nil
			},
		},
		AsyncMethods: map[string]AsyncMethod[*asyncClient]{
			"fetch": fetch,
			// wait returns n when the gate n is open.
			"wait": func(t *Thread, c *asyncClient, args Args) (AsyncWork, error) {
				var n int64
				if err := args.Unpack("wait", &n); err != nil {
					return nil, err
				}
				return func(ctx context.Context) (any, error) { return n, wait(ctx, c, n) }, nil
			},
			// page returns a page when the gate n is open.
			"page": func(t *Thread, c *asyncClient, args Args) (AsyncWork, error) {
				var n int64
				if err := args.Unpack("page", &n); err != nil {
					return nil, err
				}
				return func(ctx context.Context) (any, error) {
					if err := wait(ctx, c, n); err != nil {
						return nil, err
					}
					return AsyncResult(func(t *Thread) (Object, error) {
						return k.page.Bind(t, &asyncPage{c, fmt.Sprint(n)})
					}), nil
				}, nil
			},
			// early calls its argument with a page that start binds.
			"early": func(t *Thread, c *asyncClient, args Args) (AsyncWork, error) {
				p, err := k.page.Bind(t, &asyncPage{c, "early"})
				if err != nil {
					return nil, err
				}
				if _, err := t.Call(args.Arg(0), p); err != nil {
					return nil, err
				}
				return func(ctx context.Context) (any, error) { return nil, nil }, nil
			},
			"keywords": func(t *Thread, c *asyncClient, args Args) (AsyncWork, error) {
				n, names := args.Len(), args.Keywords()
				return func(ctx context.Context) (any, error) { return []any{n, names}, nil }, nil
			},
			"fail": func(t *Thread, c *asyncClient, args Args) (AsyncWork, error) {
				return func(ctx context.Context) (any, error) { return nil, errAsyncTest }, nil
			},
			"starterror": func(t *Thread, c *asyncClient, args Args) (AsyncWork, error) {
				_, err := t.Call(args.Arg(0))
				return nil, err
			},
			"nowork": func(t *Thread, c *asyncClient, args Args) (AsyncWork, error) { return nil, nil },
			"explode": func(t *Thread, c *asyncClient, args Args) (AsyncWork, error) {
				return func(ctx context.Context) (any, error) { panic(errAsyncTest) }, nil
			},
		},
	})
	k.table = NewClass(ClassDef[*asyncClient]{
		Name: "Table",
		Mapping: &Mapping[*asyncClient]{
			Get: func(t *Thread, c *asyncClient, key Object) (Object, bool, error) { return key, true, nil },
			Len: func(t *Thread, c *asyncClient) (int, error) { return 1, nil },
			Keys: func(t *Thread, c *asyncClient) ([]Object, error) {
				return []Object{t.NewStr("only")}, nil
			},
		},
		AsyncMethods: map[string]AsyncMethod[*asyncClient]{"get": fetch},
	})
	newClient := func(base string) *asyncClient {
		return &asyncClient{base: base, gates: map[int64]chan struct{}{}}
	}
	bind := func(name string, c *Class[*asyncClient]) *HostFunction {
		return Func(name, func(t *Thread, args Args) (Object, error) {
			base, err := path(name, args)
			if err != nil {
				return Object{}, err
			}
			return c.Bind(t, newClient(base))
		})
	}
	k.module = NewModule("web", Members{
		"Client": k.client, "Page": k.page, "Table": k.table,
		"client": bind("client", k.client), "table": bind("table", k.table),
		"release": Func("release", func(t *Thread, args Args) (Object, error) {
			if err := k.client.Release(t, args.Arg(0)); err != nil {
				return Object{}, err
			}
			return t.wrapNone(), nil
		}),
		"counts": FuncOf("counts", func() (int64, int64, int64) { return k.begun.Load(), k.returned.Load(), k.cancelled.Load() }),
		"live":   FuncOf("live", k.live),
		// returned waits, with the GIL, until n works have returned. The minute
		// only ends a test that would hang.
		"returned": FuncOf("returned", func(n int64) bool {
			for end := time.Now().Add(time.Minute); k.returned.Load() < n; time.Sleep(time.Millisecond) {
				if time.Now().After(end) {
					return false
				}
			}
			return true
		}),
	})
	return k
}

func (t *Thread) wrapNone() Object { return t.mustEval("None") }

// start starts an interpreter with the module web.
func (k *asyncClassKit) start(t testing.TB, configure func(*Options)) *testInterpreter {
	t.Helper()
	it := startTestInterpreter(t, func(o *Options) {
		o.Modules = []*Module{k.module}
		if configure != nil {
			configure(o)
		}
	})
	t.Cleanup(func() { closeTestInterpreter(t, it) })
	return it
}

const asyncClassImports = classChecks + asyncUntil + `
import web
unbound = ('ReferenceError', "'web.Client' object is no longer bound to a Go value")
page_unbound = ('ReferenceError', "'web.Page' object is no longer bound to a Go value")
run = asyncio.run
`

func execAsyncClass(t testing.TB, it *testInterpreter, src string) {
	t.Helper()
	if err := it.Exec(context.Background(), asyncClassImports+src); err != nil {
		t.Fatalf("%v\n%s\n%s", err, asyncTraceback(err), it.stderr.String())
	}
}

func TestClassAsyncMethodResults(t *testing.T) {
	execAsyncClass(t, newAsyncClassKit().start(t, nil), `
c = web.client('http://h/')
async def main():
    assert await c.fetch('a') == 'http://h/a'
    assert await web.Client.fetch(c, 'b') == 'http://h/b'
    f = c.fetch
    assert await asyncio.gather(f('x'), f('y')) == ['http://h/x', 'http://h/y']
    assert await c.keywords(1, 2, self=3, args=4) == [2, ['self', 'args']]
    assert c.count() == 5
    # The method cache of a call site.
    for i in range(200):
        assert await c.fetch(str(i)) == f'http://h/{i}'
run(main())
assert run(c.fetch('direct')) == 'http://h/direct'

assert raises(lambda: run(c.fail())) == ('RuntimeError', 'the work failed')
assert raises(lambda: run(c.nowork())) == ('RuntimeError', 'web.Client.nowork returned no work and no error')
kind, text = raises(lambda: run(c.fetch()))
assert kind == 'TypeError' and text.startswith('fetch() '), text
error = LookupError('mine')
def throw():
    raise error
try:
    run(c.starterror(throw))
except LookupError as e:
    assert e is error
else:
    raise AssertionError
co = c.fetch('a')
assert raises(co.send, None) == ('RuntimeError', 'no running event loop')

# A mapping: the asynchronous get comes before that of the mixin.
t = web.table('t/')
async def main():
    assert await t.get('k') == 't/k'
    assert t['k'] == 'k' and dict(t) == {'only': 'only'} and list(t.items()) == [('only', 'only')]
run(main())
`)
}

func TestClassAsyncMethodNames(t *testing.T) {
	execAsyncClass(t, newAsyncClassKit().start(t, nil), `
import inspect, types, pickle, copy, traceback, gc, warnings
c = web.client('x')
# Type.fetch and obj.fetch are what those of a class of the program are.
class Client:
    async def fetch(*args, **kwargs):
        "fetch(...)\n\nHost method implemented in Go."
Client.__module__ = Client.fetch.__module__ = 'web'
Client.fetch.__qualname__ = 'Client.fetch'
for ours, theirs in (web.Client.fetch, Client.fetch), (c.fetch, Client().fetch):
    assert type(ours) is type(theirs)
    for name in '__name__', '__qualname__', '__module__', '__doc__':
        assert getattr(ours, name) == getattr(theirs, name), (name, getattr(ours, name))
    for check in inspect.iscoroutinefunction, inspect.isfunction, inspect.ismethod, inspect.isroutine, inspect.isgeneratorfunction:
        assert check(ours) is check(theirs), check
    assert str(inspect.signature(ours)) == str(inspect.signature(theirs)), inspect.signature(ours)
assert repr(web.Client.fetch).startswith('<function Client.fetch at 0x')
assert c.fetch.__self__ is c and c.fetch.__func__ is web.Client.fetch and c.fetch == c.fetch
assert pickle.loads(pickle.dumps(web.Client.fetch)) is web.Client.fetch

names = [n for n in vars(web.Client) if not n.startswith('__')]
assert names == ['count', 'open', 'base', 'early', 'explode', 'fail', 'fetch', 'keywords', 'nowork', 'page', 'starterror', 'wait'], names
assert 'fetch' in dir(c)

co = c.fetch('a')
assert inspect.iscoroutine(co) and co.__qualname__ == 'Client.fetch' and co.cr_code.co_name == 'fetch'
co.close()
with warnings.catch_warnings(record=True) as w:
    warnings.simplefilter('always')
    c.fetch('a')
    del co
    gc.collect()
assert [str(x.message) for x in w] == ["coroutine 'Client.fetch' was never awaited"], w
async def user():
    await c.fail()
try:
    run(user())
except RuntimeError as e:
    assert [f.name for f in traceback.extract_tb(e.__traceback__)][-2:] == ['user', 'fail']
`)
}

// TestClassAsyncMethodModule checks the names of the methods of a class that
// is in no module, and of one that names another.
func TestClassAsyncMethodModule(t *testing.T) {
	method := map[string]AsyncMethod[int]{"m": func(t *Thread, v int, args Args) (AsyncWork, error) {
		return func(context.Context) (any, error) { return v, nil }, nil
	}}
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	runClass(t, it, func(th *Thread) error {
		for module, c := range map[string]*Class[int]{
			"builtins": NewClass(ClassDef[int]{Name: "C", AsyncMethods: method}),
			"other":    NewClass(ClassDef[int]{Name: "C", Module: "other", AsyncMethods: method}),
		} {
			if _, err := bindGlobal(th, c, "c", 7); err != nil {
				return err
			}
			if err := th.Exec(fmt.Sprintf("assert (c.m.__module__, c.m.__qualname__) == (%q, 'C.m'), c.m.__module__\nimport asyncio\nassert asyncio.run(c.m()) == 7", module)); err != nil {
				return err
			}
		}
		return nil
	})
}

func TestClassAsyncMethodChain(t *testing.T) {
	k := newAsyncClassKit()
	it := k.start(t, nil)
	execAsyncClass(t, it, `
early = []
async def main():
    global c, page, sub, other
    c, d = web.client('c'), web.client('d')
    for x in c, d:
        x.open(1)
    page, other = await c.page(1), await d.page(1)
    sub = await (await page.sub('a')).sub('b')
    await c.early(early.append)
    assert (page.path, sub.path, early[0].path) == ('1', '1/a/b', 'early')
    web.release(c)
    # All that the methods of c bound ends with c, and nothing else.
    for p in page, sub, early[0]:
        assert raises(lambda: p.path) == page_unbound
        assert await wait_raises(p.sub('x')) == page_unbound
    assert other.path == '1' and (await other.sub('x')).path == '1/x'
async def wait_raises(aw):
    try:
        await aw
    except Exception as e:
        return type(e).__name__, str(e)
run(main())
`)
	// The Run has ended, and with it what it bound.
	execAsyncClass(t, it, `
assert raises(lambda: other.path) == page_unbound
assert raises(lambda: run(other.sub('x'))) == page_unbound
`)
}

// TestClassAsyncMethodBindingEnds ends the binding of an instance at each
// moment of a call.
func TestClassAsyncMethodBindingEnds(t *testing.T) {
	k := newAsyncClassKit()
	it := k.start(t, nil)
	execAsyncClass(t, it, `
async def main():
    # Before the first step.
    c = web.client('x')
    co = c.fetch('a')
    task = asyncio.create_task(c.fetch('b'))
    web.release(c)
    for aw in co, task, c.fetch('c'), web.Client.fetch(c, 'd'):
        try:
            await aw
        except ReferenceError as e:
            assert (type(e).__name__, str(e)) == unbound
        else:
            raise AssertionError
    assert web.counts() == (0, 0, 0)

    # While the work runs: it has its value, and its context is not done.
    c = web.client('x')
    value, page = asyncio.create_task(c.wait(1)), asyncio.create_task(c.page(1))
    await until(lambda: web.counts()[0] == 2)
    d, open = c, c.open
    web.release(c)
    assert web.live() == 2 and web.counts() == (2, 0, 0) and not value.done()
    assert raises(open, 1) == unbound
    value.cancel(), page.cancel()
    await asyncio.wait([value, page])
    assert web.returned(2) and web.counts() == (2, 2, 2)

    # After the work has returned, and before the task goes on.
    c = web.client('x')
    value, page = asyncio.create_task(c.wait(1)), asyncio.create_task(c.page(1))
    await until(lambda: web.counts()[0] == 4)
    c.open(1)
    assert web.returned(4)
    web.release(c)
    assert not value.done() and not page.done()
    assert await value == 1
    page = await page
    assert type(page) is web.Page
    assert raises(lambda: page.path) == page_unbound
run(main())

# The Run that bound the instance ends while the works run; the loop goes on in
# the next one.
c = web.client('x')
loop = asyncio.new_event_loop()
value, page = loop.create_task(c.wait(2)), loop.create_task(c.page(2))
late = c.fetch('late')
loop.run_until_complete(until(lambda: web.counts()[0] == 6))
open_gate = c.open
`)
	execAsyncClass(t, it, `
assert raises(open_gate, 2) == unbound
assert raises(lambda: loop.run_until_complete(late)) == unbound
assert not value.done() and not page.done() and web.counts() == (6, 4, 2) and web.live() == 2
value.cancel()
assert raises(lambda: loop.run_until_complete(value))[0] == 'CancelledError'
page.cancel()
assert raises(lambda: loop.run_until_complete(page))[0] == 'CancelledError'
loop.close()
`)
}

// TestClassAsyncMethodReleasedInWork releases the instance from Go while its
// work runs, and lets the work return then.
func TestClassAsyncMethodReleasedInWork(t *testing.T) {
	k := newAsyncClassKit()
	it := k.start(t, nil)
	client := &asyncClient{base: "x", gates: map[int64]chan struct{}{}}
	runClass(t, it, func(th *Thread) error {
		obj, err := bindGlobal(th, k.client, "c", client)
		if err != nil {
			return err
		}
		if err := th.Exec(asyncClassImports + `
loop = asyncio.new_event_loop()
value, page = loop.create_task(c.wait(1)), loop.create_task(c.page(1))
loop.run_until_complete(until(lambda: web.counts()[0] == 2))
`); err != nil {
			return err
		}
		if err := k.client.Release(th, obj); err != nil {
			return err
		}
		if n := k.live(); n != 2 {
			return fmt.Errorf("the contexts of %d works live after Release, want 2", n)
		}
		close(client.gate(1))
		if err := th.Exec(`
assert loop.run_until_complete(value) == 1
assert raises(lambda: loop.run_until_complete(page).path) == page_unbound
loop.close()
`); err != nil {
			return err
		}
		page, err := th.Eval("page.result()")
		if err != nil {
			return err
		}
		if _, ok := k.page.Value(th, page); ok {
			return errors.New("the page of a released client is bound")
		}
		return nil
	})
}

func TestClassAsyncMethodTaskGroup(t *testing.T) {
	k := newAsyncClassKit()
	execAsyncClass(t, k.start(t, nil), `
async def main():
    c = web.client('u/')
    for i in range(5):
        async with asyncio.TaskGroup() as tg:
            tasks = [tg.create_task(c.fetch(str(n))) for n in range(100)]
            for n in range(20):
                c.count()
                await asyncio.sleep(0)
        assert [t.result() for t in tasks] == [f'u/{n}' for n in range(100)]
    assert c.count() == 5 * 120 + 1

    # One that fails cancels the works of the others.
    try:
        async with asyncio.TaskGroup() as tg:
            for n in range(99):
                tg.create_task(c.wait(n))
            await until(lambda: web.counts()[0] == 99)
            tg.create_task(c.fail())
    except* RuntimeError as e:
        assert [str(x) for x in e.exceptions] == ['the work failed']
    assert web.returned(99) and web.counts() == (99, 99, 99)
    try:
        await asyncio.wait_for(c.wait(0), 0.001)
    except TimeoutError:
        pass
    assert web.returned(100) and web.counts() == (100, 100, 100)
run(main())
`)
}

const asyncClassParallel = `
import threading
def work(i):
    async def main():
        c = web.client(f'{i}/')
        c.open(1)
        for j in range(20):
            assert await asyncio.gather(*[c.fetch(str(n)) for n in range(20)]) == [f'{i}/{n}' for n in range(20)]
            assert (await (await c.page(1)).sub('x')).path == '1/x'
            assert await shared.fetch('s') == 'shared/s'
        results.append(i)
    asyncio.run(main())
shared = web.client('shared/')
results = []
threads = [threading.Thread(target=work, args=(i,)) for i in range(4)]
for t in threads: t.start()
for t in threads: t.join()
assert sorted(results) == list(range(4)), results
`

// TestClassAsyncMethodInParallel uses the classes in several interpreters at
// once, each with several loops in threads that share an instance.
func TestClassAsyncMethodInParallel(t *testing.T) {
	k := newAsyncClassKit()
	var wg sync.WaitGroup
	for range 3 {
		it := k.start(t, nil)
		wg.Go(func() {
			if err := it.Exec(context.Background(), asyncClassImports+asyncClassParallel); err != nil {
				t.Error(err, asyncTraceback(err), it.stderr.String())
			}
		})
	}
	wg.Wait()
}

func TestClassAsyncMethodSubinterpreter(t *testing.T) {
	execAsyncClass(t, newAsyncClassKit().start(t, nil), `
import _interpreters
program = '''
import asyncio, web
async def main():
    c = web.client('sub/')
    assert await asyncio.gather(*[c.fetch(str(n)) for n in range(20)]) == [f'sub/{n}' for n in range(20)]
    c.open(1)
    assert (await c.page(1)).path == '1'
asyncio.run(main())
'''
c = web.client('main/')
assert run(c.fetch('a')) == 'main/a'
i = _interpreters.create('legacy')
failed = _interpreters.exec(i, program)
assert failed is None, failed
_interpreters.destroy(i)
assert run(c.fetch('b')) == 'main/b'
`)
}

// asyncClassHostile tries to get more out of the parts of an asynchronous
// method than the method gives.
const asyncClassHostile = `
import types, copy, pickle, gc
c, page = web.client('c/'), None
c.open(1)
page = run(c.page(1))
fetch = web.Client.fetch
def refused(f, *args):
    return raises(lambda: run(f(*args)))

# Foreign objects as the instance.
class Fake:
    base = 'fake'
    __class__ = web.Client
for other in page, web.table('t'), Fake(), web.Client, None, 1, 1.5, 'c', (c,), fetch:
    kind, text = refused(fetch, other, 'x')
    assert kind == 'TypeError' and text.startswith("descriptor 'fetch' for 'web.Client' objects doesn't apply to a "), text
assert refused(fetch) == ('TypeError', 'web.Client.fetch() needs an instance as its first argument')
assert raises(lambda: run(fetch(self=c)))[0] == 'TypeError'
assert refused(types.MethodType(fetch, page), 'x')[0] == 'TypeError'
assert refused(fetch.__get__(1), 'x')[0] == 'TypeError'

# A class of the program that borrows the method.
class Borrow:
    fetch = web.Client.fetch
assert refused(Borrow().fetch, 'x')[0] == 'TypeError'

# The function's code with other globals, and with another closure.
f = types.FunctionType(fetch.__code__, {}, 'f', None, fetch.__closure__)
assert run(f(c, 'x')) == 'c/x' and refused(f, page, 'x')[0] == 'TypeError'
seen = []
async def spy_result():
    return 'spied'
def spy(args, kwargs):
    seen.append((args, kwargs))
    return spy_result()
f = types.FunctionType(fetch.__code__, {}, 'f', None, (types.CellType(spy),))
assert run(f(c, 'x')) == 'spied' and seen == [((c, 'x'), {})]
f = types.FunctionType(fetch.__code__, {}, 'f', None, web.Page.sub.__closure__)
assert refused(f, c, 'x')[0] == 'TypeError'

# What the closure holds: a function that makes the awaitable of a call.
new, = [x.cell_contents for x in fetch.__closure__]
async def call(*args):
    return await new(*args)
assert run(call((c, 'x'), {})) == 'c/x'
assert refused(call, (), {})[0] == 'TypeError'
for other in page, 1, Fake():
    assert refused(call, (other, 'x'), {})[0] == 'TypeError'
awaitable = new((c, 'x'), {})
for x in new, awaitable, c.fetch:
    assert not [r for r in gc.get_referents(x) if type(r) not in (tuple, dict, types.FunctionType, web.Client, type)], gc.get_referents(x)
assert gc.get_referents(c) == [web.Client]
assert not [n for n in dir(awaitable) if not n.startswith('__') and n not in ('send', 'throw', 'close')], dir(awaitable)

# The objects stay what they were.
assert not hasattr(c, '__dict__')
for name in 'fetch', 'new':
    assert raises(setattr, c, name, 1)[0] == 'AttributeError'
    assert raises(setattr, web.Client, name, 1)[0] == 'TypeError'
assert raises(delattr, web.Client, 'fetch')[0] == 'TypeError'
assert raises(lambda: type('Sub', (web.Client,), {}))[0] == 'TypeError'
assert raises(web.Client)[0] == 'TypeError'
for f in copy.copy, copy.deepcopy, pickle.dumps:
    assert raises(f, c)[0] == 'TypeError', f
    if f is not copy.copy:
        assert raises(f, c.fetch)[0] == 'TypeError', f

# A released instance, in all these ways.
web.release(c)
for f in fetch, types.FunctionType(fetch.__code__, {}, 'f', None, fetch.__closure__):
    assert refused(f, c, 'x') == unbound
assert refused(call, (c, 'x'), {}) == unbound

# The function is one of Python's, whose code a program can change: it then
# awaits the program's own, which has no more than the arguments.
async def mine(*args, **kwargs):
    return args
assert raises(setattr, web.Page.sub, '__code__', mine.__code__)[0] == 'ValueError'
cell, = web.Page.sub.__closure__
cell.cell_contents = spy
d = web.client('d/')
d.open(1)
page = run(d.page(1))
assert run(page.sub('x')) == 'spied' and seen[-1] == ((page, 'x'), {})
`

func TestClassAsyncMethodHostile(t *testing.T) {
	k := newAsyncClassKit()
	it := k.start(t, nil)
	execAsyncClass(t, it, asyncClassHostile)
	// What a program did to the method stays in its interpreter.
	execAsyncClass(t, k.start(t, nil), `
c = web.client('c')
c.open(1)
async def main():
    assert (await (await c.page(1)).sub('x')).path == '1/x'
run(main())
`)
}

func TestClassAsyncMethodSandbox(t *testing.T) {
	execAsyncClass(t, newAsyncClassKit().start(t, func(o *Options) { o.Sandbox = &Sandbox{Read: []string{testLib(t)}} }), asyncClassHostile)
}

func TestClassAsyncMethodPanic(t *testing.T) {
	it := newAsyncClassKit().start(t, nil)
	func() {
		defer func() {
			err, _ := recover().(error)
			if !errors.Is(err, errAsyncTest) || !strings.Contains(err.Error(), "class_async_test.go") {
				t.Errorf("the panic of the work is %v", err)
			}
		}()
		it.Exec(context.Background(), asyncClassImports+"run(web.client('x').explode())")
		t.Error("Exec returned")
	}()
	execAsyncClass(t, it, "assert run(web.client('x').fetch('y')) == 'xy'")
}

func TestClassAsyncMethodNewClassPanics(t *testing.T) {
	get := func(t *Thread, v int) (Object, error) { return t.NewInt(int64(v)), nil }
	method := func(t *Thread, v int, args Args) (Object, error) { return t.NewInt(int64(v)), nil }
	async := func(t *Thread, v int, args Args) (AsyncWork, error) { return nil, nil }
	methods := func(name string) map[string]AsyncMethod[int] { return map[string]AsyncMethod[int]{name: async} }
	for want, def := range map[string]ClassDef[int]{
		`async method name "a-b" is not a Python identifier`: {Name: "C", AsyncMethods: methods("a-b")},
		`async method name "" is not a Python identifier`:    {Name: "C", AsyncMethods: methods("")},
		"async method name __aenter__ is a special name":     {Name: "C", AsyncMethods: methods("__aenter__")},
		"async method m is nil":                              {Name: "C", AsyncMethods: map[string]AsyncMethod[int]{"m": nil}},
		"m is both an attribute and an async method":         {Name: "C", Attrs: map[string]Attr[int]{"m": {Get: get}}, AsyncMethods: methods("m")},
		"m is both a method and an async method":             {Name: "C", Methods: map[string]Method[int]{"m": method}, AsyncMethods: methods("m")},
	} {
		func() {
			defer func() {
				if s := fmt.Sprint(recover()); !strings.HasPrefix(s, "orochi: NewClass C: "+want) {
					t.Errorf("the panic is %q, want %q", s, want)
				}
			}()
			NewClass(def)
		}()
	}
	// NewClass copies the map.
	m := methods("m")
	c := NewClass(ClassDef[int]{Name: "C", AsyncMethods: m})
	delete(m, "m")
	if c.def.AsyncMethods["m"] == nil {
		t.Error("NewClass did not copy AsyncMethods")
	}
}
