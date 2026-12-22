package gentest_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/vm"
)

// TestPlainPrograms checks that bench/compiled/plain holds the programs of
// bench/compiled without annotations, as scripts/benchplain writes them.
func TestPlainPrograms(t *testing.T) {
	var stdout, stderr bytes.Buffer
	status := vm.Py_BytesMain([]string{"orochi", "-P", "-s", "-B", "../../../scripts/benchplain/benchplain.py", "-check",
		"../../../bench/compiled"}, strings.NewReader(""), &stdout, &stderr)
	if status != 0 {
		t.Errorf("exit status %d\n%s%s", status, stdout.String(), stderr.String())
	}
}
