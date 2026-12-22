package vm

import "testing"

// TestFutureReportRunsCode checks a collection that copies the exception of a
// future whose __dict__ has keys with an __eq__ of their own, which sets and
// retrieves exceptions and collects.
func TestFutureReportRunsCode(t *testing.T) {
	stdout, stderr, status := runOrochi(`
import asyncio, gc

class K(str):
    def __hash__(self): return 1
    def __eq__(self, other):
        hook()
        return str.__eq__(self, other)

def exception(arg):
    e = KeyError(arg)
    for k in 'abcdefgh': e.__dict__[K(k)] = k
    del e.__dict__[K('a')]
    return e

def futures(*exceptions):
    r = []
    for e in exceptions:
        f = loop.create_future()
        f.set_exception(e)
        r.append(f)
    return r

def nothing(): pass
def retrieve_last(): b.exception()
def retrieve_copied(): a.exception()
def set_more():
    if len(more) < 3: more.extend(futures(TypeError(len(more))))
def collect():
    global hook
    hook = nothing
    gc.collect()

seen = []
more = []
loop = asyncio.new_event_loop()
loop.set_exception_handler(lambda loop, context: seen.append(repr(context['exception'])))
for f in nothing, retrieve_last, retrieve_copied, set_more, collect:
    hook = nothing
    a, b = futures(exception(1), ValueError(2))
    hook = f
    gc.collect()
    hook = nothing
    del a, b
    more.clear()
    gc.collect()
    gc.collect()
    print(f.__name__, sorted(seen))
    seen.clear()
loop.close()
`)
	const want = `nothing ['KeyError(1)', 'ValueError(2)']
retrieve_last ['KeyError(1)']
retrieve_copied ['ValueError(2)']
set_more ['KeyError(1)', 'TypeError(0)', 'TypeError(1)', 'TypeError(2)', 'ValueError(2)']
collect ['KeyError(1)', 'ValueError(2)']
`
	if status != 0 || stderr != "" || stdout != want {
		t.Errorf("exit status %d, stderr:\n%sstdout differs:\n%s", status, stderr, lineDiff(stdout, want))
	}
}
