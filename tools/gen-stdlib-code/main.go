// Command gen-stdlib-code compiles the Python sources of stdlib/lib into
// unchecked hash-based pyc files (PEP 552) in their __pycache__ directories.
// go generate ./stdlib runs it. The bytecode is orochi's, so the cache tag is
// orochi-314 rather than CPython's. git ignores the output: it is committed
// only in a release commit (docs/go-api.md, "Making a release").
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

func repositoryRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if st, err := os.Stat(filepath.Join(dir, "third_party", "cpython-src", "Lib")); err == nil && st.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("third_party/cpython-src/Lib not found above the working directory")
		}
		dir = parent
	}
}

func pycacheName(rel string) string {
	rel = filepath.ToSlash(rel)
	dir, file := path.Split(rel)
	base := strings.TrimSuffix(file, ".py")
	return path.Join(dir, "__pycache__", base+"."+"orochi-314"+".pyc")
}

func main() {
	root, err := repositoryRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "gen-stdlib-code: %v\n", err)
		os.Exit(1)
	}
	lib := filepath.Join(root, "stdlib", "lib")
	var files []string
	if err := filepath.WalkDir(lib, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(entry.Name(), ".py") {
			rel, err := filepath.Rel(lib, path)
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	}); err != nil {
		fmt.Fprintf(os.Stderr, "gen-stdlib-code: reading %s: %v\n", lib, err)
		os.Exit(1)
	}
	sort.Strings(files)
	if len(files) == 0 {
		fmt.Fprintf(os.Stderr, "gen-stdlib-code: no Python files in %s\n", lib)
		os.Exit(1)
	}

	var stdout, stderr bytes.Buffer
	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
	config.Stdin = strings.NewReader("")
	config.Stdout = &stdout
	config.Stderr = &stderr
	config.WriteBytecode = 0
	config.UseHashSeed = 1
	config.HashSeed = 0
	config.ModuleSearchPathsSet = 1
	config.ModuleSearchPaths = []string{filepath.Join(root, "third_party", "cpython-src", "Lib")}
	ts, status := vm.Py_InitializeFromConfig(&config)
	if status.ErrMsg != "" {
		fmt.Fprintf(os.Stderr, "gen-stdlib-code: initialization: %s: %s\n", status.Func, status.ErrMsg)
		os.Exit(1)
	}

	type output struct {
		rel  string
		data []byte
	}
	outputs := make([]output, 0, len(files))
	failed := ""
	for _, rel := range files {
		source, err := os.ReadFile(filepath.Join(lib, rel))
		if err != nil {
			failed = fmt.Sprintf("reading %s: %v", rel, err)
			break
		}
		filename := vm.PyUnicode_FromString("<embedded stdlib>/" + filepath.ToSlash(rel))
		co := vm.Py_CompileStringObject(ts, source, filename, vm.Py_file_input, nil, 0)
		if co.IsNULL() {
			failed = "compiling " + rel
			break
		}
		marshaled := vm.PyMarshal_WriteObjectToString(ts, co, vm.Py_MARSHAL_VERSION)
		if marshaled.IsNULL() {
			failed = "marshaling " + rel
			break
		}
		body := vm.PyBytes_AS_STRING(marshaled)
		data := make([]byte, 16+len(body))
		binary.LittleEndian.PutUint32(data[0:4], uint32(vm.PYC_MAGIC_NUMBER_TOKEN))
		binary.LittleEndian.PutUint32(data[4:8], 0b1) // hash-based, unchecked: the embedded source is immutable
		binary.LittleEndian.PutUint64(data[8:16], vm.PyKeyedHash(uint64(vm.PYC_MAGIC_NUMBER_TOKEN), string(source)))
		copy(data[16:], body)
		outputs = append(outputs, output{rel: pycacheName(rel), data: data})
	}
	vm.Py_FinalizeEx(ts)
	if failed != "" {
		fmt.Fprintf(os.Stderr, "gen-stdlib-code: %s failed\n%s", failed, stderr.String())
		os.Exit(1)
	}

	expected := make(map[string]bool, len(outputs))
	for _, out := range outputs {
		expected[out.rel] = true
		path := filepath.Join(lib, out.rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "gen-stdlib-code: creating %s: %v\n", filepath.Dir(path), err)
			os.Exit(1)
		}
		if err := os.WriteFile(path, out.data, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "gen-stdlib-code: writing %s: %v\n", path, err)
			os.Exit(1)
		}
	}
	// Remove pyc files of sources that the sync script removed.
	var stale []string
	if err := filepath.WalkDir(lib, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".pyc") {
			return nil
		}
		rel, err := filepath.Rel(lib, path)
		if err != nil {
			return err
		}
		if !expected[filepath.ToSlash(rel)] {
			stale = append(stale, path)
		}
		return nil
	}); err != nil {
		fmt.Fprintf(os.Stderr, "gen-stdlib-code: scanning for stale pyc files: %v\n", err)
		os.Exit(1)
	}
	for _, path := range stale {
		if err := os.Remove(path); err != nil {
			fmt.Fprintf(os.Stderr, "gen-stdlib-code: removing stale %s: %v\n", path, err)
			os.Exit(1)
		}
	}
	fmt.Printf("wrote %d embedded stdlib pyc files\n", len(outputs))
}
