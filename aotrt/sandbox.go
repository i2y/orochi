package aotrt

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/i2y/orochi/internal/hostapi"
	"github.com/i2y/orochi/internal/progsandbox"
	"github.com/i2y/orochi/internal/vm"
)

// Permissions are what the program of a binary may do, as orochi-compile got
// them: the flags of the same names of the orochi command. A path that is not
// absolute is one in the directory in which the binary is started, and one that
// begins with ~/ is in the home directory of the user who starts it.
type Permissions struct {
	Read, Write []string // -allow-read, -allow-write
	Net         []string // -allow-net
	Env         []string // -allow-env
	Exec        bool     // -allow-exec
	Log         bool     // -sandbox-log
	NoConfine   bool     // -confine none
}

// sandboxed is resumeSandboxed after Sandbox, and otherwise nil, so that the
// binary of a program without a sandbox does not have the code.
var sandboxed func(cacheDir string) (*vm.Sandbox, *progsandbox.State, error)

// Sandbox makes Main run the program in a sandbox that allows p and nothing
// more but what each program needs: its own files, which are in the binary, and
// the variables of the environment that say where it runs. The binary must have
// package github.com/i2y/orochi, whose part it is to confine the process.
func Sandbox(p Permissions) {
	sandboxed = func(cacheDir string) (*vm.Sandbox, *progsandbox.State, error) {
		if hostapi.ResumeCommand == nil {
			return nil, nil, errors.New("the binary has no package github.com/i2y/orochi")
		}
		if sb, state, err := progsandbox.Resume(); sb != nil || err != nil {
			return sb, state, err
		}
		return nil, nil, startSandboxed(p, cacheDir)
	}
}

// startSandboxed executes the process again, in the sandbox. It returns only an
// error.
func startSandboxed(p Permissions, cacheDir string) error {
	if message := vm.AOTRefuses(os.Args); message != "" {
		return errors.New(message)
	}
	home := progsandbox.Home(os.Getenv)
	entries := func(flag string, paths []string) ([]string, error) {
		here := make([]string, len(paths))
		for i, path := range paths {
			here[i] = path
			if rest, ok := strings.CutPrefix(path, "~/"); ok && home != "" {
				here[i] = filepath.Join(home, rest)
			}
		}
		return progsandbox.Entries(flag, here)
	}
	s := &progsandbox.State{
		Args: os.Args, OrigArgs: os.Args, Root: vm.AOTProgramRoot(os.Args),
		FDs: vm.AOTHelperFiles(os.Args),
		Net: p.Net, Exec: p.Exec, Log: p.Log, CacheDir: cacheDir,
	}
	if temp, err := filepath.EvalSymlinks(os.TempDir()); err == nil && filepath.IsAbs(temp) {
		s.Root.Temp = temp
	}
	var err error
	if s.Read, err = entries("-allow-read", p.Read); err != nil {
		return err
	}
	if s.Write, err = entries("-allow-write", p.Write); err != nil {
		return err
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			s.Read = append(s.Read, real)
		}
	}
	for file, dir := range progsandbox.Terminfo(os.Getenv, home) {
		if real, err := filepath.EvalSymlinks(file); err == nil && !progsandbox.Holds(real, home) {
			s.Read = append(s.Read, real)
		}
		if real, err := filepath.EvalSymlinks(dir); err == nil && !progsandbox.Holds(real, home) {
			s.Code = append(s.Code, real)
		}
	}
	// Where the interpreter looks for a library and packages outside of the
	// binary, which the program does not get.
	for _, prefix := range []string{vm.PREFIX, vm.EXEC_PREFIX, filepath.Join(home, ".local")} {
		s.Search = append(s.Search, filepath.Join(prefix, vm.SitePackages))
	}
	s.Search = append(s.Search, s.Root.Path)
	err = s.Start(s.Root.Path, p.Env, p.NoConfine)
	if !p.NoConfine && errors.Is(err, progsandbox.ErrNotConfined) {
		err = fmt.Errorf("%w\n(a program that orochi-compile builds with -confine none runs without this, held by the checks of the interpreter alone)", err)
	}
	return err
}
