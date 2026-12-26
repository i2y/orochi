package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// pythonVersion is the version of Python that orochi is.
const pythonVersion = "3.15"

// venvInterpreter returns the file of the virtual environment dir that is to
// be the interpreter: what bin/python stands for in bin. A virtual environment
// names its interpreter in several ways, links in bin that lead to one of them,
// which leads out of bin or, after a -venv, is the interpreter itself. The
// venv module names that one after the file that made the environment, orochi or
// python3.15 say, and others after python.
func venvInterpreter(dir string) (string, error) {
	if runtime.GOOS == "windows" {
		return "", errors.New("-venv is not implemented on Windows, whose environments start their interpreter by a launcher: give -o")
	}
	version, err := venvVersion(filepath.Join(dir, "pyvenv.cfg"))
	if err != nil {
		return "", fmt.Errorf("-venv %s: %v", dir, err)
	}
	if version != pythonVersion && !strings.HasPrefix(version, pythonVersion+".") {
		return "", fmt.Errorf("-venv %s: the environment is one of Python %s, and orochi is Python %s", dir, version, pythonVersion)
	}
	bin, err := filepath.Abs(filepath.Join(dir, "bin"))
	if err != nil {
		return "", err
	}
	name := "python"
	// A chain in one directory that is longer than this is a loop.
	for range 40 {
		file := filepath.Join(bin, name)
		info, err := os.Lstat(file)
		if err != nil {
			return "", fmt.Errorf("-venv %s: %v", dir, err)
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			if !info.Mode().IsRegular() {
				return "", fmt.Errorf("-venv %s: %s is neither a file nor a link", dir, file)
			}
			return file, nil
		}
		to, err := os.Readlink(file)
		if err != nil {
			return "", fmt.Errorf("-venv %s: %v", dir, err)
		}
		if !filepath.IsAbs(to) {
			to = filepath.Join(bin, to)
		}
		if filepath.Dir(to) != bin {
			return file, nil
		}
		name = filepath.Base(to)
	}
	return "", fmt.Errorf("-venv %s: the links of bin/python lead nowhere", dir)
}

// venvVersion returns the version of Python in the pyvenv.cfg name: the value
// of version, which the venv module writes, or of version_info, which
// virtualenv and uv do.
func venvVersion(name string) (string, error) {
	data, err := os.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", errors.New("not a virtual environment: it has no pyvenv.cfg (orochi -m venv makes one)")
	}
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(data)) {
		key, value, ok := strings.Cut(line, "=")
		key = strings.ToLower(strings.TrimSpace(key))
		if ok && (key == "version" || key == "version_info") {
			return strings.TrimSpace(value), nil
		}
	}
	return "", fmt.Errorf("%s has no version", name)
}
