//go:build darwin || linux

package vm

import (
	"bytes"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// timeOsShim is the os module of the orochi run of TestTimeTzsetChanges:
// os.environ's assignments and deletions reach the interpreter's
// environment through _timetest_setenv and _timetest_unsetenv, as the posix
// module's putenv and unsetenv do (the os module cannot be imported yet).
const timeOsShim = `
import sys
class _Environ(dict):
    def __setitem__(self, key, value):
        _timetest_setenv(key, value)
        dict.__setitem__(self, key, value)
    def __delitem__(self, key):
        _timetest_unsetenv(key)
        dict.__delitem__(self, key)
_os = type(sys)('os')
_os.environ = _Environ()
sys.modules['os'] = _os
del _os, _Environ, sys
`

// TestTimeTzsetChanges checks tzset() and the local time when TZ changes
// during the run: to zone files, POSIX rules, "" and unset, with and without
// tzset() (localtime() reads TZ again itself; time.tzname does not change
// until tzset()).
func TestTimeTzsetChanges(t *testing.T) {
	timeDarwinOnly(t)
	src := timePrelude + `
import os
def mk(s):
    try:
        return time.mktime(s)
    except Exception as e:
        return type(e).__name__
def show_tz():
    print(time.tzname, time.timezone, time.altzone, time.daylight)
    for x in [0, 1710052200, 1730611800, 2**33, 4e9, -2**33]:
        try:
            s = time.localtime(x)
        except Exception as e:
            print(x, type(e).__name__, e)
            continue
        print(x, s, s.tm_zone, s.tm_gmtoff, time.strftime('%Z %z', s),
              time.strftime('%Z %z', tuple(s)), mk(s))
for tz in ['America/New_York', '', 'UTC', 'Asia/Tokyo', 'EST5EDT', '',
           'Australia/Lord_Howe', 'XYZ-3', None, 'Europe/London', ':Asia/Tokyo',
           'Nonexistent/Zone', 'America/New_York']:
    if tz is None:
        del os.environ['TZ']
    else:
        os.environ['TZ'] = tz
    print(repr(tz), 'before tzset')
    show_tz()
    time.tzset()
    print(repr(tz), 'after tzset')
    show_tz()
`
	env := timeEnv("Europe/Moscow")
	cmd := cpytest.Child(t, cpython(t), "-P", "-s", "-B", "-c", src)
	cmd.Env = env
	var wantOut, wantErr bytes.Buffer
	cmd.Stdout = &wantOut
	cmd.Stderr = &wantErr
	if err := cmd.Run(); err != nil {
		t.Fatalf("python3: %v\n%s", err, wantErr.String())
	}
	setup := func(ts *ThreadState) {
		setenv := PyCFunction_NewEx(&PyMethodDef{MlName: "_timetest_setenv",
			MlMeth: methVarargs(func(ts *ThreadState, self Value, args *TupleObject) Value {
				var name, value string
				if !PyArg_ParseTuple(ts, args, "ss", &name, &value) {
					return NULL
				}
				if posix_setenv(ts, name, value) != 0 {
					return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
				}
				return Py_None
			}), MlFlags: METH_VARARGS}, NULL, NULL)
		unsetenv := PyCFunction_NewEx(&PyMethodDef{MlName: "_timetest_unsetenv",
			MlMeth: methVarargs(func(ts *ThreadState, self Value, args *TupleObject) Value {
				var name string
				if !PyArg_ParseTuple(ts, args, "s", &name) {
					return NULL
				}
				if posix_unsetenv(ts, name) != 0 {
					return PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
				}
				return Py_None
			}), MlFlags: METH_VARARGS}, NULL, NULL)
		builtins := PyEval_GetBuiltins(ts)
		if setenv.IsNULL() || unsetenv.IsNULL() ||
			PyDict_SetItemString(ts, builtins, "_timetest_setenv", setenv) < 0 ||
			PyDict_SetItemString(ts, builtins, "_timetest_unsetenv", unsetenv) < 0 ||
			PyRun_SimpleStringFlags(ts, []byte(timeOsShim), nil) != 0 {
			t.Errorf("setup: %s", formatExceptionForPanic(ts))
		}
	}
	gotOut, gotErr := runTimeProgramWith(t, env, setup, src)
	if gotOut != wantOut.String() {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut.String()))
	}
	if gotErr != wantErr.String() {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr.String()))
	}
}

// TestSandboxClocks checks that the clocks of a sandbox are those that the
// module has names for: on Linux a number can name the clock of a process or
// of a descriptor.
func TestSandboxClocks(t *testing.T) {
	for _, c := range time_clock_macros {
		if !sandbox_clock_known(int32(c.value)) {
			t.Errorf("%s is refused", c.name)
		}
	}
	for _, pid := range []int32{1, 2, 4711} {
		for typ := range int32(4) { // the kinds of clocks, one of them for descriptors
			if id := ^pid<<3 | typ; sandbox_clock_known(id) {
				t.Errorf("the clock %d of process or descriptor %d is allowed", typ, pid)
			}
		}
	}
	if sandbox_clock_known(12345) || sandbox_clock_known(-1) {
		t.Error("an unknown clock is allowed")
	}
}
