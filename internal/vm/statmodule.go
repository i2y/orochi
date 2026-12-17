// Translates Modules/_stat.c of CPython 3.14.6: the _stat module, the
// constants and functions of <sys/stat.h> that the stat module imports.
//
// orochi: the values of the macros of <sys/stat.h> (and of <windows.h> for
// the FILE_ATTRIBUTE_* and IO_REPARSE_TAG_* constants) are those of each
// platform's headers, in statmodule_darwin.go, statmodule_windows.go and
// statmodule_other.go (those of linux), with _stat.c's defaults where a
// header does not define a macro; mode_t is as wide as the platform's.

package vm

/* stat.h interface
 *
 * The module defines all S_IF*, S_I*, UF_*, SF_* and ST_* constants to
 * sensible default values as well as defines S_IS*() macros in order to keep
 * backward compatibility with the old stat.py module.
 *
 * New constants and macros such as S_IFDOOR / S_ISDOOR() are always defined
 * as int 0.
 *
 * NOTE: POSIX only defines the values of the S_I* permission bits.
 *
 */

/* From Python's stat.py */
// S_IMODE is the mask of the permission bits (_stat.c's default: no
// header defines it).
const S_IMODE = 0o7777

/* S_IFXXX constants (file types)
 *
 * Only the names are defined by POSIX but not their value. All common file
 * types seems to have the same numeric value on all platforms, though.
 *
 * fileutils.h guarantees S_IFMT, S_IFDIR, S_IFCHR, S_IFREG and S_IFLNK
 */

/* S_ISXXX()
 * fileutils.h defines S_ISDIR(), S_ISREG() and S_ISCHR()
 */

// S_ISDIR reports whether mode is a directory's.
func S_ISDIR(mode mode_t) bool { return mode&S_IFMT == S_IFDIR }

// S_ISCHR reports whether mode is a character device's.
func S_ISCHR(mode mode_t) bool { return mode&S_IFMT == S_IFCHR }

// S_ISBLK reports whether mode is a block device's.
func S_ISBLK(mode mode_t) bool { return mode&S_IFMT == S_IFBLK }

// S_ISREG reports whether mode is a regular file's.
func S_ISREG(mode mode_t) bool { return mode&S_IFMT == S_IFREG }

// S_ISFIFO reports whether mode is a FIFO's.
func S_ISFIFO(mode mode_t) bool { return mode&S_IFMT == S_IFIFO }

// S_ISLNK reports whether mode is a symbolic link's.
func S_ISLNK(mode mode_t) bool { return mode&S_IFMT == S_IFLNK }

// S_ISSOCK reports whether mode is a socket's.
func S_ISSOCK(mode mode_t) bool { return mode&S_IFMT == S_IFSOCK }

// S_ISDOOR, S_ISPORT and S_ISWHT are in the platform's file: the macro of
// its header, or _stat.c's default, 0.

/* S_I* file permission
 *
 * The permission bit value are defined by POSIX standards.
 */

/* what is S_ENFMT? */

/* Names for file flags */

// _PyLong_AsMode_t returns the mode_t of the int op, or (mode_t)-1 with an
// exception.
func _PyLong_AsMode_t(ts *ThreadState, op Value) mode_t {
	var value uint64
	var mode mode_t

	if PyLong_Check(op) {
		value = PyLong_AsUnsignedLong(ts, op)
	} else {
		op = PyNumber_Index(ts, op)
		if op.IsNULL() {
			return ^mode_t(0)
		}
		value = PyLong_AsUnsignedLong(ts, op)
	}

	if (value == ^uint64(0)) && PyErr_Occurred(ts) != nil {
		return ^mode_t(0)
	}
	// orochi: PyLong_AsUnsignedLong converts to an unsigned long of 64
	// bits; Windows' has 32, past which CPython's raises this error.
	if value > stat_ULONG_MAX {
		PyErr_SetString(ts, PyExc_OverflowError, "Python int too large to convert to C unsigned long")
		return ^mode_t(0)
	}

	mode = mode_t(value)
	if uint64(mode) != value {
		PyErr_SetString(ts, PyExc_OverflowError, "mode out of range")
		return ^mode_t(0)
	}
	return mode
}

// stat_S_ISFUNC makes the function of the module that applies isfunc to
// its argument (C's stat_S_ISFUNC macro).
func stat_S_ISFUNC(isfunc func(mode mode_t) bool) func(ts *ThreadState, self, omode Value) Value {
	return func(ts *ThreadState, self, omode Value) Value {
		mode := _PyLong_AsMode_t(ts, omode)
		if (mode == ^mode_t(0)) && PyErr_Occurred(ts) != nil {
			return NULL
		}
		return PyBool_FromLong(isfunc(mode))
	}
}

var (
	stat_S_ISDIR  = stat_S_ISFUNC(S_ISDIR)
	stat_S_ISCHR  = stat_S_ISFUNC(S_ISCHR)
	stat_S_ISBLK  = stat_S_ISFUNC(S_ISBLK)
	stat_S_ISREG  = stat_S_ISFUNC(S_ISREG)
	stat_S_ISFIFO = stat_S_ISFUNC(S_ISFIFO)
	stat_S_ISLNK  = stat_S_ISFUNC(S_ISLNK)
	stat_S_ISSOCK = stat_S_ISFUNC(S_ISSOCK)
	stat_S_ISDOOR = stat_S_ISFUNC(S_ISDOOR)
	stat_S_ISPORT = stat_S_ISFUNC(S_ISPORT)
	stat_S_ISWHT  = stat_S_ISFUNC(S_ISWHT)
)

const (
	stat_S_ISDIR_doc = "S_ISDIR(mode) -> bool\n\n" +
		"Return True if mode is from a directory."
	stat_S_ISCHR_doc = "S_ISCHR(mode) -> bool\n\n" +
		"Return True if mode is from a character special device file."
	stat_S_ISBLK_doc = "S_ISBLK(mode) -> bool\n\n" +
		"Return True if mode is from a block special device file."
	stat_S_ISREG_doc = "S_ISREG(mode) -> bool\n\n" +
		"Return True if mode is from a regular file."
	stat_S_ISFIFO_doc = "S_ISFIFO(mode) -> bool\n\n" +
		"Return True if mode is from a FIFO (named pipe)."
	stat_S_ISLNK_doc = "S_ISLNK(mode) -> bool\n\n" +
		"Return True if mode is from a symbolic link."
	stat_S_ISSOCK_doc = "S_ISSOCK(mode) -> bool\n\n" +
		"Return True if mode is from a socket."
	stat_S_ISDOOR_doc = "S_ISDOOR(mode) -> bool\n\n" +
		"Return True if mode is from a door."
	stat_S_ISPORT_doc = "S_ISPORT(mode) -> bool\n\n" +
		"Return True if mode is from an event port."
	stat_S_ISWHT_doc = "S_ISWHT(mode) -> bool\n\n" +
		"Return True if mode is from a whiteout."
)

const stat_S_IMODE_doc = "Return the portion of the file's mode that can be set by os.chmod()."

// stat_S_IMODE is S_IMODE(mode).
func stat_S_IMODE(ts *ThreadState, self, omode Value) Value {
	mode := _PyLong_AsMode_t(ts, omode)
	if (mode == ^mode_t(0)) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromUnsignedLong(uint64(mode & S_IMODE))
}

const stat_S_IFMT_doc = "Return the portion of the file's mode that describes the file type."

// stat_S_IFMT is S_IFMT(mode).
func stat_S_IFMT(ts *ThreadState, self, omode Value) Value {
	mode := _PyLong_AsMode_t(ts, omode)
	if (mode == ^mode_t(0)) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromUnsignedLong(uint64(mode & S_IFMT))
}

/* file type chars according to
   http://en.wikibooks.org/wiki/C_Programming/POSIX_Reference/sys/stat.h */

// filetype returns the character of filemode() for the type of mode.
func filetype(mode mode_t) byte {
	/* common cases first */
	if S_ISREG(mode) {
		return '-'
	}
	if S_ISDIR(mode) {
		return 'd'
	}
	if S_ISLNK(mode) {
		return 'l'
	}
	/* special files */
	if S_ISBLK(mode) {
		return 'b'
	}
	if S_ISCHR(mode) {
		return 'c'
	}
	if S_ISFIFO(mode) {
		return 'p'
	}
	if S_ISSOCK(mode) {
		return 's'
	}
	/* non-standard types */
	if S_ISDOOR(mode) {
		return 'D'
	}
	if S_ISPORT(mode) {
		return 'P'
	}
	if S_ISWHT(mode) {
		return 'w'
	}
	/* unknown */
	return '?'
}

// fileperm writes the nine permission characters of mode to buf.
func fileperm(mode mode_t, buf []byte) {
	ch := func(set bool, c byte) byte {
		if set {
			return c
		}
		return '-'
	}
	buf[0] = ch(mode&S_IRUSR != 0, 'r')
	buf[1] = ch(mode&S_IWUSR != 0, 'w')
	if mode&S_ISUID != 0 {
		buf[2] = 'S'
		if mode&S_IXUSR != 0 {
			buf[2] = 's'
		}
	} else {
		buf[2] = ch(mode&S_IXUSR != 0, 'x')
	}
	buf[3] = ch(mode&S_IRGRP != 0, 'r')
	buf[4] = ch(mode&S_IWGRP != 0, 'w')
	if mode&S_ISGID != 0 {
		buf[5] = 'S'
		if mode&S_IXGRP != 0 {
			buf[5] = 's'
		}
	} else {
		buf[5] = ch(mode&S_IXGRP != 0, 'x')
	}
	buf[6] = ch(mode&S_IROTH != 0, 'r')
	buf[7] = ch(mode&S_IWOTH != 0, 'w')
	if mode&S_ISVTX != 0 {
		buf[8] = 'T'
		if mode&S_IXOTH != 0 {
			buf[8] = 't'
		}
	} else {
		buf[8] = ch(mode&S_IXOTH != 0, 'x')
	}
}

const stat_filemode_doc = "Convert a file's mode to a string of the form '-rwxrwxrwx'"

// stat_filemode is filemode(mode).
func stat_filemode(ts *ThreadState, self, omode Value) Value {
	var buf [10]byte
	var mode mode_t

	mode = _PyLong_AsMode_t(ts, omode)
	if (mode == ^mode_t(0)) && PyErr_Occurred(ts) != nil {
		return NULL
	}

	buf[0] = filetype(mode)
	fileperm(mode, buf[1:])
	return PyUnicode_FromString(string(buf[:]))
}

// stat_methods are the functions of the _stat module.
var stat_methods = []PyMethodDef{
	{MlName: "S_ISDIR", MlMeth: methO(stat_S_ISDIR), MlFlags: METH_O, MlDoc: stat_S_ISDIR_doc},
	{MlName: "S_ISCHR", MlMeth: methO(stat_S_ISCHR), MlFlags: METH_O, MlDoc: stat_S_ISCHR_doc},
	{MlName: "S_ISBLK", MlMeth: methO(stat_S_ISBLK), MlFlags: METH_O, MlDoc: stat_S_ISBLK_doc},
	{MlName: "S_ISREG", MlMeth: methO(stat_S_ISREG), MlFlags: METH_O, MlDoc: stat_S_ISREG_doc},
	{MlName: "S_ISFIFO", MlMeth: methO(stat_S_ISFIFO), MlFlags: METH_O, MlDoc: stat_S_ISFIFO_doc},
	{MlName: "S_ISLNK", MlMeth: methO(stat_S_ISLNK), MlFlags: METH_O, MlDoc: stat_S_ISLNK_doc},
	{MlName: "S_ISSOCK", MlMeth: methO(stat_S_ISSOCK), MlFlags: METH_O, MlDoc: stat_S_ISSOCK_doc},
	{MlName: "S_ISDOOR", MlMeth: methO(stat_S_ISDOOR), MlFlags: METH_O, MlDoc: stat_S_ISDOOR_doc},
	{MlName: "S_ISPORT", MlMeth: methO(stat_S_ISPORT), MlFlags: METH_O, MlDoc: stat_S_ISPORT_doc},
	{MlName: "S_ISWHT", MlMeth: methO(stat_S_ISWHT), MlFlags: METH_O, MlDoc: stat_S_ISWHT_doc},
	{MlName: "S_IMODE", MlMeth: methO(stat_S_IMODE), MlFlags: METH_O, MlDoc: stat_S_IMODE_doc},
	{MlName: "S_IFMT", MlMeth: methO(stat_S_IFMT), MlFlags: METH_O, MlDoc: stat_S_IFMT_doc},
	{MlName: "filemode", MlMeth: methO(stat_filemode), MlFlags: METH_O, MlDoc: stat_filemode_doc},
}

// stat_module_doc is the doc of the _stat module (C's module_doc).
const stat_module_doc = "S_IFMT_: file type bits\n" +
	"S_IFDIR: directory\n" +
	"S_IFCHR: character device\n" +
	"S_IFBLK: block device\n" +
	"S_IFREG: regular file\n" +
	"S_IFIFO: fifo (named pipe)\n" +
	"S_IFLNK: symbolic link\n" +
	"S_IFSOCK: socket file\n" +
	"S_IFDOOR: door\n" +
	"S_IFPORT: event port\n" +
	"S_IFWHT: whiteout\n" +
	"\n" +

	"S_ISUID: set UID bit\n" +
	"S_ISGID: set GID bit\n" +
	"S_ENFMT: file locking enforcement\n" +
	"S_ISVTX: sticky bit\n" +
	"S_IREAD: Unix V7 synonym for S_IRUSR\n" +
	"S_IWRITE: Unix V7 synonym for S_IWUSR\n" +
	"S_IEXEC: Unix V7 synonym for S_IXUSR\n" +
	"S_IRWXU: mask for owner permissions\n" +
	"S_IRUSR: read by owner\n" +
	"S_IWUSR: write by owner\n" +
	"S_IXUSR: execute by owner\n" +
	"S_IRWXG: mask for group permissions\n" +
	"S_IRGRP: read by group\n" +
	"S_IWGRP: write by group\n" +
	"S_IXGRP: execute by group\n" +
	"S_IRWXO: mask for others (not in group) permissions\n" +
	"S_IROTH: read by others\n" +
	"S_IWOTH: write by others\n" +
	"S_IXOTH: execute by others\n" +
	"\n" +

	"UF_SETTABLE: mask of owner changeable flags\n" +
	"UF_NODUMP: do not dump file\n" +
	"UF_IMMUTABLE: file may not be changed\n" +
	"UF_APPEND: file may only be appended to\n" +
	"UF_OPAQUE: directory is opaque when viewed through a union stack\n" +
	"UF_NOUNLINK: file may not be renamed or deleted\n" +
	"UF_COMPRESSED: macOS: file is hfs-compressed\n" +
	"UF_TRACKED: used for dealing with document IDs\n" +
	"UF_DATAVAULT: entitlement required for reading and writing\n" +
	"UF_HIDDEN: macOS: file should not be displayed\n" +
	"SF_SETTABLE: mask of super user changeable flags\n" +
	"SF_ARCHIVED: file may be archived\n" +
	"SF_IMMUTABLE: file may not be changed\n" +
	"SF_APPEND: file may only be appended to\n" +
	"SF_RESTRICTED: entitlement required for writing\n" +
	"SF_NOUNLINK: file may not be renamed or deleted\n" +
	"SF_SNAPSHOT: file is a snapshot file\n" +
	"SF_FIRMLINK: file is a firmlink\n" +
	"SF_DATALESS: file is a dataless object\n" +
	"\n" +
	"On macOS:\n" +
	"SF_SUPPORTED: mask of super user supported flags\n" +
	"SF_SYNTHETIC: mask of read-only synthetic flags\n" +
	"\n" +

	"ST_MODE\n" +
	"ST_INO\n" +
	"ST_DEV\n" +
	"ST_NLINK\n" +
	"ST_UID\n" +
	"ST_GID\n" +
	"ST_SIZE\n" +
	"ST_ATIME\n" +
	"ST_MTIME\n" +
	"ST_CTIME\n" +
	"\n" +

	"FILE_ATTRIBUTE_*: Windows file attribute constants\n" +
	"                   (only present on Windows)\n"

// stat_exec adds the constants to the _stat module.
func stat_exec(ts *ThreadState, module Value) int {
	// ADD_INT_MACRO adds the int constant macro as name.
	ADD_INT_MACRO := func(name string, macro int64) bool {
		return PyModule_AddIntConstant(ts, module, name, macro) >= 0
	}

	for _, c := range []struct {
		name  string
		value int64
	}{
		{"S_IFDIR", S_IFDIR},
		{"S_IFCHR", S_IFCHR},
		{"S_IFBLK", S_IFBLK},
		{"S_IFREG", S_IFREG},
		{"S_IFIFO", S_IFIFO},
		{"S_IFLNK", S_IFLNK},
		{"S_IFSOCK", S_IFSOCK},
		{"S_IFDOOR", S_IFDOOR},
		{"S_IFPORT", S_IFPORT},
		{"S_IFWHT", S_IFWHT},

		{"S_ISUID", S_ISUID},
		{"S_ISGID", S_ISGID},
		{"S_ISVTX", S_ISVTX},
		{"S_ENFMT", S_ENFMT},

		{"S_IREAD", S_IREAD},
		{"S_IWRITE", S_IWRITE},
		{"S_IEXEC", S_IEXEC},

		{"S_IRWXU", S_IRWXU},
		{"S_IRUSR", S_IRUSR},
		{"S_IWUSR", S_IWUSR},
		{"S_IXUSR", S_IXUSR},

		{"S_IRWXG", S_IRWXG},
		{"S_IRGRP", S_IRGRP},
		{"S_IWGRP", S_IWGRP},
		{"S_IXGRP", S_IXGRP},

		{"S_IRWXO", S_IRWXO},
		{"S_IROTH", S_IROTH},
		{"S_IWOTH", S_IWOTH},
		{"S_IXOTH", S_IXOTH},

		{"UF_SETTABLE", UF_SETTABLE},
		{"UF_NODUMP", UF_NODUMP},
		{"UF_IMMUTABLE", UF_IMMUTABLE},
		{"UF_APPEND", UF_APPEND},
		{"UF_OPAQUE", UF_OPAQUE},
		{"UF_NOUNLINK", UF_NOUNLINK},
		{"UF_COMPRESSED", UF_COMPRESSED},
		{"UF_TRACKED", UF_TRACKED},
		{"UF_DATAVAULT", UF_DATAVAULT},
		{"UF_HIDDEN", UF_HIDDEN},
		{"SF_SETTABLE", SF_SETTABLE},
		{"SF_ARCHIVED", SF_ARCHIVED},
		{"SF_IMMUTABLE", SF_IMMUTABLE},
		{"SF_APPEND", SF_APPEND},
		{"SF_NOUNLINK", SF_NOUNLINK},
		{"SF_SNAPSHOT", SF_SNAPSHOT},
		{"SF_FIRMLINK", SF_FIRMLINK},
		{"SF_DATALESS", SF_DATALESS},
	} {
		if !ADD_INT_MACRO(c.name, c.value) {
			return -1
		}
	}

	// #ifdef SF_SUPPORTED, #ifdef SF_SYNTHETIC
	for _, c := range stat_sf_macros {
		if !ADD_INT_MACRO(c.name, c.value) {
			return -1
		}
	}

	st_constants := []string{
		"ST_MODE",
		"ST_INO",
		"ST_DEV",
		"ST_NLINK",
		"ST_UID",
		"ST_GID",
		"ST_SIZE",
		"ST_ATIME",
		"ST_MTIME",
		"ST_CTIME",
	}

	for i := 0; i < len(st_constants); i++ {
		if PyModule_AddIntConstant(ts, module, st_constants[i], int64(i)) < 0 {
			return -1
		}
	}

	// #ifdef MS_WINDOWS: the FILE_ATTRIBUTE_* constants, then the
	// IO_REPARSE_TAG_* ones as unsigned longs.
	for _, c := range stat_windows_attributes {
		if !ADD_INT_MACRO(c.name, c.value) {
			return -1
		}
	}
	for _, c := range stat_windows_reparse_tags {
		if PyModule_Add(ts, module, c.name, PyLong_FromUnsignedLong(c.value)) < 0 {
			return -1
		}
	}

	return 0
}

// statmodule is the definition of the _stat module.
var statmodule = PyModuleDef{
	MName:    "_stat",
	MDoc:     stat_module_doc,
	MMethods: stat_methods,
	MExec:    stat_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__stat makes the _stat module.
func PyInit__stat(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &statmodule)
}

func init() {
	PyImport_AppendInittab("_stat", PyInit__stat)
}
