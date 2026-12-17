package orochi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// auditRecorder records the audit events that Options.Audit sees, as the
// event and the repr of its arguments, for the events whose name has one of
// prefixes.
type auditRecorder struct {
	prefixes []string
	mu       sync.Mutex
	events   []string
}

func (r *auditRecorder) hook(t *Thread, event string, args []Object) error {
	if !slices.ContainsFunc(r.prefixes, func(p string) bool { return strings.HasPrefix(event, p) }) {
		return nil
	}
	reprs := make([]string, len(args))
	for k, a := range args {
		s, err := t.Repr(a)
		if err != nil {
			return err
		}
		reprs[k] = s
	}
	r.mu.Lock()
	r.events = append(r.events, event+"("+strings.Join(reprs, ", ")+")")
	r.mu.Unlock()
	return nil
}

func (r *auditRecorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	events := r.events
	r.events = nil
	return events
}

// TestAuditEvents checks that Options.Audit sees the audit events of the
// interpreter's Python code, with their arguments, on the threads that
// Python code starts too, until Close clears the interpreter.
func TestAuditEvents(t *testing.T) {
	rec := &auditRecorder{prefixes: []string{"open", "custom.", "os.mkdir", "exec", "cpython.PyInterpreterState_Clear"}}
	it := startTestInterpreter(t, func(o *Options) { o.Audit = rec.hook })
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	err := it.Exec(context.Background(), fmt.Sprintf(`
import os, sys, threading
open(%[1]q, 'w').close()
sys.audit('custom.event', 1, 'x')
def other():
    os.mkdir(%[2]q)
th = threading.Thread(target=other)
th.start()
th.join()
`, path, filepath.Join(dir, "d")))
	if err != nil {
		t.Fatal(err)
	}
	got := rec.take()
	flags := evalString(t, it, "str(os.O_WRONLY | os.O_CREAT | os.O_TRUNC | os.O_CLOEXEC)")
	want := []string{
		fmt.Sprintf("open(%s, 'w', %s)", pyRepr(path), flags),
		"custom.event(1, 'x')",
		fmt.Sprintf("os.mkdir(%s, 511, -1)", pyRepr(filepath.Join(dir, "d"))),
	}
	// Exec's own compile and exec come first, and the imports open the
	// files of their modules and may make their __pycache__ directories.
	got = slices.DeleteFunc(got, func(e string) bool {
		return !strings.HasPrefix(e, "custom.") && !strings.Contains(e, dir)
	})
	if !slices.Equal(got, want) {
		t.Fatalf("the hook saw\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	closeTestInterpreter(t, it)
	if got := rec.take(); !slices.Contains(got, "cpython.PyInterpreterState_Clear()") {
		t.Fatalf("the hook saw %q in Close", got)
	}
}

// pyRepr returns Python's repr of the str s, for the strings of the tests:
// ASCII with no quote or backslash.
func pyRepr(s string) string { return "'" + s + "'" }

// TestAuditDeny checks that an error of Options.Audit aborts the operation
// that raised the event: an *Exception is raised as itself, another error as
// RuntimeError, before the hooks of sys.addaudithook.
func TestAuditDeny(t *testing.T) {
	dir := t.TempDir()
	readable := filepath.Join(dir, "readable")
	if err := os.WriteFile(readable, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	written := filepath.Join(dir, "written")
	audit := func(t *Thread, event string, args []Object) error {
		switch event {
		case "open":
			path, err := t.Str(args[0])
			if err != nil {
				return err
			}
			if path == written {
				permissionError, err := t.Eval("PermissionError")
				if err != nil {
					return err
				}
				return t.Raise(permissionError, "writing is not granted")
			}
		case "socket.connect":
			return errors.New("no network")
		}
		return nil
	}
	it := startTestInterpreter(t, func(o *Options) { o.Audit = audit })
	defer closeTestInterpreter(t, it)
	err := it.Exec(context.Background(), fmt.Sprintf(`
import socket, sys
seen = []
sys.addaudithook(lambda event, args: seen.append(event) if event == 'socket.connect' or event == 'open' and str(args[0]).startswith(%[3]q) else None)
with open(%[1]q) as f:
    assert f.read() == 'data'
try:
    open(%[2]q, 'w')
except PermissionError as e:
    denied = str(e)
s = socket.socket()
try:
    s.connect(('127.0.0.1', 9))
except RuntimeError as e:
    refused = str(e)
finally:
    s.close()
`, readable, written, dir))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(written); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the denied open made the file: %v", err)
	}
	for expr, want := range map[string]string{
		"denied":    "writing is not granted",
		"refused":   "no network",
		"str(seen)": "['open']",
	} {
		if got := evalString(t, it, expr); got != want {
			t.Errorf("%s = %q, want %q", expr, got, want)
		}
	}
}

// TestAuditNone checks that an interpreter whose Options has no Audit runs
// the hooks of sys.addaudithook alone.
func TestAuditNone(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	err := it.Exec(context.Background(), `
import sys
seen = []
sys.addaudithook(lambda event, args: seen.append(args) if event == 'custom.event' else None)
sys.audit('custom.event', 2)
`)
	if err != nil {
		t.Fatal(err)
	}
	if got := evalString(t, it, "str(seen)"); got != "[(2,)]" {
		t.Fatalf("seen = %s", got)
	}
}
