//go:build darwin || linux

package vm

import (
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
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
raising('first with a timeout', waiter(r), 3600)
wait = waiter(r)
t = soon(os.write, w, b'x')
counting('change', lambda: wait() == readable)
t.join()
raising('ready', lambda: [wait() == readable for i in range(3)] and time.sleep(3600))
os.read(r, 1)
def remaining(timeout):
    # The wait takes its time, though alarms end it again and again.
    t0 = time.monotonic()
    r = wait(timeout)
    return r, time.monotonic() - t0 > timeout * 0.9
over('remaining', remaining, timeout=0.6)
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
when_inside(signal.setitimer, signal.ITIMER_REAL, 0.001)
begin()
events = sel.select()
print(len(events), got == [signal.SIGALRM], a.recv(10) == bytes([signal.SIGALRM]))
signal.set_wakeup_fd(old)

async def forever():
    when_inside(os.kill, os.getpid(), signal.SIGINT)
    # A SIGINT that comes just before the system call does not end the wait:
    # the next signal does.
    send(os.kill, os.getpid(), signal.SIGUSR2)
    try:
        begin()
        await asyncio.sleep(3600)
    except asyncio.CancelledError:
        print('cancelled')
        raise
signal.signal(signal.SIGINT, signal.default_int_handler)
signal.signal(signal.SIGUSR2, lambda n, f: None)
try:
    asyncio.run(forever())
except KeyboardInterrupt:
    print('KeyboardInterrupt')

async def handler():
    loop, done = asyncio.get_running_loop(), asyncio.Event()
    loop.add_signal_handler(signal.SIGUSR1, done.set)
    when_inside(os.kill, os.getpid(), signal.SIGUSR1)
    begin()
    await done.wait()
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
	want := "[] no pipe\ninterrupted true\n1 again\ntrue time left\n"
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
	var fds [2]int
	if err := unix.Pipe(fds[:]); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	run(fmt.Sprintf(`
import select, os
r = %d
if hasattr(select, 'kqueue'):
    kq = select.kqueue()
    kq.control([select.kevent(r)], 0)
    wait = lambda timeout: kq.control(None, 2, timeout)
else:
    ep = select.epoll()
    ep.register(r)
    wait = ep.poll
print(wait(0.02), end=' ', flush=True)
`, fds[0]))
	state := sighub_state(ts.interp)
	state.intr.mu.Lock()
	if state.intr.fd == [2]int{-1, -1} {
		fmt.Println("no pipe")
	} else {
		fmt.Println("a pipe")
	}
	state.intr.mu.Unlock()

	// A wake ends the system call; the code above it waits again. wakes wakes
	// the calls that wait, one after the other, while more says so, and
	// returns how many it saw end.
	wakes := func(more func(ended int) bool) (ended int) {
		waiting := func() (number uint64) {
			state.intr.mu.Lock()
			defer state.intr.mu.Unlock()
			if state.intr.call.active && state.intr.call.mode == intr_wait {
				number = state.intr.call.number
			}
			return number
		}
		for more(ended) {
			before := waiting()
			if before != 0 {
				state.signal_wake()
			}
			for more(ended) && waiting() == before {
				time.Sleep(time.Millisecond)
			}
			if before != 0 && waiting() != before {
				ended++
			}
		}
		return ended
	}
	calls := make(chan int)
	go func() {
		n := wakes(func(ended int) bool { return ended < 3 })
		unix.Write(fds[1], []byte("x")) // ends the wait
		calls <- n
	}()
	run("import time; got = wait(None)\n")
	fmt.Println("interrupted", <-calls >= 3)
	run("print(len(got), 'again', flush=True); os.read(r, 1)\n")
	// With a timeout it waits for the time that remains: one that began
	// again after each wake would not end.
	for seconds := 0.2; ; seconds *= 2 {
		var over atomic.Bool
		go func() { calls <- wakes(func(int) bool { return !over.Load() }) }()
		run(fmt.Sprintf("t0 = time.monotonic(); got = wait(%g); late = time.monotonic() - t0 >= %g\n", seconds, seconds*0.95))
		over.Store(true)
		if <-calls > 0 {
			break
		}
	}
	run("print('true' if late and not got else 'false', 'time left', flush=True)\n")
	Py_FinalizeEx(ts)
}
