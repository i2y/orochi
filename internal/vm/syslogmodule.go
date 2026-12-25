//go:build darwin || linux

/***********************************************************
Copyright 1994 by Lance Ellinghouse,
Cathedral City, California Republic, United States of America.

                        All Rights Reserved

Permission to use, copy, modify, and distribute this software and its
documentation for any purpose and without fee is hereby granted,
provided that the above copyright notice appear in all copies and that
both that copyright notice and this permission notice appear in
supporting documentation, and that the name of Lance Ellinghouse
not be used in advertising or publicity pertaining to distribution
of the software without specific, written prior permission.

LANCE ELLINGHOUSE DISCLAIMS ALL WARRANTIES WITH REGARD TO
THIS SOFTWARE, INCLUDING ALL IMPLIED WARRANTIES OF MERCHANTABILITY AND
FITNESS, IN NO EVENT SHALL LANCE ELLINGHOUSE BE LIABLE FOR ANY SPECIAL,
INDIRECT OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES WHATSOEVER RESULTING
FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN ACTION OF CONTRACT,
NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF OR IN CONNECTION
WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.

******************************************************************/

/******************************************************************

Revision history:

2010/04/20 (Sean Reifschneider)
  - Use basename(sys.argv[0]) for the default "ident".
  - Arguments to openlog() are now keyword args and are all optional.
  - syslog() calls openlog() if it hasn't already been called.

1998/04/28 (Sean Reifschneider)
  - When facility not specified to syslog() method, use default from openlog()
    (This is how it was claimed to work in the documentation)
  - Potential resource leak of o_ident, now cleaned up in closelog()
  - Minor comment accuracy fix.

95/06/29 (Steve Clift)
  - Changed arg parsing to use PyArg_ParseTuple.
  - Added PyErr_Clear() call(s) where needed.
  - Fix core dumps if user message contains format specifiers.
  - Change openlog arg defaults to match normal syslog behavior.
  - Plug memory leak in openlog().
  - Fix setlogmask() to return previous mask value.

******************************************************************/

// The syslog module: Modules/syslogmodule.c of CPython 3.15.3 with its
// Argument Clinic code (clinic/syslogmodule.c.h).
//
// orochi:
//   - The functions of the C library are the platform files': libSystem's on
//     macOS (syslogmodule_darwin.go), and on linux ones that send the
//     messages to the socket of the system logger (syslogmodule_linux.go).
//     What openlog() and setlogmask() set is the process's in C. It is so
//     here on macOS, where other runs of the process see it; on linux it is
//     the run's. S_log_open is the run's on both.
//   - A sandboxed program cannot use the log of the host: the functions that
//     reach it raise PermissionError.

package vm

import (
	"os"
	"path/filepath"
	"sync"
)

// syslog_state is the state of the module in a run: S_log_open, and the
// state of the C library's functions on linux.
type syslog_state struct {
	mu         sync.Mutex // the critical section of the module
	S_log_open bool
	libc       syslog_libc
}

func syslog_get_state(ts *ThreadState) *syslog_state {
	return &ts.interp.runtime.syslog
}

func syslog_is_main_interpreter(ts *ThreadState) bool {
	return ts.interp == PyInterpreterState_Main(ts.interp.runtime)
}

// The constants of <syslog.h> that both platforms have, whose values are
// those of the BSDs. The numbers of the priorities and the facilities are
// those of RFC 5424 (section 6.2.1).
const (
	LOG_EMERG   = 0
	LOG_ALERT   = 1
	LOG_CRIT    = 2
	LOG_ERR     = 3
	LOG_WARNING = 4
	LOG_NOTICE  = 5
	LOG_INFO    = 6
	LOG_DEBUG   = 7

	LOG_PID    = 0x01
	LOG_CONS   = 0x02
	LOG_ODELAY = 0x04
	LOG_NDELAY = 0x08
	LOG_NOWAIT = 0x10
	LOG_PERROR = 0x20

	LOG_USER = 1 << 3
)

type syslog_constant struct {
	name  string
	value int64
}

var syslog_constants = []syslog_constant{
	/* Priorities */
	{"LOG_EMERG", LOG_EMERG},
	{"LOG_ALERT", LOG_ALERT},
	{"LOG_CRIT", LOG_CRIT},
	{"LOG_ERR", LOG_ERR},
	{"LOG_WARNING", LOG_WARNING},
	{"LOG_NOTICE", LOG_NOTICE},
	{"LOG_INFO", LOG_INFO},
	{"LOG_DEBUG", LOG_DEBUG},

	/* openlog() option flags */
	{"LOG_PID", LOG_PID},
	{"LOG_CONS", LOG_CONS},
	{"LOG_NDELAY", LOG_NDELAY},
	{"LOG_ODELAY", LOG_ODELAY},
	{"LOG_NOWAIT", LOG_NOWAIT},
	{"LOG_PERROR", LOG_PERROR},

	/* Facilities */
	{"LOG_KERN", 0 << 3},
	{"LOG_USER", LOG_USER},
	{"LOG_MAIL", 2 << 3},
	{"LOG_DAEMON", 3 << 3},
	{"LOG_AUTH", 4 << 3},
	{"LOG_LPR", 6 << 3},
	{"LOG_LOCAL0", 16 << 3},
	{"LOG_LOCAL1", 17 << 3},
	{"LOG_LOCAL2", 18 << 3},
	{"LOG_LOCAL3", 19 << 3},
	{"LOG_LOCAL4", 20 << 3},
	{"LOG_LOCAL5", 21 << 3},
	{"LOG_LOCAL6", 22 << 3},
	{"LOG_LOCAL7", 23 << 3},

	{"LOG_SYSLOG", 5 << 3},
	{"LOG_CRON", 9 << 3},
	{"LOG_UUCP", 8 << 3},
	{"LOG_NEWS", 7 << 3},
	{"LOG_AUTHPRIV", 10 << 3},
	{"LOG_FTP", 11 << 3},
}

// syslog_get_argv figures out what to use for as the program "ident" for
// openlog(). This swallows exceptions and continues rather than failing out,
// because the syslog module can still be used because openlog(3) is optional.
func syslog_get_argv(ts *ThreadState) Value {
	var argv Value
	if _PySys_GetOptionalAttrString(ts, "argv", &argv) <= 0 {
		return NULL
	}

	argv_len := PyList_Size(ts, argv)
	if argv_len == -1 {
		PyErr_Clear(ts)
		return NULL
	}
	if argv_len == 0 {
		return NULL
	}

	scriptobj := PyList_GetItemRef(ts, argv, 0)
	if scriptobj.IsNULL() {
		PyErr_Clear(ts)
		return NULL
	}
	if !PyUnicode_Check(scriptobj) {
		return NULL
	}
	scriptlen := PyUnicode_GET_LENGTH(asStr(scriptobj))
	if scriptlen == 0 {
		return NULL
	}

	slash := PyUnicode_FindChar(asStr(scriptobj), SEP, 0, scriptlen, -1)
	if slash != -1 {
		scriptobj = PyUnicode_Substring(asStr(scriptobj), slash+1, scriptlen).value()
	}
	return scriptobj
}

var syslog_openlog_parser = _PyArg_Parser{
	keywords: []string{"ident", "logoption", "facility"},
	fname:    "openlog",
}

func syslog_openlog(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var ident, arg_logopt, arg_facility Value
	if !_PyArg_UnpackKeywordsTo(ts, &syslog_openlog_parser, args, builtinNargs(args, kwnames), nil, kwnames,
		/*minpos*/ 0 /*maxpos*/, 3 /*minkw*/, 0, &ident, &arg_logopt, &arg_facility) {
		return NULL
	}
	logopt, facility := int64(0), int64(LOG_USER)
	if !ident.IsNULL() && !PyUnicode_Check(ident) {
		_PyArg_BadArgument(ts, "openlog", "argument 'ident'", "str", ident)
		return NULL
	}
	if !arg_logopt.IsNULL() {
		logopt = PyLong_AsLong(ts, arg_logopt)
		if logopt == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if !arg_facility.IsNULL() {
		facility = PyLong_AsLong(ts, arg_facility)
		if facility == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	return syslog_openlog_impl(ts, ident, logopt, facility)
}

func syslog_openlog_impl(ts *ThreadState, ident Value, logopt, facility int64) Value {
	// Since the sys.openlog changes the process level state of syslog library,
	// this operation is only allowed for the main interpreter.
	if !syslog_is_main_interpreter(ts) {
		PyErr_SetString(ts, PyExc_RuntimeError, "subinterpreter can't use syslog.openlog()")
		return NULL
	}

	if ident.IsNULL() {
		/* get sys.argv[0] or NULL if we can't for some reason  */
		ident = syslog_get_argv(ts)
		if ident.IsNULL() && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}

	/* If NULL, just let openlog figure it out (probably using C argv[0]). */
	ident_str := ""
	if len(os.Args) > 0 {
		ident_str = filepath.Base(os.Args[0])
	}
	auditIdent := Py_None
	if !ident.IsNULL() {
		var ok bool
		if ident_str, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(ident)); !ok {
			return NULL
		}
		ident_str = ident_str[:strlen(ident_str)]
		auditIdent = ident
	}
	if PySys_Audit(ts, "syslog.openlog", auditIdent, PyLong_FromLong(logopt), PyLong_FromLong(facility)) < 0 {
		return NULL
	}
	if ts.interp.sandbox != nil {
		return sandboxForbid(ts)
	}

	st := syslog_get_state(ts)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.libc.openlog(ident_str, int32(logopt), int32(facility))
	st.S_log_open = true
	return Py_None
}

func syslog_syslog(ts *ThreadState, module Value, args *TupleObject) Value {
	priority := LOG_INFO
	var message string
	switch PyTuple_GET_SIZE(args) {
	case 1:
		if !PyArg_ParseTuple(ts, args, "s:syslog", &message) {
			return NULL
		}
	case 2:
		if !PyArg_ParseTuple(ts, args, "is:syslog", &priority, &message) {
			return NULL
		}
	default:
		PyErr_SetString(ts, PyExc_TypeError, "syslog.syslog requires 1 to 2 arguments")
		return NULL
	}
	return syslog_syslog_impl(ts, int32(priority), message)
}

func syslog_syslog_impl(ts *ThreadState, priority int32, message string) Value {
	if PySys_Audit(ts, "syslog.syslog", PyLong_FromLong(int64(priority)), PyUnicode_FromString(message)) < 0 {
		return NULL
	}
	if ts.interp.sandbox != nil {
		return sandboxForbid(ts)
	}

	/*  if log is not opened, open it now  */
	st := syslog_get_state(ts)
	st.mu.Lock()
	open := st.S_log_open
	st.mu.Unlock()
	if !open {
		if !syslog_is_main_interpreter(ts) {
			PyErr_SetString(ts, PyExc_RuntimeError, "subinterpreter can't use syslog.syslog() "+
				"until the syslog is opened by the main interpreter")
			return NULL
		}
		if syslog_openlog_impl(ts, NULL, 0, LOG_USER).IsNULL() {
			return NULL
		}
	}

	// orochi: C keeps the GIL on macOS, where its syslog() is not
	// thread-safe (gh-98178). The lock is enough.
	save := PyEval_SaveThread(ts)
	with_lock(&st.mu, func() {
		st.libc.syslog(ts.interp.runtime, priority, message)
	})
	PyEval_RestoreThread(save)
	return Py_None
}

func syslog_closelog(ts *ThreadState, module Value) Value {
	// Since the sys.closelog changes the process level state of syslog library,
	// this operation is only allowed for the main interpreter.
	if !syslog_is_main_interpreter(ts) {
		PyErr_SetString(ts, PyExc_RuntimeError, "subinterpreter can't use syslog.closelog()")
		return NULL
	}

	if PySys_Audit(ts, "syslog.closelog") < 0 {
		return NULL
	}

	st := syslog_get_state(ts)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.S_log_open {
		st.S_log_open = false
		st.libc.closelog()
	}
	return Py_None
}

// syslog_long converts the argument of the functions that take a long.
func syslog_long(ts *ThreadState, arg Value) (int64, bool) {
	n := PyLong_AsLong(ts, arg)
	return n, n != -1 || PyErr_Occurred(ts) == nil
}

func syslog_setlogmask(ts *ThreadState, module, arg Value) Value {
	maskpri, ok := syslog_long(ts, arg)
	if !ok {
		return NULL
	}
	if PySys_Audit(ts, "syslog.setlogmask", PyLong_FromLong(maskpri)) < 0 {
		return NULL
	}
	if ts.interp.sandbox != nil {
		return sandboxForbid(ts)
	}
	st := syslog_get_state(ts)
	st.mu.Lock()
	defer st.mu.Unlock()
	return PyLong_FromLong(int64(st.libc.setlogmask(int32(maskpri))))
}

// syslog_LOG_MASK is the macro LOG_MASK(pri), (1 << (pri)). orochi: C does
// not define the shift of an int by 32 and more; the processors use the
// lowest 5 bits of the count, and so does this.
func syslog_LOG_MASK(ts *ThreadState, module, arg Value) Value {
	pri, ok := syslog_long(ts, arg)
	if !ok {
		return NULL
	}
	return PyLong_FromLong(int64(int32(1) << (pri & 31)))
}

// syslog_LOG_UPTO is the macro LOG_UPTO(pri), ((1 << ((pri)+1)) - 1).
func syslog_LOG_UPTO(ts *ThreadState, module, arg Value) Value {
	pri, ok := syslog_long(ts, arg)
	if !ok {
		return NULL
	}
	return PyLong_FromLong(int64(int32(1)<<((pri+1)&31) - 1))
}

/* List of functions defined in the module */

var syslog_methods = []PyMethodDef{
	{MlName: "openlog", MlMeth: methFastcallKw(syslog_openlog), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "openlog($module, /, ident=<unrepresentable>, logoption=0,\n" +
			"        facility=LOG_USER)\n" +
			"--\n" +
			"\n" +
			"Set logging options of subsequent syslog() calls."},
	{MlName: "closelog", MlMeth: methNoargs(syslog_closelog), MlFlags: METH_NOARGS,
		MlDoc: "closelog($module, /)\n" +
			"--\n" +
			"\n" +
			"Reset the syslog module values and call the system library closelog()."},
	{MlName: "syslog", MlMeth: methVarargs(syslog_syslog), MlFlags: METH_VARARGS,
		MlDoc: "syslog([priority=LOG_INFO,] message)\n" +
			"Send the string message to the system logger."},
	{MlName: "setlogmask", MlMeth: methO(syslog_setlogmask), MlFlags: METH_O,
		MlDoc: "setlogmask($module, maskpri, /)\n" +
			"--\n" +
			"\n" +
			"Set the priority mask to maskpri and return the previous mask value."},
	{MlName: "LOG_MASK", MlMeth: methO(syslog_LOG_MASK), MlFlags: METH_O,
		MlDoc: "LOG_MASK($module, pri, /)\n" +
			"--\n" +
			"\n" +
			"Calculates the mask for the individual priority pri."},
	{MlName: "LOG_UPTO", MlMeth: methO(syslog_LOG_UPTO), MlFlags: METH_O,
		MlDoc: "LOG_UPTO($module, pri, /)\n" +
			"--\n" +
			"\n" +
			"Calculates the mask for all priorities up to and including pri."},
}

func syslog_exec(ts *ThreadState, module Value) int {
	for _, c := range append(syslog_constants[:len(syslog_constants):len(syslog_constants)], syslog_platform_constants...) {
		if PyModule_AddIntConstant(ts, module, c.name, c.value) < 0 {
			return -1
		}
	}
	return 0
}

var syslogmodule = PyModuleDef{
	MName:    "syslog",
	MMethods: syslog_methods,
	MExec:    syslog_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_syslog makes the syslog module.
func PyInit_syslog(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &syslogmodule)
}

func init() {
	PyImport_AppendInittab("syslog", PyInit_syslog)
}
