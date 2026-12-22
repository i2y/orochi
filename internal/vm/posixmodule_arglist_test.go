//go:build darwin || linux

package vm

import "testing"

// TestExecArgumentsLength passes lists and tuples of arguments whose
// __len__ does not tell the truth.
func TestExecArgumentsLength(t *testing.T) {
	checkChildSameAsCPython(t, `
import os
def step(f, *args):
    try:
        print(f(*args))
    except Exception as e:
        print(type(e).__name__, e)
class L(list):
    def __len__(self):
        return n
class T(tuple):
    def __len__(self):
        return n
for n in 2, 0, -1, 2**62:
    print(n)
    for args in L(['a']), T(['a']):
        step(os.execv, '/nonexistent', args)
        step(os.execve, '/nonexistent', args, {})
        step(os.posix_spawn, '/nonexistent', args, {})
        step(os.spawnv, os.P_WAIT, '/nonexistent', args)
`)
}
