// The linux part of syslogmodule.go: the functions of syslog(3), from that
// manual page and RFC 3164, the format of the messages that the system
// loggers read from the socket /dev/log.

package vm

import (
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

var syslog_platform_constants []syslog_constant

// syslog_libc is the state of the functions of syslog(3).
type syslog_libc struct {
	ident    string
	logopt   int32
	facility int32
	mask     int32 // 0 before the first setlogmask(): all priorities
	conn     net.Conn
	path     string // the socket of the system logger, "" for /dev/log
}

func (st *syslog_libc) openlog(ident string, logopt, facility int32) {
	st.ident, st.logopt = ident, logopt
	st.facility = facility
	if facility == 0 {
		/* LOG_KERN can't be generated from user processes; LOG_USER is
		   the default. */
		st.facility = LOG_USER
	}
	if logopt&LOG_NDELAY != 0 {
		st.connect()
	}
}

func (st *syslog_libc) closelog() {
	if st.conn != nil {
		st.conn.Close()
		st.conn = nil
	}
}

func (st *syslog_libc) setlogmask(maskpri int32) int32 {
	old := st.mask
	if old == 0 {
		old = 0xff
	}
	/* If the mask argument is 0, the current log mask is not modified. */
	if maskpri != 0 {
		st.mask = maskpri
	}
	return old
}

// connect connects to the socket of the system logger, whose type is the
// logger's choice.
func (st *syslog_libc) connect() bool {
	if st.conn != nil {
		return true
	}
	path := st.path
	if path == "" {
		path = "/dev/log"
	}
	for _, network := range []string{"unixgram", "unix"} {
		if conn, err := net.DialTimeout(network, path, time.Second); err == nil {
			st.conn = conn
			return true
		}
	}
	return false
}

// send sends a message, again on a new connection if the logger has started
// anew since the last one.
func (st *syslog_libc) send(message string) bool {
	for range 2 {
		if !st.connect() {
			return false
		}
		st.conn.SetWriteDeadline(time.Now().Add(time.Second))
		data := message
		if st.conn.RemoteAddr().Network() == "unix" {
			data += "\n"
		}
		if _, err := st.conn.Write([]byte(data)); err == nil {
			return true
		}
		st.closelog()
	}
	return false
}

func (st *syslog_libc) syslog(rt *_PyRuntimeState, priority int32, message string) {
	if priority&^0x3ff != 0 || st.setlogmask(0)&(1<<(priority&7)) == 0 {
		return
	}
	if priority&^7 == 0 {
		priority |= st.facility
	}
	line := syslog_line(st.ident, st.logopt, message)
	if st.logopt&LOG_PERROR != 0 {
		putsNoraise(rt.stderr, line+"\n")
	}
	stamp := time.Now().Format(time.Stamp)
	if st.send("<"+strconv.Itoa(int(priority))+">"+stamp+" "+line) || st.logopt&LOG_CONS == 0 {
		return
	}
	/* Write directly to the system console if there is an error while
	   sending to the system logger. */
	if console, err := os.OpenFile("/dev/console", os.O_WRONLY, 0); err == nil {
		console.WriteString(line + "\r\n")
		console.Close()
	}
}

// syslog_line returns the message with its tag, "ident[pid]: message".
func syslog_line(ident string, logopt int32, message string) string {
	if logopt&LOG_PID != 0 {
		ident += "[" + strconv.Itoa(os.Getpid()) + "]"
	}
	return ident + ": " + strings.TrimSuffix(message, "\n")
}
