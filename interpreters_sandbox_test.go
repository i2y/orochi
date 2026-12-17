//go:build darwin || linux

package orochi

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// TestPyInterpretersSandbox checks that the interpreters that the code of a
// sandboxed interpreter makes share its sandbox: they read what it reads,
// and are refused what it is refused.
func TestPyInterpretersSandbox(t *testing.T) {
	ro, rw, out := sandboxDirs(t)
	it := startTestInterpreter(t, func(o *Options) {
		o.Sandbox = &Sandbox{Read: []string{testLib(t), ro}, Write: []string{rw}}
	})
	defer closeTestInterpreter(t, it)
	err := it.Exec(context.Background(), fmt.Sprintf(`
from concurrent import interpreters
interp = interpreters.create()
interp.prepare_main(ro=%[1]s, rw=%[2]s, out=%[3]s)
interp.exec("""
with open(ro + '/a.txt') as f:
    assert f.read() == 'hello'
with open(rw + '/b.txt', 'w') as f:
    f.write('sub')
for path, mode in [(out + '/secret', 'r'), (ro + '/c.txt', 'w')]:
    try:
        open(path, mode).close()
    except PermissionError:
        pass
    else:
        raise AssertionError('opened ' + path)
""")
interp.close()
with open(%[2]s + '/b.txt') as f:
    assert f.read() == 'sub'
`, pyStr(ro), pyStr(rw), pyStr(out)))
	if err != nil {
		t.Fatal(err)
	}
	if s := it.stderr.String(); strings.Contains(s, "Traceback") {
		t.Errorf("stderr: %s", s)
	}
}
