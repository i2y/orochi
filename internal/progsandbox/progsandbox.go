// Package progsandbox runs a program, that of the orochi command or of a
// binary that orochi-compile built, in a sandbox of its own process.
//
// The process starts twice. The first one finds what the program may do (a
// State), and executes itself again, as the same process: with the environment
// that the program may see and no other, and confined by the operating system
// (hostapi.ConfineCommand). The second one makes the interpreter with a sandbox
// that holds from its first line. No code but orochi's own runs before that.
package progsandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/i2y/orochi/internal/hostapi"
	"github.com/i2y/orochi/internal/vm"
)

// State is what the first process hands the second.
type State struct {
	Args     []string `json:"args"` // the command line
	OrigArgs []string `json:"orig_args"`
	Code     []string `json:"code,omitempty"`
	Read     []string `json:"read,omitempty"`
	Write    []string `json:"write,omitempty"`
	Net      []string `json:"net,omitempty"`
	Exec     bool     `json:"exec,omitempty"`
	Log      bool     `json:"log,omitempty"`
	CacheDir string   `json:"cache_dir,omitempty"`
	// Root is where the files of a program in a binary are (vm.AOTRoot).
	Root vm.AOTRoot `json:"root,omitzero"`
	// FDs are descriptors that the code may use, besides the standard streams.
	FDs []int `json:"fds,omitempty"`
	// Search is where the interpreter looks for the standard library and the
	// packages, and Above the directories above the entries, the program, the
	// working directory and the home directory. Code that resolves a path
	// (os.path.realpath) or makes sure that a directory is there (os.makedirs)
	// asks about each directory on the way: the log does not tell of that, let
	// alone advise to allow all that is in them.
	Search []string `json:"search,omitempty"`
	Above  []string `json:"above,omitempty"`

	// Files are vm.SandboxConfig.HostFiles, which go beside the rest
	// (CommandConfinement.Secret).
	Files map[string][]byte `json:"-"`
}

// config is the sandbox of the interpreter.
func (s *State) config() vm.SandboxConfig {
	cfg := vm.SandboxConfig{
		Code: s.Code, Read: s.Read, Write: s.Write, Net: s.Net, Exec: s.Exec,
		OwnProcess: true, PrivateNames: true, HostFiles: s.Files,
	}
	if s.Log {
		cfg.Refused = newRefusalLog(os.Stderr, append(s.Search, s.Above...)).refused
	}
	return cfg
}

// ErrWindows is the error of Start on Windows.
var ErrWindows = errors.New("the sandbox is not implemented on Windows")

// ErrNotConfined is the error of Start where the operating system does not
// confine the process.
var ErrNotConfined = errors.New("the operating system cannot confine the program")

// Start executes the process again as the second one, for the program at the
// path program ("" for none) and with the variables of the environment that
// env, the names of --allow-env, adds. It returns only an error.
func (s *State) Start(program string, env []string, noConfine bool) error {
	if runtime.GOOS == "windows" {
		return ErrWindows
	}
	known := []string{Abs(""), Abs(program), Home(os.Getenv), os.Getenv("HOME")}
	for _, path := range append(append(known, s.Read...), s.Write...) {
		if real, err := filepath.EvalSymlinks(path); err == nil && filepath.IsAbs(path) {
			s.Above = append(s.Above, filepath.Dir(path), filepath.Dir(real))
		}
	}
	environ, withheld := environment(os.Environ(), env)
	if s.Log && len(withheld) > 0 {
		fmt.Fprintf(os.Stderr, "orochi: sandbox: the program does not see these environment variables (--allow-env NAME): %s\n", strings.Join(withheld, " "))
	}
	// The errors of the entries first, with the names of the flags.
	sb, err := vm.NewSandbox(s.config())
	if err != nil {
		return err
	}
	sb.Release()
	c := s.confinement(environ)
	if c.Payload, err = json.Marshal(s); err != nil {
		return err
	}
	if len(s.Files) != 0 {
		if c.Secret, err = json.Marshal(s.Files); err != nil {
			return err
		}
	}
	if noConfine {
		return hostapi.RestartCommand(c)
	}
	return fmt.Errorf("%w: %w", ErrNotConfined, hostapi.ConfineCommand(c))
}

// confinement is what the operating system is to confine the process to.
func (s *State) confinement(environ []string) hostapi.CommandConfinement {
	c := hostapi.CommandConfinement{
		Code: s.Code, Read: s.Read, Write: s.Write, Net: len(s.Net) != 0, Exec: s.Exec,
		Temp: s.Root.Temp, Environ: environ,
	}
	if s.CacheDir != "" {
		// The interpreter's own cache of the standard library.
		c.Own = append(c.Own, s.CacheDir)
	}
	return c
}

// Resume is the second process: it returns the sandbox of the interpreter and
// the State, or nil when this process is no second one. After an error the
// process must end.
func Resume() (*vm.Sandbox, *State, error) {
	var state State
	ok, err := hostapi.ResumeCommand(func(payload, secret []byte) (hostapi.CommandConfinement, error) {
		if err := json.Unmarshal(payload, &state); err != nil {
			return hostapi.CommandConfinement{}, err
		}
		if len(secret) != 0 {
			if err := json.Unmarshal(secret, &state.Files); err != nil {
				return hostapi.CommandConfinement{}, err
			}
		}
		return state.confinement(nil), nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("the sandbox of the program: %w", err)
	}
	if !ok {
		return nil, nil, nil
	}
	sb, err := vm.NewSandbox(state.config())
	if err != nil {
		return nil, nil, err
	}
	sb.GrantFiles(state.FDs)
	return sb, &state, nil
}

// Entries makes the paths of the flag name absolute, and checks that
// they are there.
func Entries(name string, paths []string) ([]string, error) {
	var out []string
	for _, p := range paths {
		abs := Abs(p)
		if _, err := os.Stat(abs); err != nil {
			return nil, fmt.Errorf("%s %s: %w", name, p, errors.Unwrap(err))
		}
		out = append(out, abs)
	}
	return out, nil
}

// Abs is p as an absolute path; "" is the working directory.
func Abs(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// Same reports whether the paths p and q are of the same file.
func Same(p, q string) bool {
	a, err := os.Stat(Abs(p))
	if err != nil {
		return false
	}
	b, err := os.Stat(Abs(q))
	return err == nil && os.SameFile(a, b)
}

// GlobQuote is p as a pattern of filepath.Glob that matches p alone.
func GlobQuote(p string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(p)
}

// Home is the home directory of the user, without links, or "".
func Home(getenv func(string) string) string {
	home := getenv("HOME")
	if home == "" {
		if u, err := user.Current(); err == nil {
			home = u.HomeDir
		}
	}
	if real, err := filepath.EvalSymlinks(home); err == nil {
		return real
	}
	return home
}

// Holds reports whether the directory dir is path or holds it.
func Holds(dir, path string) bool {
	return path != "" && (dir == "/" || path == dir || strings.HasPrefix(path, dir+"/"))
}

// Terminfo yields the files that describe the terminal, which a prompt reads,
// each with the directory of descriptions that it is in.
func Terminfo(getenv func(string) string, home string) iter.Seq2[string, string] {
	return func(yield func(file, dir string) bool) {
		term := getenv("TERM")
		if term == "" || strings.Contains(term, "/") {
			return
		}
		dirs := append([]string{getenv("TERMINFO"), filepath.Join(home, ".terminfo")}, filepath.SplitList(getenv("TERMINFO_DIRS"))...)
		for _, dir := range append(dirs, "/etc/terminfo", "/lib/terminfo", "/usr/lib/terminfo", "/usr/share/terminfo") {
			for _, sub := range []string{term[:1], fmt.Sprintf("%02x", term[0])} {
				file := filepath.Join(dir, sub, term)
				if _, err := os.Stat(file); err == nil && filepath.IsAbs(dir) && !yield(file, dir) {
					return
				}
			}
		}
	}
}

// plainEnv are the variables that every program sees: they say where
// and how it runs, and hold no secret. Those of Go's runtime and of orochi
// are for the process itself. The proxies (HTTP_PROXY) are not among them, as
// their URLs can have a password.
var plainEnv = []string{
	"PATH", "HOME", "USER", "LOGNAME", "SHELL", "PWD", "TMPDIR", "TZ",
	"LANG", "LANGUAGE", "LC_*", "TERM", "COLORTERM", "NO_COLOR", "FORCE_COLOR",
	"TERMINFO", "TERMINFO_DIRS", "COLUMNS", "LINES", "VIRTUAL_ENV", "PYTHON*", "__PYVENV_LAUNCHER__",
	"GOGC", "GOMAXPROCS", "GOMEMLIMIT", "GOTRACEBACK", "GODEBUG", "OROCHI_*",
}

// environment returns the variables of environ that the program may see,
// those of plainEnv and of allowed, and the names of the others.
func environment(environ, allowed []string) (visible, withheld []string) {
	matches := func(name string) bool {
		for _, list := range [][]string{plainEnv, allowed} {
			for _, pattern := range list {
				prefix, wild := strings.CutSuffix(pattern, "*")
				if name == pattern || wild && strings.HasPrefix(name, prefix) {
					return true
				}
			}
		}
		return false
	}
	visible = []string{}
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if matches(name) {
			visible = append(visible, kv)
		} else {
			withheld = append(withheld, printable(name))
		}
	}
	return visible, withheld
}
