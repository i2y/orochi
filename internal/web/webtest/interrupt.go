package webtest

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Stopping is the environment variable with the name of the file that RunProgram
// makes when srv.Shutdown has begun. A request that waits for the file still runs
// when the signal comes, however slow the machine is.
const Stopping = "OROCHI_TEST_STOPPING"

// watchdogTime is the time after which RunInterrupted ends a program that hangs.
const watchdogTime = 3 * time.Minute

// RunProgram is the main function of a program like that of the guide
// (docs/guide/web.md): it serves handler until Ctrl-C and then ends both
// servers. RunInterrupted starts it.
func RunProgram(start func(ctx context.Context) (http.Handler, func(context.Context) error, error)) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	handler, shutdown, err := start(ctx)
	if err != nil {
		fmt.Println("start:", err)
		os.Exit(1)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	srv := &http.Server{Handler: handler}
	srv.RegisterOnShutdown(func() {
		if err := os.WriteFile(os.Getenv(Stopping), nil, 0o600); err != nil {
			fmt.Println(err)
		}
	})
	go srv.Serve(listener)
	fmt.Printf("\nlistening %s\n", listener.Addr())
	<-ctx.Done()
	// An end that takes the whole time does not come before the watchdog.
	end, cancel := context.WithTimeout(context.Background(), 10*watchdogTime)
	defer cancel()
	fmt.Println("\nsrv.Shutdown:", srv.Shutdown(end))
	fmt.Println("\napp.Shutdown:", shutdown(end))
}

// RunInterrupted starts cmd, whose main function is RunProgram, sends SIGINT
// while a request of path runs, which prints a line "running", and returns the
// answer and what the program wrote after "listening".
func RunInterrupted(t *testing.T, cmd *exec.Cmd, path string) (answer, output string) {
	t.Helper()
	out, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	cmd.Stdout, cmd.Stderr = w, w
	cmd.Env = append(cmd.Env, Stopping+"="+filepath.Join(t.TempDir(), "stopping"))
	err = cmd.Start()
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	watchdog := time.AfterFunc(watchdogTime, func() { cmd.Process.Kill() })
	defer watchdog.Stop()

	var text strings.Builder
	answers := make(chan string, 1)
	lines := bufio.NewScanner(out)
	for lines.Scan() {
		line := lines.Text()
		if addr, ok := strings.CutPrefix(line, "listening "); ok {
			text.Reset()
			go func() {
				resp, err := http.Get("http://" + addr + path)
				if err != nil {
					answers <- err.Error()
					return
				}
				defer resp.Body.Close()
				body, _ := io.ReadAll(resp.Body)
				answers <- fmt.Sprint(resp.StatusCode, " ", string(body))
			}()
			continue
		}
		if line == "running" {
			cmd.Process.Signal(os.Interrupt)
		}
		if line != "" {
			text.WriteString(line + "\n")
		}
	}
	select {
	case answer = <-answers:
	case <-time.After(time.Minute):
		answer = "none"
	}
	return answer, text.String()
}
