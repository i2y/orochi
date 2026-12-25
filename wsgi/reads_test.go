package wsgi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// PanicOfHost panics with value, or makes a mistake in the code of internal/vm when that
// is nil. It is in the package wsgi_test, as a panic of this one is a mistake of orochi's.
var PanicOfHost func(value any)

// panicBody is a body whose Read panics with value, or makes a mistake in the code of
// internal/vm when that is nil.
type panicBody struct {
	io.ReadCloser
	value any
}

func (b *panicBody) Read([]byte) (int, error) {
	PanicOfHost(b.value)
	return 0, nil
}

type panicWriter struct {
	http.ResponseWriter
	value any
}

func (w *panicWriter) Write([]byte) (int, error) {
	PanicOfHost(w.value)
	return 0, nil
}

// TestHostPanics: the panic of a body or a ResponseWriter of the host's, which threads of
// the interpreter use, goes on in the goroutine of the handler, with its value. A mistake
// of orochi's own there ends the interpreter, and a new one serves the next request.
func TestHostPanics(t *testing.T) {
	cfg, l := testConfig(t, "apps:app")
	app, _ := serve(t, cfg)
	for _, value := range []any{"mine", http.ErrAbortHandler, nil} {
		for _, what := range []string{"body", "writer"} {
			if value == nil && what == "writer" {
				continue // the same boundary
			}
			panics := make(chan any, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Good") == "" {
					defer func() {
						r := recover()
						if panics <- r; r != nil {
							panic(http.ErrAbortHandler)
						}
					}()
					if what == "body" {
						r.Body = &panicBody{r.Body, value}
					} else {
						w = &panicWriter{w, value}
					}
				}
				app.ServeHTTP(w, r)
			}))
			for range 3 {
				resp, err := http.Post(srv.URL+"/echo", "text/plain", strings.NewReader("text"))
				if err == nil {
					resp.Body.Close()
				}
				if value == nil && (err != nil || resp.StatusCode != 500) || value != nil && err == nil {
					t.Errorf("%v of a %s: the client gets %v %v", value, what, resp, err)
				}
				if r := <-panics; r != value {
					t.Errorf("%s: the handler panics with %v, want %v", what, r, value)
				}
				req, _ := http.NewRequest("POST", srv.URL+"/echo", strings.NewReader("text"))
				req.Header.Set("Good", "1")
				if resp, err = http.DefaultClient.Do(req); err != nil {
					t.Fatal(err)
				}
				if body, _ := io.ReadAll(resp.Body); resp.StatusCode != 200 || !strings.Contains(string(body), "text") {
					t.Errorf("the next request gets %s %q", resp.Status, body)
				}
				resp.Body.Close()
				got := l.take()
				switch value {
				case "mine":
					if strings.Count(got, "The use of a request panicked: mine\ngoroutine ") != 1 || !strings.Contains(got, "reads_host_test.go") {
						t.Errorf("%s: log: %s", what, got)
					}
				case nil:
					if strings.Count(got, "a new one starts") != 1 || !strings.Contains(got, "an internal error in vm.") {
						t.Errorf("%s: log: %s", what, got)
					}
				default:
					if strings.Contains(got, "panicked") {
						t.Errorf("%s: log: %s", what, got)
					}
				}
			}
			srv.Close()
		}
	}
}
