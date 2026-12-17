//go:build !orochi_nosqlite && !(darwin || linux)

package vm

import "modernc.org/libc"

// The sandbox is not implemented here (sandbox_windows.go): no interpreter
// has one.

func sqliteInstallSandboxHooks(tls *libc.TLS) {}

func sqliteSandboxHooksReady() bool { return false }
