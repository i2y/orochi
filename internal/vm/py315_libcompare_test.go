package vm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/stdlib"
)

// runOrochiScriptArgs runs script with orochi as the orochi command does,
// with the arguments args after it.
func runOrochiScriptArgs(script string, args ...string) (string, string, int) {
	argv := append([]string{"orochi", "-P", "-s", "-B", script}, args...)
	var stdout, stderr bytes.Buffer
	status := Py_BytesMainWithEmbeddedStdlib(argv, strings.NewReader(""), &stdout, &stderr, stdlib.FS, "")
	return stdout.String(), stderr.String(), processExitStatus(status)
}

// runCPython315Script runs script with the CPython 3.15 reference and the
// arguments args after it.
func runCPython315Script(t testing.TB, script string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(cpytest.Path315(t), append([]string{"-P", "-s", "-B", script}, args...)...)
	cmd.Env = cpytest.Env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	status := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("CPython 3.15: %v", err)
		}
		status = exitErr.ExitCode()
	}
	return stdout.String(), stderr.String(), status
}

// comparePy315Lib runs testdata/py315_lib_compare.py with orochi and with
// CPython 3.15 over the whole Lib tree, and requires every per-file result
// to be the same.
func comparePy315Lib(t *testing.T, parts string) {
	t.Helper()
	root := "../../third_party/cpython-src/Lib"
	script := "testdata/py315_lib_compare.py"
	gotOut, gotErr, gotStatus := runOrochiScriptArgs(script, root, parts)
	wantOut, wantErr, wantStatus := runCPython315Script(t, script, root, parts)
	if gotStatus != wantStatus {
		t.Errorf("orochi exit status %d, CPython 3.15 exit status %d", gotStatus, wantStatus)
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
	if gotOut != wantOut {
		gotLines := strings.Split(strings.TrimSuffix(gotOut, "\n"), "\n")
		wantLines := strings.Split(strings.TrimSuffix(wantOut, "\n"), "\n")
		mismatches := 0
		compared := min(len(gotLines), len(wantLines))
		for i := 0; i < compared; i++ {
			if gotLines[i] != wantLines[i] {
				mismatches++
			}
		}
		if len(gotLines) != len(wantLines) {
			mismatches += abs(len(gotLines) - len(wantLines))
		}
		t.Errorf("%d of %d compared files differ (%d orochi rows, %d CPython rows):\n%s",
			mismatches, compared, len(gotLines), len(wantLines), lineDiff(gotOut, wantOut))
		logPy315LibDifferences(t, gotLines, wantLines)
		return
	}
	rows := strings.Count(gotOut, "\n")
	t.Logf("%d files compared exactly", rows)
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// logPy315LibDifferences logs a compact per-file summary of the first
// differing rows. The lines themselves already carry the exact outcome;
// parsing them here only keeps the test log readable.
func logPy315LibDifferences(t *testing.T, gotLines, wantLines []string) {
	t.Helper()
	shown := 0
	for i := 0; i < len(gotLines) && i < len(wantLines) && shown < 12; i++ {
		if gotLines[i] == wantLines[i] {
			continue
		}
		var gotRow, wantRow map[string]any
		if json.Unmarshal([]byte(gotLines[i]), &gotRow) != nil || json.Unmarshal([]byte(wantLines[i]), &wantRow) != nil {
			continue
		}
		file := fmt.Sprint(gotRow["file"])
		var parts []string
		for _, part := range []string{"compile", "ast", "symtable"} {
			g, gok := gotRow[part]
			w, wok := wantRow[part]
			if gok && wok && !reflect.DeepEqual(g, w) {
				parts = append(parts, part)
			}
		}
		if len(parts) == 0 {
			parts = append(parts, "row")
		}
		t.Logf("%s differs in %s", file, strings.Join(parts, ", "))
		shown++
	}
}

func TestPy315LibCompileAST(t *testing.T) {
	comparePy315Lib(t, "compile,ast")
}

func TestPy315LibSymtable(t *testing.T) {
	comparePy315Lib(t, "symtable")
}
