package vm

import (
	"time"

	"golang.org/x/sys/unix"
)

// programWatchFlag is the flag of open for a descriptor that kqueue watches.
const programWatchFlag = unix.O_EVTONLY

func setBirthtimespec(st *unix.Stat_t, t unix.Timespec) { st.Btim = t }

// anonymousFile returns a descriptor for reading of a new file without a
// name, which holds data. dir is unlinkedFile's.
func anonymousFile(dir string, data []byte, modTime time.Time) (int, error) {
	return unlinkedFile(dir, data, modTime)
}
