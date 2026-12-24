//go:build darwin || linux

package orochi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/stdlib"
)

// TestMappedFileCutExecutor checks that a session goes on in a new
// interpreter, or in a new child.
func TestMappedFileCutExecutor(t *testing.T) {
	forBackends(t, func(t *testing.T, mk mkExec) {
		rw := t.TempDir()
		e := mk(t, ExecOptions{Sandbox: &Sandbox{Write: []string{rw}}})
		code := "RW = " + pyStr(rw) + faultPrelude + "print('out', flush=True)\n"
		res := execute(t, e, code+"cut()[0]")
		if res.Stop != StopCrash || !res.SessionLost || !strings.Contains(res.Hint, "new session") {
			t.Errorf("a fault: %s", resultJSON(res))
		}
		if res = execute(t, e, "'RW' in globals()"); res.Stop != StopFinished || res.SessionLost || res.Value != "False" {
			t.Errorf("the next Execute: %s", resultJSON(res))
		}
		// A thread that goes on after its Execute.
		goes := filepath.Join(rw, "goes")
		if res = execute(t, e, code+"threading.Thread(target=lambda: (wait(lambda: os.path.exists("+pyStr(goes)+")), cut()[0]), daemon=True).start()"); res.Stop != StopFinished {
			t.Errorf("a thread: %s", resultJSON(res))
		}
		if err := os.WriteFile(goes, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		// The host learns from the next Execute that the interpreter of a child has
		// ended.
		child := e.child != nil
		if !comesTrue(func() bool {
			if !child {
				return e.ended()
			}
			res = execute(t, e, "import time; time.sleep(0.001)")
			return res.Stop != StopFinished
		}) {
			t.Fatal("the thread does not end the session")
		}
		if !child {
			res = execute(t, e, "print('ran')")
		}
		if res.Stop != StopCrash || !res.SessionLost || strings.Contains(res.Stdout, "ran") {
			t.Errorf("after the thread: %s", resultJSON(res))
		}
		if res = execute(t, e, "1 + 1"); res.Value != "2" {
			t.Errorf("the last Execute: %s", resultJSON(res))
		}
	})
	res, err := RunCode(context.Background(), "RW = "+pyStr(t.TempDir())+faultPrelude+"cut()[0]", ExecOptions{NoSandbox: true, Stdlib: stdlib.FS})
	if err != nil || res.Stop != StopCrash || !res.SessionLost {
		t.Errorf("RunCode: %v, %v", res, err)
	}
}
