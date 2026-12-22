//go:build darwin

package vm

import (
	_ "embed"
	"fmt"
	"sort"
	"strings"
	"testing"
)

// surfaceProgram prints the public surface of the modules written in C, one
// fact per line, "path | key = value": every name of every module and of
// every type that they reach, with its type, value, docstring and signature.
//
//go:embed testdata/surface.py
var surfaceProgram string

// A surfaceGroup is a list of differences between the two surfaces with one
// reason. An item is
//
//	"- path"        CPython has the name path and orochi does not
//	"+ path"        orochi has it and CPython does not
//	"~ path | key"  both have it, and the value of key differs
//
// and an item that ends in "*" stands for all that begin with what precedes.
type surfaceGroup struct {
	reason string
	items  []string
}

// surfaceByDesign are the differences that stay. TestSurface fails when one
// of them is gone, so that the list does not outlive its reasons.
var surfaceByDesign = []surfaceGroup{
	{"orochi says what it is", []string{
		"~ sys._git | value",
		"~ sys.implementation | fields",
		"~ sys.version | value",
	}},
	{"orochi has all its modules built in", []string{
		"~ sys.builtin_module_names | value",
	}},
	{"the bytecode is orochi's own, and its caches are not CPython's specialized instructions", []string{
		"~ _imp.pyc_magic_number_token | value",
		"~ _opcode.ENABLE_SPECIALIZATION | value",
	}},
	{"nothing loads shared libraries, as in a build of CPython without HAVE_DYNAMIC_LOADING " +
		"and without --enable-loadable-sqlite-extensions", []string{
		"- _imp.create_dynamic",
		"- _imp.exec_dynamic",
		"- type sqlite3.Connection.enable_load_extension",
		"- type sqlite3.Connection.load_extension",
	}},
	{"orochi has no process that it could read: the types that need one have no methods", []string{
		"- _remote_debugging.BinaryReader",
		"- _remote_debugging.BinaryWriter",
		"- type _remote_debugging.BinaryReader*",
		"- type _remote_debugging.BinaryWriter*",
		"- type _remote_debugging.GCMonitor.get_gc_stats",
		"- type _remote_debugging.RemoteUnwinder.get_all_awaited_by",
		"- type _remote_debugging.RemoteUnwinder.get_async_stack_trace",
		"- type _remote_debugging.RemoteUnwinder.get_stack_trace",
		"- type _remote_debugging.RemoteUnwinder.get_stats",
		"- type _remote_debugging.RemoteUnwinder.pause_threads",
		"- type _remote_debugging.RemoteUnwinder.resume_threads",
	}},
	{"Go's crypto/tls and crypto packages stand for OpenSSL: no TLS 1.0 and 1.1, " +
		"no pre-shared keys, no post-handshake authentication, fewer digests", []string{
		"~ _hashlib.openssl_md_meth_names | value",
		"~ _ssl.HAS_PHA | value",
		"~ _ssl.HAS_PSK | value",
		"~ _ssl.HAS_PSK_TLS13 | value",
		"~ _ssl.HAS_TLSv1 | value",
		"~ _ssl.HAS_TLSv1_1 | value",
		"~ _ssl.OPENSSL_VERSION | value",
	}},
	{"CPython readies the type of co_branches() by itself, not with its built-in types", []string{
		"~ type line_iterator | __flags__", // _Py_TPFLAGS_STATIC_BUILTIN
	}},
}

// surfaceByBuild are the differences that come from the versions of the
// libraries that the reference CPython links: another build of it may have
// orochi's version, so that they may be there or not.
var surfaceByBuild = []surfaceGroup{
	{"the reference may link another version of the library than orochi follows", []string{
		"~ _decimal.__libmpdec_version__ | value",
		"~ _sqlite3.sqlite_version | value",
		"~ _ssl.OPENSSL_VERSION_INFO | value",
		"~ _ssl.OPENSSL_VERSION_NUMBER | value",
		"~ _ssl._OPENSSL_API_VERSION | value",
		"~ zlib.ZLIB_RUNTIME_VERSION | value",
		"~ zlib.ZLIB_VERSION | value",
	}},
}

// surfaceOtherTypes are the prefixes of the types of a module whose names do
// not begin with the name of the module.
var surfaceOtherTypes = map[string][]string{
	"_ctypes":   {"ctypes."},
	"_curses":   {"curses."},
	"_locale":   {"locale.Error"},
	"_zoneinfo": {"zoneinfo."},
	"_zstd":     {"compression.zstd."},
}

// surfaceNotYetModules are the modules that orochi does not have yet.
// Remove a module from the list when it is there.
var surfaceNotYetModules = strings.Fields(`
_ctypes _curses _curses_panel _dbm _hmac _interpchannels _locale _uuid
_zoneinfo _zstd readline syslog
`)

// surfaceNotYetPosix are the names of posix that orochi does not have yet.
// Remove a name from the list when it is there.
var surfaceNotYetPosix = strings.Fields(`
abort chflags chroot confstr confstr_names ctermid fork forkpty fpathconf
fstatvfs getgrouplist getpgid getpgrp getpriority getsid grantpt initgroups
killpg lchflags lockf login_tty major makedev minor mkfifo mknod nice
pathconf pathconf_names posix_openpt posix_spawn posix_spawnp preadv ptsname
pwrite pwritev readv sched_get_priority_max sched_get_priority_min
sched_yield sendfile setegid seteuid setgid setpgid setpgrp setpriority
setsid setuid statvfs sync tcgetpgrp tcsetpgrp ttyname unlockpt writev
`)

// surfaceModuleItems returns the items for all names of a module that only
// CPython ("-") or only orochi ("+") has.
func surfaceModuleItems(sign, module string) []string {
	items := []string{"~ " + module + " | *", sign + " " + module + ".*", sign + " type " + module + ".*"}
	for _, prefix := range surfaceOtherTypes[module] {
		items = append(items, sign+" type "+prefix+"*")
	}
	return items
}

// surfaceNotInReference returns the differences that come from the modules
// that the reference CPython, whose output is want, was built without.
func surfaceNotInReference(want map[string]string) []surfaceGroup {
	var groups []surfaceGroup
	for fact := range want {
		if module, ok := strings.CutSuffix(fact, " | import"); ok {
			groups = append(groups, surfaceGroup{"the reference CPython has no " + module, surfaceModuleItems("+", module)})
		}
	}
	return groups
}

// surfaceNotYet returns the differences that come from what orochi does not
// have yet.
func surfaceNotYet() []surfaceGroup {
	var groups []surfaceGroup
	for _, module := range surfaceNotYetModules {
		groups = append(groups, surfaceGroup{module + " is not there yet", surfaceModuleItems("-", module)})
	}
	items := []string{"~ posix._have_functions | value", "~ instance os.statvfs(\"/\") | *"}
	for _, name := range surfaceNotYetPosix {
		items = append(items, "- posix."+name)
	}
	return append(groups, surfaceGroup{"functions of posix that are not there yet", items})
}

// TestSurface compares the public surface of the modules written in C with
// CPython's: a new name, docstring, signature, flag or constant that differs
// fails the test until it is fixed or listed above with its reason.
func TestSurface(t *testing.T) {
	wantOut, wantErr, wantStatus := runCPythonFull(t, surfaceProgram)
	if wantStatus != 0 {
		t.Fatalf("CPython: status %d\n%s", wantStatus, wantErr)
	}
	gotOut, gotErr, gotStatus := runOrochi(surfaceProgram)
	if gotStatus != 0 {
		t.Fatalf("orochi: status %d\n%s", gotStatus, gotErr)
	}
	want, _ := surfaceFacts(wantOut)
	if len(want) < 40000 {
		t.Fatalf("CPython printed %d facts only", len(want))
	}
	left := surfaceUnlisted(wantOut, gotOut, surfaceByDesign, append(surfaceNotYet(), surfaceByBuild...))
	if n := len(left); n > 0 {
		t.Errorf("%d differences from CPython that no group lists:\n%s", n, strings.Join(left[:min(n, 200)], "\n"))
	}
}

// surfaceUnlisted compares the outputs of surfaceProgram of CPython and of
// orochi, and returns the differences that no group has and the items of
// stay that are no longer a difference. An item of may may be one or not.
func surfaceUnlisted(wantOut, gotOut string, stay, may []surfaceGroup) []string {
	want, wantPaths := surfaceFacts(wantOut)
	got, gotPaths := surfaceFacts(gotOut)

	// The differences, as the items of the groups, with their details.
	diff := map[string]string{}
	for path := range wantPaths {
		if !gotPaths[path] {
			diff["- "+path] = ""
		}
	}
	for path := range gotPaths {
		if !wantPaths[path] {
			diff["+ "+path] = ""
		}
	}
	for fact, w := range want {
		path, _, _ := strings.Cut(fact, " | ")
		if g, ok := got[fact]; gotPaths[path] && (!ok || g != w) {
			if !ok {
				g = "(none)"
			}
			diff["~ "+fact] = fmt.Sprintf("\n    orochi  %.300s\n    CPython %.300s", g, w)
		}
	}
	for fact, g := range got {
		path, _, _ := strings.Cut(fact, " | ")
		if _, ok := want[fact]; wantPaths[path] && !ok {
			diff["~ "+fact] = fmt.Sprintf("\n    orochi  %.300s\n    CPython (none)", g)
		}
	}

	var left []string
	listed := map[string]bool{}
	check := func(groups []surfaceGroup, stay bool) {
		for _, group := range groups {
			for _, item := range group.items {
				prefix, many := strings.CutSuffix(item, "*")
				found := false
				for d := range diff {
					if d == item || many && strings.HasPrefix(d, prefix) {
						listed[d] = true
						found = true
					}
				}
				if !found && stay {
					left = append(left, fmt.Sprintf("%q (%s) is no longer a difference: remove it from the list", item, group.reason))
				}
			}
		}
	}
	check(stay, true)
	check(append(surfaceNotInReference(want), may...), false)

	for d, detail := range diff {
		if !listed[d] {
			left = append(left, d+detail)
		}
	}
	sort.Strings(left)
	return left
}

// TestSurfaceUnlisted checks what TestSurface fails for.
func TestSurfaceUnlisted(t *testing.T) {
	const cpython = "m.f | type = function\nm.f | __doc__ = 'f() -> int'\nm.g | type = function\nm.X | value = 1\ntype m.T | __flags__ = 8 9"
	stay := []surfaceGroup{{"by design", []string{"~ m.X | value"}}}
	may := []surfaceGroup{{"later", []string{"- n.*"}}, {"another version", []string{"~ m.V | value"}}}
	orochi := strings.Replace(cpython, "value = 1", "value = 2", 1)
	for _, test := range []struct {
		name, want, got, left string
	}{
		{"same", cpython, orochi, ""},
		{"docstring", cpython, strings.Replace(orochi, "int", "str", 1), "~ m.f | __doc__\n    orochi  'f() -> str'\n    CPython 'f() -> int'"},
		{"fact missing", cpython, strings.Replace(orochi, "m.f | __doc__ = 'f() -> int'\n", "", 1), "~ m.f | __doc__\n    orochi  (none)\n    CPython 'f() -> int'"},
		{"fact added", cpython, orochi + "\nm.g | __doc__ = 'g'", "~ m.g | __doc__\n    orochi  'g'\n    CPython (none)"},
		{"flags", cpython, strings.Replace(orochi, "8 9", "8", 1), "~ type m.T | __flags__\n    orochi  8\n    CPython 8 9"},
		{"name missing", cpython, strings.Replace(orochi, "m.g | type = function\n", "", 1), "- m.g"},
		{"name added", cpython, orochi + "\nm.h | type = function", "+ m.h"},
		{"not yet", cpython + "\nn.f | type = function", orochi, ""},
		{"same version", cpython + "\nm.V | value = 1", orochi + "\nm.V | value = 1", ""},
		{"other version", cpython + "\nm.V | value = 1", orochi + "\nm.V | value = 2", ""},
		{"difference gone", cpython, cpython, `"~ m.X | value" (by design) is no longer a difference: remove it from the list`},
		{"module not in the reference", cpython + "\n_locale | import = ImportError: no", orochi +
			"\n_locale | dir = same\n_locale.f | type = function\ntype locale.Error | __flags__ = 9", ""},
	} {
		if left := strings.Join(surfaceUnlisted(test.want, test.got, stay, may), "\n"); left != test.left {
			t.Errorf("%s: got\n%s\nwant\n%s", test.name, left, test.left)
		}
	}
}

// surfaceFacts returns the facts of the output of surfaceProgram and the
// paths they are about.
func surfaceFacts(out string) (map[string]string, map[string]bool) {
	facts, paths := map[string]string{}, map[string]bool{}
	for line := range strings.Lines(out) {
		fact, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " = ")
		facts[fact] = value
		path, _, _ := strings.Cut(fact, " | ")
		paths[path] = true
	}
	return facts, paths
}
