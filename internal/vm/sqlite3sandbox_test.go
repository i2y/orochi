//go:build !orochi_nosqlite && (darwin || linux)

package vm

import (
	"slices"
	"strings"
	"testing"
)

// TestSandboxPragmas checks that the sandbox knows every pragma of the SQLite
// that orochi has, and refuses those that reach beyond the connection.
func TestSandboxPragmas(t *testing.T) {
	r := runPymainOrochi([]string{"-I", "-c", `
import sqlite3
print(*(name for name, in sqlite3.connect(':memory:').execute('pragma pragma_list')), sep='\n')
`}, "", nil)
	if r.status != 0 {
		t.Fatalf("status %d: %s", r.status, r.stderr)
	}
	names := strings.Fields(r.stdout)
	if len(names) < 60 {
		t.Fatalf("pragma_list has %d names", len(names))
	}
	process := []string{"temp_store_directory", "soft_heap_limit", "hard_heap_limit"}
	for _, name := range names {
		var want, wantArgument error
		switch {
		case name == "lock_proxy_file":
			want, wantArgument = errSandboxForbidden, errSandboxForbidden
		case name == "mmap_size":
			wantArgument = errSandboxIgnored
		case slices.Contains(process, name):
			wantArgument = errSandboxForbidden
		}
		for _, name := range []string{name, strings.ToUpper(name)} {
			if err := sqliteSandboxPragma(name, false); err != want {
				t.Errorf("pragma %s: %v, want %v", name, err, want)
			}
			if err := sqliteSandboxPragma(name, true); err != wantArgument {
				t.Errorf("pragma %s with an argument: %v, want %v", name, err, wantArgument)
			}
		}
	}
	for _, name := range []string{"", "key", "journal_mode ", "new_pragma"} {
		if err := sqliteSandboxPragma(name, true); err != errSandboxIgnored {
			t.Errorf("the unknown pragma %q: %v", name, err)
		}
	}
}
