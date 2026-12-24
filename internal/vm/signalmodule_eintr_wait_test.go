//go:build darwin || linux

package vm

import (
	"fmt"
	"os"
	"testing"
	"time"
)

func init() {
	signalChildModes["eventwait"] = signalEventWaitChild
}

// TestSignalInterruptsEventWait checks the wait of an event loop, one system
// call (intr_wait in signalmodule_eintr.go): the changes that kqueue.control
// makes as it waits, a wakeup fd, KeyboardInterrupt in asyncio, and the time
// that remains after signals, alone and beside a thread that runs.
func TestSignalInterruptsEventWait(t *testing.T) {
	signalChildCheck()
	program := `
import asyncio, os, select, selectors, socket
r, w = os.pipe()
if hasattr(select, 'kqueue'):
    def waiter(fd):
        # The change is made by the call that waits.
        kq, change = select.kqueue(), [select.kevent(fd, select.KQ_FILTER_READ, select.KQ_EV_ADD)]
        def wait(timeout=None):
            changes = change[:]
            change.clear()
            return [(ev.ident == fd, ev.data) for ev in kq.control(changes, 4, timeout)]
        return wait
    readable = [(True, 1)]
else:
    def waiter(fd):
        ep = select.epoll()
        ep.register(fd, select.EPOLLIN)
        return lambda timeout=None: [(f == fd, ev) for f, ev in ep.poll(timeout)]
    readable = [(True, select.EPOLLIN)]
raising('first', waiter(r))
raising('first with a timeout', waiter(r), 10)
wait = waiter(r)
t = soon(os.write, w, b'x')
counting('change', lambda: wait() == readable)
t.join()
raising('ready', lambda: [wait() == readable for i in range(3)] and time.sleep(5))
os.read(r, 1)
t0 = time.monotonic()
counting('remaining', wait, 0.6)
print(0.55 < time.monotonic() - t0 < 5, len(got) > 3)
print(seen)
del seen[:]

# a wakeup fd ends the wait of the selector that watches it
a, b = socket.socketpair()
a.setblocking(False); b.setblocking(False)
sel = selectors.DefaultSelector()
sel.register(a, selectors.EVENT_READ)
old = signal.set_wakeup_fd(b.fileno())
signal.signal(signal.SIGALRM, lambda n, f: got.append(n))
del got[:]
signal.setitimer(signal.ITIMER_REAL, 0.1)
print(len(sel.select(20)), got == [signal.SIGALRM], a.recv(10) == bytes([signal.SIGALRM]))
signal.set_wakeup_fd(old)

async def forever():
    asyncio.get_running_loop().call_later(0.1, os.kill, os.getpid(), signal.SIGINT)
    try:
        await asyncio.sleep(50)
    except asyncio.CancelledError:
        print('cancelled')
        raise
signal.signal(signal.SIGINT, signal.default_int_handler)
try:
    asyncio.run(forever())
except KeyboardInterrupt:
    print('KeyboardInterrupt')

async def handler():
    loop, done = asyncio.get_running_loop(), asyncio.Event()
    loop.add_signal_handler(signal.SIGUSR1, done.set)
    t = threading.Timer(0.1, os.kill, (os.getpid(), signal.SIGUSR1))
    t.start()
    await asyncio.wait_for(done.wait(), 20)
    t.join()
    return 'handled'
print(asyncio.run(handler()))
`
	checkSignalProgram(t, "program", eintrPrelude+program)
	// The wait looks for events before it blocks, as another thread runs.
	checkSignalProgram(t, "program", eintrPrelude+`
running = True
def busy():
    while running:
        pass
threading.Thread(target=busy).start()
`+program+"running = False\n")
}

// TestSignalEventWaitIsOneCall: such a wait makes no interrupt fd, and what
// ends other calls that C does not restart ends it: a wake for the finalizers.
func TestSignalEventWaitIsOneCall(t *testing.T) {
	signalChildCheck()
	out, errOut, end := signalRunChild(t, "eventwait", "")
	want := "[] no pipe\ninterrupted true\n[] again\ntime left\n"
	if out != want || errOut != "" || end != "exit 0" {
		t.Errorf("got %q, %q, %s; want %q, \"\", exit 0", out, errOut, end, want)
	}
}

func signalEventWaitChild() {
	ts := signalStart()
	run := func(src string) {
		if PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0 {
			os.Exit(1)
		}
	}
	run(`
import select, os
r, w = os.pipe()
if hasattr(select, 'kqueue'):
    kq = select.kqueue()
    kq.control([select.kevent(r)], 0)
    wait = lambda timeout: kq.control(None, 2, timeout)
else:
    ep = select.epoll()
    ep.register(r)
    wait = ep.poll
print(wait(0.02), end=' ', flush=True)
`)
	state := sighub_state(ts.interp)
	state.intr.mu.Lock()
	if state.intr.fd == [2]int{-1, -1} {
		fmt.Println("no pipe")
	} else {
		fmt.Println("a pipe")
	}
	state.intr.mu.Unlock()

	// A wake ends the system call; the code above it waits again.
	calls := make(chan bool)
	go func() {
		time.Sleep(50 * time.Millisecond)
		number := func() uint64 {
			state.intr.mu.Lock()
			defer state.intr.mu.Unlock()
			return state.intr.call.number
		}
		before := number()
		state.signal_wake()
		for number() == before {
			time.Sleep(time.Millisecond)
		}
		// More than one call has ended when Go collected meanwhile: that wakes the wait too.
		calls <- true
	}()
	run("import time; t0 = time.monotonic(); got = wait(1)\n")
	fmt.Println("interrupted", <-calls)
	run(`
print(got, 'again')
print('time left' if 0.95 < time.monotonic() - t0 < 5 else 'too early', flush=True)
`)
	Py_FinalizeEx(ts)
}
