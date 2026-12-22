//go:build darwin || linux

// Modules/grpmodule.c: the grp module of CPython 3.15.3, translated
// function by function. orochi: the group database itself comes from
// grpmodule_darwin.go (libSystem's getgr*_r) or grpmodule_linux.go
// (/etc/group), each of which has the note of its differences.
//
//   - The mutex of the non-reentrant getgr* calls is unneeded: the
//     reentrant forms are the platform's on both, and the getgrent
//     entries are copied into Go values as mkgrent copies them in C.
//   - mkgrent takes the entry as a Go struct; the layout of struct
//     group is the platform file's.

package vm

// grpEntry is a group database entry: the fields of struct group that
// mkgrent reads, as Go values.
type grpEntry struct {
	grName   string
	grPasswd string
	grGid    uint32
	grMem    []string

	// grNameOnly is set for a line of linux's group(5) that is only a name
	// ("+" or "-group", for NIS): gr_passwd is NULL in C.
	grNameOnly bool
}

var struct_group_type_fields = []PyStructSequence_Field{
	{"gr_name", "group name"},
	{"gr_passwd", "password"},
	{"gr_gid", "group id"},
	{"gr_mem", "group members"},
}

const struct_group__doc__ = "grp.struct_group: Results from getgr*() routines.\n" +
	"\n" +
	"This object may be accessed either as a tuple of\n" +
	"  (gr_name,gr_passwd,gr_gid,gr_mem)\n" +
	"or via the object attributes as named in the above tuple.\n"

var struct_group_type_desc = PyStructSequence_Desc{
	"grp.struct_group",
	struct_group__doc__,
	struct_group_type_fields,
	4,
}

// grpmodulestate is the state of the grp module (CPython's
// grpmodulestate): its struct sequence type.
type grpmodulestate struct {
	StructGrpType *TypeObject
}

// get_grp_state returns the state of the grp module module.
func get_grp_state(module Value) *grpmodulestate {
	state := PyModule_GetState(nil, module)
	if state == nil {
		return nil
	}
	return state.(*grpmodulestate)
}

// mkgrent makes the struct_group of the entry p (CPython's mkgrent,
// which reads the fields of struct group).
func mkgrent(ts *ThreadState, module Value, p *grpEntry) Value {
	v := PyStructSequence_New(ts, get_grp_state(module).StructGrpType)
	if v.IsNULL() {
		return NULL
	}

	w := PyList_New(0).value()
	if w.IsNULL() {
		return NULL
	}
	for _, member := range p.grMem {
		x := PyUnicode_DecodeFSDefault(ts, member)
		if x.IsNULL() || PyList_Append(ts, w, x) != 0 {
			return NULL
		}
	}

	setIndex := 0
	SET := func(val Value) {
		PyStructSequence_SetItem(v, setIndex, val)
		setIndex++
	}
	SET(PyUnicode_DecodeFSDefault(ts, p.grName))
	if p.grNameOnly {
		SET(Py_None)
	} else {
		SET(PyUnicode_DecodeFSDefault(ts, p.grPasswd))
	}
	SET(_PyLong_FromGid(p.grGid))
	SET(w)

	if PyErr_Occurred(ts) != nil {
		return NULL
	}

	return v
}

const grp_getgrgid__doc__ = "getgrgid($module, /, id)\n" +
	"--\n" +
	"\n" +
	"Return the group database entry for the given numeric group ID.\n" +
	"\n" +
	"If id is not valid, raise KeyError."

var grp_getgrgid_parser = _PyArg_Parser{
	keywords: []string{"id"},
	fname:    "getgrgid",
}

// grp_getgrgid_impl is the implementation of grp.getgrgid.
func grp_getgrgid_impl(ts *ThreadState, module, id Value) Value {
	var retval Value
	var gid uint32

	if _Py_Gid_Converter(ts, id, &gid) == 0 {
		return NULL
	}
	// HAVE_GETGRGID_R is set on darwin and linux: the platform files
	// have the reentrant lookups.
	_save := PyEval_SaveThread(ts)
	p, found := posix_getgrgid_r(ts, gid)
	PyEval_RestoreThread(_save)
	if !found {
		gidObj := _PyLong_FromGid(gid)
		if gidObj.IsNULL() {
			return NULL
		}
		PyErr_Format(ts, PyExc_KeyError, "getgrgid(): gid not found: %S", gidObj)
		return NULL
	}
	retval = mkgrent(ts, module, p)
	return retval
}

// grp_getgrgid is the clinic wrapper of grp.getgrgid.
func grp_getgrgid(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var returnValue Value
	var argsbuf [1]Value
	nargs := builtinNargs(args, kwnames)
	var id Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &grp_getgrgid_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	id = args[0]
	returnValue = grp_getgrgid_impl(ts, module, id)

exit:
	return returnValue
}

const grp_getgrnam__doc__ = "getgrnam($module, /, name)\n" +
	"--\n" +
	"\n" +
	"Return the group database entry for the given group name.\n" +
	"\n" +
	"If name is not valid, raise KeyError."

var grp_getgrnam_parser = _PyArg_Parser{
	keywords: []string{"name"},
	fname:    "getgrnam",
}

// grp_getgrnam_impl is the implementation of grp.getgrnam.
func grp_getgrnam_impl(ts *ThreadState, module, name Value) Value {
	var retval Value
	var bytes Value
	var nameChars string
	var p *grpEntry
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
	// HAVE_GETGRNAM_R is set on darwin and linux.
	_save = PyEval_SaveThread(ts)
	p, found = posix_getgrnam_r(ts, nameChars)
	PyEval_RestoreThread(_save)
	if !found {
		PyErr_Format(ts, PyExc_KeyError,
			"getgrnam(): name not found: %R", name)
		goto out
	}
	retval = mkgrent(ts, module, p)
out:
	return retval
}

// grp_getgrnam is the clinic wrapper of grp.getgrnam.
func grp_getgrnam(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var returnValue Value
	var argsbuf [1]Value
	nargs := builtinNargs(args, kwnames)
	var name Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &grp_getgrnam_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	name = args[0]
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "getgrnam", "argument 'name'", "str", args[0])
		goto exit
	}
	returnValue = grp_getgrnam_impl(ts, module, name)

exit:
	return returnValue
}

const grp_getgrall__doc__ = "getgrall($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a list of all available group entries, in arbitrary order.\n" +
	"\n" +
	"An entry whose name starts with '+' or '-' represents an instruction\n" +
	"to use YP/NIS and may not be accessible via getgrnam or getgrgid."

// grp_getgrall_impl is the implementation of grp.getgrall.
func grp_getgrall_impl(ts *ThreadState, module Value) Value {
	d := PyList_New(0).value()
	if d.IsNULL() {
		return NULL
	}

	for _, p := range posix_getgrent_all(ts) {
		v := mkgrent(ts, module, p)
		if v.IsNULL() || PyList_Append(ts, d, v) != 0 {
			return NULL
		}
	}

	return d
}

// grp_getgrall is the clinic wrapper of grp.getgrall (METH_NOARGS).
func grp_getgrall(ts *ThreadState, module Value) Value {
	return grp_getgrall_impl(ts, module)
}

var (
	GRP_GETGRGID_METHODDEF = PyMethodDef{MlName: "getgrgid", MlMeth: methFastcallKw(grp_getgrgid),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: grp_getgrgid__doc__}
	GRP_GETGRNAM_METHODDEF = PyMethodDef{MlName: "getgrnam", MlMeth: methFastcallKw(grp_getgrnam),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: grp_getgrnam__doc__}
	GRP_GETGRALL_METHODDEF = PyMethodDef{MlName: "getgrall", MlMeth: methNoargs(grp_getgrall),
		MlFlags: METH_NOARGS, MlDoc: grp_getgrall__doc__}
)

var grp_methods = []PyMethodDef{
	GRP_GETGRGID_METHODDEF,
	GRP_GETGRNAM_METHODDEF,
	GRP_GETGRALL_METHODDEF,
}

const grp__doc__ = "Access to the Unix group database.\n" +
	"\n" +
	"Group entries are reported as 4-tuples containing the following fields\n" +
	"from the group database, in order:\n" +
	"\n" +
	"  gr_name   - name of the group\n" +
	"  gr_passwd - group password (encrypted); often empty\n" +
	"  gr_gid    - numeric ID of the group\n" +
	"  gr_mem    - list of members\n" +
	"\n" +
	"The gid is an integer, name and password are strings.  (Note that most\n" +
	"users are not explicitly listed as members of the groups they are in\n" +
	"according to the password database.  Check both databases to get\n" +
	"complete membership information.)"

// grpmodule_exec is the Py_mod_exec slot of the grp module.
func grpmodule_exec(ts *ThreadState, module Value) int {
	state := &grpmodulestate{}

	state.StructGrpType = PyStructSequence_NewType(ts, &struct_group_type_desc)
	if state.StructGrpType == nil {
		return -1
	}
	PyModule_SetState(module, state)
	if PyModule_AddType(ts, module, state.StructGrpType) < 0 {
		return -1
	}
	return 0
}

// grpmodule is the definition of the grp module.
var grpmodule = PyModuleDef{
	MName:    "grp",
	MDoc:     grp__doc__,
	MMethods: grp_methods,
	MExec:    grpmodule_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_grp makes the grp module.
func PyInit_grp(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &grpmodule)
}

func init() {
	PyImport_AppendInittab("grp", PyInit_grp)
}
