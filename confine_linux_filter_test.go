//go:build linux && (amd64 || arm64)

package orochi

import (
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"
)

// bpfRun runs a classic BPF program of seccomp on the struct seccomp_data of
// nr, arch and args, with an interpreter of the instructions that the filter
// uses, apart from the kernel: Docker's own filter refuses some of the same
// system calls, which would hide a rule that the confinement lost.
func bpfRun(t *testing.T, prog []unix.SockFilter, nr int, arch uint32, args ...uint64) uint32 {
	t.Helper()
	var data [64]byte
	binary.LittleEndian.PutUint32(data[0:], uint32(nr))
	binary.LittleEndian.PutUint32(data[4:], arch)
	for i, a := range args {
		binary.LittleEndian.PutUint64(data[16+8*i:], a)
	}
	var acc uint32
	for pc := 0; pc < len(prog); pc++ {
		ins := prog[pc]
		switch ins.Code {
		case unix.BPF_LD | unix.BPF_W | unix.BPF_ABS:
			if ins.K%4 != 0 || ins.K+4 > uint32(len(data)) {
				t.Fatalf("instruction %d loads at %d", pc, ins.K)
			}
			acc = binary.LittleEndian.Uint32(data[ins.K:])
		case unix.BPF_ALU | unix.BPF_AND | unix.BPF_K:
			acc &= ins.K
		case unix.BPF_JMP | unix.BPF_JA:
			pc += int(ins.K)
		case unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K,
			unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K:
			var cond bool
			switch ins.Code &^ (unix.BPF_JMP | unix.BPF_K) {
			case unix.BPF_JEQ:
				cond = acc == ins.K
			case unix.BPF_JGE:
				cond = acc >= ins.K
			case unix.BPF_JSET:
				cond = acc&ins.K != 0
			}
			if cond {
				pc += int(ins.Jt)
			} else {
				pc += int(ins.Jf)
			}
		case unix.BPF_RET | unix.BPF_K:
			return ins.K
		default:
			t.Fatalf("instruction %d: code %#x", pc, ins.Code)
		}
	}
	t.Fatal("the program ends without a return")
	return 0
}

// TestConfineLinuxFilter checks the decisions of the seccomp filter for each
// policy, against a list of its own of what the filter must refuse.
func TestConfineLinuxFilter(t *testing.T) {
	const (
		allow  = uint32(unix.SECCOMP_RET_ALLOW)
		eperm  = unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)
		enosys = unix.SECCOMP_RET_ERRNO | uint32(unix.ENOSYS)
		kill   = uint32(unix.SECCOMP_RET_KILL_PROCESS)
	)
	name := func(r uint32) string {
		switch r {
		case allow:
			return "allow"
		case eperm:
			return "EPERM"
		case enosys:
			return "ENOSYS"
		case kill:
			return "kill"
		}
		return fmt.Sprintf("%#x", r)
	}
	// What the doc comments of seccompDenied and docs/go-api.md say the filter refuses, always.
	denied := map[string]int{
		"ptrace": unix.SYS_PTRACE, "process_vm_readv": unix.SYS_PROCESS_VM_READV,
		"process_vm_writev": unix.SYS_PROCESS_VM_WRITEV, "mount": unix.SYS_MOUNT, "umount2": unix.SYS_UMOUNT2,
		"pivot_root": unix.SYS_PIVOT_ROOT, "unshare": unix.SYS_UNSHARE, "setns": unix.SYS_SETNS,
		"bpf": unix.SYS_BPF, "perf_event_open": unix.SYS_PERF_EVENT_OPEN, "userfaultfd": unix.SYS_USERFAULTFD,
		"io_uring_setup": unix.SYS_IO_URING_SETUP, "io_uring_enter": unix.SYS_IO_URING_ENTER,
		"io_uring_register": unix.SYS_IO_URING_REGISTER, "keyctl": unix.SYS_KEYCTL, "add_key": unix.SYS_ADD_KEY,
		"request_key": unix.SYS_REQUEST_KEY, "kexec_load": unix.SYS_KEXEC_LOAD,
		"kexec_file_load": unix.SYS_KEXEC_FILE_LOAD, "init_module": unix.SYS_INIT_MODULE,
		"finit_module": unix.SYS_FINIT_MODULE, "delete_module": unix.SYS_DELETE_MODULE,
		"open_by_handle_at": unix.SYS_OPEN_BY_HANDLE_AT, "settimeofday": unix.SYS_SETTIMEOFDAY,
		"clock_settime": unix.SYS_CLOCK_SETTIME, "clock_adjtime": unix.SYS_CLOCK_ADJTIME,
		"adjtimex": unix.SYS_ADJTIMEX, "swapon": unix.SYS_SWAPON, "swapoff": unix.SYS_SWAPOFF,
		"reboot": unix.SYS_REBOOT, "acct": unix.SYS_ACCT, "pidfd_getfd": unix.SYS_PIDFD_GETFD,
		"fsopen": unix.SYS_FSOPEN, "fsmount": unix.SYS_FSMOUNT, "move_mount": unix.SYS_MOVE_MOUNT,
		"open_tree": unix.SYS_OPEN_TREE, "chroot": unix.SYS_CHROOT,
	}
	for k, v := range filterArchDenied {
		denied[k] = v
	}
	namespaces := map[string]uint64{"CLONE_NEWNS": unix.CLONE_NEWNS, "CLONE_NEWUSER": unix.CLONE_NEWUSER,
		"CLONE_NEWPID": unix.CLONE_NEWPID, "CLONE_NEWNET": unix.CLONE_NEWNET, "CLONE_NEWIPC": unix.CLONE_NEWIPC,
		"CLONE_NEWUTS": unix.CLONE_NEWUTS, "CLONE_NEWCGROUP": unix.CLONE_NEWCGROUP}
	// The flags of a thread of the Go runtime, and of a fork of a C library.
	const goThread = unix.CLONE_VM | unix.CLONE_FS | unix.CLONE_FILES | unix.CLONE_SIGHAND |
		unix.CLONE_SYSVSEM | unix.CLONE_THREAD
	const fork = unix.CLONE_CHILD_SETTID | unix.CLONE_CHILD_CLEARTID | uint64(unix.SIGCHLD)
	other := uint64(os.Getpid() + 1)

	for _, abi := range []int{1, 6, 7, 9} {
		for _, pol := range []struct {
			name      string
			net, exec bool
		}{{"neither", false, false}, {"exec", false, true}, {"net", true, false}, {"net and exec", true, true}} {
			p := confinePolicy{net: pol.net, exec: pol.exec}
			prog, err := seccompFilter(p, abi)
			if err != nil {
				t.Fatal(err)
			}
			check := func(what string, want uint32, nr int, args ...uint64) {
				t.Helper()
				if got := bpfRun(t, prog, nr, seccompAuditArch, args...); got != want {
					t.Errorf("ABI %d, %s: %s: %s, want %s", abi, pol.name, what, name(got), name(want))
				}
			}
			for what, nr := range denied {
				check(what, eperm, nr)
			}
			// Another architecture is killed, whatever its call.
			for _, arch := range []uint32{unix.AUDIT_ARCH_I386, unix.AUDIT_ARCH_ARM, unix.AUDIT_ARCH_X86_64, unix.AUDIT_ARCH_AARCH64} {
				if arch == seccompAuditArch {
					continue
				}
				if got := bpfRun(t, prog, unix.SYS_READ, arch); got != kill {
					t.Errorf("ABI %d, %s: arch %#x: %s, want kill", abi, pol.name, arch, name(got))
				}
			}
			if runtime.GOARCH == "amd64" {
				check("x32 read", kill, 0x40000000|unix.SYS_READ)
			}
			check("read", allow, unix.SYS_READ)
			check("openat", allow, unix.SYS_OPENAT)
			check("socketpair", allow, unix.SYS_SOCKETPAIR, unix.AF_UNIX, unix.SOCK_STREAM)
			check("clone3", enosys, unix.SYS_CLONE3)
			check("clone of a thread", allow, unix.SYS_CLONE, goThread)
			check("clone of a fork", allow, unix.SYS_CLONE, fork)
			for flag, v := range namespaces {
				check("clone "+flag, eperm, unix.SYS_CLONE, fork|v)
			}
			check("ioctl TIOCGWINSZ", allow, unix.SYS_IOCTL, 0, unix.TIOCGWINSZ)
			check("ioctl TIOCSTI", eperm, unix.SYS_IOCTL, 0, unix.TIOCSTI)
			check("ioctl TIOCSTI with a high half", eperm, unix.SYS_IOCTL, 0, 1<<32|unix.TIOCSTI)
			check("ioctl TIOCLINUX", eperm, unix.SYS_IOCTL, 0, unix.TIOCLINUX)
			check("personality 0", allow, unix.SYS_PERSONALITY, 0)
			check("personality query", allow, unix.SYS_PERSONALITY, 0xffffffff)
			check("personality ADDR_NO_RANDOMIZE", eperm, unix.SYS_PERSONALITY, 0x0040000)
			check("personality PER_LINUX32", eperm, unix.SYS_PERSONALITY, 0x0008)

			// Processes and signals.
			ex := eperm
			if pol.exec {
				ex = allow
			}
			check("execve", ex, unix.SYS_EXECVE)
			check("execveat", ex, unix.SYS_EXECVEAT)
			for what, nr := range map[string]int{"kill": unix.SYS_KILL, "tgkill": unix.SYS_TGKILL,
				"rt_sigqueueinfo": unix.SYS_RT_SIGQUEUEINFO} {
				check(what+" self", allow, nr, uint64(os.Getpid()))
				check(what+" other", ex, nr, other)
			}
			check("tkill", ex, unix.SYS_TKILL, other)
			check("pidfd_send_signal", ex, unix.SYS_PIDFD_SEND_SIGNAL)

			// Sockets.
			ip := eperm
			if pol.net {
				ip = allow
			}
			inert := !pol.net && !pol.exec
			tcp := ip
			if inert {
				tcp = allow
			}
			check("socket inet tcp", tcp, unix.SYS_SOCKET, unix.AF_INET, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
			check("socket inet6 tcp", tcp, unix.SYS_SOCKET, unix.AF_INET6, unix.SOCK_STREAM, unix.IPPROTO_TCP)
			check("socket inet udp", tcp, unix.SYS_SOCKET, unix.AF_INET, unix.SOCK_DGRAM, 0)
			check("socket inet6 udp", tcp, unix.SYS_SOCKET, unix.AF_INET6, unix.SOCK_DGRAM|unix.SOCK_NONBLOCK, unix.IPPROTO_UDP)
			check("socket inet udplite", ip, unix.SYS_SOCKET, unix.AF_INET, unix.SOCK_DGRAM, unix.IPPROTO_UDPLITE)
			check("socket inet icmp", ip, unix.SYS_SOCKET, unix.AF_INET, unix.SOCK_DGRAM, unix.IPPROTO_ICMP)
			check("socket inet raw", ip, unix.SYS_SOCKET, unix.AF_INET, unix.SOCK_RAW, 1)
			check("socket inet sctp", ip, unix.SYS_SOCKET, unix.AF_INET, unix.SOCK_STREAM, unix.IPPROTO_SCTP)
			check("socket inet mptcp", ip, unix.SYS_SOCKET, unix.AF_INET, unix.SOCK_STREAM, unix.IPPROTO_MPTCP)
			check("socket netlink", ip, unix.SYS_SOCKET, unix.AF_NETLINK, unix.SOCK_RAW, 0)
			for what, family := range map[string]uint64{"packet": unix.AF_PACKET, "vsock": unix.AF_VSOCK,
				"bluetooth": unix.AF_BLUETOOTH, "alg": unix.AF_ALG, "key": unix.AF_KEY} {
				check("socket "+what, eperm, unix.SYS_SOCKET, family, unix.SOCK_RAW, 0)
			}
			ux := eperm
			if abi >= 9 && !inert {
				ux = allow
			}
			check("socket unix", ux, unix.SYS_SOCKET, unix.AF_UNIX, unix.SOCK_STREAM, 0)
			addressed := allow
			if inert {
				addressed = eperm
			}
			for what, nr := range map[string]int{"connect": unix.SYS_CONNECT, "bind": unix.SYS_BIND,
				"listen": unix.SYS_LISTEN, "sendmsg": unix.SYS_SENDMSG, "sendmmsg": unix.SYS_SENDMMSG} {
				check(what, addressed, nr)
			}
			for what, opt := range map[string][2]uint64{
				"IP_ADD_MEMBERSHIP": {unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP}, "IP_ADD_SOURCE_MEMBERSHIP": {unix.IPPROTO_IP, unix.IP_ADD_SOURCE_MEMBERSHIP},
				"MCAST_JOIN_GROUP": {unix.IPPROTO_IP, unix.MCAST_JOIN_GROUP}, "MCAST_JOIN_SOURCE_GROUP": {unix.IPPROTO_IP, unix.MCAST_JOIN_SOURCE_GROUP},
				"IPV6_ADD_MEMBERSHIP": {unix.IPPROTO_IPV6, unix.IPV6_ADD_MEMBERSHIP}, "IPV6_JOIN_ANYCAST": {unix.IPPROTO_IPV6, unix.IPV6_JOIN_ANYCAST},
				"MCAST_JOIN_GROUP v6": {unix.IPPROTO_IPV6, unix.MCAST_JOIN_GROUP}, "MCAST_JOIN_SOURCE_GROUP v6": {unix.IPPROTO_IPV6, unix.MCAST_JOIN_SOURCE_GROUP},
			} {
				check("setsockopt "+what, addressed, unix.SYS_SETSOCKOPT, 3, opt[0], opt[1])
			}
			check("setsockopt SO_REUSEADDR", allow, unix.SYS_SETSOCKOPT, 3, unix.SOL_SOCKET, unix.SO_REUSEADDR)
			check("setsockopt IP_TTL", allow, unix.SYS_SETSOCKOPT, 3, unix.IPPROTO_IP, unix.IP_TTL)
			check("setsockopt TCP_NODELAY", allow, unix.SYS_SETSOCKOPT, 3, unix.IPPROTO_TCP, unix.TCP_NODELAY)
			check("sendto without an address", allow, unix.SYS_SENDTO, 3, 0x1000, 1, 0, 0, 0)
			check("sendto to an address", addressed, unix.SYS_SENDTO, 3, 0x1000, 1, 0, 0x7f0000001000, 16)
			check("sendto to a low address", addressed, unix.SYS_SENDTO, 3, 0x1000, 1, 0, 0x1000, 16)
			check("sendto to a high address", addressed, unix.SYS_SENDTO, 3, 0x1000, 1, 0, 0x7f00000000000000, 16)
		}
	}
}
