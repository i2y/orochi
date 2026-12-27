package vm

// threadKiller returns a function that sends a signal to the thread that calls
// threadKiller.
func threadKiller() func(sig int) {
	self, _, _ := posix_syscall(posix_exec_pthread_self_trampoline_addr, 0, 0, 0)
	return func(sig int) { posix_syscall(posix_exec_pthread_kill_trampoline_addr, self, uintptr(sig), 0) }
}
