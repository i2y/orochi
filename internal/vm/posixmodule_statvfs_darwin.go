// The darwin parts of posixmodule_statvfs_unix.go: as CPython does,
// os.statvfs uses statfs(2), because struct statvfs has 32-bit block
// counts there, which overflow for file systems of more than 4 TB.

package vm

import "golang.org/x/sys/unix"

// The flags of f_flag (<sys/statvfs.h>).
const (
	st_RDONLY = 1
	st_NOSUID = 2
)

// statvfs_items are the items of os.statvfs_result.
func statvfs_items(st *unix.Statfs_t) [11]Value {
	flags := 0
	if st.Flags&unix.MNT_RDONLY != 0 {
		flags |= st_RDONLY
	}
	if st.Flags&unix.MNT_NOSUID != 0 {
		flags |= st_NOSUID
	}
	const NAME_MAX = 255
	return [11]Value{
		PyLong_FromLong(int64(st.Iosize)),
		PyLong_FromLong(int64(st.Bsize)),
		PyLong_FromLongLong(int64(st.Blocks)),
		PyLong_FromLongLong(int64(st.Bfree)),
		PyLong_FromLongLong(int64(st.Bavail)),
		PyLong_FromLongLong(int64(st.Files)),
		PyLong_FromLongLong(int64(st.Ffree)),
		PyLong_FromLongLong(int64(st.Ffree)),
		PyLong_FromLong(int64(flags)),
		PyLong_FromLong(NAME_MAX),
		PyLong_FromUnsignedLong(uint64(int64(st.Fsid.Val[0]))),
	}
}
