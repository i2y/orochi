//go:build linux

// os.sysconf on linux: the numbers of <unistd.h> and what they stand for
// (sysconf(3), POSIX sysconf). There is no C library to ask, so the fixed
// values are those that the C library was observed to return, and the others
// come from the kernel as its documents describe.

package vm

import (
	"os"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// sysconf_fixed has the values that depend on neither the process nor the
// machine. -1 is an option that is not supported or a limit that is not
// definite, which is no error.
var sysconf_fixed = map[int]int64{
	2:   100,       // SC_CLK_TCK
	5:   16,        // SC_STREAM_MAX
	6:   -1,        // SC_TZNAME_MAX
	7:   1,         // SC_JOB_CONTROL
	8:   1,         // SC_SAVED_IDS
	9:   200809,    // SC_REALTIME_SIGNALS
	10:  200809,    // SC_PRIORITY_SCHEDULING
	11:  200809,    // SC_TIMERS
	12:  200809,    // SC_ASYNCHRONOUS_IO
	13:  200809,    // SC_PRIORITIZED_IO
	14:  200809,    // SC_SYNCHRONIZED_IO
	15:  200809,    // SC_FSYNC
	16:  200809,    // SC_MAPPED_FILES
	17:  200809,    // SC_MEMLOCK
	18:  200809,    // SC_MEMLOCK_RANGE
	19:  200809,    // SC_MEMORY_PROTECTION
	20:  200809,    // SC_MESSAGE_PASSING
	21:  200809,    // SC_SEMAPHORES
	22:  200809,    // SC_SHARED_MEMORY_OBJECTS
	23:  -1,        // SC_AIO_LISTIO_MAX
	24:  -1,        // SC_AIO_MAX
	25:  20,        // SC_AIO_PRIO_DELTA_MAX
	26:  1<<31 - 1, // SC_DELAYTIMER_MAX
	27:  -1,        // SC_MQ_OPEN_MAX
	28:  32768,     // SC_MQ_PRIO_MAX
	29:  200809,    // SC_VERSION
	31:  32,        // SC_RTSIG_MAX
	32:  -1,        // SC_SEM_NSEMS_MAX
	33:  1<<31 - 1, // SC_SEM_VALUE_MAX
	35:  -1,        // SC_TIMER_MAX
	36:  99,        // SC_BC_BASE_MAX
	37:  2048,      // SC_BC_DIM_MAX
	38:  99,        // SC_BC_SCALE_MAX
	39:  1000,      // SC_BC_STRING_MAX
	40:  255,       // SC_COLL_WEIGHTS_MAX
	42:  32,        // SC_EXPR_NEST_MAX
	43:  2048,      // SC_LINE_MAX
	44:  32767,     // SC_RE_DUP_MAX
	45:  2048,      // SC_CHARCLASS_NAME_MAX
	46:  200809,    // SC_2_VERSION
	47:  200809,    // SC_2_C_BIND
	48:  200809,    // SC_2_C_DEV
	49:  -1,        // SC_2_FORT_DEV
	50:  -1,        // SC_2_FORT_RUN
	51:  200809,    // SC_2_SW_DEV
	52:  200809,    // SC_2_LOCALEDEF
	53:  -1,        // SC_PII
	54:  -1,        // SC_PII_XTI
	55:  -1,        // SC_PII_SOCKET
	56:  -1,        // SC_PII_INTERNET
	57:  -1,        // SC_PII_OSI
	58:  -1,        // SC_POLL
	59:  -1,        // SC_SELECT
	60:  1024,      // SC_IOV_MAX SC_UIO_MAXIOV
	61:  -1,        // SC_PII_INTERNET_STREAM
	62:  -1,        // SC_PII_INTERNET_DGRAM
	63:  -1,        // SC_PII_OSI_COTS
	64:  -1,        // SC_PII_OSI_CLTS
	65:  -1,        // SC_PII_OSI_M
	66:  -1,        // SC_T_IOV_MAX
	67:  200809,    // SC_THREADS
	68:  200809,    // SC_THREAD_SAFE_FUNCTIONS
	69:  1024,      // SC_GETGR_R_SIZE_MAX
	70:  1024,      // SC_GETPW_R_SIZE_MAX
	71:  256,       // SC_LOGIN_NAME_MAX
	72:  32,        // SC_TTY_NAME_MAX
	73:  4,         // SC_THREAD_DESTRUCTOR_ITERATIONS
	74:  1024,      // SC_THREAD_KEYS_MAX
	76:  -1,        // SC_THREAD_THREADS_MAX
	77:  200809,    // SC_THREAD_ATTR_STACKADDR
	78:  200809,    // SC_THREAD_ATTR_STACKSIZE
	79:  200809,    // SC_THREAD_PRIORITY_SCHEDULING
	80:  200809,    // SC_THREAD_PRIO_INHERIT
	81:  200809,    // SC_THREAD_PRIO_PROTECT
	82:  200809,    // SC_THREAD_PROCESS_SHARED
	87:  1<<31 - 1, // SC_ATEXIT_MAX
	88:  8192,      // SC_PASS_MAX
	89:  700,       // SC_XOPEN_VERSION
	90:  4,         // SC_XOPEN_XCU_VERSION
	91:  1,         // SC_XOPEN_UNIX
	92:  -1,        // SC_XOPEN_CRYPT
	93:  1,         // SC_XOPEN_ENH_I18N
	94:  1,         // SC_XOPEN_SHM
	95:  200809,    // SC_2_CHAR_TERM
	96:  200809,    // SC_2_C_VERSION
	97:  -1,        // SC_2_UPE
	98:  1,         // SC_XOPEN_XPG2
	99:  1,         // SC_XOPEN_XPG3
	100: 1,         // SC_XOPEN_XPG4
	101: 8,         // SC_CHAR_BIT
	104: 1<<31 - 1, // SC_INT_MAX
	105: -1 << 31,  // SC_INT_MIN
	106: 64,        // SC_LONG_BIT
	107: 32,        // SC_WORD_BIT
	108: 16,        // SC_MB_LEN_MAX
	109: 20,        // SC_NZERO
	110: 32767,     // SC_SSIZE_MAX
	111: 127,       // SC_SCHAR_MAX
	112: -128,      // SC_SCHAR_MIN
	113: 32767,     // SC_SHRT_MAX
	114: -32768,    // SC_SHRT_MIN
	115: 255,       // SC_UCHAR_MAX
	116: 1<<32 - 1, // SC_UINT_MAX
	117: -1,        // SC_ULONG_MAX
	118: 65535,     // SC_USHRT_MAX
	119: 4096,      // SC_NL_ARGMAX
	120: 2048,      // SC_NL_LANGMAX
	121: 1<<31 - 1, // SC_NL_MSGMAX
	122: 1<<31 - 1, // SC_NL_NMAX
	123: 1<<31 - 1, // SC_NL_SETMAX
	124: 1<<31 - 1, // SC_NL_TEXTMAX
	125: -1,        // SC_XBS5_ILP32_OFF32
	126: -1,        // SC_XBS5_ILP32_OFFBIG
	127: 1,         // SC_XBS5_LP64_OFF64
	128: -1,        // SC_XBS5_LPBIG_OFFBIG
	129: 1,         // SC_XOPEN_LEGACY
	130: 1,         // SC_XOPEN_REALTIME
	131: 1,         // SC_XOPEN_REALTIME_THREADS

	// Numbers without a name in os.sysconf_names. 180 is HOST_NAME_MAX.
	134: -1, 135: -1, 136: -1, 140: -1, 141: -1, 142: -1, 143: -1, 144: -1,
	145: -1, 146: -1, 147: -1, 148: -1, 150: -1, 151: -1, 152: -1, 156: -1,
	158: -1, 160: -1, 161: -1, 162: -1, 163: -1, 165: -1, 166: -1, 167: -1,
	168: -1, 169: -1, 170: -1, 171: -1, 172: -1, 173: -1, 174: -1, 175: -1,
	176: -1, 177: -1, 179: -1, 181: -1, 182: -1, 183: -1, 184: -1, 237: -1,
	238: -1, 240: -1, 242: -1, 243: -1, 244: -1, 245: -1, 246: -1,
	155: 1, 157: 1, 178: 1, 239: 1,
	180: 64,
	132: 200809, 133: 200809, 137: 200809, 138: 200809, 139: 200809, 149: 200809, 153: 200809, 154: 200809,
	159: 200809, 164: 200809, 235: 200809, 236: 200809,
}

// sysconf_errno is the errno for a number that sysconf does not know.
const sysconf_errno = int(unix.EINVAL)

// The numbers of <unistd.h> whose values are computed.
const (
	sc_ARG_MAX          = 0
	sc_CHILD_MAX        = 1
	sc_NGROUPS_MAX      = 3
	sc_OPEN_MAX         = 4
	sc_PAGESIZE         = 30
	sc_SIGQUEUE_MAX     = 34
	sc_THREAD_STACK_MIN = 75
	sc_NPROCESSORS_CONF = 83
	sc_NPROCESSORS_ONLN = 84
	sc_PHYS_PAGES       = 85
	sc_AVPHYS_PAGES     = 86
	sc_CHAR_MAX         = 102
	sc_CHAR_MIN         = 103
	sc_MINSIGSTKSZ      = 249
	sc_SIGSTKSZ         = 250

	// The size, the associativity and the line size of the caches, from
	// that for instructions of level 1 to that of level 4.
	sc_CACHE_FIRST = 185
	sc_CACHE_LAST  = 199
)

// posix_sysconf behaves as sysconf(3): the value of a number, or -1 with
// EINVAL for a number that there is not.
func posix_sysconf(name int) (int64, int) {
	amd64 := runtime.GOARCH == "amd64"
	switch name {
	case sc_ARG_MAX:
		// execve(2): a quarter of the soft limit of the stack, at least 32
		// pages of 4 KiB and at most three quarters of 8 MiB.
		return min(max(int64(min(soft_limit(unix.RLIMIT_STACK), 1<<40))/4, 32*4096), 6<<20), 0
	case sc_CHILD_MAX:
		// An unlimited resource (RLIM_INFINITY) is -1, as a long.
		return int64(soft_limit(unix.RLIMIT_NPROC)), 0
	case sc_OPEN_MAX:
		return int64(soft_limit(unix.RLIMIT_NOFILE)), 0
	case sc_SIGQUEUE_MAX:
		return int64(soft_limit(unix.RLIMIT_SIGPENDING)), 0
	case sc_NGROUPS_MAX:
		// proc_sys_kernel(5); 65536 since Linux 2.6.4 (getgroups(2)).
		if text, err := os.ReadFile("/proc/sys/kernel/ngroups_max"); err == nil {
			if n, err := strconv.ParseInt(strings.TrimSpace(string(text)), 10, 32); err == nil {
				return n, 0
			}
		}
		return 65536, 0
	case sc_PAGESIZE:
		return int64(os.Getpagesize()), 0
	case sc_THREAD_STACK_MIN:
		// PTHREAD_STACK_MIN (pthread_attr_setstacksize(3)).
		if amd64 {
			return 16384, 0
		}
		return 131072, 0
	case sc_NPROCESSORS_CONF:
		return int64(count_processors("/sys/devices/system/cpu/possible", "/proc/stat")), 0
	case sc_NPROCESSORS_ONLN:
		return int64(sysconf_SC_NPROCESSORS_ONLN()), 0
	case sc_PHYS_PAGES, sc_AVPHYS_PAGES:
		var info unix.Sysinfo_t // sysinfo(2)
		if err := unix.Sysinfo(&info); err != nil {
			return -1, posix_errno(err)
		}
		n := uint64(info.Totalram)
		if name == sc_AVPHYS_PAGES {
			n = uint64(info.Freeram)
		}
		return int64(n * uint64(info.Unit) / uint64(os.Getpagesize())), 0
	case sc_CHAR_MAX, sc_CHAR_MIN:
		// The type char has a sign on x86-64 and none on arm64.
		switch {
		case name == sc_CHAR_MAX && amd64:
			return 127, 0
		case name == sc_CHAR_MAX:
			return 255, 0
		case amd64:
			return -128, 0
		}
		return 0, 0
	case sc_MINSIGSTKSZ:
		return min_signal_stack(), 0
	case sc_SIGSTKSZ:
		// Four times the minimum, in whole pages.
		page := int64(os.Getpagesize())
		return (4*min_signal_stack() + page - 1) / page * page, 0
	}
	if name >= sc_CACHE_FIRST && name <= sc_CACHE_LAST {
		// 0 is not known. The third of each cache is its line size, which
		// the C library knows on arm64 for the two caches of level 1.
		//
		// orochi: the C library asks an x86-64 processor for all of them.
		if !amd64 && (name == sc_CACHE_FIRST+2 || name == sc_CACHE_FIRST+5) {
			return 64, 0
		}
		return 0, 0
	}
	if amd64 {
		switch name {
		case 125, 126, 176, 177, 237, 238:
			// XBS5_, V6_ and V7_ILP32_OFF32 and _OFFBIG: x86-64 has a
			// 32-bit environment, arm64 has none.
			return 1, 0
		}
	}
	if value, ok := sysconf_fixed[name]; ok {
		return value, 0
	}
	return -1, sysconf_errno
}

// soft_limit is the soft limit of a resource (getrlimit(2)).
func soft_limit(resource int) uint64 {
	var limit unix.Rlimit
	if unix.Getrlimit(resource, &limit) != nil {
		return unix.RLIM_INFINITY
	}
	return limit.Cur
}

// min_signal_stack is the smallest stack for a signal handler. It depends on
// the registers of the processor, so the kernel tells it to the process
// (AT_MINSIGSTKSZ, getauxval(3)). An older kernel does not; then it is the
// MINSIGSTKSZ of <signal.h>.
func min_signal_stack() int64 {
	const AT_MINSIGSTKSZ = 51
	if auxv, err := unix.Auxv(); err == nil {
		for _, entry := range auxv {
			if entry[0] == AT_MINSIGSTKSZ {
				return int64(entry[1])
			}
		}
	}
	if runtime.GOARCH == "amd64" {
		return 2048
	}
	return 5120
}

// sysconf_SC_NPROCESSORS_ONLN is the number of processors that are online,
// which os.cpu_count returns too.
func sysconf_SC_NPROCESSORS_ONLN() int {
	return count_processors("/sys/devices/system/cpu/online", "/proc/stat")
}

// count_processors counts the processors in a list file of sysfs. Without a
// valid list it counts those of /proc/stat (proc_stat(5)), and without these
// the ones that the process may run on (sched_getaffinity(2)).
func count_processors(listFile, statFile string) int {
	if text, err := read_sysfs(listFile); err == nil {
		if n := count_cpu_list(string(text)); n > 0 {
			return n
		}
	}
	n := 0
	if text, err := os.ReadFile(statFile); err == nil {
		for line := range strings.Lines(string(text)) {
			// "cpu0 ...": the line "cpu" is the sum of the others.
			if rest, ok := strings.CutPrefix(line, "cpu"); ok && rest != "" && rest[0] >= '0' && rest[0] <= '9' {
				n++
			}
		}
	}
	if n > 0 {
		return n
	}
	var set unix.CPUSet
	if unix.SchedGetaffinity(0, &set) == nil && set.Count() > 0 {
		return set.Count()
	}
	return runtime.NumCPU()
}

// read_sysfs reads a small file of sysfs. The kernel gives such a file whole
// to one read (sysfs in its documents), which spares os.ReadFile's other
// system calls.
func read_sysfs(path string) ([]byte, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	var buf [512]byte
	n, err := unix.Read(fd, buf[:])
	if err != nil || n == len(buf) {
		return os.ReadFile(path)
	}
	return buf[:n], nil
}

// count_cpu_list counts the processors in a list as the kernel writes it
// (cputopology in its documents): numbers and ranges, "0-3,5". It returns 0
// for text that is no such list.
func count_cpu_list(text string) int {
	line, _, _ := strings.Cut(text, "\n")
	total := 0
	for _, item := range strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == ' ' }) {
		first, last, isRange := strings.Cut(item, "-")
		if !isRange {
			last = first
		}
		a, err1 := strconv.ParseUint(first, 10, 16)
		b, err2 := strconv.ParseUint(last, 10, 16)
		if err1 != nil || err2 != nil || b < a {
			return 0
		}
		total += int(b-a) + 1
	}
	return total
}
