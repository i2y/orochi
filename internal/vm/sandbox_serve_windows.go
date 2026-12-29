package vm

// Windows has no sandbox (NewSandbox).

func sandboxListenName(ts *ThreadState, host string, port int) (string, bool) {
	sandboxRaiseHost(ts, host, port)
	return "", false
}
