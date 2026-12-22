// The linux parts of posixmodule_statvfs_unix.go. statvfs(3) is a function
// of the C library over statfs(2): the items are made here from struct
// statfs, from what the two manual pages say of the fields.

package vm

import (
	"encoding/binary"

	"golang.org/x/sys/unix"
)

// st_VALID is a flag that the kernel sets in f_flags, as strace shows, and
// that statvfs(3) does not have.
const st_VALID = 0x20

// statvfs_items are the items of os.statvfs_result.
func statvfs_items(st *unix.Statfs_t) [11]Value {
	// f_fsid is an unsigned long in struct statvfs and two ints in struct
	// statfs: the same 8 bytes.
	var fsid [8]byte
	binary.NativeEndian.PutUint32(fsid[:4], uint32(st.Fsid.Val[0]))
	binary.NativeEndian.PutUint32(fsid[4:], uint32(st.Fsid.Val[1]))
	return [11]Value{
		PyLong_FromLong(int64(st.Bsize)),
		PyLong_FromLong(int64(st.Frsize)),
		PyLong_FromLongLong(int64(st.Blocks)),
		PyLong_FromLongLong(int64(st.Bfree)),
		PyLong_FromLongLong(int64(st.Bavail)),
		PyLong_FromLongLong(int64(st.Files)),
		PyLong_FromLongLong(int64(st.Ffree)),
		PyLong_FromLongLong(int64(st.Ffree)), // f_favail: statfs(2) has no count for users of its own
		PyLong_FromLong(int64(st.Flags) &^ st_VALID),
		PyLong_FromLong(int64(st.Namelen)),
		PyLong_FromUnsignedLong(binary.NativeEndian.Uint64(fsid[:])),
	}
}
