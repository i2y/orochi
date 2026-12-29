//go:build darwin || linux

package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// sandboxedProgram tries what a sandbox refuses, in its main program, in the
// interpreters of a server and in processes that it starts.
const sandboxedProgram = `
import multiprocessing, os, socket, subprocess, sys
from pathlib import Path

HERE = Path(__file__).parent

def attempt(f):
    try:
        return f()
    except OSError as e:
        return f"{type(e).__name__} {e.errno}"
    except BaseException as e:
        return type(e).__name__

def tries(_=None):
    return "\n".join(f"{name}: {attempt(f)}" for name, f in {
        "own data": lambda: (HERE / "data" / "own.txt").read_text(),
        "own module": lambda: __import__("beside").V,
        "own files": lambda: sorted(os.listdir(HERE)),
        "allowed file": lambda: Path("in/a.txt").read_text(),
        "allowed file at home": lambda: Path("~/notes/b.txt").expanduser().read_text(),
        "allowed variable": lambda: os.environ["APP_MODE"],
        "another file": lambda: Path(".env").read_text(),
        "another file at home": lambda: Path("~/.ssh/id").expanduser().read_text(),
        "another variable": lambda: os.environ["SECRET_KEY"],
        "write": lambda: Path("in/new").write_text(""),
        "write in the binary": lambda: (HERE / "new").write_text(""),
        "host": lambda: socket.create_connection(("192.0.2.1", 80), 1),
        "variables of orochi": lambda: [n for n in os.environ if n.startswith("OROCHI") and "STAGE" in n],
    }.items())

async def app(scope, receive, send):
    if scope["type"] == "http":
        await send({"type": "http.response.start", "status": 200, "headers": []})
        await send({"type": "http.response.body", "body": tries().encode()})

if __name__ == "__main__":
    how, *rest = sys.argv[1:] or ["tries"]
    if how == "serve":
        import orochi.serve
        orochi.serve.run("main:app", port=0, interpreters=2)
    elif how == "write":
        print(Path("out/new").write_text("written"))
    elif how == "start":
        print(attempt(lambda: subprocess.run([sys.executable, *rest], capture_output=True, text=True).stdout), end="")
    elif how == "pool":
        with multiprocessing.get_context("spawn").Pool(2) as pool:
            print(*pool.map(tries, range(2)), sep="\n")
    elif how == "where":
        print(sys.argv, os.path.relpath(sys.path[0]), os.path.relpath(__file__), sys.executable == os.path.realpath(HERE), sep="\n")
    else:
        print(tries())
`

const sandboxedProgramTries = `own data: own
own module: 7
own files: ['__pycache__', 'beside.py', 'data', 'main.py']
allowed file: a
allowed file at home: b
allowed variable: test
another file: PermissionError 13
another file at home: PermissionError 13
another variable: KeyError
write: PermissionError 13
write in the binary: OSError 30
host: PermissionError 13
variables of orochi: []
`

// TestSandbox builds binaries whose programs run in a sandbox.
func TestSandbox(t *testing.T) {
	if testing.Short() {
		t.Skip("builds binaries")
	}
	t.Parallel()
	root := tempDir(t)
	src, dir, home := filepath.Join(root, "src"), filepath.Join(root, "run"), filepath.Join(root, "home")
	writeTree(t, src, map[string]string{"main.py": sandboxedProgram, "beside.py": "V = 7\n", "data/own.txt": "own"})
	writeTree(t, dir, map[string]string{"in/a.txt": "a", "out/old": "", ".env": "in-the-env-file"})
	writeTree(t, home, map[string]string{"notes/b.txt": "b", ".ssh/id": "in-the-key"})
	writeTree(t, filepath.Join(root, "tmp"), map[string]string{"unrelated": ""})
	environ := append(childEnv(), "HOME="+home, "TMPDIR="+filepath.Join(root, "tmp"), "APP_MODE=test", "SECRET_KEY=in-the-environment")
	command := func(t *testing.T, app string, args ...string) *exec.Cmd {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		t.Cleanup(cancel)
		cmd := exec.CommandContext(ctx, app, args...)
		cmd.Dir, cmd.Env = dir, environ
		return cmd
	}
	runApp := func(t *testing.T, app string, args ...string) (stdout, stderr string, status int) {
		t.Helper()
		var out, errOut bytes.Buffer
		cmd := command(t, app, args...)
		cmd.Stdout, cmd.Stderr = &out, &errOut
		cmd.Run()
		return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
	}
	for _, mode := range []struct {
		name  string
		flags []string
	}{{"interpreter", []string{"-confine", "none"}}, {"system", nil}} {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			build := func(name string, flags ...string) string {
				app := filepath.Join(root, mode.name, name)
				if err := os.MkdirAll(filepath.Dir(app), 0o755); err != nil {
					t.Fatal(err)
				}
				args := append([]string{"-o", app, "-data", filepath.Join(src, "data"), "-orochi", repoRoot(t)}, mode.flags...)
				var stderr bytes.Buffer
				if status := run(append(append(args, flags...), filepath.Join(src, "main.py")), io.Discard, &stderr, buildEnv()); status != 0 {
					t.Fatalf("orochi-compile -o: exit status %d\n%s", status, stderr.String())
				}
				return app
			}
			allowed := []string{"-allow-read", "in", "-allow-read", "~/notes", "-allow-write", "out", "-allow-env", "APP_*"}
			app := build("app", append(allowed, "-allow-net", "127.0.0.1")...)
			if _, stderr, status := runApp(t, app); status != 0 && os.Getenv("CI") == "" &&
				(strings.Contains(stderr, "has no Landlock") || strings.Contains(stderr, "in a sandbox of macOS already")) {
				t.Skip(stderr)
			}
			if runtime.GOOS == "linux" {
				allowed = append(allowed, "-allow-write", filepath.Join(root, "tmp")) // for the locks of multiprocessing
			}
			starts := build("starts", append(allowed, "-allow-exec")...)
			for _, c := range []struct{ app, args, want string }{
				{app, "", sandboxedProgramTries},
				// The command line is the program's.
				{app, "tries --allow-read . --allow-exec", sandboxedProgramTries},
				{app, "write", "7\n"},
				{app, "start tries", "PermissionError 13"},
				{app, "where", "['" + app + "', 'where']\n../" + mode.name + "/app\n../" + mode.name + "/app/main.py\nTrue\n"},
				{starts, "start tries", sandboxedProgramTries},
				{starts, "pool", sandboxedProgramTries + sandboxedProgramTries},
			} {
				stdout, stderr, status := runApp(t, c.app, strings.Fields(c.args)...)
				if stdout != c.want || stderr != "" || status != 0 {
					t.Errorf("%s %s: status %d, output\n%s\nwant\n%s\nstderr:\n%s", filepath.Base(c.app), c.args, status, stdout, c.want, stderr)
				}
			}
			t.Run("serve", func(t *testing.T) { sandboxedServe(t, command(t, app, "serve")) })

			missing := build("missing", "-allow-read", "nowhere")
			if stdout, stderr, status := runApp(t, missing); status != 2 || stdout != "" || stderr != "missing: -allow-read nowhere: no such file or directory\n" {
				t.Errorf("a missing entry: status %d, output %q, stderr %q", status, stdout, stderr)
			}
		})
	}
}

// sandboxedServe asks the server of cmd.
func sandboxedServe(t *testing.T, cmd *exec.Cmd) {
	pipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(pipe)
	greeting := regexp.MustCompile(`orochi\.serve: .* at (http://\S+) `)
	var stderr strings.Builder
	url := ""
	for url == "" && lines.Scan() {
		stderr.WriteString(lines.Text() + "\n")
		if m := greeting.FindStringSubmatch(lines.Text()); m != nil {
			url = m[1]
		}
	}
	if url == "" {
		cmd.Wait()
		t.Fatalf("the program does not serve:\n%s", stderr.String())
	}
	for range 4 {
		resp, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body)+"\n" != sandboxedProgramTries {
			t.Errorf("got\n%s\nwant\n%s", body, sandboxedProgramTries)
		}
	}
	cmd.Process.Signal(syscall.SIGTERM)
	io.Copy(io.Discard, pipe)
	cmd.Wait()
}
