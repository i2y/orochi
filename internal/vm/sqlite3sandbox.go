//go:build !orochi_nosqlite

// The SQLite of a sandboxed interpreter (sandbox.go). The system calls of
// SQLite's unix VFSes that name files run in the sandbox of the
// interpreter that calls SQLite (sqlite3sandbox_unix.go), so that every
// file SQLite opens, makes, removes or looks at (databases, journals,
// write-ahead logs) is checked as os.open checks it, without a race; only
// its temporary files, in the directory the host chose, are not. Before
// that, connect, ATTACH and VACUUM INTO check the database by the rules of
// docs/go-api.md (sqliteSandboxCheck), and a URI may not choose a VFS or
// the shared cache, which reach the databases of other connections of the
// process. An authorizer that Python cannot remove makes the checks of
// ATTACH and VACUUM INTO, and refuses the pragmas that change the whole
// process.

package vm

import (
	"errors"
	"strings"
	"sync/atomic"
	"weak"

	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"
)

// sqliteName is a database name as sqlite3ParseUri reads it.
type sqliteName struct {
	path    string
	mode    string // the mode parameter of a URI, or ""
	cache   string // its cache parameter, or ""
	vfs     bool   // it has a vfs parameter
	invalid bool   // SQLite refuses the URI
}

// sqliteParseURI parses the URI name ("file:...") as sqlite3ParseUri of
// SQLite 3.51 does.
func sqliteParseURI(name string) sqliteName {
	var r sqliteName
	in := 5
	if strings.HasPrefix(name[in:], "//") {
		in = 7
		for in < len(name) && name[in] != '/' {
			in++
		}
		if in != 7 && (in != 16 || name[7:16] != "localhost") {
			r.invalid = true
			return r
		}
	}
	// The file name, then name and value of each parameter, separated by
	// NULs as SQLite's buffer has them.
	var out []byte
	state := 0
	for in < len(name) && name[in] != '#' {
		c := name[in]
		in++
		if c == '%' && in+1 < len(name) && sqliteIsXDigit(name[in]) && sqliteIsXDigit(name[in+1]) {
			octet := sqliteHexToInt(name[in])<<4 | sqliteHexToInt(name[in+1])
			in += 2
			if octet == 0 {
				for in < len(name) && name[in] != '#' &&
					(state != 0 || name[in] != '?') &&
					(state != 1 || (name[in] != '=' && name[in] != '&')) &&
					(state != 2 || name[in] != '&') {
					in++
				}
				continue
			}
			c = octet
		} else if state == 1 && (c == '&' || c == '=') {
			if len(out) > 0 && out[len(out)-1] == 0 {
				// An empty option name: the option is ignored.
				for in < len(name) && name[in] != '#' && name[in-1] != '&' {
					in++
				}
				continue
			}
			if c == '&' {
				out = append(out, 0)
			} else {
				state = 2
			}
			c = 0
		} else if (state == 0 && c == '?') || (state == 2 && c == '&') {
			c = 0
			state = 1
		}
		out = append(out, c)
	}
	if state == 1 {
		out = append(out, 0)
	}
	fields := strings.Split(string(out), "\x00")
	r.path = fields[0]
	for i := 1; i+1 < len(fields); i += 2 {
		opt, val := fields[i], fields[i+1]
		if opt == "" {
			break
		}
		switch opt {
		case "vfs":
			r.vfs = true
		case "cache":
			if val != "shared" && val != "private" {
				r.invalid = true
			}
			r.cache = val
		case "mode":
			if val != "ro" && val != "rw" && val != "rwc" && val != "memory" {
				r.invalid = true
			}
			r.mode = val
		}
	}
	return r
}

func sqliteIsXDigit(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

func sqliteHexToInt(c byte) byte {
	switch {
	case c <= '9':
		return c - '0'
	case c >= 'a':
		return c - 'a' + 10
	}
	return c - 'A' + 10
}

// sqliteSandboxCheck checks the database name that a connection, ATTACH
// or VACUUM INTO of a sandboxed interpreter opens (a URI when uri is set):
// ":memory:", "" (a temporary database) and mode=memory need nothing,
// mode=ro a Read entry for the file, any other mode a Write entry for the
// file and its directory; a URI with a vfs parameter or cache=shared is
// never allowed. An error that is not the sandbox's is left to SQLite.
func sqliteSandboxCheck(sb *Sandbox, name string, uri bool) error {
	n := sqliteName{path: name}
	if strings.HasPrefix(name, "file:") {
		// A file: name is a URI when sqlite3_config(SQLITE_CONFIG_URI)
		// says so too: its parameters are refused either way.
		u := sqliteParseURI(name)
		if u.vfs || u.cache == "shared" {
			return errSandboxForbidden
		}
		if uri {
			n = u
		}
	}
	if n.invalid || n.mode == "memory" || n.path == "" || n.path == ":memory:" {
		return nil
	}
	if err := sb.SQLiteFile(n.path, n.mode != "ro"); err != nil {
		if _, denied := sandboxErrno(err); denied {
			return err
		}
	}
	return nil
}

// sqliteSandboxAuth is the authorizer of a sandboxed connection: its checks,
// then the authorizer of set_authorizer (user).
type sqliteSandboxAuth struct {
	sb           *Sandbox
	uri          bool
	registration uintptr
	user         atomic.Pointer[sqliteCallbackContext]
}

var sqliteSandboxAuths = map[uintptr]weak.Pointer[sqliteSandboxAuth]{}

// sqliteNewSandboxAuth makes the authorizer of a connection that the
// connection holds; SQLite has its registration.
func sqliteNewSandboxAuth(sb *Sandbox, uri bool) *sqliteSandboxAuth {
	a := &sqliteSandboxAuth{sb: sb, uri: uri}
	sqliteCallbacks.Lock()
	a.registration = sqliteNextCallbackID()
	sqliteSandboxAuths[a.registration] = weak.Make(a)
	sqliteCallbacks.Unlock()
	return a
}

func sqliteSandboxAuthOf(id uintptr) *sqliteSandboxAuth {
	sqliteCallbacks.Lock()
	a := sqliteSandboxAuths[id].Value()
	sqliteCallbacks.Unlock()
	return a
}

// sqliteFreeSandboxAuth drops the registration of a.
func sqliteFreeSandboxAuth(a *sqliteSandboxAuth) {
	if a == nil {
		return
	}
	sqliteCallbacks.Lock()
	delete(sqliteSandboxAuths, a.registration)
	sqliteCallbacks.Unlock()
}

// errSandboxIgnored is what check returns for a statement that SQLite is to
// leave out.
var errSandboxIgnored = errors.New("ignored")

// sqliteSandboxPragmas are the pragmas that a sandbox lets through, which act
// on the connection and its databases, or tell about them.
var sqliteSandboxPragmas = map[string]bool{
	"analysis_limit": true, "application_id": true, "auto_vacuum": true, "automatic_index": true,
	"busy_timeout": true, "cache_size": true, "cache_spill": true, "case_sensitive_like": true,
	"cell_size_check": true, "checkpoint_fullfsync": true, "collation_list": true, "compile_options": true,
	"count_changes": true, "data_version": true, "database_list": true, "default_cache_size": true,
	"defer_foreign_keys": true, "empty_result_callbacks": true, "encoding": true, "foreign_key_check": true,
	"foreign_key_list": true, "foreign_keys": true, "freelist_count": true, "full_column_names": true,
	"fullfsync": true, "function_list": true, "ignore_check_constraints": true, "incremental_vacuum": true,
	"index_info": true, "index_list": true, "index_xinfo": true, "integrity_check": true, "journal_mode": true,
	"journal_size_limit": true, "legacy_alter_table": true, "locking_mode": true, "max_page_count": true,
	"module_list": true, "optimize": true, "page_count": true, "page_size": true,
	"pragma_list": true, "query_only": true, "quick_check": true, "read_uncommitted": true,
	"recursive_triggers": true, "reverse_unordered_selects": true, "schema_version": true, "secure_delete": true,
	"short_column_names": true, "shrink_memory": true, "synchronous": true, "table_info": true, "table_list": true,
	"table_xinfo": true, "temp_store": true, "threads": true, "trusted_schema": true, "user_version": true,
	"wal_autocheckpoint": true, "wal_checkpoint": true, "writable_schema": true,
}

// sqliteSandboxPragma is the check of the pragma name, in any case, with an
// argument or without one: nil when SQLite may run it, errSandboxForbidden
// for one that the sandbox refuses, and errSandboxIgnored for a name that it
// does not know, as SQLite does nothing for one that it does not know.
func sqliteSandboxPragma(name string, argument bool) error {
	name = strings.ToLower(name)
	switch name {
	case "temp_store_directory", "data_store_directory", "soft_heap_limit", "hard_heap_limit":
		// State of the whole process, which may be read.
		if argument {
			return errSandboxForbidden
		}
		return nil
	case "lock_proxy_file":
		// Locks by way of a file that it names (darwin).
		return errSandboxForbidden
	case "mmap_size":
		// SQLite reads the file then, and maps no page of it that goes away
		// when the code cuts the file: using one is a fault, which ends the
		// process.
		if argument {
			return errSandboxIgnored
		}
		return nil
	}
	if !sqliteSandboxPragmas[name] {
		return errSandboxIgnored
	}
	return nil
}

// check is the sandbox's part of the authorizer: ATTACH (and the one of
// VACUUM INTO) by sqliteSandboxCheck, of a file name that SQLite knows when
// it prepares the statement (not ATTACH ?), and the pragmas
// (sqliteSandboxPragma).
func (a *sqliteSandboxAuth) check(action int32, arg1, arg2 uintptr) (error, string) {
	switch action {
	case sqlite3.SQLITE_ATTACH:
		if arg1 == 0 {
			return errSandboxDenied, ""
		}
		name := sqliteGoString(arg1)
		return sqliteSandboxCheck(a.sb, name, a.uri), name
	case sqlite3.SQLITE_PRAGMA:
		if arg1 == 0 {
			return errSandboxForbidden, ""
		}
		return sqliteSandboxPragma(sqliteGoString(arg1), arg2 != 0), ""
	}
	return nil, ""
}

func sqliteSandboxAuthorizerTrampoline(tls *libc.TLS, context uintptr, action int32, arg1, arg2, dbname, source uintptr) int32 {
	ts := sqliteTSOfTLS(tls)
	if ts != nil {
		ts.sandboxSQLite = sandboxSQLiteDenial{}
	}
	a := sqliteSandboxAuthOf(context)
	if a == nil {
		return sqlite3.SQLITE_DENY
	}
	if err, name := a.check(action, arg1, arg2); err == errSandboxIgnored {
		return sqlite3.SQLITE_IGNORE
	} else if err != nil {
		if ts != nil {
			ts.sandboxSQLite = sandboxSQLiteDenial{err: err, name: name}
		}
		return sqlite3.SQLITE_DENY
	}
	if ctx := a.user.Load(); ctx != nil {
		return sqliteAuthorizerCall(tls, ctx, action, arg1, arg2, dbname, source)
	}
	return sqlite3.SQLITE_OK
}

var sqliteSandboxAuthorizerPtr = sqliteCFuncPointer(sqliteSandboxAuthorizerTrampoline)

// sqliteSandboxRaise raises the PermissionError of the refusal of the
// sandbox's authorizer that made the statement fail with SQLITE_AUTH, and
// reports whether there was one.
func sqliteSandboxRaise(ts *ThreadState, errorcode int32) bool {
	d := ts.sandboxSQLite
	if d.err == nil {
		return false
	}
	ts.sandboxSQLite = sandboxSQLiteDenial{}
	if errorcode != sqlite3.SQLITE_AUTH {
		return false
	}
	name := NULL
	if d.name != "" {
		name = PyUnicode_DecodeFSDefault(ts, d.name)
	}
	sandboxRaise(ts, d.err, name)
	return true
}
