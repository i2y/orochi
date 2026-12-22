//go:build !darwin && !linux

package vm

// syslog_state is the state of the syslog module, which only darwin and
// linux have.
type syslog_state struct{}
