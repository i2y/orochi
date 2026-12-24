//go:build darwin || linux

package vm

import (
	"strings"
	"testing"
)

// TestSreCraftedCode gives _sre.compile() code with skips that point
// backwards or outside.
func TestSreCraftedCode(t *testing.T) {
	out, errOut, status := runOrochiChild(t, `
import _sre
from re._constants import *
def compile(code):
    return _sre.compile('x', 0, code, 0, {}, (None,))
for op in IN, IN_IGNORE, IN_UNI_IGNORE, IN_LOC_IGNORE:
    for skip in 0, 1:
        for rest in [1], [0, 1], [4, 5, 1]:
            try:
                print(op, skip, rest, compile([op, skip, *rest]))
            except RuntimeError as e:
                if str(e) != 'invalid SRE code':
                    print(op, skip, rest, e)
# An INFO whose skip ends before its charset, which is code too: CPython 3.15.3
# finds nothing.
print(compile([INFO, 3, SRE_INFO_CHARSET, 0, ANY, LITERAL, 97, FAILURE, SUCCESS]).search('aaa'))
# An INFO that says that more LITERALs follow it than there are, where C goes
# on outside the code.
for n in 1, 2:
    for skip in n, n + 1, 5, 0x7fffffff, 0xffffffff:
        code = [INFO, 6 + 2 * n, SRE_INFO_PREFIX, n, n, n, skip, *[97, 98][:n], *[0] * n, LITERAL, 97, LITERAL, 98]
        print(compile(code[:7 + 4 * n] + [SUCCESS]).search("xab").span(), end=" ")
`)
	if status != 0 || out != "None\n"+strings.Repeat("(1, 2) ", 5)+strings.Repeat("(1, 3) ", 5) || errOut != "" {
		t.Errorf("status %d, stdout %q, stderr %.500q", status, out, errOut)
	}
}

// TestSreInterruptLongCount interrupts searches in which a repeat counts to
// the end of a long text from each position. A search that is not interrupted
// takes hours, and its alarm would be seen only as it returns.
func TestSreInterruptLongCount(t *testing.T) {
	out, errOut, status := runOrochiChild(t, `
import re, signal
class Alarm(Exception):
    pass
def search(pattern, text):
    return pattern.search(text)
def alarm(signum, frame):
    # An alarm that comes before the search does not count.
    if frame.f_code is search.__code__ and frame.f_lineno == search.__code__.co_firstlineno + 1:
        raise Alarm
signal.signal(signal.SIGALRM, alarm)
for pattern in r'\w*\s', r'(\w*)[xy]', r'\w*+x', r'\w{2,}x':
    pattern = re.compile(pattern)
    signal.setitimer(signal.ITIMER_REAL, 0.05, 0.05)
    try:
        print(search(pattern, '\u0100' * 5_000_000))
    except Alarm:
        pass
    signal.setitimer(signal.ITIMER_REAL, 0)
print('done')
`)
	if status != 0 || out != "done\n" || errOut != "" {
		t.Errorf("status %d, stdout %q, stderr %.500q", status, out, errOut)
	}
}
