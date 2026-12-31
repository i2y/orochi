package bundler

import (
	"bytes"
	"debug/buildinfo"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestReadBuildInfo compares readBuildInfo with debug/buildinfo, for this test
// and for executables of other systems.
func TestReadBuildInfo(t *testing.T) {
	files := []string{}
	if exe, err := os.Executable(); err == nil {
		files = append(files, exe)
	}
	dir := t.TempDir()
	for _, target := range []string{"linux/amd64", "darwin/amd64", "darwin/arm64", "windows/amd64"} {
		file := filepath.Join(dir, strings.ReplaceAll(target, "/", "-"))
		goos, goarch, _ := strings.Cut(target, "/")
		cmd := exec.Command("go", "build", "-tags=one,two", "-ldflags=-s -w", "-o", file, "../embedprog/testdata/show")
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go build for %s: %v\n%s", target, err, out)
		}
		files = append(files, file)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		want, err := buildinfo.Read(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if got := readBuildInfo(data); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got\n%v\nwant\n%v", file, got, want)
		}
		// A file that ends too early is no reason to panic.
		at := bytes.LastIndex(data, []byte(buildInfoMagic))
		for n := range 64 {
			readBuildInfo(data[:min(len(data), at+n)])
		}
	}
	for _, s := range []string{"", "\xff Go buildinf:", strings.Repeat("\xff Go buildinf:\x08\x02", 4), "\xff Go buildinf:\x08\x02" + strings.Repeat("\xff", 64)} {
		if got := readBuildInfo([]byte(s)); got != nil {
			t.Errorf("%q: got %v", s, got)
		}
	}
}
