//go:build darwin || linux

// Differential tests of the termios module against CPython 3.14.6 on a
// pty from posix.openpty.

package vm

import "testing"

// TestTermiosDifferential exercises the attribute operations, the window
// size, the actions and the error messages of the module.
func TestTermiosDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import os, termios
m, s = os.openpty()
attrs = termios.tcgetattr(m)
print('attrs', len(attrs), attrs[4], attrs[5], len(attrs[6]))
print('cc', attrs[6])
print('flags', attrs[0], attrs[1], attrs[2], attrs[3])
try:
    termios.tcsetattr(m, 99, attrs)
except Exception as e:
    print('when99', type(e).__name__, str(e))
try:
    termios.tcgetattr(9999)
except Exception as e:
    print('badfd', type(e).__name__, str(e), getattr(e, 'errno', 'NONE'))
print('error', str(termios.error), [b.__name__ for b in termios.error.__bases__])
f = open('/dev/null', 'rb')
try:
    termios.tcgetattr(f.fileno())
except Exception as e:
    print('null', type(e).__name__, str(e))
try:
    termios.tcsetattr(m, termios.TCSANOW, attrs[:6])
except Exception as e:
    print('short', type(e).__name__, str(e))
try:
    termios.tcsetattr(m, termios.TCSANOW, tuple(attrs))
except Exception as e:
    print('tuple', type(e).__name__, str(e))
try:
    termios.tcsetattr(m, termios.TCSANOW, attrs[:6] + [attrs[6][:-1]])
except Exception as e:
    print('ccshort', type(e).__name__, str(e))
try:
    termios.tcsetattr(m, termios.TCSANOW, attrs[:6] + [[42] * 20])
except Exception as e:
    print('ccint', type(e).__name__, str(e))
w = termios.tcgetwinsize(m)
print('winsize', w)
termios.tcsetwinsize(m, (30, 90))
print('winsize2', termios.tcgetwinsize(m))
termios.tcsetwinsize(m, [31, 91])
print('winsize3', termios.tcgetwinsize(m))
try:
    termios.tcsetwinsize(m, (65536, 1))
except Exception as e:
    print('wsovf', type(e).__name__, str(e))
try:
    termios.tcsetwinsize(m, [1, 2, 3])
except Exception as e:
    print('wsbad', type(e).__name__, str(e))
try:
    termios.tcsetwinsize(m, (2**80, 1))
except Exception as e:
    print('wsbig', type(e).__name__, str(e))
try:
    termios.tcsetwinsize(m, 42)
except Exception as e:
    print('wsint', type(e).__name__, str(e))
names = sorted(n for n in dir(termios) if n.isupper())
print('nconst', len(names))
import hashlib
h = hashlib.sha256()
for n in names:
    h.update(('%s=%x;' % (n, getattr(termios, n))).encode())
print('constdigest', h.hexdigest()[:16])
# noncanonical mode: VMIN/VTIME become ints
attrs[3] = attrs[3] & ~termios.ICANON
attrs[6][termios.VMIN] = 4
attrs[6][termios.VTIME] = 5
termios.tcsetattr(m, termios.TCSANOW, attrs)
a2 = termios.tcgetattr(m)
print('noncanon', a2[6][termios.VMIN], a2[6][termios.VTIME], type(a2[6][termios.VMIN]).__name__, type(a2[6][termios.VEOF]).__name__)
# restore canonical
termios.tcsetattr(m, termios.TCSANOW, attrs)
termios.tcflow(m, termios.TCOON)
termios.tcflow(m, termios.TCIOFF)
termios.tcflow(m, termios.TCION)
termios.tcflow(m, termios.TCOOFF)
termios.tcflow(m, termios.TCOON)
print('flow ok')
try:
    termios.tcflow(m, 99)
except Exception as e:
    print('flow99', type(e).__name__, str(e))
try:
    termios.tcflush(m, 99)
except Exception as e:
    print('flush99', type(e).__name__, str(e))
termios.tcflush(m, termios.TCIOFLUSH)
termios.tcsendbreak(m, 0)
termios.tcdrain(m)
print('misc ok')
try:
    termios.tcgetattr('str')
except Exception as e:
    print('strfd', type(e).__name__, str(e))
os.close(m); os.close(s)
`)
}

// TestTermiosReleasesTheGIL has a thread read the output that tcsetattr and
// tcdrain wait for.
func TestTermiosReleasesTheGIL(t *testing.T) {
	checkSameAsCPython(t, `
import os, termios, threading, time
master, slave = os.openpty()
attrs = termios.tcgetattr(slave)
attrs[1] &= ~termios.OPOST
termios.tcsetattr(slave, termios.TCSANOW, attrs)

def waits(f, *args):
    os.write(slave, b'x' * 100)
    started = threading.Event()
    got = []
    def reader():
        started.set()
        time.sleep(0.05)
        while sum(map(len, got)) < 100:
            got.append(os.read(master, 1000))
    t = threading.Thread(target=reader)
    t.start()
    started.wait()
    r = f(slave, *args)
    t.join()
    print(f.__name__, r, sum(map(len, got)))

waits(termios.tcsetattr, termios.TCSADRAIN, attrs)
waits(termios.tcdrain)
os.close(slave)
os.close(master)
`)
}
