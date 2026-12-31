package orochi

import (
	"go/build/constraint"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestDynamicImports checks the libraries of macOS that the source names for the
// linker. When a host uses cgo, the C compiler links it, and Go gives that the
// names of the libraries which the standard library uses, and of no others:
// libSystem always, and CoreFoundation and Security with crypto/x509, which
// orochi has for ssl. Any other library must be loaded when it is used
// (scproxy_darwin.go): a program with cgo that embeds orochi would not link.
func TestDynamicImports(t *testing.T) {
	const frameworks = "/System/Library/Frameworks/"
	withSSL := map[string]bool{
		frameworks + "CoreFoundation.framework/Versions/A/CoreFoundation": true,
		frameworks + "Security.framework/Versions/A/Security":             true,
	}
	directive := regexp.MustCompile(`(?m)^//go:cgo_import_dynamic \S+ (\S+) "([^"]*)"`)
	n := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == "third_party" || path == "examples" || strings.HasPrefix(d.Name(), ".") && path != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range directive.FindAllStringSubmatch(string(src), -1) {
			n++
			name, library := m[1], m[2]
			switch {
			case library == "/usr/lib/libSystem.B.dylib":
			case !withSSL[library]:
				t.Errorf("%s: %s is of %s, which no linker gets the name of", path, name, library)
			case builtWithoutSSL(t, path, string(src)):
				t.Errorf("%s: %s is of %s, which a program without crypto/x509 does not link", path, name, library)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 100 {
		t.Errorf("%d imports found", n)
	}
}

// builtWithoutSSL reports whether the build tag orochi_nossl leaves the file in.
func builtWithoutSSL(t *testing.T, path, src string) bool {
	for line := range strings.Lines(src) {
		line = strings.TrimSpace(line)
		if constraint.IsGoBuild(line) {
			expr, err := constraint.Parse(line)
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			return expr.Eval(func(tag string) bool { return true })
		}
		if strings.HasPrefix(line, "package ") {
			break
		}
	}
	return true
}
