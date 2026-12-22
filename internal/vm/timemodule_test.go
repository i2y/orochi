package vm

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// timeEnv returns the environment of a time test: cpytest.Env() with TZ set
// to tz, or without TZ when tz is "-".
func timeEnv(tz string) []string {
	var env []string
	for _, kv := range cpytest.Env() {
		if !strings.HasPrefix(kv, "TZ=") {
			env = append(env, kv)
		}
	}
	if tz != "-" {
		env = append(env, "TZ="+tz)
	}
	return env
}

// runTimeProgram runs src with orochi, with the environment env, and
// returns its standard output and standard error.
//
// orochi: the start-up does not install the whole import system yet (see
// the top of pylifecycle.go), so an import statement finds only the modules
// in sys.modules. Until it does, the run starts an interpreter as the
// start-up does, puts the built-in modules time, errno, _stat and atexit in
// sys.modules itself, and runs src as the -c command runs it.
func runTimeProgram(t *testing.T, env []string, src string) (string, string) {
	t.Helper()
	return runTimeProgramWith(t, env, nil, src)
}

// runTimeProgramWith is runTimeProgram that calls setup, when not nil, with
// the thread state before it runs src.
func runTimeProgramWith(t *testing.T, env []string, setup func(*ThreadState), src string) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	var failure string
	func() {
		defer func() {
			if r := recover(); r != nil {
				failure = fmt.Sprintf("panic: %v\n%s", r, debug.Stack())
			}
		}()
		// The Python configuration, as the command's: the run reads env
		// and sets LC_CTYPE from it, which tm_zone's decoding takes.
		var config PyConfig
		PyConfig_InitPythonConfig(&config)
		config.Stdin = strings.NewReader("")
		config.Stdout = &stdout
		config.Stderr = &stderr
		config.WriteBytecode = 0
		config.Environ = env
		ts, status := Py_InitializeFromConfig(&config)
		if _PyStatus_EXCEPTION(status) {
			failure = fmt.Sprintf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, stderr.String())
			return
		}
		for _, m := range []struct {
			name string
			init func(*ThreadState) Value
		}{
			{"time", PyInit_time},
			{"errno", PyInit_errno},
			{"_stat", PyInit__stat},
			{"atexit", PyInit_atexit},
		} {
			mod := m.init(ts)
			if mod.IsNULL() || _PyImport_SetModuleString(ts, m.name, mod) < 0 {
				failure = fmt.Sprintf("module %s: %s", m.name, formatExceptionForPanic(ts))
				return
			}
		}
		if setup != nil {
			setup(ts)
		}
		// As the -c command runs it: named <string>, with its source in
		// linecache for the tracebacks.
		if res := _PyRun_SimpleString(ts, []byte(src), PyUnicode_FromString("<string>"), nil); res.IsNULL() {
			PyErr_Print(ts)
		}
		Py_FinalizeEx(ts)
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// checkTimeProgram runs src with orochi and with CPython, both with the
// environment timeEnv(tz), and fails the test when their standard output
// or standard error differ.
func checkTimeProgram(t *testing.T, tz, src string) {
	t.Helper()
	env := timeEnv(tz)
	cmd := exec.Command(cpython(t), "-P", "-s", "-B", "-c", src)
	cmd.Env = env
	var wantOut, wantErr bytes.Buffer
	cmd.Stdout = &wantOut
	cmd.Stderr = &wantErr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("python3: %v", err)
		}
	}
	if strings.Contains(wantErr.String(), ", in <module>\n") {
		t.Errorf("TZ=%q: CPython raised:\n%s", tz, wantErr.String())
	}
	gotOut, gotErr := runTimeProgram(t, env, src)
	if gotOut == wantOut.String() && gotErr == wantErr.String() {
		return
	}
	if gotOut != wantOut.String() {
		t.Errorf("TZ=%q: stdout differs:\n%s", tz, lineDiff(gotOut, wantOut.String()))
	}
	if gotErr != wantErr.String() {
		t.Errorf("TZ=%q: stderr differs:\n%s", tz, lineDiff(gotErr, wantErr.String()))
	}
}

// timeDarwinOnly skips the tests whose results are those of the C library
// where it is not Apple's: orochi's local time is Apple's on every platform
// (timemodule_tz.go), and linux's and the UCRT's differ from it, as does
// linux's time module, which has pthread_getcpuclockid.
func timeDarwinOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the results are those of Apple's C library")
	}
}

// timePrelude is the start of the programs of the time tests: show prints
// the result of a call, or its exception.
const timePrelude = `
import time
def show(f, *args):
    try:
        r = f(*args)
    except Exception as e:
        print(type(e).__name__, e)
    else:
        print(repr(r))
`

// timeZones are the TZ values of the tests of the local time: zone files
// with and without daylight saving time, in both hemispheres, with half-hour
// shifts and changes of the standard offset, the POSIX forms of TZ with and
// without rules (with the default rules of posixrules), and the forms that
// fail ("-" is TZ unset: the system's zone).
var timeZones = []string{
	"UTC", "America/New_York", "Asia/Tokyo", "Australia/Lord_Howe",
	"Europe/Moscow", "Europe/London", "America/Sao_Paulo", "Asia/Tehran",
	"Indian/Maldives", "Pacific/Kwajalein", "Europe/Istanbul", "EST",
	"EST5EDT", "JST-9JDT", "JST-9JDT-11", "XYZ-3:30:15", "<30A>5<30B>",
	"XYZ5ABC,J60/2,J300/26", "XYZ5ABC,60/2,300", "XYZ5ABC,M3.5.0/-1,M10.5.0",
	":Asia/Tokyo", "Asia/../Asia/Tokyo", "", "-", "Nonexistent/Zone",
	"ABCDEFGHIJKLMNOPQRSTUVWXYZ5", "<ÉST>5", "XYZ+25", "XYZ-24:59:59",
	"A5", "XYZ", strings.Repeat("Q", 300) + "5", strings.Repeat("Q", 511) + "5",
	strings.Repeat("Q", 512) + "5",
}

// TestTimeModule checks the module's attributes: its doc, the names it
// defines, the docs of its functions, its constants and struct_time.
func TestTimeModule(t *testing.T) {
	timeDarwinOnly(t)
	checkTimeProgram(t, "UTC", timePrelude+`
print(repr(time.__doc__))
print([k for k in sorted(dir(time)) if not k.startswith('__')])
for k in sorted(dir(time)):
    f = getattr(time, k)
    if callable(f) and not isinstance(f, type):
        print(k, repr(f.__doc__), repr(f.__text_signature__), f.__name__, f.__module__, repr(f))
for k in sorted(dir(time)):
    if k.startswith('CLOCK_') or k == '_STRUCT_TM_ITEMS':
        print(k, getattr(time, k))
st = time.struct_time
print(st, st.__module__, st.__name__, st.__qualname__, repr(st.__doc__))
print(st.n_fields, st.n_sequence_fields, st.n_unnamed_fields, st.__match_args__)
for name in st.__match_args__ + ('tm_zone', 'tm_gmtoff'):
    print(name, repr(getattr(st, name).__doc__))
s = time.gmtime(1e9)
print(s, len(s), s[:], s.tm_zone, s.tm_gmtoff, s == tuple(s), s.__reduce__())
print(time.struct_time((1, 2, 3, 4, 5, 6, 7, 8, 9)))
print(time.struct_time((1, 2, 3, 4, 5, 6, 7, 8, 9, 'X', 10)).tm_zone)
show(time.struct_time, (1, 2))
`)
}

// TestTimeInittab checks that the time module is a built-in module.
func TestTimeInittab(t *testing.T) {
	for _, e := range PyImport_Inittab {
		if e.name == "time" && e.initfunc != nil {
			return
		}
	}
	t.Error("time is not in PyImport_Inittab")
}

// TestTimeGmtime checks gmtime() on the timestamps the C library can
// convert and beyond, and its argument conversions.
func TestTimeGmtime(t *testing.T) {
	checkTimeProgram(t, "UTC", timePrelude+`
for x in [0, -1, 1, 1.5, -1.5, 0.999999, -0.999999, 1e9, -1e9, 2**31, -2**31 - 1,
          951782400, 951868800, 253402300799, 253402300800, -62135596800,
          -62135596801, 10**15, -10**15, 67768036191676799, 67768036191676800,
          -67768040609740800, -67768040609740801, 2**62, -2**62, 2**63 - 1,
          2**63, -2**63, -2**63 - 1, 1e17, -1e17, 1e19, -1e19, 1e300,
          float('inf'), float('-inf'), float('nan'), True, '1', 1j, [],
          3.000000001, -3.000000001]:
    show(time.gmtime, x)
show(time.gmtime, 0, 1)
s = time.gmtime(1700000000)
print(s.tm_zone, s.tm_gmtoff)
print(type(time.gmtime()).__name__, len(time.gmtime()))
class I:
    def __index__(self): return 5
class F:
    def __float__(self): return 5.5
show(time.gmtime, I())
show(time.gmtime, F())
n = time.gmtime(None)
print(abs(time.mktime(n) - time.time()) < 2, len(n))
`)
}

// TestTimeLocaltime checks localtime(), the time zone variables and mktime()
// in each zone of timeZones.
func TestTimeLocaltime(t *testing.T) {
	timeDarwinOnly(t)
	for _, tz := range timeZones {
		checkTimeProgram(t, tz, timePrelude+`
print(time.tzname, time.timezone, time.altzone, time.daylight)
time.tzset()
print(time.tzname, time.timezone, time.altzone, time.daylight)
for x in [0, -1, 1, 86399, 1710052199, 1710052200, 1710055799, 1710055800,
          1730611799, 1730611800, 1730615399, 1730615400, 1728143099,
          1728143100, 1712414699, 1712414700, 1712416500, 1730563199,
          1730563200, 2**31 - 1, 2**31, -2**31, -2**31 - 1, 2**33, -2**33,
          2**40, -2**40, 253402300799, 253402300800, -62135596800,
          -62135596801, 10**15, -10**15, 67768036191676799, 67768036191676800,
          -67768040609740800, -67768040609740801, 2**62, -2**62, 1e17, -1e17,
          -5e9, -3e9, 4e9, 1e10, 2e10, 5e11]:
    try:
        s = time.localtime(x)
    except Exception as e:
        print(x, type(e).__name__, e)
    else:
        print(x, s, s.tm_zone, s.tm_gmtoff)
        show(time.mktime, s)
for c in [(2024, 3, 10, 2, 30, 0, 0, 0, -1), (2024, 3, 10, 2, 30, 0, 0, 0, 0),
          (2024, 3, 10, 2, 30, 0, 0, 0, 1), (2024, 11, 3, 1, 30, 0, 0, 0, -1),
          (2024, 11, 3, 1, 30, 0, 0, 0, 0), (2024, 11, 3, 1, 30, 0, 0, 0, 1),
          (2024, 10, 6, 2, 15, 0, 0, 0, -1), (2024, 10, 6, 2, 15, 0, 0, 0, 0),
          (2024, 10, 6, 2, 15, 0, 0, 0, 1), (2024, 4, 7, 1, 45, 0, 0, 0, -1),
          (2024, 4, 7, 1, 45, 0, 0, 0, 0), (2024, 4, 7, 1, 45, 0, 0, 0, 1),
          (2024, 14, 40, 25, 61, 61, 0, 0, -1), (2024, -14, -40, -25, -61, -61, 0, 0, -1),
          (2024, 1, 1, 0, 0, 0, 0, 0, 2), (2024, 7, 1, 0, 0, 0, 0, 0, 5),
          (2024, 7, 1, 0, 0, 0, 0, 0, -5), (2024, 1, 1, 0, 0, 0, 0, 0, 1),
          (2024, 7, 1, 0, 0, 0, 0, 0, 0), (2024, 7, 1, 0, 0, 0, 0, 0, 1),
          (1970, 1, 1, 0, 0, 0, 0, 0, 0), (1969, 12, 31, 23, 59, 59, 0, 0, 0),
          (1900, 1, 1, 0, 0, 0, 0, 0, -1), (1, 1, 1, 0, 0, 0, 0, 0, -1),
          (-1000, 1, 1, 0, 0, 0, 0, 0, -1), (100000, 1, 1, 0, 0, 0, 0, 0, -1),
          (2147483647, 12, 31, 23, 59, 59, 0, 0, 0), (2147483647, 1, 1, 0, 0, 0, 0, 0, 0),
          (-2147481748, 1, 1, 0, 0, 0, 0, 0, 0), (-2147481749, 1, 1, 0, 0, 0, 0, 0, 0),
          (2147483648, 1, 1, 0, 0, 0, 0, 0, 0), (2024, 2147483647, 1, 0, 0, 0, 0, 0, 0),
          (2024, 1, 2147483647, 0, 0, 0, 0, 0, 0), (2024, 1, 1, 2147483647, 0, 0, 0, 0, 0),
          (2024, 1, 1, 0, 2147483647, 0, 0, 0, 0), (2024, 1, 1, 0, 0, 2147483647, 0, 0, 0),
          (2024, -2147483647, 1, 0, 0, 0, 0, 0, 0), (2024, 1, -2147483648, 0, 0, 0, 0, 0, 0),
          (2038, 1, 19, 3, 14, 8, 0, 0, -1), (1901, 12, 13, 20, 45, 51, 0, 0, -1),
          (2024, 1, 1, 0, 0, 0, 0, 0), (2024,), 5, None, '2024',
          (2024.0, 1, 1, 0, 0, 0, 0, 0, 0), (2024, 1, 1, 0, 0, 0, 0, 0, 0, 0)]:
    show(time.mktime, c)
st = time.struct_time((2024, 7, 1, 12, 0, 0, 0, 0, -1, 'XXX', 12345))
show(time.mktime, st)
for x in [0, 1e9, 1710052200, 1730611800]:
    show(time.ctime, x)
`)
	}
}

// TestTimeStrftime checks strftime() on each conversion and on the forms
// around them, on tuples with tm_isdst unknown, off and on, in each zone of
// a few.
func TestTimeStrftime(t *testing.T) {
	if runtime.GOOS == "windows" {
		timeDarwinOnly(t)
	}
	for _, tz := range []string{"UTC", "America/New_York", "Australia/Lord_Howe",
		"Indian/Maldives", "Europe/Moscow", "", "XYZ5ABC,J60/2,J300/26"} {
		if runtime.GOOS == "linux" && (tz == "" || tz == "Europe/Moscow") {
			// orochi: the names of the local time are Apple's: linux calls the
			// zone of an empty TZ Universal, and Moscow has no MSD in 2024.
			continue
		}
		checkTimeProgram(t, tz, timePrelude+`
formats = ['%' + c for c in 'aAbBcCdDeEfFgGhHiIjJkKlLmMnNoOpPqQrRsStTuUvVwWxXyYzZ'] + [
    '%%', '%+', '%Ec', '%EC', '%Ex', '%EX', '%Ey', '%EY', '%Od', '%Oe', '%OH',
    '%OI', '%Om', '%OM', '%OS', '%Ou', '%OU', '%OV', '%Ow', '%OW', '%Oy', '%OB',
    '%-d', '%_d', '%0d', '%-H', '%_H', '%0H', '%-j', '%_j', '%0j', '%^a', '%#a',
    '%10d', '%-', '%_', '%0', '%E', '%O', '%Ed', '%Oz', '%-Y', '%_Y', '%0Y',
    '%-y', '%_C', '%-G', '%_g', '%-k', '%0l', '%-s', '%_z', '%-Z', 'x%', '%',
    '', 'abc', '%Y-%m-%dT%H:%M:%S%z', '\xe9%Y€%m\U0001f600%d', '%Y\x00%m',
    '\x00', '%\x00Y', '%y %x %c %D', '%%Y', '%%%Y', '%c|%x|%X|%r|%R|%T|%D|%F|%v',
    '\udc80%Y\udcff', '%Y\ud800', '%c' * 100, '%Z' * 600, 'x' * 5000 + '%Y']
tuples = [(2024, 3, 9, 14, 5, 7, 5, 69, 0), (2024, 3, 9, 14, 5, 7, 5, 69, 1),
          (2024, 3, 9, 14, 5, 7, 5, 69, -1), (2024, 3, 9, 14, 5, 7, 5, 69, 2),
          (2024, 3, 9, 14, 5, 7, 5, 69, -2), (1999, 12, 31, 23, 59, 59, 4, 365, 0),
          (2000, 1, 1, 0, 0, 0, 5, 1, 0), (2021, 1, 3, 12, 0, 0, 6, 3, 0),
          (2020, 12, 31, 0, 0, 0, 3, 366, 0), (2024, 12, 30, 0, 0, 0, 0, 365, 0),
          (-5, 1, 1, 0, 0, 0, 0, 1, 0), (12345, 1, 1, 0, 0, 0, 0, 1, 0),
          (0, 1, 1, 0, 0, 0, 0, 1, 0), (-99, 1, 1, 0, 0, 0, 0, 1, 0),
          (-1234, 1, 1, 0, 0, 0, 0, 1, 0), (1, 1, 1, 0, 0, 0, 0, 1, 0),
          (9999, 12, 31, 23, 59, 60, 6, 366, 0), (1900, 1, 1, 0, 0, 61, 0, 1, 0),
          (-2147481748, 1, 1, 0, 0, 0, 0, 1, 0), (2147483647, 1, 1, 0, 0, 0, 0, 1, 0),
          (2024, 0, 0, 0, 0, 0, 0, 0, 0), (2024, 1, 1, 12, 0, 0, 6, 1, 0),
          (2024, 1, 1, 0, 0, 0, 13, 1, 0)]
numbers = [0, 1710052200, 1730611800, 1e10, -1e10]
import sys
if sys.platform == 'linux':
    # orochi: the local time is Apple's: it has no local mean time before a
    # zone's first change, and other limits of mktime(), which %s calls.
    tuples = [tup for tup in tuples if abs(tup[0]) < 2147480000]
    numbers.pop()
for tup in tuples:
    print(tup)
    for f in formats:
        show(time.strftime, f, tup)
for x in numbers:
    s = time.localtime(x)
    for f in formats:
        show(time.strftime, f, s)
`)
	}
}

// TestTimeStrftimeFlags checks the flags, widths and modifiers that the C
// library takes before a conversion, each with each character, and mktime()
// before 1900 and with a tm_isdst that the zone does not have.
func TestTimeStrftimeFlags(t *testing.T) {
	if runtime.GOOS == "windows" {
		timeDarwinOnly(t)
	}
	for _, tz := range []string{"UTC", "Europe/London", "abc-3:30"} {
		checkTimeProgram(t, tz, timePrelude+`
import sys
flags = ['', '-', '_', '0', '^', '#', '_^', '^#', '-#', '0-', 'E', 'O', '_E', '^E', '^O', '-O', '0E', '5', '05',
         '_5', '-5', '^5', '#5', '012', '-12', '12E', '012E', '_12O', '00', '0_5', '5_', '5-', '5^', '+5', ':',
         '::', '15:', 'E5', 'O5', 'EE', 'OO', '99999999999999999999']
for tup in ((2026, 2, 3, 4, 5, 6, 1, 34, 0), (5, 12, 31, 13, 59, 60, 3, 365, -1), (-5, 3, 1, 0, 1, 1, 0, 60, 0),
            (-1234, 1, 1, 0, 0, 0, 4, 1, 0), (2027, 1, 1, 12, 0, 0, 4, 1, 0)):
    for flag in flags:
        print(flag, [time.strftime('%' + flag + chr(c), tup) for c in range(32, 127)])
        print(time.strftime('a%' + flag, tup))
for year in -5, 1, 1850, 1899, 1900, 1969, 1970, 2026, 9000:
    show(time.mktime, (year, 7, 1, 12, 0, 0, 0, 1, 0))
if time.tzname[0] != 'GMT':
    show(time.mktime, (2026, 7, 1, 12, 0, 0, 0, 1, 1))
for zone in 'abc', '\xe9', '\u65e5\u672c', '':
    for offset in 3600, -3599, -59, 45296, 2**31, -2**63:
        s = time.struct_time((2026, 1, 2, 3, 4, 5, 4, 2, 0, zone, offset))
        show(time.strftime, '%Z %^Z %#Z %9Z %-9Z %09Z', s)
        if sys.platform == 'linux' or offset == 3600:
            show(time.strftime, '%z %8z %_z %-z', s)
`)
	}
}

// TestTimeStrftimeArguments checks the arguments of strftime(): the checks
// of the fields, the tuple, tm_zone and tm_gmtoff, and the buffer that
// grows up to 256 times the format.
func TestTimeStrftimeArguments(t *testing.T) {
	timeDarwinOnly(t)
	checkTimeProgram(t, "America/New_York", timePrelude+`
base = [2024, 3, 9, 14, 5, 7, 5, 69, 0]
for i, vals in enumerate([[0, 1, 12, 13, -1, 2**31, -2**31 - 1], [0, 1, 31, 32, -1],
                          [0, 23, 24, -1], [0, 59, 60, -1], [0, 60, 61, 62, -1],
                          [0, 6, 7, -1, -2, -8, 2**31 - 1], [0, 1, 366, 367, -1],
                          [-1, 0, 1, 2, -2, 2**31 - 1, -2**31]], start=1):
    for v in vals:
        tup = list(base)
        tup[i] = v
        show(time.strftime, '%Y %m %d %H %M %S %w %j %Z', tuple(tup))
for v in [2**31 - 1, 2**31, -2**31, -2**31 + 1899, -2**31 + 1900, 1.5, '1', None]:
    tup = list(base)
    tup[0] = v
    show(time.strftime, '%Y', tuple(tup))
show(time.strftime, '%Y', (2024,))
show(time.strftime, '%Y', base)
show(time.strftime, '%Y', 5)
show(time.strftime, 5)
show(time.strftime, b'%Y', tuple(base))
show(time.strftime)
show(time.strftime, '%Y', tuple(base), 1)
def st(zone, gmtoff):
    return time.struct_time(tuple(base) + (zone, gmtoff))
for zone in ['X' * 600, 'X' * 1100, '', 'ab\x00cd', '\xe9', '\udc80', None, 5, b'ab']:
    for f in ['%Z', '%Z%Z', '%Z.%Z', 'abcd%Z', '%Z|%z']:
        r = None
        try:
            r = time.strftime(f, st(zone, 3600))
        except Exception as e:
            print(type(e).__name__, e)
        else:
            print(len(r), repr(r[:20]), repr(r[-20:]))
for gmtoff in [0, 3600, -3600, 2**63 - 1, 2**63, -2**63, -2**63 - 1, None, 1.5, '1']:
    show(time.strftime, '%z %Z', st('ABC', gmtoff))
show(time.strftime, '%Y', time.struct_time((2024, 3, 9, 14, 5, 7, 5, 69, 0)))
print(len(time.strftime('%c')), len(time.strftime('%Y-%m-%dT%H:%M:%S')))
`)
}

// TestTimeStrftimeY2KWarning checks the warning that the C library's
// strftime writes to stderr for the formats of two-digit years when
// CHECK_STRFTIME_FORMATS_FOR_TWO_DIGIT_YEARS is set (darwin).
func TestTimeStrftimeY2KWarning(t *testing.T) {
	timeDarwinOnly(t)
	src := timePrelude + `
import sys
for f in ['%y', '%x', '%c', '%D', '%y %x %c %D', '%Y', '%g', '%C', '%Ex', '%Oy', '%v']:
    print(repr(time.strftime(f, (2024, 3, 9, 14, 5, 7, 5, 69, 0))))
    sys.stdout.flush()
`
	env := append(timeEnv("UTC"), "CHECK_STRFTIME_FORMATS_FOR_TWO_DIGIT_YEARS=1")
	cmd := exec.Command(cpython(t), "-P", "-s", "-B", "-c", src)
	cmd.Env = env
	var wantOut, wantErr bytes.Buffer
	cmd.Stdout = &wantOut
	cmd.Stderr = &wantErr
	if err := cmd.Run(); err != nil {
		t.Fatalf("python3: %v\n%s", err, wantErr.String())
	}
	gotOut, gotErr := runTimeProgram(t, env, src)
	if gotOut != wantOut.String() {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut.String()))
	}
	if gotErr != wantErr.String() {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr.String()))
	}
}

// TestTimeAsctime checks asctime() and its checks of the fields.
func TestTimeAsctime(t *testing.T) {
	checkTimeProgram(t, "Asia/Tokyo", timePrelude+`
for tup in [(2024, 3, 9, 14, 5, 7, 5, 69, 0), (2024, 0, 0, 0, 0, 0, 6, 0, 0),
            (-5, 12, 31, 23, 59, 61, 0, 366, 0), (12345, 1, 1, 0, 0, 0, 0, 1, 0),
            (2147483647, 1, 1, 0, 0, 0, 0, 1, 0), (-2147481748, 1, 1, 0, 0, 0, 0, 1, 0),
            (-2147481749, 1, 1, 0, 0, 0, 0, 1, 0), (2024, 13, 1, 0, 0, 0, 0, 1, 0),
            (2024, 1, 1, 0, 0, 0, -1, 1, 0), (2024, 1, 1, 0, 0, 0, -2, 1, 0),
            (2024, 1, 1, 0, 0, 0, 0, 1), (2024, 1, 1, 0, 0, 0, 0, 1, 0, 0), 5, [2024]]:
    show(time.asctime, tup)
show(time.asctime, time.gmtime(1e9))
show(time.asctime, time.localtime(1e9))
show(time.asctime, (1, 2, 3, 4, 5, 6, 7, 8, 9), 1)
print(len(time.asctime()), len(time.ctime()), len(time.ctime(None)))
for x in [0, 1e9, -1e9, 1e12, 'x', 2**70]:
    show(time.ctime, x)
`)
}

// TestTimeClocks checks the clocks: time(), monotonic(), perf_counter(),
// process_time(), thread_time() and the clock_* functions, their units,
// get_clock_info() and the errors of their arguments.
func TestTimeClocks(t *testing.T) {
	timeDarwinOnly(t)
	checkTimeProgram(t, "UTC", timePrelude+`
for name in ['time', 'monotonic', 'perf_counter', 'process_time', 'thread_time']:
    info = time.get_clock_info(name)
    print(name, type(info).__name__, sorted(vars(info)), info.implementation,
          info.monotonic, info.adjustable, info.resolution)
show(time.get_clock_info, 'xxx')
show(time.get_clock_info, 5)
show(time.get_clock_info, 'time\x00')
show(time.get_clock_info)
for f, g in [(time.time, time.time_ns), (time.monotonic, time.monotonic_ns),
             (time.perf_counter, time.perf_counter_ns),
             (time.process_time, time.process_time_ns),
             (time.thread_time, time.thread_time_ns)]:
    a = g(); b = f(); c = g()
    print(f.__name__, type(b).__name__, type(a).__name__, a <= c,
          abs(b * 1e9 - a) < 1e9, abs(b * 1e9 - c) < 1e9)
    show(f, 1)
a = time.monotonic(); b = time.monotonic(); print(a <= b)
x = time.process_time()
sum(range(200000))
print(time.process_time() >= x)
for clk in sorted(k for k in dir(time) if k.startswith('CLOCK_')):
    c = getattr(time, clk)
    r = time.clock_getres(c)
    print(clk, type(r).__name__, r > 0, r < 1)
    a = time.clock_gettime_ns(c); b = time.clock_gettime(c); d = time.clock_gettime_ns(c)
    print(clk, type(a).__name__, type(b).__name__, a <= d, abs(b * 1e9 - a) < 1e9)
print(abs(time.clock_gettime(time.CLOCK_REALTIME) - time.time()) < 1)
for f in [time.clock_gettime, time.clock_gettime_ns, time.clock_getres]:
    for arg in [-1, 1000, 2**31, 2**63, 'x', 1.5, None]:
        show(f, arg)
    show(f)
show(time.clock_settime, time.CLOCK_REALTIME, 0)
show(time.clock_settime_ns, time.CLOCK_REALTIME, 0)
show(time.clock_settime, time.CLOCK_MONOTONIC, 0)
show(time.clock_settime, -1, 0)
show(time.clock_settime, 'x', 0)
show(time.clock_settime, 0, 'x')
show(time.clock_settime_ns, 0, 1.5)
show(time.clock_settime, 0, float('nan'))
show(time.clock_settime, 0, 1e300)
show(time.clock_settime_ns, 0, 2**100)
show(time.clock_settime, 0)
`)
}

// TestTimeSleep checks sleep(): its argument and that it waits.
func TestTimeSleep(t *testing.T) {
	checkTimeProgram(t, "UTC", timePrelude+`
for x in [0, 0.0, 1e-9, -1e-9, 0.001, -1, -0.5, float('nan'), float('inf'), float('-inf'),
          'x', None, 2**63, -2**63, False, 1j]:
    if x in (float('inf'), 2**63):
        continue
    show(time.sleep, x)
a = time.monotonic()
time.sleep(0.05)
print(time.monotonic() - a >= 0.05)
show(time.sleep)
show(time.sleep, 1, 2)
`)
}

// TestTimeStrptime checks that strptime() calls _strptime._strptime_time,
// when _strptime can be imported.
func TestTimeStrptime(t *testing.T) {
	out, _ := runTimeProgram(t, timeEnv("UTC"), "import _strptime\nprint('ok')\n")
	if out != "ok\n" {
		t.Skip("_strptime cannot be imported yet")
	}
	checkTimeProgram(t, "UTC", timePrelude+`
show(time.strptime, '2024-03-09 14:05:07', '%Y-%m-%d %H:%M:%S')
show(time.strptime, 'x', '%Y')
show(time.strptime)
`)
}
