//go:build darwin || linux

// Modules/pwdmodule.c: the pwd module of CPython 3.15.3, translated
// function by function. orochi: the password database itself comes from
// pwdmodule_darwin.go (libSystem's getpw*_r) or pwdmodule_linux.go
// (/etc/passwd), each of which has the note of its differences.
//
//   - The reentrant buffers of the getpw*_r calls are Go slices, so
//     ERANGE growth cannot run out of memory (the C module's nomem path).
//   - mkpwent takes the entry as a Go struct; the layout of struct
//     passwd is the platform file's.

package vm

// pwdEntry is a password database entry: the fields of struct passwd
// that mkpwent reads, as Go values.
type pwdEntry struct {
	pwName   string
	pwPasswd string
	pwUid    uint32
	pwGid    uint32
	pwGecos  string
	pwDir    string
	pwShell  string

	// pwNameOnly is set for a line of linux's passwd(5) that is only a name
	// ("+" or "-user", for NIS): the other strings are NULL in C.
	pwNameOnly bool
}

var struct_pwd_type_fields = []PyStructSequence_Field{
	{"pw_name", "user name"},
	{"pw_passwd", "password"},
	{"pw_uid", "user id"},
	{"pw_gid", "group id"},
	{"pw_gecos", "real name"},
	{"pw_dir", "home directory"},
	{"pw_shell", "shell program"},
}

const struct_passwd__doc__ = "pwd.struct_passwd: Results from getpw*() routines.\n" +
	"\n" +
	"This object may be accessed either as a tuple of\n" +
	"  (pw_name,pw_passwd,pw_uid,pw_gid,pw_gecos,pw_dir,pw_shell)\n" +
	"or via the object attributes as named in the above tuple."

var struct_pwd_type_desc = PyStructSequence_Desc{
	"pwd.struct_passwd",
	struct_passwd__doc__,
	struct_pwd_type_fields,
	7,
}

const pwd__doc__ = "This module provides access to the Unix password database.\n" +
	"It is available on all Unix versions.\n" +
	"\n" +
	"Password database entries are reported as 7-tuples containing the following\n" +
	"items from the password database (see `<pwd.h>'), in order:\n" +
	"pw_name, pw_passwd, pw_uid, pw_gid, pw_gecos, pw_dir, pw_shell.\n" +
	"The uid and gid items are integers, all others are strings. An\n" +
	"exception is raised if the entry asked for cannot be found."

// pwdmodulestate is the state of the pwd module (CPython's
// pwdmodulestate): its struct sequence type.
type pwdmodulestate struct {
	StructPwdType *TypeObject
}

// get_pwd_state returns the state of the pwd module module.
func get_pwd_state(module Value) *pwdmodulestate {
	state := PyModule_GetState(nil, module)
	if state == nil {
		return nil
	}
	return state.(*pwdmodulestate)
}

// mkpwent makes the struct_passwd of the entry p (CPython's mkpwent,
// which reads the fields of struct passwd).
func mkpwent(ts *ThreadState, module Value, p *pwdEntry) Value {
	v := PyStructSequence_New(ts, get_pwd_state(module).StructPwdType)
	if v.IsNULL() {
		return NULL
	}

	setIndex := 0

	SET_STRING := func(s string) bool {
		// orochi: a NULL in C, where the Go entry has pwNameOnly.
		item := Py_None
		if setIndex == 0 || !p.pwNameOnly {
			item = PyUnicode_DecodeFSDefault(ts, s)
		}
		if item.IsNULL() {
			return false
		}
		PyStructSequence_SetItem(v, setIndex, item)
		setIndex++
		return true
	}
	SET_RESULT := func(item Value) bool {
		if item.IsNULL() {
			return false
		}
		PyStructSequence_SetItem(v, setIndex, item)
		setIndex++
		return true
	}

	// HAVE_STRUCT_PASSWD_PW_PASSWD and HAVE_STRUCT_PASSWD_PW_GECOS are
	// set on darwin and linux.
	if !SET_STRING(p.pwName) ||
		!SET_STRING(p.pwPasswd) ||
		!SET_RESULT(_PyLong_FromUid(p.pwUid)) ||
		!SET_RESULT(_PyLong_FromGid(p.pwGid)) ||
		!SET_STRING(p.pwGecos) ||
		!SET_STRING(p.pwDir) ||
		!SET_STRING(p.pwShell) {
		return NULL
	}

	return v
}

const pwd_getpwuid__doc__ = "getpwuid($module, uidobj, /)\n" +
	"--\n" +
	"\n" +
	"Return the password database entry for the given numeric user ID.\n" +
	"\n" +
	"See `help(pwd)` for more on password database entries."

// pwd_getpwuid is pwd.getpwuid (METH_O).
func pwd_getpwuid(ts *ThreadState, module, uidobj Value) Value {
	var retval Value
	var uid uint32

	if _Py_Uid_Converter(ts, uidobj, &uid) == 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			PyErr_Format(ts, PyExc_KeyError, "getpwuid(): uid not found")
		}
		return NULL
	}
	// HAVE_GETPWUID_R is set on darwin and linux: the platform files
	// have the reentrant lookups.
	_save := PyEval_SaveThread(ts)
	p, found := posix_getpwuid_r(ts, uid)
	PyEval_RestoreThread(_save)
	if !found {
		uid_obj := _PyLong_FromUid(uid)
		if uid_obj.IsNULL() {
			return NULL
		}
		PyErr_Format(ts, PyExc_KeyError,
			"getpwuid(): uid not found: %S", uid_obj)
		return NULL
	}
	retval = mkpwent(ts, module, p)
	return retval
}

const pwd_getpwnam__doc__ = "getpwnam($module, name, /)\n" +
	"--\n" +
	"\n" +
	"Return the password database entry for the given user name.\n" +
	"\n" +
	"See `help(pwd)` for more on password database entries."

// pwd_getpwnam_impl is the implementation of pwd.getpwnam.
func pwd_getpwnam_impl(ts *ThreadState, module, name Value) Value {
	var retval Value
	var bytes Value
	var nameChars string
	var p *pwdEntry
	var found bool
	var _save *ThreadState

	bytes = PyUnicode_EncodeFSDefault(ts, name)
	if bytes.IsNULL() {
		return NULL
	}
	/* check for embedded null bytes */
	if PyBytes_AsStringAndSize(ts, bytes, &nameChars, nil) == -1 {
		goto out
	}
	// HAVE_GETPWNAM_R is set on darwin and linux.
	_save = PyEval_SaveThread(ts)
	p, found = posix_getpwnam_r(ts, nameChars)
	PyEval_RestoreThread(_save)
	if !found {
		PyErr_Format(ts, PyExc_KeyError,
			"getpwnam(): name not found: %R", name)
		goto out
	}
	retval = mkpwent(ts, module, p)
out:
	return retval
}

// pwd_getpwnam is the clinic wrapper of pwd.getpwnam (METH_O).
func pwd_getpwnam(ts *ThreadState, module, arg Value) Value {
	var returnValue Value
	var name Value

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "getpwnam", "argument", "str", arg)
		goto exit
	}
	name = arg
	returnValue = pwd_getpwnam_impl(ts, module, name)

exit:
	return returnValue
}

const pwd_getpwall__doc__ = "getpwall($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a list of all available password database entries, in arbitrary order.\n" +
	"\n" +
	"See help(pwd) for more on password database entries."

// pwd_getpwall_impl is the implementation of pwd.getpwall
// (HAVE_GETPWENT is set on darwin and linux).
func pwd_getpwall_impl(ts *ThreadState, module Value) Value {
	d := PyList_New(0).value()
	if d.IsNULL() {
		return NULL
	}
	for _, p := range posix_getpwent_all(ts) {
		v := mkpwent(ts, module, p)
		if v.IsNULL() || PyList_Append(ts, d, v) != 0 {
			return NULL
		}
	}
	return d
}

// pwd_getpwall is the clinic wrapper of pwd.getpwall (METH_NOARGS).
func pwd_getpwall(ts *ThreadState, module Value) Value {
	return pwd_getpwall_impl(ts, module)
}

var (
	PWD_GETPWUID_METHODDEF = PyMethodDef{MlName: "getpwuid", MlMeth: methO(pwd_getpwuid),
		MlFlags: METH_O, MlDoc: pwd_getpwuid__doc__}
	PWD_GETPWNAM_METHODDEF = PyMethodDef{MlName: "getpwnam", MlMeth: methO(pwd_getpwnam),
		MlFlags: METH_O, MlDoc: pwd_getpwnam__doc__}
	PWD_GETPWALL_METHODDEF = PyMethodDef{MlName: "getpwall", MlMeth: methNoargs(pwd_getpwall),
		MlFlags: METH_NOARGS, MlDoc: pwd_getpwall__doc__}
)

var pwd_methods = []PyMethodDef{
	PWD_GETPWUID_METHODDEF,
	PWD_GETPWNAM_METHODDEF,
	PWD_GETPWALL_METHODDEF,
}

// pwdmodule_exec is the Py_mod_exec slot of the pwd module.
func pwdmodule_exec(ts *ThreadState, module Value) int {
	state := &pwdmodulestate{}

	state.StructPwdType = PyStructSequence_NewType(ts, &struct_pwd_type_desc)
	if state.StructPwdType == nil {
		return -1
	}
	PyModule_SetState(module, state)
	if PyModule_AddType(ts, module, state.StructPwdType) < 0 {
		return -1
	}
	return 0
}

// pwdmodule is the definition of the pwd module.
var pwdmodule = PyModuleDef{
	MName:    "pwd",
	MDoc:     pwd__doc__,
	MMethods: pwd_methods,
	MExec:    pwdmodule_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_pwd makes the pwd module.
func PyInit_pwd(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &pwdmodule)
}

func init() {
	PyImport_AppendInittab("pwd", PyInit_pwd)
}
