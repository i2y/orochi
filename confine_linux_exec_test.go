//go:build linux && (amd64 || arm64)

package orochi

import (
	"strings"
	"testing"
)

// TestConfineLinuxChannel checks that the code of the confined child cannot
// read what the first stage of the confinement gave the second: the memfd
// of the state is closed, and its variable gone from os.environ, even where
// the Sandbox lets the code read /proc (whose /proc/self/environ keeps the
// environment of the exec: the number of the closed memfd, not the state).
func TestConfineLinuxChannel(t *testing.T) {
	code := `import os
links = []
for name in os.listdir('/proc/self/fd'):
    try:
        links.append(os.readlink('/proc/self/fd/' + name))
    except OSError as e:
        links.append(type(e).__name__)
try:
    with open('/proc/self/environ', 'rb') as g:
        environ = g.read()
except OSError as e:
    environ = b''
(sorted(set(l for l in links if 'memfd' in l)),
 sorted(k for k in os.environ if k.startswith('OROCHI')),
 [k for k in (b'"policy"', b'"canary"', b'"carry"') if k in environ])`
	for _, sandbox := range []*Sandbox{{Read: []string{"/proc"}}, {Read: []string{"/proc"}, Exec: true}} {
		e := newChildExecutor(t, ExecOptions{Sandbox: sandbox})
		system := confinedSystem(e)
		res := execute(t, e, code)
		t.Logf("sandbox %+v (%s): %s", sandbox, system, res.Value)
		if res.Stop != StopFinished || res.Value != "([], [], [])" {
			t.Errorf("sandbox %+v: the code sees the state of the confinement:\n%s", sandbox, resultJSON(res))
		}
		if !strings.Contains(system, "re-executed") {
			t.Errorf("sandbox %+v: %q, want re-executed", sandbox, system)
		}
	}
}
