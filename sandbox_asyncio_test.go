//go:build darwin || linux

package orochi

import "testing"

// TestSandboxAsyncio checks that the tasks and callbacks of an event loop run
// in a sandbox that allows nothing, with a call_soon of asyncio's own and with
// one of the program, and that a callback is refused what the sandbox refuses.
func TestSandboxAsyncio(t *testing.T) {
	got := runSandboxed(t, Sandbox{}, nil, nil, `
import asyncio
from asyncio import base_events
log = []
def reads(f): log.append('called'); open('/etc/hosts').close()
async def work(n):
    for i in range(n): await asyncio.sleep(0)
    return n
async def main():
    loop = asyncio.get_running_loop()
    loop.set_exception_handler(lambda loop, context: log.append(type(context['exception']).__name__))
    f = loop.create_future(); f.add_done_callback(reads); f.set_result(1)
    return sum(await asyncio.gather(*[work(i) for i in range(5)]))
t('own', lambda: (asyncio.run(main()), log))
log = []
orig = base_events.BaseEventLoop.call_soon
def call_soon(self, callback, *args, context=None):
    calls.append(1)
    return orig(self, callback, *args, context=context)
calls = []
base_events.BaseEventLoop.call_soon = call_soon
t('replaced', lambda: (asyncio.run(main()), log, len(calls) > 20))
`)
	checkLines(t, got, `
		own: ok (10, ['called', 'PermissionError'])
		replaced: ok (10, ['called', 'PermissionError'], True)
	`)
}
