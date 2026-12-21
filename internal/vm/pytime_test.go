package vm

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
)

// pytimeArg is an argument of a pytime test case: an int (decimal
// digits), a float (strconv's format), a str or None.
type pytimeArg struct {
	Kind string `json:"kind"`
	V    string `json:"v"`
}

// pytimeCase is a call of a function of _testinternalcapi (or _testcapi)
// that tests Python/pytime.c.
type pytimeCase struct {
	Func  string    `json:"func"`
	Arg   pytimeArg `json:"arg"`
	Round int       `json:"round"` // -1: the function takes no rounding mode
}

// pytimeCPythonScript runs the cases of the JSON list that follows it and
// prints one line per case: the result (the items of a tuple separated by
// commas) or the exception's type and message.
const pytimeCPythonScript = `
import json, _testinternalcapi, _testcapi
def arg(a):
    k, v = a['kind'], a['v']
    if k == 'int': return int(v)
    if k == 'float': return float(v)
    if k == 'str': return v
    return None
for c in json.loads(CASES):
    f = getattr(_testinternalcapi, c['func'], None) or getattr(_testcapi, c['func'])
    args = (arg(c['arg']),) if c['round'] < 0 else (arg(c['arg']), c['round'])
    try:
        r = f(*args)
    except Exception as e:
        print('%s: %s' % (type(e).__name__, e))
        continue
    if isinstance(r, tuple):
        print(','.join(repr(x) for x in r))
    else:
        print(repr(r))
`

func pytimeInts(vals ...string) []pytimeArg {
	var args []pytimeArg
	for _, v := range vals {
		args = append(args, pytimeArg{"int", v})
	}
	return args
}

func pytimeFloats(vals ...float64) []pytimeArg {
	var args []pytimeArg
	for _, v := range vals {
		args = append(args, pytimeArg{"float", strconv.FormatFloat(v, 'g', -1, 64)})
	}
	return args
}

// TestPyTimeConversions compares the conversions of pytime.go with
// CPython 3.15's, through the functions of _testinternalcapi that call
// them. 3.15 reordered the type checks of _PyTime_ObjectToTime_t and
// pytime_object_to_denominator and reworded the overflow error.
func TestPyTimeConversions(t *testing.T) {
	ns := pytimeInts("0", "1", "-1", "499", "500", "501", "-499", "-500",
		"-501", "999", "1000", "1001", "-999", "-1000", "-1001", "1499",
		"1500", "1501", "-1500", "2500", "-2500", "499999", "500000",
		"500001", "-500000", "1500000", "-1500000", "2500000", "-2500000",
		"999999999", "1000000000", "-1000000000", "1000000001",
		"-1000000001", "1500000000", "-1500000000", "9223372036854775807",
		"-9223372036854775808", "9223372036854775808",
		"-9223372036854775809", "4611686018427387904",
		"-4611686018427387904", "123456789123456789",
		"-123456789123456789", "9223372036854775000",
		"-9223372036854775000")
	ns = append(ns, pytimeArg{"float", "1"}, pytimeArg{"str", "abc"})

	secs := pytimeInts("0", "1", "-1", "8589934592", "-8589934592",
		"9223372036", "9223372037", "-9223372036", "-9223372037",
		"9223372036854775807", "-9223372036854775808",
		"9223372036854775808", "-9223372036854775809",
		"1267650600228229401496703205376")
	secs = append(secs, pytimeFloats(0, math.Copysign(0, -1), 1e-9, -1e-9,
		0.5e-9, -0.5e-9, 1.5e-9, -1.5e-9, 2.5e-9, -2.5e-9, 1e-6, -1e-6,
		0.5e-6, -0.5e-6, 1.5e-6, -1.5e-6, 1.1, -1.1, 1.2, -1.2, 2.5, -2.5,
		0.5, -0.5, 1.5, -1.5, 123.456789123, -123.456789123,
		9223372036.854775, -9223372036.854775, 9223372037, -9223372037,
		1e19, -1e19, 9.2233720368547758e18, -9.2233720368547758e18,
		9.223372036854775e18, -9.223372036854775e18, 1e300, -1e300,
		math.Inf(1), math.Inf(-1), math.NaN(), 0.9999999999, -0.9999999999,
		1e-10, -1e-10, 4.9999999999e-7, 5e-7)...)
	secs = append(secs, pytimeArg{"str", "abc"}, pytimeArg{"none", ""})

	var cases []pytimeCase
	for round := 0; round <= 3; round++ {
		for _, a := range secs {
			for _, f := range []string{"_PyTime_FromSecondsObject",
				"_PyTime_ObjectToTime_t", "_PyTime_ObjectToTimeval",
				"_PyTime_ObjectToTimespec"} {
				cases = append(cases, pytimeCase{f, a, round})
			}
		}
		for _, a := range ns {
			for _, f := range []string{"_PyTime_AsTimeval",
				"_PyTime_AsTimeval_clamp", "_PyTime_AsMilliseconds",
				"_PyTime_AsMicroseconds"} {
				cases = append(cases, pytimeCase{f, a, round})
			}
		}
	}
	for _, a := range ns {
		for _, f := range []string{"_PyTime_AsTimespec",
			"_PyTime_AsTimespec_clamp", "PyTime_AsSecondsDouble"} {
			if f == "PyTime_AsSecondsDouble" && a.Kind != "int" {
				continue
			}
			cases = append(cases, pytimeCase{f, a, -1})
		}
	}
	for _, a := range pytimeInts("0", "1", "-1", "2147483647", "-2147483648") {
		cases = append(cases, pytimeCase{"_PyTime_FromSeconds", a, -1})
	}

	want := runCPython315Chunked(t, len(cases), func(lo, hi int) string {
		js, err := json.Marshal(cases[lo:hi])
		if err != nil {
			t.Fatal(err)
		}
		return "CASES = r'''" + string(js) + "'''\n" + pytimeCPythonScript
	})
	if len(want) != len(cases) {
		t.Fatalf("CPython printed %d lines for %d cases", len(want), len(cases))
	}

	ts := newTestThreadState(t)
	for i, c := range cases {
		got := pytimeRun(t, ts, c)
		if got != want[i] {
			t.Errorf("%s(%s %s, %d) = %s, CPython: %s", c.Func, c.Arg.Kind, c.Arg.V, c.Round, got, want[i])
		}
	}
}

// pytimeValue returns the Python object of a.
func pytimeValue(t *testing.T, ts *ThreadState, a pytimeArg) Value {
	switch a.Kind {
	case "int":
		v, _ := PyLong_FromString(ts, a.V, 10)
		return mustOK(t, ts, v)
	case "float":
		f, err := strconv.ParseFloat(a.V, 64)
		if err != nil {
			t.Fatal(err)
		}
		return PyFloat_FromDouble(f)
	case "str":
		return PyUnicode_FromString(a.V)
	}
	return Py_None
}

// pytimeRun runs c as _testinternalcapi does and returns the line that
// pytimeCPythonScript prints for it.
func pytimeRun(t *testing.T, ts *ThreadState, c pytimeCase) string {
	obj := pytimeValue(t, ts, c.Arg)
	round := _PyTime_round_t(c.Round)
	fail := func() string {
		exc := PyErr_GetRaisedException(ts)
		if exc.IsNULL() {
			t.Fatalf("%s: failure without an exception", c.Func)
		}
		return Py_TYPE(exc).TpName + ": " + asStr(mustOK(t, ts, PyObject_Str(ts, exc))).goString()
	}
	// 3.15's _testinternalcapi converts with PyLong_AsInt64 where
	// 3.14's used _PyTime_FromLong.
	fromLong := func(tp *PyTime_t) bool {
		return PyLong_AsInt64(ts, obj, (*int64)(tp)) == 0
	}
	floatRepr := func(f float64) string {
		return asStr(mustOK(t, ts, PyObject_Repr(ts, PyFloat_FromDouble(f)))).goString()
	}
	var tp PyTime_t
	switch c.Func {
	case "_PyTime_FromSeconds":
		n, err := strconv.ParseInt(c.Arg.V, 10, 32)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(_PyTime_FromSeconds(int32(n)))
	case "_PyTime_FromSecondsObject":
		if _PyTime_FromSecondsObject(ts, &tp, obj, round) == -1 {
			return fail()
		}
		return fmt.Sprint(tp)
	case "_PyTime_ObjectToTime_t":
		var sec time_t
		if _PyTime_ObjectToTime_t(ts, obj, &sec, round) == -1 {
			return fail()
		}
		return fmt.Sprint(sec)
	case "_PyTime_ObjectToTimeval", "_PyTime_ObjectToTimespec":
		var sec time_t
		var sub int64
		var r int
		if c.Func == "_PyTime_ObjectToTimeval" {
			r = _PyTime_ObjectToTimeval(ts, obj, &sec, &sub, round)
		} else {
			r = _PyTime_ObjectToTimespec(ts, obj, &sec, &sub, round)
		}
		if r == -1 {
			return fail()
		}
		return fmt.Sprintf("%d,%d", sec, sub)
	case "_PyTime_AsTimeval", "_PyTime_AsTimeval_clamp":
		if !fromLong(&tp) {
			return fail()
		}
		var tv timeval
		if c.Func == "_PyTime_AsTimeval" {
			if _PyTime_AsTimeval(ts, tp, &tv, round) < 0 {
				return fail()
			}
		} else {
			_PyTime_AsTimeval_clamp(tp, &tv, round)
		}
		return fmt.Sprintf("%d,%d", tv.tv_sec, tv.tv_usec)
	case "_PyTime_AsTimespec", "_PyTime_AsTimespec_clamp":
		if !fromLong(&tp) {
			return fail()
		}
		var tsp timespec
		if c.Func == "_PyTime_AsTimespec" {
			if _PyTime_AsTimespec(ts, tp, &tsp) == -1 {
				return fail()
			}
		} else {
			_PyTime_AsTimespec_clamp(tp, &tsp)
		}
		return fmt.Sprintf("%d,%d", tsp.tv_sec, tsp.tv_nsec)
	case "_PyTime_AsMilliseconds", "_PyTime_AsMicroseconds":
		// _testinternalcapi converts the time before checking the
		// rounding mode.
		if !fromLong(&tp) {
			return fail()
		}
		if c.Func == "_PyTime_AsMilliseconds" {
			return fmt.Sprint(_PyTime_AsMilliseconds(tp, round))
		}
		return fmt.Sprint(_PyTime_AsMicroseconds(tp, round))
	case "PyTime_AsSecondsDouble":
		// _testcapi converts the int with PyLong_AsLongLong.
		n := PyLong_AsLongLong(ts, obj)
		if n == -1 && PyErr_Occurred(ts) != nil {
			return fail()
		}
		return floatRepr(PyTime_AsSecondsDouble(n))
	}
	t.Fatalf("unknown function %s", c.Func)
	return ""
}

// TestPyTimeClocks compares the clocks of pytime.go with CPython's: the
// information of time.get_clock_info, and readings, which must bracket
// CPython's (the clocks are the system's).
func TestPyTimeClocks(t *testing.T) {
	ts := newTestThreadState(t)
	var mono0, time0 PyTime_t
	var monoInfo, timeInfo _Py_clock_info_t
	if _PyTime_MonotonicWithInfo(ts, &mono0, &monoInfo) < 0 || _PyTime_TimeWithInfo(ts, &time0, &timeInfo) < 0 {
		t.Fatal("a clock failed")
	}
	out := runCPython(t, `
import time
for name in ('monotonic', 'perf_counter', 'time'):
    i = time.get_clock_info(name)
    print(name, i.implementation, i.monotonic, i.adjustable, repr(i.resolution))
print(time.monotonic_ns(), time.time_ns())
`)
	var mono1, time1, perf1 PyTime_t
	if PyTime_Monotonic(ts, &mono1) < 0 || PyTime_Time(ts, &time1) < 0 || PyTime_PerfCounter(ts, &perf1) < 0 {
		t.Fatal("a clock failed")
	}
	var perfInfo _Py_clock_info_t
	var perf0 PyTime_t
	if _PyTime_PerfCounterWithInfo(ts, &perf0, &perfInfo) < 0 {
		t.Fatal("perf_counter failed")
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	info := func(name string, i _Py_clock_info_t) string {
		pybool := map[bool]string{false: "False", true: "True"}
		return fmt.Sprintf("%s %s %s %s %s", name, i.implementation, pybool[i.monotonic != 0], pybool[i.adjustable != 0],
			asStr(mustOK(t, ts, PyObject_Repr(ts, PyFloat_FromDouble(i.resolution)))).goString())
	}
	for i, got := range []string{info("monotonic", monoInfo), info("perf_counter", perfInfo), info("time", timeInfo)} {
		if got != lines[i] {
			t.Errorf("clock info: %s, CPython: %s", got, lines[i])
		}
	}
	var cmono, ctime int64
	if _, err := fmt.Sscan(lines[3], &cmono, &ctime); err != nil {
		t.Fatal(err)
	}
	if !(mono0 <= cmono && cmono <= mono1) {
		t.Errorf("CPython's monotonic clock %d is not between %d and %d", cmono, mono0, mono1)
	}
	if !(time0 <= ctime && ctime <= time1) {
		t.Errorf("CPython's system clock %d is not between %d and %d", ctime, time0, time1)
	}

	var raw PyTime_t
	if PyTime_MonotonicRaw(&raw) < 0 || raw < mono1 {
		t.Errorf("PyTime_MonotonicRaw went back: %d < %d", raw, mono1)
	}
	if PyTime_TimeRaw(&raw) < 0 || PyTime_PerfCounterRaw(&raw) < 0 {
		t.Error("a raw clock failed")
	}
	deadline := _PyDeadline_Init(_PyTime_FromSeconds(10))
	if left := _PyDeadline_Get(deadline); left <= 0 || left > _PyTime_FromSeconds(10) {
		t.Errorf("_PyDeadline_Get = %d", left)
	}
}

// TestPyTimeBrokenDown compares _PyTime_localtime and _PyTime_gmtime with
// time.localtime and time.gmtime of CPython, which call them.
func TestPyTimeBrokenDown(t *testing.T) {
	ts := newTestThreadState(t)
	stamps := []time_t{0, 1, -1, 86399, 951782400, 1700000000, -2208988800,
		253402300799, 32503680000, -62135596800, 1 << 40, -(1 << 40), 1 << 56,
		-(1 << 56), 1 << 62, -(1 << 62)}
	var src strings.Builder
	src.WriteString("import time\nfor t in (")
	for _, s := range stamps {
		fmt.Fprintf(&src, "%d, ", s)
	}
	src.WriteString(`):
    for f in (time.gmtime, time.localtime):
        try:
            r = f(t)
        except Exception as e:
            print('%s: %s' % (type(e).__name__, e))
            continue
        print(tuple(r)[:9], r.tm_zone, r.tm_gmtoff)
`)
	want := strings.Split(strings.TrimSpace(runCPython(t, src.String())), "\n")
	i := 0
	for _, s := range stamps {
		for _, f := range []func(*ThreadState, time_t, *tm) int{_PyTime_gmtime, _PyTime_localtime} {
			var p tm
			var got string
			if f(ts, s, &p) < 0 {
				exc := PyErr_GetRaisedException(ts)
				got = Py_TYPE(exc).TpName + ": " + asStr(mustOK(t, ts, PyObject_Str(ts, exc))).goString()
			} else {
				got = fmt.Sprintf("(%d, %d, %d, %d, %d, %d, %d, %d, %d) %s %d",
					int64(p.tm_year)+1900, p.tm_mon+1, p.tm_mday, p.tm_hour, p.tm_min, p.tm_sec,
					(p.tm_wday+6)%7, p.tm_yday+1, p.tm_isdst, p.tm_zone, p.tm_gmtoff)
			}
			if got != want[i] {
				t.Errorf("broken-down time of %d: %s, CPython: %s", s, got, want[i])
			}
			i++
		}
	}
}
