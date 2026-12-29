package command

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"unicode"

	"github.com/i2y/orochi/internal/vm"
)

// refusalLog writes what the sandbox refuses, and the flag that would allow
// it (--sandbox-log): a program can catch the PermissionError and say nothing,
// or something else.
type refusalLog struct {
	mu   sync.Mutex
	w    io.Writer
	seen map[string]bool
	full bool
	// search is sandboxState.Search.
	search []string
}

// refusalLogLines is how many different refusals the log tells of: the
// program chooses the paths.
const refusalLogLines = 200

func newRefusalLog(w io.Writer, search []string) *refusalLog {
	return &refusalLog{w: w, seen: map[string]bool{}, search: search}
}

// ordinary reports whether r comes from the interpreter's own work, with any
// program: the look at the directories above those of the modules, and the
// attempt to keep the bytecode of a module beside it.
func (l *refusalLog) ordinary(r vm.SandboxRefusal) bool {
	switch r.Kind {
	case vm.SandboxRefusedRead:
		for _, p := range l.search {
			if sandboxHolds(r.What, p) {
				return true
			}
		}
	case vm.SandboxRefusedWrite:
		return filepath.Base(r.What) == "__pycache__" || filepath.Base(filepath.Dir(r.What)) == "__pycache__"
	}
	return false
}

// refused is vm.SandboxConfig.Refused.
func (l *refusalLog) refused(r vm.SandboxRefusal) {
	if l.ordinary(r) {
		return
	}
	line := refusalText(r)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.full || l.seen[line] {
		return
	}
	if len(l.seen) == refusalLogLines {
		l.full = true
		line = "and more, which is not listed"
	}
	l.seen[line] = true
	fmt.Fprintf(l.w, "orochi: sandbox: %s\n", line)
}

func refusalText(r vm.SandboxRefusal) string {
	what := sandboxPrintable(r.What)
	switch r.Kind {
	case vm.SandboxRefusedRead:
		return fmt.Sprintf("refused to read %s; allow it with --allow-read %s", what, sandboxQuote(what))
	case vm.SandboxRefusedWrite:
		return fmt.Sprintf("refused to write %s; allow it with --allow-write and this path, or a directory that holds it", what)
	case vm.SandboxRefusedNet:
		if what == "" {
			return "refused a socket; allow the hosts that the program needs with --allow-net HOST:PORT"
		}
		return fmt.Sprintf("refused to reach %s; allow it with --allow-net %s", what, sandboxQuote(what))
	case vm.SandboxRefusedExec:
		if what == "" {
			return "refused to start a program; allow it with --allow-exec"
		}
		return fmt.Sprintf("refused to start %s; allow it with --allow-exec", what)
	}
	return "refused an operation on other processes or on the whole system, which a sandbox never allows"
}

// sandboxPrintable is s without the characters that a terminal acts on, and
// not longer than a path can be of use.
func sandboxPrintable(s string) string {
	const most = 1024
	if len(s) > most {
		s = s[:most] + "..."
	}
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return unicode.ReplacementChar
		}
		return r
	}, s)
}

// sandboxQuote is s as a word of the shell.
func sandboxQuote(s string) string {
	plain := func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("/._-:[]@%+,", r)
	}
	if strings.IndexFunc(s, func(r rune) bool { return !plain(r) }) < 0 && !strings.ContainsAny(s, "[]") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
