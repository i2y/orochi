package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/i2y/orochi/internal/aotprofile"
	"github.com/i2y/orochi/internal/runtimefds"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// readTypes reads the profile in file.
func readTypes(file string) (*aotprofile.Profile, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	p, err := aotprofile.Decode(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", file, err)
	}
	return p, nil
}

// record runs the program cfg.entry with the arguments cfg.args in the
// interpreter, as the orochi command runs it, and writes the types that its
// functions met to the file cfg.record. It returns the exit status of the
// program, or 1 when the profile could not be written.
func record(cfg *config) int {
	fail := func(err error) int {
		fmt.Fprintln(cfg.stderr, "orochi-compile:", err)
		return 1
	}
	info, err := os.Stat(cfg.entry)
	if err != nil {
		return fail(err)
	}
	if !info.Mode().IsRegular() {
		return fail(fmt.Errorf("%s is not a regular file", cfg.entry))
	}
	// The run may change the current directory.
	file, err := absPath(cfg.record)
	if err != nil {
		return fail(err)
	}
	if info, err := os.Stat(filepath.Dir(file)); err != nil {
		return fail(err)
	} else if !info.IsDir() {
		return fail(fmt.Errorf("%s is not a directory", filepath.Dir(file)))
	}
	entry := cfg.entry
	if strings.HasPrefix(entry, "-") {
		entry = "." + string(os.PathSeparator) + entry
	}
	r := vm.NewAOTRecorder(filepath.Dir(entry))

	// The process is set up as the orochi command's (cmd/orochi).
	vm.UseCFileDescriptors(runtimefds.Free)
	vm.UseCSignalDefaults()
	vm.UseCFileLimit()
	if os.Getenv("GOGC") == "" {
		vm.PyMem_SetGCPercent(500)
	}
	cacheDir := ""
	if userCacheDir, err := os.UserCacheDir(); err == nil {
		cacheDir = userCacheDir + string(os.PathSeparator) + "orochi"
	}
	args := append([]string{os.Args[0], entry}, cfg.args...)
	status := vm.AOTRecordMain(args, os.Stdin, os.Stdout, os.Stderr, stdlib.FS, cacheDir, r)

	data, err := r.Profile().Encode()
	if err == nil {
		err = os.WriteFile(file, data, 0o644)
	}
	if err != nil {
		fmt.Fprintln(cfg.stderr, "orochi-compile: the profile is not written:", err)
		if status == 0 {
			status = 1
		}
	}
	if vm.UnhandledKeyboardInterrupt() {
		status = vm.ExitSigint()
	}
	return status
}
