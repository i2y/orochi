package vm

import (
	"net"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"
)

// TestSyslogSocket reads what syslog() sends to a logger's socket, of both
// types, and checks that it finds a logger that has started anew.
func TestSyslogSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	want := func(got []byte, pattern string) {
		t.Helper()
		pattern = "^" + pattern + "$"
		if !regexp.MustCompile(pattern).Match(got) {
			t.Errorf("got %q, want %s", got, pattern)
		}
	}
	const stamp = `[A-Z][a-z]{2} [ 1-3][0-9] [0-9]{2}:[0-9]{2}:[0-9]{2} `
	buf := make([]byte, 1000)

	st := &syslog_libc{path: path}
	st.openlog("none", 0, LOG_USER)
	st.syslog(nil, LOG_INFO, "nobody listens")
	for range 2 {
		c, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
		if err != nil {
			t.Fatal(err)
		}
		c.SetReadDeadline(time.Now().Add(20 * time.Second))
		read := func() []byte {
			t.Helper()
			n, err := c.Read(buf)
			if err != nil {
				t.Fatal(err)
			}
			return buf[:n]
		}
		st.openlog("prog", 0, LOG_USER)
		st.syslog(nil, LOG_INFO, "hello\n")
		want(read(), "<14>"+stamp+"prog: hello")
		st.openlog("prog", LOG_PID|LOG_NDELAY, 2<<3)
		st.setlogmask(1<<LOG_ERR | 1<<LOG_NOTICE)
		st.syslog(nil, LOG_INFO, "masked")
		st.syslog(nil, LOG_ERR, "a %s")
		want(read(), "<19>"+stamp+`prog\[[0-9]+\]: a %s`)
		st.syslog(nil, 16<<3|LOG_NOTICE, "local0")
		want(read(), "<133>"+stamp+`prog\[[0-9]+\]: local0`)
		st.setlogmask(0xff)
		c.Close()
		os.Remove(path)
	}
	st.closelog()

	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	st.openlog("prog", LOG_NDELAY, 0)
	c, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(20 * time.Second))
	st.syslog(nil, LOG_INFO, "stream")
	n, err := c.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	want(buf[:n], "<14>"+stamp+"prog: stream\n")
	st.closelog()
}
