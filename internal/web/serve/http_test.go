package serve

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestProxies has the lists of uvicorn's ProxyHeadersMiddleware.
func TestProxies(t *testing.T) {
	for _, c := range []struct {
		trusted, peer, proto, client string
		want                         string // scheme and address
	}{
		{"127.0.0.1", "127.0.0.1", "https", "1.2.3.4", "https 1.2.3.4:0"},
		{"127.0.0.1", "127.0.0.1", "https", "", "https 127.0.0.1:99"},
		{"127.0.0.1", "127.0.0.1", "", "1.2.3.4", "http 1.2.3.4:0"},
		{"127.0.0.1", "127.0.0.1", "wss", "", "https 127.0.0.1:99"},
		{"127.0.0.1", "127.0.0.1", "ftp", "", "http 127.0.0.1:99"},
		{"127.0.0.1", "192.168.0.1", "https", "1.2.3.4", "http 192.168.0.1:99"},
		{"", "127.0.0.1", "https", "1.2.3.4", "http 127.0.0.1:99"},
		{"*", "192.168.0.1", "https", "1.2.3.4, 10.0.0.1", "https 1.2.3.4:0"},
		{"127.0.0.1, 10.0.0.0/8", "10.0.0.2", "https", "6.6.6.6, 1.2.3.4, 10.0.0.1", "https 1.2.3.4:0"},
		{"127.0.0.1,10.0.0.0/8", "10.0.0.2", "https", "10.0.0.5, 10.0.0.1", "https 10.0.0.5:0"},
		{"127.0.0.1", "127.0.0.1", "https", "no address", "https no address:0"},
		{"::1", "::1", "https", "2001:db8::1", "https [2001:db8::1]:0"},
		{"127.0.0.1", "::ffff:127.0.0.1", "https", "", "https [::ffff:127.0.0.1]:99"},
		{"::ffff:127.0.0.1", "127.0.0.1", "https", "1.2.3.4", "https 1.2.3.4:0"},
		// With ports, which uvicorn leaves in the address.
		{"127.0.0.1", "127.0.0.1", "", "1.2.3.4:55", "http 1.2.3.4:0"},
		{"127.0.0.1", "127.0.0.1", "", "[2001:db8::1]:55", "http [2001:db8::1]:0"},
		{"*", "127.0.0.1", "", "[2001:db8::1]", "http [2001:db8::1]:0"},
		{"127.0.0.1,10.0.0.0/8", "127.0.0.1", "", "6.6.6.6, 1.2.3.4:55, 10.0.0.1:443", "http 1.2.3.4:0"},
	} {
		p, err := newProxies(c.trusted)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.peer + ":99"
		if strings.Contains(c.peer, ":") {
			r.RemoteAddr = "[" + c.peer + "]:99"
		}
		if c.proto != "" {
			r.Header.Set("X-Forwarded-Proto", c.proto)
		}
		if c.client != "" {
			r.Header.Set("X-Forwarded-For", c.client)
		}
		got := ""
		var h http.Handler = http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			got = "http " + r.RemoteAddr
			if r.TLS != nil {
				got = "https " + r.RemoteAddr
			}
		})
		if p != nil {
			h = p.handler(h)
		}
		h.ServeHTTP(httptest.NewRecorder(), r)
		if got != c.want {
			t.Errorf("%+v: got %s", c, got)
		}
	}
}

func TestProxiesErrors(t *testing.T) {
	for _, list := range []string{"127.0.0.1,*", "*,*", "localhost", "10.0.0.0/33", "127.0.0.1:80"} {
		if p, err := newProxies(list); err == nil {
			t.Errorf("%s: got %+v", list, p)
		}
	}
	for _, list := range []string{" * ", "", " , "} {
		if p, err := newProxies(list); err != nil || (p != nil) != strings.Contains(list, "*") {
			t.Errorf("%q: got %+v, %v", list, p, err)
		}
	}
}

// sink is a ResponseWriter that takes everything.
type sink struct{}

func (sink) Header() http.Header         { return http.Header{} }
func (sink) WriteHeader(int)             {}
func (sink) Write(b []byte) (int, error) { return len(b), nil }

func TestAccessLog(t *testing.T) {
	var out strings.Builder
	l := &accessLog{out: &out, next: http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hints":
			rw.WriteHeader(103)
			rw.WriteHeader(404)
			rw.Write([]byte("abc"))
		case "/cut":
			rw.WriteHeader(200)
			panic(http.ErrAbortHandler)
		}
	})}
	for _, target := range []string{"/", "/hints", "/cut", "/\u00e9\"\\\x1b[31m"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.URL.Path, r.RequestURI = target, target
		r.RemoteAddr = "1.2.3.4:5"
		func() {
			defer func() { recover() }()
			l.ServeHTTP(sink{}, r)
		}()
	}
	var got []string
	for line := range strings.Lines(out.String()) {
		_, text, _ := strings.Cut(line, "] ")
		if !strings.HasPrefix(line, "1.2.3.4 - - [") {
			t.Errorf("got %q", line)
		}
		got = append(got, strings.TrimSpace(text))
	}
	// The client's address can be text of the client (X-Forwarded-For).
	out.Reset()
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "1.2.3.4 - - \"GET /admin\x9b:0"
	l.ServeHTTP(sink{}, r)
	if line := out.String(); !strings.HasPrefix(line, `1.2.3.4\x20-\x20-\x20\"GET\x20/admin\x9b - - [`) {
		t.Errorf("got %q", line)
	}
	want := []string{
		`"GET / HTTP/1.1" 200 -`, `"GET /hints HTTP/1.1" 404 3`, `"GET /cut HTTP/1.1" 200 -`,
		`"GET /\xc3\xa9\"\\\x1b[31m HTTP/1.1" 200 -`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s", strings.Join(got, "\n"))
	}
}
