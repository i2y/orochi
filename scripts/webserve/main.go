// Command webserve serves a WSGI or ASGI application on a free port of
// 127.0.0.1, for the scripts that compare the answers of an application with
// those of another server. It prints the address, and ends at SIGTERM.
//
//	webserve -kind wsgi -app mysite.wsgi:application -path DIR -path DIR
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/asgi"
	_ "github.com/i2y/orochi/pydantic"
	"github.com/i2y/orochi/stdlib"
	"github.com/i2y/orochi/wsgi"
)

type handler interface {
	http.Handler
	Shutdown(context.Context) error
}

func main() {
	var path []string
	flag.Func("path", "a directory of modules", func(dir string) error { path = append(path, dir); return nil })
	kind := flag.String("kind", "wsgi", "wsgi or asgi")
	app := flag.String("app", "", "the application, module:attribute")
	interpreters := flag.Int("interpreters", 1, "the number of interpreters")
	threads := flag.Int("threads", 1, "the threads of an interpreter, for wsgi")
	cache := flag.String("cache", "", "a directory for the compiled standard library")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	options := orochi.Options{Stdlib: stdlib.FS, StdlibCacheDir: *cache, Path: path, Stdout: os.Stdout, Stderr: os.Stderr, Env: os.Environ()}
	start := time.Now()
	var h handler
	var err error
	if *kind == "asgi" {
		h, err = asgi.New(ctx, asgi.Config{App: *app, Interpreters: *interpreters, Options: options})
	} else {
		h, err = wsgi.New(ctx, wsgi.Config{App: *app, Interpreters: *interpreters, Threads: *threads, Options: options})
	}
	if err != nil {
		log.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go func() {
		if err := srv.Serve(l); err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	fmt.Fprintf(os.Stderr, "started in %v\n", time.Since(start).Round(time.Millisecond))
	fmt.Println("listening on", l.Addr())
	<-ctx.Done()
	end, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(end); err != nil {
		log.Fatal(err)
	}
	if err := h.Shutdown(end); err != nil {
		log.Fatal(err)
	}
}
