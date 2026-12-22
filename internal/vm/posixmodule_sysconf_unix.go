//go:build darwin || linux

// os.sysconf and its name table of Modules/posixmodule.c and
// Modules/clinic/posixmodule.c.h.

package vm

import (
	"slices"

	"golang.org/x/sys/unix"
)

// constdef is an entry of posixmodule.c's configuration-name tables.
type constdef struct {
	name  string
	value int
}

// conv_confname converts a configuration name or integer, as
// posixmodule.c's conv_confname does.
func conv_confname(ts *ThreadState, module Value, arg Value, tablename string) (int, bool) {
	if PyUnicode_Check(arg) {
		table := PyObject_GetAttrString(ts, module, tablename)
		if table.IsNULL() {
			return 0, false
		}
		item := PyObject_GetItem(ts, table, arg)
		if item.IsNULL() {
			// The missing key's KeyError is replaced by this ValueError.
			PyErr_Clear(ts)
			PyErr_SetString(ts, PyExc_ValueError, "unrecognized configuration name")
			return 0, false
		}
		arg = item
	}

	if !PyIndex_Check(arg) {
		PyErr_SetString(ts, PyExc_TypeError, "configuration names must be strings or integers")
		return 0, false
	}
	value := PyLong_AsInt(ts, arg)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return 0, false
	}
	return value, true
}

// sandbox_denies_confname reports whether name is in none of the entries of
// table, one of the module's tables. In a sandbox the system is not asked for
// such a name, and the error is the one that it gives (EINVAL). The dict of
// the module that has the names is the code's to change.
func sandbox_denies_confname(ts *ThreadState, table []constdef, name int) bool {
	return ts.interp.sandbox != nil && !slices.ContainsFunc(table, func(c constdef) bool { return c.value == name })
}

const os_sysconf__doc__ = "sysconf($module, name, /)\n--\n\nReturn an integer-valued system configuration variable."

var OS_SYSCONF_METHODDEF = PyMethodDef{MlName: "sysconf", MlMeth: methO(os_sysconf), MlFlags: METH_O, MlDoc: os_sysconf__doc__}

// os_sysconf_impl is os.sysconf.
func os_sysconf_impl(ts *ThreadState, module Value, name int) int64 {
	if sandbox_denies_confname(ts, posix_constants_sysconf, name) {
		ts.errno = int(unix.EINVAL)
		posix_error(ts)
		return -1
	}
	value, errno := posix_sysconf(name)
	if value == -1 && errno != 0 {
		ts.errno = errno
		posix_error(ts)
		return -1
	}
	return value
}

// os_sysconf is os.sysconf's Argument Clinic wrapper.
func os_sysconf(ts *ThreadState, module Value, arg Value) Value {
	name, ok := conv_confname(ts, module, arg, "sysconf_names")
	if !ok {
		return NULL
	}
	value := os_sysconf_impl(ts, module, name)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLong(value)
}

// setup_confname_table makes one of posixmodule.c's configuration-name
// tables and adds it to module.
func setup_confname_table(ts *ThreadState, table []constdef, tablename string, module Value) int {
	d := PyDict_New()
	if d.IsNULL() {
		return -1
	}
	for _, entry := range table {
		o := PyLong_FromLong(int64(entry.value))
		if o.IsNULL() || PyDict_SetItemString(ts, d, entry.name, o) == -1 {
			return -1
		}
	}
	return PyModule_Add(ts, module, tablename, d)
}
