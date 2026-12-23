package greenlet

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// suiteDifferences are the tests of greenlet 3.5.6 that fail on orochi, with the
// reason. CPython 3.15.3 passes them all.
var suiteDifferences = map[string]string{
	// They need an object to go with its last reference, or count references.
	"test_contextvars.test_context_assignment_while_running":       "sys.getrefcount",
	"test_greenlet.test_dealloc_catches_GreenletExit_throws_other": "dropped",
	"test_greenlet.test_dealloc_switch_args_not_lost":              "dropped",
	"test_greenlet.test_parent_restored_on_kill":                   "dropped",
	"test_greenlet.test_reentrant_switch_run_callable_has_del":     "dropped",
	"test_greenlet.test_two_recursive_children":                    "sys.getrefcount",
	"test_greenlet_trash.test_it":                                  "dropped",
	"test_leaks.test_kwarg_refs":                                   "sys.getrefcount",
	"test_weakref.test_dealloc_weakref":                            "dropped",
	// The end of a thread ends its greenlets, whose frames are gone then. C
	// leaves them in memory.
	"test_greenlet.test_throw_to_dead_thread_doesnt_crash": "gr_frame is None",
	// The test wants the process to crash. orochi raises SystemError.
	"test_greenlet.test_failed_to_slp_switch_into_running": "no crash",
	// They import greenlet's extension module for tests.
	"test_greenlet.test_get_stack_with_nested_c_calls":                                "_test_extension_cpp",
	"test_interpreter_shutdown.test_api_getcurrent_no_system_error_at_module_gc_time": "_test_extension",
	"test_interpreter_shutdown.test_switch_no_error_at_module_gc_time":                "_test_extension",
}

// TestSuite runs greenlet's own tests, those of its wheel that do not test the C
// interface. $OROCHI_GREENLET_SITE is a PYTHONPATH whose first directory has the
// package greenlet of the wheel, without its extension modules, and which has
// modules psutil and objgraph too. $OROCHI_GREENLET_PYTHON is the orochi command,
// which the tests start again.
func TestSuite(t *testing.T) {
	site, python := os.Getenv("OROCHI_GREENLET_SITE"), os.Getenv("OROCHI_GREENLET_PYTHON")
	if site == "" || python == "" {
		t.Skip("OROCHI_GREENLET_SITE and OROCHI_GREENLET_PYTHON are not set")
	}
	files, err := filepath.Glob(filepath.Join(filepath.SplitList(site)[0], "greenlet", "tests", "test_*.py"))
	if err != nil || len(files) == 0 {
		t.Fatal("no tests", err)
	}
	failed := regexp.MustCompile(`(?m)^(?:ERROR|FAIL): (\w+) \(greenlet\.tests\.(\w+)\.`)
	ran := regexp.MustCompile(`(?m)^Ran (\d+) tests? in`)
	total := 0
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".py")
		if name == "test_cpp" || name == "test_extension_interface" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			var stderr bytes.Buffer
			out, _ := runPython(fmt.Sprintf(`
import os, subprocess, sys
env = {'PATH': '/usr/bin:/bin', 'HOME': %q, 'PYTHONPATH': %q, 'PYTHONDONTWRITEBYTECODE': '1', 'GREENLET_SKIP_LEAKCHECKS': '1'}
r = subprocess.run([%q, '-m', 'unittest', 'greenlet.tests.%s'], env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=300)
print(r.stdout.decode('utf-8', 'replace'))
`, t.TempDir(), site, python, name), &stderr)
			m := ran.FindStringSubmatch(out)
			if m == nil {
				t.Fatalf("no result:\n%s%s", out, stderr.String())
			}
			n, _ := strconv.Atoi(m[1])
			total += n
			var tests []string
			for _, m := range failed.FindAllStringSubmatch(out, -1) {
				tests = append(tests, name+"."+m[1])
			}
			slices.Sort(tests)
			for _, test := range slices.Compact(tests) {
				if suiteDifferences[test] == "" {
					t.Errorf("%s failed:\n%s", test, out)
				}
			}
			for test := range suiteDifferences {
				if strings.HasPrefix(test, name+".") && !slices.Contains(tests, test) {
					t.Logf("%s passes", test)
				}
			}
		})
	}
	t.Logf("%d tests", total)
}
