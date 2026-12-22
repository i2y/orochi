package serve

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// proxies are the addresses whose X-Forwarded-For and X-Forwarded-Proto
// count.
type proxies struct {
	all  bool
	nets []netip.Prefix
}

// newProxies reads a list of addresses and networks, with commas, or "*" for
// all, which is an error in a list: it would make the others mean nothing. It
// returns nil for an empty one.
func newProxies(list string) (*proxies, error) {
	p := &proxies{all: strings.TrimSpace(list) == "*"}
	if p.all {
		return p, nil
	}
	for item := range strings.SplitSeq(list, ",") {
		item = strings.TrimSpace(item)
		switch {
		case item == "":
		default:
			prefix, err := netip.ParsePrefix(item)
			if err != nil {
				addr, err := netip.ParseAddr(item)
				if err != nil {
					return nil, errors.New("no address and no network: " + strconv.Quote(item))
				}
				addr = addr.Unmap() // as trust does with that of a client
				prefix = netip.PrefixFrom(addr, addr.BitLen())
			}
			p.nets = append(p.nets, prefix)
		}
	}
	if p.nets == nil {
		return nil, nil
	}
	return p, nil
}

func (p *proxies) trust(host string) bool {
	if p.all {
		return true
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, n := range p.nets {
		if n.Contains(addr) {
			return true
		}
	}
	return false
}

// handler gives next the requests of a proxy with the address and the scheme
// of the proxy's client.
func (p *proxies) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		proto, client := r.Header["X-Forwarded-Proto"], r.Header["X-Forwarded-For"]
		if proto == nil && client == nil {
			next.ServeHTTP(rw, r)
			return
		}
		if host, _, err := net.SplitHostPort(r.RemoteAddr); err != nil || !p.trust(host) {
			next.ServeHTTP(rw, r)
			return
		}
		changed := *r
		if proto != nil {
			switch strings.TrimSpace(proto[len(proto)-1]) {
			case "https", "wss":
				if r.TLS == nil {
					changed.TLS = new(tls.ConnectionState)
				}
			case "http", "ws":
				changed.TLS = nil
			}
		}
		if host := p.client(strings.Join(client, ",")); host != "" {
			changed.RemoteAddr = net.JoinHostPort(host, "0") // its port is not known
		}
		next.ServeHTTP(rw, &changed)
	})
}

// client returns the client of a list of X-Forwarded-For. Each proxy adds the
// address that it sees at the end: the last one that is no proxy is what a
// proxy has seen, and those before it are what that client says.
func (p *proxies) client(list string) string {
	hosts := strings.Split(list, ",")
	for i := len(hosts) - 1; i >= 0 && !p.all; i-- {
		if host := withoutPort(hosts[i]); !p.trust(host) {
			return host
		}
	}
	return withoutPort(hosts[0])
}

// withoutPort returns the address of an item of X-Forwarded-For, to which some
// proxies add the port, and the brackets of IPv6. An item that has no address
// stays as it is.
func withoutPort(item string) string {
	item = strings.TrimSpace(item)
	if a, err := netip.ParseAddrPort(item); err == nil {
		return a.Addr().String()
	}
	if n := len(item); n > 2 && item[0] == '[' && item[n-1] == ']' {
		if a, err := netip.ParseAddr(item[1 : n-1]); err == nil {
			return a.String()
		}
	}
	return item
}

// accessLog writes a line for each request, in the Common Log Format.
type accessLog struct {
	next http.Handler
	mu   sync.Mutex
	out  io.Writer
}

func (l *accessLog) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	w := &countingWriter{ResponseWriter: rw}
	start := time.Now()
	defer func() {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = "-"
		}
		status := w.status
		if status == 0 {
			status = http.StatusOK
			if r.Header["Upgrade"] != nil {
				status = http.StatusSwitchingProtocols // the connection is a websocket's
			}
		}
		size := "-"
		if w.size > 0 {
			size = strconv.FormatInt(w.size, 10)
		}
		line := fmt.Sprintf("%s - - [%s] \"%s %s %s\" %d %s\n", logText(host), start.Format("02/Jan/2006:15:04:05 -0700"),
			logText(r.Method), logText(r.RequestURI), r.Proto, status, size)
		l.mu.Lock()
		defer l.mu.Unlock()
		io.WriteString(l.out, line)
	}()
	l.next.ServeHTTP(w, r)
}

// logText is text of the client in a line of the log: nothing in it ends the
// field or the line, or talks to a terminal.
func logText(s string) string {
	plain := true
	for i := range len(s) {
		plain = plain && ' ' < s[i] && s[i] < 0x7f && s[i] != '"' && s[i] != '\\'
	}
	if plain {
		return s
	}
	var b strings.Builder
	for i := range len(s) {
		switch c := s[i]; {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c <= ' ' || c >= 0x7f:
			fmt.Fprintf(&b, `\x%02x`, c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// countingWriter keeps the status and the size of a response.
type countingWriter struct {
	http.ResponseWriter
	status int
	size   int64
}

// Unwrap is for http.ResponseController.
func (w *countingWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *countingWriter) WriteHeader(status int) {
	if w.status == 0 && status >= 200 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *countingWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.size += int64(n)
	return n, err
}

// WriteString is for io.WriteString.
func (w *countingWriter) WriteString(s string) (int, error) {
	n, err := io.WriteString(w.ResponseWriter, s)
	w.size += int64(n)
	return n, err
}
