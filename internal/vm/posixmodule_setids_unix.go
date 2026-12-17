//go:build darwin || linux

// os.setreuid, os.setregid and os.setgroups of Modules/posixmodule.c and
// Modules/clinic/posixmodule.c.h. They are in this file because the main
// posixmodule.c translation is split by subsystem; subprocess also uses
// the presence of these functions to decide whether its user, group and
// extra_groups parameters are supported.

package vm

import "golang.org/x/sys/unix"

// os_setreuid_impl is os.setreuid (HAVE_SETREUID).
func os_setreuid_impl(ts *ThreadState, module Value, ruid uint32, euid uint32) Value {
	if ts.interp.sandbox != nil {
		// orochi: the ids are the whole process's (sandbox.go).
		return sandboxForbid(ts)
	}
	if posix_result(ts, unix.Setreuid(int(ruid), int(euid))) < 0 {
		return posix_error(ts)
	}
	return Py_None
}

const os_setreuid__doc__ = "setreuid($module, ruid, euid, /)\n" +
	"--\n" +
	"\n" +
	"Set the current process's real and effective user ids."

// os_setreuid is the clinic wrapper of setreuid (METH_FASTCALL).
func os_setreuid(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "setreuid", len(args), 2, 2) {
		return NULL
	}
	var ruid uint32
	if _Py_Uid_Converter(ts, args[0], &ruid) == 0 {
		return NULL
	}
	var euid uint32
	if _Py_Uid_Converter(ts, args[1], &euid) == 0 {
		return NULL
	}
	return os_setreuid_impl(ts, module, ruid, euid)
}

var OS_SETREUID_METHODDEF = PyMethodDef{MlName: "setreuid", MlMeth: methFastcall(os_setreuid), MlFlags: METH_FASTCALL, MlDoc: os_setreuid__doc__}

// os_setregid_impl is os.setregid (HAVE_SETREGID).
func os_setregid_impl(ts *ThreadState, module Value, rgid uint32, egid uint32) Value {
	if ts.interp.sandbox != nil {
		// orochi: the ids are the whole process's (sandbox.go).
		return sandboxForbid(ts)
	}
	if posix_result(ts, unix.Setregid(int(rgid), int(egid))) < 0 {
		return posix_error(ts)
	}
	return Py_None
}

const os_setregid__doc__ = "setregid($module, rgid, egid, /)\n" +
	"--\n" +
	"\n" +
	"Set the current process's real and effective group ids."

// os_setregid is the clinic wrapper of setregid (METH_FASTCALL).
func os_setregid(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "setregid", len(args), 2, 2) {
		return NULL
	}
	var rgid uint32
	if _Py_Gid_Converter(ts, args[0], &rgid) == 0 {
		return NULL
	}
	var egid uint32
	if _Py_Gid_Converter(ts, args[1], &egid) == 0 {
		return NULL
	}
	return os_setregid_impl(ts, module, rgid, egid)
}

var OS_SETREGID_METHODDEF = PyMethodDef{MlName: "setregid", MlMeth: methFastcall(os_setregid), MlFlags: METH_FASTCALL, MlDoc: os_setregid__doc__}

const os_setgroups__doc__ = "setgroups($module, groups, /)\n" +
	"--\n" +
	"\n" +
	"Set the groups of the current process to list."

// os_setgroups is os.setgroups (HAVE_SETGROUPS, METH_O).
func os_setgroups(ts *ThreadState, module Value, groups Value) Value {
	if !PySequence_Check(groups) {
		PyErr_SetString(ts, PyExc_TypeError, "setgroups argument must be a sequence")
		return NULL
	}
	length := PySequence_Size(ts, groups)
	if length < 0 {
		return NULL
	}
	if length > posixsubprocess_MAX_GROUPS {
		PyErr_SetString(ts, PyExc_ValueError, "too many groups")
		return NULL
	}

	grouplist := make([]uint32, length)
	for i := 0; i < length; i++ {
		elem := PySequence_GetItem(ts, groups, i)
		if elem.IsNULL() {
			return NULL
		}
		if !PyIndex_Check(elem) {
			PyErr_SetString(ts, PyExc_TypeError, "groups must be integers")
			return NULL
		}
		if _Py_Gid_Converter(ts, elem, &grouplist[i]) == 0 {
			return NULL
		}
	}

	if ts.interp.sandbox != nil {
		// orochi: the groups are the whole process's (sandbox.go).
		return sandboxForbid(ts)
	}
	if posix_result(ts, posixSetgroups(grouplist)) < 0 {
		return posix_error(ts)
	}
	return Py_None
}

var OS_SETGROUPS_METHODDEF = PyMethodDef{MlName: "setgroups", MlMeth: methO(os_setgroups), MlFlags: METH_O, MlDoc: os_setgroups__doc__}
