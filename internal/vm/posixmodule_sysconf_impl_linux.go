//go:build linux

// sysconf for linux, implemented with linux's system calls and /proc and
// /sys data, with the values that os.sysconf gives with glibc 2.41 on arm64
// (sysconf(3), and the POSIX limits and minimums it gives).
//
// orochi: sysconf is a C library function and orochi's linux binary does
// not link a C library. This implements the usual linux values directly;
// the values of limits that are POSIX minimums are those minimums, so some
// obscure values can differ from those of the C library.

package vm

import (
	"math"
	"runtime"

	"golang.org/x/sys/unix"
)

const (
	scARG_MAX                = 0
	scCHILD_MAX              = 1
	scCLK_TCK                = 2
	scNGROUPS_MAX            = 3
	scOPEN_MAX               = 4
	scSTREAM_MAX             = 5
	scTZNAME_MAX             = 6
	scJOB_CONTROL            = 7
	scSAVED_IDS              = 8
	scREALTIME_SIGNALS       = 9
	scPRIORITY_SCHEDULING    = 10
	scTIMERS                 = 11
	scASYNCHRONOUS_IO        = 12
	scPRIORITIZED_IO         = 13
	scSYNCHRONIZED_IO        = 14
	scFSYNC                  = 15
	scMAPPED_FILES           = 16
	scMEMLOCK                = 17
	scMEMLOCK_RANGE          = 18
	scMEMORY_PROTECTION      = 19
	scMESSAGE_PASSING        = 20
	scSEMAPHORES             = 21
	scSHARED_MEMORY_OBJECTS  = 22
	scAIO_LISTIO_MAX         = 23
	scAIO_MAX                = 24
	scAIO_PRIO_DELTA_MAX     = 25
	scDELAYTIMER_MAX         = 26
	scMQ_OPEN_MAX            = 27
	scMQ_PRIO_MAX            = 28
	scVERSION                = 29
	scPAGESIZE               = 30
	scRTSIG_MAX              = 31
	scSEM_NSEMS_MAX          = 32
	scSEM_VALUE_MAX          = 33
	scSIGQUEUE_MAX           = 34
	scTIMER_MAX              = 35
	scBC_BASE_MAX            = 36
	scBC_DIM_MAX             = 37
	scBC_SCALE_MAX           = 38
	scBC_STRING_MAX          = 39
	scCOLL_WEIGHTS_MAX       = 40
	scEQUIV_CLASS_MAX        = 41
	scEXPR_NEST_MAX          = 42
	scLINE_MAX               = 43
	scRE_DUP_MAX             = 44
	scCHARCLASS_NAME_MAX     = 45
	sc2_VERSION              = 46
	sc2_C_BIND               = 47
	sc2_C_DEV                = 48
	sc2_FORT_DEV             = 49
	sc2_FORT_RUN             = 50
	sc2_SW_DEV               = 51
	sc2_LOCALEDEF            = 52
	scPII                    = 53
	scPII_XTI                = 54
	scPII_SOCKET             = 55
	scPII_INTERNET           = 56
	scPII_OSI                = 57
	scPOLL                   = 58
	scSELECT                 = 59
	scUIO_MAXIOV             = 60
	scPII_INTERNET_STREAM    = 61
	scPII_INTERNET_DGRAM     = 62
	scPII_OSI_COTS           = 63
	scPII_OSI_CLTS           = 64
	scPII_OSI_M              = 65
	scT_IOV_MAX              = 66
	scTHREADS                = 67
	scTHREAD_SAFE_FUNCTIONS  = 68
	scGETGR_R_SIZE_MAX       = 69
	scGETPW_R_SIZE_MAX       = 70
	scLOGIN_NAME_MAX         = 71
	scTTY_NAME_MAX           = 72
	scTHREAD_DESTRUCTOR_ITER = 73
	scTHREAD_KEYS_MAX        = 74
	scTHREAD_STACK_MIN       = 75
	scTHREAD_THREADS_MAX     = 76
	scTHREAD_ATTR_STACKADDR  = 77
	scTHREAD_ATTR_STACKSIZE  = 78
	scTHREAD_PRIORITY_SCHED  = 79
	scTHREAD_PRIO_INHERIT    = 80
	scTHREAD_PRIO_PROTECT    = 81
	scTHREAD_PROCESS_SHARED  = 82
	scNPROCESSORS_CONF       = 83
	scNPROCESSORS_ONLN       = 84
	scPHYS_PAGES             = 85
	scAVPHYS_PAGES           = 86
	scATEXIT_MAX             = 87
	scPASS_MAX               = 88
	scXOPEN_VERSION          = 89
	scXOPEN_XCU_VERSION      = 90
	scXOPEN_UNIX             = 91
	scXOPEN_CRYPT            = 92
	scXOPEN_ENH_I18N         = 93
	scXOPEN_SHM              = 94
	sc2_CHAR_TERM            = 95
	sc2_C_VERSION            = 96
	sc2_UPE                  = 97
	scXOPEN_XPG2             = 98
	scXOPEN_XPG3             = 99
	scXOPEN_XPG4             = 100
	scXBS5_ILP32_OFF32       = 125
	scXBS5_ILP32_OFFBIG      = 126
	scXBS5_LP64_OFF64        = 127
	scXBS5_LPBIG_OFFBIG      = 128
	scXOPEN_LEGACY           = 129
	scXOPEN_REALTIME         = 130
	scXOPEN_REALTIME_THREADS = 131
	scCHAR_BIT               = 101
	scCHAR_MAX               = 102
	scCHAR_MIN               = 103
	scINT_MAX                = 104
	scINT_MIN                = 105
	scLONG_BIT               = 106
	scWORD_BIT               = 107
	scMB_LEN_MAX             = 108
	scNZERO                  = 109
	scSSIZE_MAX              = 110
	scSCHAR_MAX              = 111
	scSCHAR_MIN              = 112
	scSHRT_MAX               = 113
	scSHRT_MIN               = 114
	scUCHAR_MAX              = 115
	scUINT_MAX               = 116
	scULONG_MAX              = 117
	scUSHRT_MAX              = 118
	scNL_ARGMAX              = 119
	scNL_LANGMAX             = 120
	scNL_MSGMAX              = 121
	scNL_NMAX                = 122
	scNL_SETMAX              = 123
	scNL_TEXTMAX             = 124
	scMINSIGSTKSZ            = 249
)

// rlimit_value converts an rlimit current value to sysconf's long, using
// -1 for RLIM_INFINITY where that is how sysconf represents it.
func rlimit_value(resource int, infinityAsMinusOne bool) (int64, int) {
	var rlim unix.Rlimit
	if err := unix.Getrlimit(resource, &rlim); err != nil {
		return -1, posix_errno(err)
	}
	if rlim.Cur == unix.RLIM_INFINITY && infinityAsMinusOne {
		return -1, 0
	}
	if rlim.Cur > math.MaxInt64 {
		return math.MaxInt64, 0
	}
	return int64(rlim.Cur), 0
}

// sysconf_memory_pages is the physical memory of sysinfo in pages.
func sysconf_memory_pages(available bool) (int64, int) {
	var info unix.Sysinfo_t
	if err := unix.Sysinfo(&info); err != nil {
		return -1, posix_errno(err)
	}
	mem := info.Totalram
	if available {
		mem = info.Freeram
	}
	pagesize := uint64(unix.Getpagesize())
	unit := uint64(info.Unit)
	if unit == 0 {
		unit = 1
	}
	return int64((mem * unit) / pagesize), 0
}

// sysconf_minsigstksz is the smallest stack of a signal handler:
// AT_MINSIGSTKSZ of the auxiliary vector (<linux/auxvec.h>, getauxval(3)),
// or MINSIGSTKSZ of <asm/signal.h> for a kernel that does not give it.
func sysconf_minsigstksz() int64 {
	const AT_MINSIGSTKSZ = 51
	if auxv, err := unix.Auxv(); err == nil {
		for _, entry := range auxv {
			if entry[0] == AT_MINSIGSTKSZ {
				return int64(entry[1])
			}
		}
	}
	if runtime.GOARCH == "arm64" {
		return 5120
	}
	return 2048
}

// The bounds of ARG_MAX, from execve(2): the arguments have at least the 32
// pages that they had before linux 2.6.23, and since linux 4.13 at most
// three quarters of 8 MiB, however big the stack is.
const (
	least_ARG_MAX = 32 * 4096
	most_ARG_MAX  = 8 * 1024 * 1024 / 4 * 3
)

// posix_sysconf is sysconf: its value, or -1 and errno.
func posix_sysconf(name int) (int64, int) {
	switch name {
	case scARG_MAX:
		// A quarter of the soft limit of the stack, which is the room that
		// execve gives the arguments and the environment, within the
		// bounds of execve(2).
		var rlimit unix.Rlimit
		if err := unix.Getrlimit(unix.RLIMIT_STACK, &rlimit); err == nil {
			limit := max(least_ARG_MAX, rlimit.Cur/4)
			return int64(min(limit, most_ARG_MAX)), 0
		}
		return least_ARG_MAX, 0
	case scCHILD_MAX:
		return rlimit_value(unix.RLIMIT_NPROC, true)
	case scCLK_TCK:
		return 100, 0
	case scNGROUPS_MAX:
		return 65536, 0
	case scOPEN_MAX:
		return rlimit_value(unix.RLIMIT_NOFILE, false)
	case scSTREAM_MAX:
		return 16, 0
	case scJOB_CONTROL, scSAVED_IDS, scXOPEN_UNIX,
		scXOPEN_ENH_I18N, scXOPEN_SHM, scXOPEN_LEGACY, scXOPEN_REALTIME,
		scXOPEN_REALTIME_THREADS, scXOPEN_XPG2, scXOPEN_XPG3, scXOPEN_XPG4:
		return 1, 0
	case scREALTIME_SIGNALS, scPRIORITY_SCHEDULING,
		scTIMERS, scASYNCHRONOUS_IO, scPRIORITIZED_IO, scSYNCHRONIZED_IO,
		scFSYNC, scMAPPED_FILES, scMEMLOCK, scMEMLOCK_RANGE, scMEMORY_PROTECTION,
		scMESSAGE_PASSING, scSEMAPHORES, scSHARED_MEMORY_OBJECTS,
		scTHREADS, scTHREAD_SAFE_FUNCTIONS, scTHREAD_ATTR_STACKADDR,
		scTHREAD_ATTR_STACKSIZE, scTHREAD_PRIORITY_SCHED, scTHREAD_PRIO_INHERIT,
		scTHREAD_PRIO_PROTECT, scTHREAD_PROCESS_SHARED:
		return 200809, 0 // the version of POSIX that has the option
	case scAIO_LISTIO_MAX, scAIO_MAX, scMQ_OPEN_MAX, scSEM_NSEMS_MAX, scTIMER_MAX:
		return -1, 0 // no limit
	case scAIO_PRIO_DELTA_MAX:
		return 20, 0
	case scDELAYTIMER_MAX:
		return math.MaxInt32, 0
	case scSIGQUEUE_MAX:
		return rlimit_value(unix.RLIMIT_SIGPENDING, true)
	case scMQ_PRIO_MAX:
		return 32768, 0
	case scVERSION, sc2_VERSION, sc2_CHAR_TERM, sc2_C_VERSION, sc2_C_BIND, sc2_C_DEV,
		sc2_SW_DEV, sc2_LOCALEDEF:
		return 200809, 0
	case sc2_FORT_DEV, sc2_FORT_RUN, sc2_UPE, scPOLL, scSELECT, scXOPEN_CRYPT, scTZNAME_MAX:
		return -1, 0
	case scPAGESIZE:
		return int64(unix.Getpagesize()), 0
	case scRTSIG_MAX:
		return 32, 0
	case scSEM_VALUE_MAX:
		return math.MaxInt32, 0
	case scBC_BASE_MAX, scBC_SCALE_MAX:
		return 99, 0
	case scBC_DIM_MAX, scLINE_MAX:
		return 2048, 0
	case scBC_STRING_MAX:
		return 1000, 0
	case scCOLL_WEIGHTS_MAX:
		return 255, 0
	case scPII, scPII_XTI, scPII_SOCKET, scPII_INTERNET, scPII_OSI,
		scPII_INTERNET_STREAM, scPII_INTERNET_DGRAM, scPII_OSI_COTS, scPII_OSI_CLTS,
		scPII_OSI_M, scT_IOV_MAX:
		return -1, 0
	case scEQUIV_CLASS_MAX:
		return -1, int(unix.EINVAL) // the one name of the table that is refused
	case scEXPR_NEST_MAX:
		return 32, 0
	case scRE_DUP_MAX:
		return 32767, 0
	case scCHARCLASS_NAME_MAX:
		return 2048, 0
	case scUIO_MAXIOV:
		return 1024, 0
	case scGETGR_R_SIZE_MAX, scGETPW_R_SIZE_MAX:
		return 1024, 0
	case scLOGIN_NAME_MAX:
		return 256, 0
	case scTTY_NAME_MAX:
		return 32, 0
	case scTHREAD_DESTRUCTOR_ITER:
		return 4, 0
	case scTHREAD_KEYS_MAX:
		return 1024, 0
	case scTHREAD_STACK_MIN:
		if runtime.GOARCH == "arm64" {
			return 131072, 0
		}
		return 16384, 0 // pthread_attr_setstacksize(3)
	case scTHREAD_THREADS_MAX:
		return -1, 0
	case scNPROCESSORS_CONF, scNPROCESSORS_ONLN:
		return int64(sysconf_SC_NPROCESSORS_ONLN()), 0
	case scPHYS_PAGES:
		return sysconf_memory_pages(false)
	case scAVPHYS_PAGES:
		return sysconf_memory_pages(true)
	case scATEXIT_MAX:
		return math.MaxInt32, 0
	case scPASS_MAX:
		return 8192, 0
	case scXOPEN_VERSION:
		return 700, 0
	case scXOPEN_XCU_VERSION:
		return 4, 0
	case scXBS5_ILP32_OFF32, scXBS5_ILP32_OFFBIG, scXBS5_LPBIG_OFFBIG:
		return -1, 0
	case scXBS5_LP64_OFF64:
		return 1, 0
	case scCHAR_BIT:
		return 8, 0
	case scCHAR_MAX:
		if runtime.GOARCH == "arm64" { // char is unsigned
			return 255, 0
		}
		return 127, 0
	case scCHAR_MIN:
		if runtime.GOARCH == "arm64" {
			return 0, 0
		}
		return -128, 0
	case scSCHAR_MAX:
		return 127, 0
	case scSCHAR_MIN:
		return -128, 0
	case scINT_MAX:
		return math.MaxInt32, 0
	case scINT_MIN:
		return math.MinInt32, 0
	case scLONG_BIT:
		return 64, 0
	case scWORD_BIT:
		return 32, 0
	case scMB_LEN_MAX:
		return 16, 0
	case scNZERO:
		return 20, 0
	case scSSIZE_MAX:
		return 32767, 0 // _POSIX_SSIZE_MAX
	case scSHRT_MAX:
		return 32767, 0
	case scSHRT_MIN:
		return -32768, 0
	case scUCHAR_MAX:
		return 255, 0
	case scUINT_MAX:
		return math.MaxUint32, 0
	case scULONG_MAX:
		// ULONG_MAX does not fit sysconf's signed long and becomes -1.
		return -1, 0
	case scUSHRT_MAX:
		return 65535, 0
	case scNL_ARGMAX:
		return 4096, 0
	case scNL_LANGMAX:
		return 2048, 0
	case scNL_MSGMAX, scNL_NMAX, scNL_SETMAX, scNL_TEXTMAX:
		return math.MaxInt32, 0
	case scMINSIGSTKSZ:
		return sysconf_minsigstksz(), 0
	default:
		return -1, int(unix.EINVAL)
	}
}
