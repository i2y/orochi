//go:build (darwin || linux) && !orochi_noserve

package command

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// TestExtensionServe checks that all the interpreters of orochi.serve have the
// extension modules of the command, and their files.
func TestExtensionServe(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "web.py"), []byte(`
import fastgeo, maps

async def app(scope, receive, send):
    if scope["type"] == "lifespan":
        await receive()
        print("starts", fastgeo.area(6, 7), maps.tiles(1), flush=True)
        await send({"type": "lifespan.startup.complete"})
        await receive()
        await send({"type": "lifespan.shutdown.complete"})
`), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := cpytest.Child(t, os.Args[0], "-m", "orochi.serve", "--interpreters", "3", "--port", "0", "web:app")
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "OROCHI_TEST_MAIN=1")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	pipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	for lines := bufio.NewScanner(pipe); lines.Scan(); {
		log.WriteString(lines.Text() + "\n")
		if strings.Contains(lines.Text(), " at http://") {
			cmd.Process.Signal(syscall.SIGINT)
		}
	}
	err = cmd.Wait()
	if want := strings.Repeat("starts 42 4\n", 3); stdout.String() != want {
		t.Errorf("%v, stdout %q, want %q, stderr:\n%s", err, stdout.String(), want, log.String())
	}
}
