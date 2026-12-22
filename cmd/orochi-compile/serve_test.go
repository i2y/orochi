//go:build darwin || linux

package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// servedProgram is a server of an application that reads a file beside it
// and imports a module of a package.
const servedProgram = `
from pathlib import Path

import orochi.serve
import words

PAGE = Path(__file__).parent / "templates" / "page.html"
count = 0

async def app(scope, receive, send):
    global count
    if scope["type"] == "lifespan":
        await receive()
        await send({"type": "lifespan.startup.complete"})
        await receive()
        print("stops", __name__, flush=True)
        return await send({"type": "lifespan.shutdown.complete"})
    count += 1
    body = PAGE.read_text().format(word=words.WORD, name=__name__, id=id(app)).encode()
    await send({"type": "http.response.start", "status": 200, "headers": [(b"content-length", str(len(body)).encode())]})
    await send({"type": "http.response.body", "body": body})

if __name__ == "__main__":
    orochi.serve.run("main:app", port=0, interpreters=3)
    print("after", flush=True)
`

// TestServe builds a binary of a program that calls orochi.serve.run, and
// asks its server, whose interpreters all have the program from the binary.
func TestServe(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	root := tempDir(t)
	src, site := filepath.Join(root, "src"), filepath.Join(root, "site")
	writeTree(t, src, map[string]string{"main.py": servedProgram, "templates/page.html": "<p>{word} from {name} {id}</p>"})
	writeTree(t, site, map[string]string{"words/__init__.py": "WORD = 'hello'\n"})
	app := filepath.Join(root, "app")
	var stderr bytes.Buffer
	if status := run([]string{"-o", app, "-path", site, "-data", filepath.Join(src, "templates"), "-orochi", repoRoot(t), filepath.Join(src, "main.py")}, io.Discard, &stderr, buildEnv()); status != 0 {
		t.Fatalf("orochi-compile -o: exit status %d\n%s", status, stderr.String())
	}
	greeting := regexp.MustCompile(`orochi\.serve: .* at (http://\S+) `)
	page := regexp.MustCompile(`^<p>hello from main \d+</p>$`)
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, app)
		cmd.Dir, cmd.Env = root, childEnv()
		var stdout bytes.Buffer
		cmd.Stdout = &stdout
		pipe, err := cmd.StderrPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		lines := bufio.NewScanner(pipe)
		var log strings.Builder
		url := ""
		for url == "" && lines.Scan() {
			log.WriteString(lines.Text() + "\n")
			if m := greeting.FindStringSubmatch(lines.Text()); m != nil {
				url = m[1]
			}
		}
		if url == "" {
			cmd.Wait()
			t.Fatalf("no server:\n%s", log.String())
		}
		// Requests at once go to all the interpreters, each with an app of
		// its own.
		var mu sync.Mutex
		pages := make(map[string]int)
		var wg sync.WaitGroup
		for range 12 {
			wg.Go(func() {
				for range 20 {
					r, err := http.Get(url)
					if err != nil {
						t.Error(err)
						return
					}
					body, err := io.ReadAll(r.Body)
					r.Body.Close()
					if err != nil || r.StatusCode != 200 || !page.Match(body) {
						t.Errorf("%d %q %v", r.StatusCode, body, err)
						return
					}
					mu.Lock()
					pages[string(body)]++
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		if len(pages) != 3 {
			t.Errorf("%d interpreters answered, want 3: %v", len(pages), pages)
		}
		cmd.Process.Signal(sig)
		for lines.Scan() {
			log.WriteString(lines.Text() + "\n")
		}
		cmd.Wait()
		// SIGTERM ends the process when the server has ended, as in the
		// orochi command.
		status, want := "exit status 0", strings.Repeat("stops main\n", 3)+"after\n"
		if sig == syscall.SIGTERM {
			status, want = "signal: terminated", strings.TrimSuffix(want, "after\n")
		}
		if got := cmd.ProcessState.String(); got != status {
			t.Errorf("%v: %s, want %s\n%s", sig, got, status, log.String())
		}
		if got := stdout.String(); got != want {
			t.Errorf("%v: stdout %q, want %q\n%s", sig, got, want, log.String())
		}
	}
}
