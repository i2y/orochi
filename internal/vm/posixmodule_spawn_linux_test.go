//go:build linux

package vm

import "testing"

// TestPosixSpawnLinux compares posix_spawn's scheduler and the file action
// POSIX_SPAWN_CLOSEFROM, which darwin does not have, and spawnve with a
// descriptor for the program.
func TestPosixSpawnLinux(t *testing.T) {
	signalChildCheck()
	checkSignalProgram(t, "program", posixSpawnPrelude+`
T = os.sched_param
for scheduler in [(None, T(0)), (os.SCHED_OTHER, T(0)), (os.SCHED_BATCH, T(0)), (99, T(0)), (None, T(5)),
                  (None, 0), (None,), (1, 2, 3), ('x', T(0)), (os.SCHED_OTHER, T(5))]:
    sh(scheduler, 'exit 3', scheduler=scheduler)
C = os.POSIX_SPAWN_CLOSEFROM
os.dup2(1, 9)
sh('closefrom', 'echo x 2>/dev/null >&9; exit $?', file_actions=[(C, 5)])
sh('closefrom', 'echo x >&9', file_actions=[(C, 10)])
sh('closefrom', 'exit 1', file_actions=[(C, -1)])
sh('closefrom', 'exit 1', file_actions=[(C,)])
fd = os.open('/bin/sh', os.O_RDONLY)
show('spawnve descriptor', os.spawnve, os.P_WAIT, fd, ['sh', '-c', 'exit 8'], {})
`)
}
