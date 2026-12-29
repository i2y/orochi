package serve

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/i2y/orochi/internal/hostapi"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/internal/web"
	"github.com/i2y/orochi/internal/web/asgi"
	"github.com/i2y/orochi/internal/web/wsgi"
)

const (
	// headerTime is how long a client has to send the head of a request,
	// and idleTime how long a connection without a request stays. That is
	// longer than the minute of the usual proxies, which would send a
	// request to a connection that the server closes at that moment.
	headerTime = 30 * time.Second
	idleTime   = 75 * time.Second
	// maxHead is the size of the largest head of a request, uvicorn's.
	maxHead = 64 << 10
)

// options are the arguments of orochi.serve.run.
type options struct {
	App          string   `json:"app"`
	Host         string   `json:"host"`
	Port         int      `json:"port"`
	Interpreters int      `json:"interpreters"`
	Threads      int      `json:"threads"`
	WSGI         bool     `json:"wsgi"`
	Factory      bool     `json:"factory"`
	Lifespan     string   `json:"lifespan"`
	RootPath     string   `json:"root_path"`
	AccessLog    bool     `json:"access_log"`
	CertFile     string   `json:"certfile"`
	KeyFile      string   `json:"keyfile"`
	H2C          bool     `json:"h2c"`
	Graceful     *float64 `json:"timeout_graceful_shutdown"`
	Forwarded    string   `json:"forwarded_allow_ips"`
}

// server is a run of orochi.serve.run.
type server struct {
	vm.Object
	opt options
	// The application comes from its name, in interpreters that newConfig
	// configures, or it is object, of the interpreter that calls run.
	newConfig func() (*vm.PyConfig, vm.PyStatus)
	object    vm.Value

	listener net.Listener
	tls      *tls.Config
	proxies  *proxies
	log      *log.Logger

	ran      bool
	stopping chan struct{} // closes with the first stop
	forced   chan struct{} // closes with the first stop by force
	mu       sync.Mutex    // of the closing of the two

	// What the thread of run does for the pool: the serving of object.
	call   *call
	called chan struct{}
}

// call is a function that needs the thread of run.
type call struct {
	fn   func(ts *vm.ThreadState) error
	err  error
	done chan struct{}
}

// run calls the function. A panic of the host's code goes on, in the thread of the host that
// has called orochi.serve.run, and the server ends.
func (c *call) run(ts *vm.ThreadState) {
	defer close(c.done)
	c.err = errors.New("the function has not returned")
	c.err = c.fn(ts)
}

// errorAt is an error with the file or the address that it is about.
type errorAt struct {
	name    string
	network bool
	err     error
}

func (e *errorAt) Error() string { return e.name + ": " + e.err.Error() }
func (e *errorAt) Unwrap() error { return e.err }

func newServer() *server {
	return &server{
		Object: vm.Object{ObType: &serverType}, log: log.New(os.Stderr, "", log.LstdFlags),
		stopping: make(chan struct{}), forced: make(chan struct{}), called: make(chan struct{}),
	}
}

// listen takes the address, and reads the certificate, with the rights of the
// sandbox of ts, if it has one.
func (s *server) listen(ts *vm.ThreadState) error {
	var err error
	if s.proxies, err = newProxies(s.opt.Forwarded); err != nil {
		return err
	}
	if s.opt.CertFile != "" {
		cert, key := s.opt.CertFile, s.opt.KeyFile
		if key == "" {
			key = cert
		}
		var pair [2][]byte
		for i, name := range []string{cert, key} {
			if pair[i], err = vm.SandboxReadFile(ts, name); err != nil {
				return &errorAt{name: name, err: err}
			}
		}
		c, err := tls.X509KeyPair(pair[0], pair[1])
		if err != nil {
			return &errorAt{name: cert, err: err}
		}
		s.tls = &tls.Config{Certificates: []tls.Certificate{c}}
	}
	host, ok := vm.SandboxListenHost(ts, s.opt.Host, s.opt.Port)
	if !ok {
		return errRaised
	}
	// "tcp" would take the addresses of IPv6 for 0.0.0.0, too.
	network := "tcp"
	if a, err := netip.ParseAddr(host); err == nil {
		if network = "tcp6"; a.Is4() {
			network = "tcp4"
		}
	}
	addr := net.JoinHostPort(host, strconv.Itoa(s.opt.Port))
	if s.listener, err = net.Listen(network, addr); err != nil {
		return &errorAt{name: addr, network: true, err: err}
	}
	return nil
}

// stop ends run.
func (s *server) stop(force bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range []chan struct{}{s.stopping, s.forced} {
		select {
		case <-c:
		default:
			close(c)
		}
		if !force {
			return
		}
	}
}

// run serves until stop. The thread that calls it waits, handles the
// signals of the interpreter, and serves the object, if there is one.
func (s *server) run(ts *vm.ThreadState) vm.Value {
	if s.ran {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "the server has run")
		return vm.NULL
	}
	s.ran = true
	if runtime.GOOS == "windows" {
		defer s.takeInterrupts()()
	}
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		err = s.serve()
	}()
	exc := vm.NULL // of a handler of a signal
	for {
		switch vm.PyThread_WaitChan(ts, done, s.called, nil) {
		case vm.WaitReady:
			switch {
			case !exc.IsNULL():
				vm.PyErr_SetRaisedException(ts, exc)
				return vm.NULL
			case err != nil:
				return vm.PyUnicode_FromString(err.Error())
			}
			return vm.Py_None
		case vm.WaitAlso:
			s.call.run(ts)
		case vm.WaitInterrupted:
			if vm.PyErr_CheckSignals(ts) != 0 {
				exc = vm.PyErr_GetRaisedException(ts)
				s.stop(true)
			}
		}
	}
}

// takeInterrupts lets Ctrl-C stop the server where Python has no signals.
func (s *server) takeInterrupts() (end func()) {
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt)
	go func() {
		for n := 0; ; n++ {
			if _, ok := <-c; !ok {
				return
			}
			s.stop(n > 0)
		}
	}()
	return func() {
		signal.Stop(c)
		close(c)
	}
}

// app is an App of package asgi or wsgi.
type app interface {
	http.Handler
	Shutdown(ctx context.Context) error
	Closed() <-chan struct{}
}

// newApp starts the application.
func (s *server) newApp(ctx context.Context) (app, error) {
	newInterp := s.newInterp
	if !s.object.IsNULL() {
		newInterp = s.thisInterp
	}
	if s.opt.WSGI {
		return wsgi.New(ctx, wsgi.Config{
			App: s.opt.App, Object: s.object, Factory: s.opt.Factory, ScriptName: s.opt.RootPath,
			Interpreters: s.opt.Interpreters, Threads: s.opt.Threads, Logf: s.log.Printf, New: newInterp,
		})
	}
	return asgi.New(ctx, asgi.Config{
		App: s.opt.App, Object: s.object, Factory: s.opt.Factory, RootPath: s.opt.RootPath, Lifespan: s.opt.Lifespan,
		Interpreters: s.opt.Interpreters, Logf: s.log.Printf, New: newInterp,
	})
}

// newInterp makes an interpreter for the application.
func (s *server) newInterp() (*web.Interp, error) {
	config, status := s.newConfig()
	if status.Type != 0 {
		return nil, errors.New(status.ErrMsg)
	}
	interp, err := hostapi.New(config)
	if err != nil {
		return nil, err
	}
	return &web.Interp{
		Main: func(ctx context.Context, fn func(ts *vm.ThreadState) error) error {
			return hostapi.RunMain(interp, ctx, 0, fn)
		},
		Close: func(ctx context.Context) error { return hostapi.Close(interp, ctx, 0) },
	}, nil
}

// thisInterp gives the thread of run to the pool as its interpreter.
func (s *server) thisInterp() (*web.Interp, error) {
	return &web.Interp{
		Main: func(ctx context.Context, fn func(ts *vm.ThreadState) error) error {
			c := &call{fn: fn, done: make(chan struct{})}
			s.call = c
			select {
			case s.called <- struct{}{}:
			case <-ctx.Done():
				return ctx.Err()
			}
			<-c.done
			return c.err
		},
		Close: func(context.Context) error { return nil },
	}, nil
}

// setGC sets the GOGC of the server, unless the environment does. The command
// orochi changes it by how fast the program allocates (internal/vm/gcpace.go),
// which depends on the clients here.
func setGC() {
	if os.Getenv("GOGC") == "" {
		vm.PyMem_SetGCPercent(200)
	}
}

// serve starts the application, serves until stop, and ends it. Its error is
// that of a start that failed, or of what ended the server otherwise.
func (s *server) serve() error {
	setGC()
	starting, started := context.WithCancel(context.Background())
	go func() {
		select {
		case <-s.stopping:
			started()
		case <-starting.Done():
		}
	}()
	app, err := s.newApp(starting)
	started()
	if err != nil {
		s.listener.Close()
		select {
		case <-s.stopping:
			return nil // that is why
		default:
			return err
		}
	}

	var handler http.Handler = app
	if s.opt.AccessLog {
		handler = &accessLog{next: handler, out: os.Stdout}
	}
	if s.proxies != nil {
		handler = s.proxies.handler(handler)
	}
	srv := &http.Server{
		Handler: handler, TLSConfig: s.tls, ErrorLog: s.log,
		ReadHeaderTimeout: headerTime, IdleTimeout: idleTime, MaxHeaderBytes: maxHead,
		DisableGeneralOptionsHandler: true, // OPTIONS * is the application's
	}
	if s.opt.H2C {
		srv.Protocols = new(http.Protocols)
		srv.Protocols.SetHTTP1(true)
		srv.Protocols.SetUnencryptedHTTP2(true)
	}
	if a, ok := app.(*asgi.App); ok {
		srv.RegisterOnShutdown(a.CloseWebSockets)
	}
	ended := make(chan error, 1)
	go func() {
		if s.tls != nil {
			ended <- srv.ServeTLS(s.listener, "", "")
		} else {
			ended <- srv.Serve(s.listener)
		}
	}()
	s.log.Print(s.greeting())
	if s.object.IsNULL() {
		// Without cached bytecode, each interpreter has left several times its
		// size in garbage of the compiler.
		go debug.FreeOSMemory()
	}

	select {
	case <-s.stopping:
	case err = <-ended:
	case <-app.Closed():
		err = errors.New("the application has ended its interpreter")
	}
	// The requests that run have their time to end.
	ctx, cancel := context.WithCancel(context.Background())
	if s.opt.Graceful != nil {
		ctx, cancel = context.WithTimeout(ctx, time.Duration(*s.opt.Graceful*float64(time.Second)))
	}
	defer cancel()
	go func() {
		select {
		case <-s.forced:
			cancel()
		case <-ctx.Done():
		}
	}()
	srv.Shutdown(ctx)
	if e := app.Shutdown(ctx); e != nil && err == nil {
		s.log.Print("orochi.serve: the time of the shutdown was over before the requests ended")
	}
	srv.Close()
	return err
}

// greeting is the line that tells that the server serves.
func (s *server) greeting() string {
	scheme := "http"
	if s.tls != nil {
		scheme = "https"
	}
	name := s.opt.App
	if name == "" {
		name = "the application"
	}
	where := ""
	if s.object.IsNULL() {
		where = fmt.Sprintf(" in %d interpreters", s.opt.Interpreters)
		if s.opt.Interpreters == 1 {
			where = " in 1 interpreter"
		}
	}
	return fmt.Sprintf("orochi.serve: %s runs%s at %s://%s (Ctrl-C ends it)", name, where, scheme, s.listener.Addr())
}
