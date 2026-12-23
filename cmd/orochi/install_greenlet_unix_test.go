//go:build (darwin || linux) && !orochi_nogreenlet

package main

import (
	"os"
	"testing"
)

// TestGreenletDistribution checks that greenlet, which no directory holds, is an
// installed distribution, and that its module works.
func TestGreenletDistribution(t *testing.T) {
	out, ok := runPython(t, os.Args[0], nil, "-c", `
import os
from importlib import metadata as M
d = M.distribution('greenlet')
print(d.name, d.version, d.read_text('INSTALLER').strip(), d.read_text('RECORD'), d.read_text('licenses/LICENSE') is not None)
print(os.path.relpath(d._path, os.path.dirname(os.__file__)))
import greenlet
print(greenlet.__version__ == d.version, greenlet.greenlet(lambda x: x + 1).switch(1))
`)
	want := "greenlet 3.5.6 orochi None True\norochi-greenlet/greenlet-3.5.6.dist-info\nTrue 2\n"
	if !ok || out != want {
		t.Errorf("got\n%swant\n%s", out, want)
	}
}

// TestGreenletSignals checks that a signal ends the blocking calls of the
// greenlet that the main thread runs, whose handler runs in that greenlet, and
// that SystemExit in a greenlet ends the program. The output is that of CPython
// 3.15.3 with greenlet 3.5.6.
func TestGreenletSignals(t *testing.T) {
	out, ok := runPython(t, os.Args[0], nil, "-c", `
import os, select, signal, sys, threading, time
import greenlet
class Stop(Exception): pass
def handler(sig, frame):
    print('handler', greenlet.getcurrent() is current, end=' ')
    raise Stop
signal.signal(signal.SIGALRM, handler)
def waits(name, f, *args):
    global current
    current = greenlet.getcurrent()
    signal.setitimer(signal.ITIMER_REAL, 0.02)
    try:
        f(*args)
    except Stop:
        print(name)
def loops():
    while True: pass
r, w = os.pipe()
for args in ('sleep', time.sleep, 60), ('select', select.select, [r], [], [], 60), ('event', threading.Event().wait, 60), ('read', os.read, r, 1), ('loop', loops):
    greenlet.greenlet(waits).switch(*args)
def interrupted():
    signal.raise_signal(signal.SIGINT)
    loops()
g = greenlet.greenlet(interrupted)
try:
    g.switch()
except KeyboardInterrupt:
    print('KeyboardInterrupt', g.dead)
sys.stdout.flush()
greenlet.greenlet(lambda: sys.exit(0)).switch()
print('never')
`)
	want := `handler True sleep
handler True select
handler True event
handler True read
handler True loop
KeyboardInterrupt True
`
	if !ok || out != want {
		t.Errorf("got\n%swant\n%s", out, want)
	}
}
