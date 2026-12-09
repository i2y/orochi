package vm

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// programDifferences are the known differences between orochi's and
// CPython's runs of the programs of testdata/programs, by file name, with
// their reasons. A program listed here is still run; the test fails if
// its output stops differing, so the entry can be removed.
var programDifferences = map[string]string{}

// TestPrograms runs each program of testdata/programs with orochi and
// with CPython, and compares their standard output, standard error and
// exit status.
func TestPrograms(t *testing.T) {
	python := cpython(t)
	files, err := filepath.Glob(filepath.Join("..", "..", "testdata", "programs", "*.py"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no programs in testdata/programs")
	}
	for _, file := range files {
		name := filepath.Base(file)
		t.Run(strings.TrimSuffix(name, ".py"), func(t *testing.T) {
			wantOut, wantErr, wantStatus := runProgramCPython(t, python, file)
			gotOut, gotErr, gotStatus := runProgramOrochi(file)
			same := gotOut == wantOut && gotErr == wantErr && gotStatus == wantStatus
			if reason, ok := programDifferences[name]; ok {
				if same {
					t.Errorf("%s now runs as in CPython; remove it from programDifferences (%s)", name, reason)
				}
				return
			}
			if gotStatus != wantStatus {
				t.Errorf("exit status %d, want %d", gotStatus, wantStatus)
			}
			if gotOut != wantOut {
				t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
			}
			if gotErr != wantErr {
				t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
			}
		})
	}
}

// runProgramCPython runs file with CPython and returns its standard
// output, standard error and exit status.
func runProgramCPython(t *testing.T, python, file string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(python, "-P", "-s", "-B", file)
	cmd.Env = cpytest.Env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	status := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("python3: %v", err)
		}
		status = exitErr.ExitCode()
	}
	return stdout.String(), stderr.String(), status
}

// runProgramOrochi runs file with orochi as the orochi command does and
// returns its standard output, standard error and exit status.
func runProgramOrochi(file string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	status := Py_BytesMain([]string{"orochi", "-P", "-s", "-B", file}, strings.NewReader(""), &stdout, &stderr)
	return stdout.String(), stderr.String(), processExitStatus(status)
}

// processExitStatus is the exit status that a process exiting with status
// reports, as exit() truncates it: its low 8 bits on Unix, the whole
// 32-bit value on Windows.
func processExitStatus(status int) int {
	if runtime.GOOS == "windows" {
		return int(uint32(status))
	}
	return status & 0xff
}

// runOrochi runs the Python source src in-process as `orochi -P -s -B -c
// src` does, with an empty standard input, and returns its standard output,
// standard error and exit status. Compare with runCPythonFull.
func runOrochi(src string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	status := Py_BytesMain([]string{"orochi", "-P", "-s", "-B", "-c", src}, strings.NewReader(""), &stdout, &stderr)
	return stdout.String(), stderr.String(), processExitStatus(status)
}

// runCPythonFull runs the Python source src with CPython 3.14 as
// `python3 -P -s -B -c src` and returns its standard output, standard error
// and exit status.
func runCPythonFull(t testing.TB, src string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(cpython(t), "-P", "-s", "-B", "-c", src)
	cmd.Env = cpytest.Env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	status := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("python3: %v", err)
		}
		status = exitErr.ExitCode()
	}
	return stdout.String(), stderr.String(), status
}

// checkSameAsCPython runs src with orochi and with CPython and fails the
// test when their standard output, standard error or exit status differ.
func checkSameAsCPython(t *testing.T, src string) {
	t.Helper()
	wantOut, wantErr, wantStatus := runCPythonFull(t, src)
	gotOut, gotErr, gotStatus := runOrochi(src)
	if gotStatus != wantStatus {
		t.Errorf("exit status %d, want %d", gotStatus, wantStatus)
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// lineDiff shows the first lines where got and want differ.
func lineDiff(got, want string) string {
	g := strings.Split(got, "\n")
	w := strings.Split(want, "\n")
	var b strings.Builder
	shown := 0
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl == wl {
			continue
		}
		b.WriteString("line ")
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteString(":\n  got:  ")
		b.WriteString(gl)
		b.WriteString("\n  want: ")
		b.WriteString(wl)
		b.WriteString("\n")
		if shown++; shown == 10 {
			b.WriteString("...\n")
			break
		}
	}
	return b.String()
}
