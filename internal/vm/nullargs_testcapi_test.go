//go:build testcapi

package vm

import (
	"strings"
	"testing"
)

// TestNullArguments checks that the functions of the number
// protocol raise SystemError for a NULL argument, as C's do.
func TestNullArguments(t *testing.T) {
	ts := listThreadState(t)
	for _, c := range []struct {
		name string
		call func() Value
		want string
	}{
		{"PyNumber_Negative", func() Value { return PyNumber_Negative(ts, NULL) }, "SystemError: null argument to internal routine"},
		{"PyNumber_Positive", func() Value { return PyNumber_Positive(ts, NULL) }, "SystemError: null argument to internal routine"},
		{"PyNumber_Invert", func() Value { return PyNumber_Invert(ts, NULL) }, "SystemError: null argument to internal routine"},
		{"PyNumber_Absolute", func() Value { return PyNumber_Absolute(ts, NULL) }, "SystemError: null argument to internal routine"},
	} {
		if res := c.call(); !res.IsNULL() {
			t.Errorf("%s does not return NULL", c.name)
		}
		if PyErr_Occurred(ts) == nil {
			t.Errorf("%s sets no exception", c.name)
			continue
		}
		if got := formatExceptionForPanic(ts); !strings.Contains(got, c.want) {
			t.Errorf("%s raises %q, want %q", c.name, got, c.want)
		}
		PyErr_Clear(ts)
	}
}
