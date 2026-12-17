//go:build linux && (arm64 || loong64 || riscv64)

package fdlimit

// __NR_prlimit64 of linux's include/uapi/asm-generic/unistd.h, the system
// call table of these architectures.
const sysPrlimit64 = 261
