package command

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/i2y/orochi/internal/hostapi"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// The sandbox of a program that the command runs: orochi --allow-read data
// app.py and the other flags of sandboxFlags.
//
// The command starts twice. The first process reads the command line, finds
// what the program may read without being asked for it (sandboxPolicy), and
// executes itself again, as the same process: with the environment that the
// program may see and no other, and confined by the operating system
// (hostapi.ConfineCommand). The second makes the interpreter with a sandbox
// that holds from its first line. No code but orochi's own runs before that.

// sandboxFlags are the flags of the command's sandbox.
type sandboxFlags struct {
	read, write, net, env []string
	exec                  bool
	log                   bool
	noConfine             bool
}

// sandboxUsage describes the flags, after the message of an error.
const sandboxUsage = `The sandbox flags, before -c, -m or the script:
  --sandbox               run the program in a sandbox that allows nothing more
  --allow-read PATH       and allow it to read PATH
  --allow-write PATH      to read and write PATH
  --allow-net HOST[:PORT] to reach HOST[:PORT], or to serve at it
  --allow-env NAME        to see the environment variable NAME (or NAME*)
  --allow-exec            to start other programs
  --sandbox-log           write what the sandbox refuses to standard error
  --confine none          leave out the confinement by the operating system
Each of the --allow flags implies --sandbox, and all but --allow-exec can be repeated.
`

// parseSandboxFlags takes the flags of the sandbox out of args, a command
// line, and returns the rest, the command line of python3. It returns nil
// flags when there are none. They stand among the options of python3, before
// -c, -m, the script or "-": what follows is the program's own.
func parseSandboxFlags(args []string) (*sandboxFlags, []string, error) {
	var flags sandboxFlags
	found := false
	rest := append([]string(nil), args[:min(1, len(args))]...)
	i := 1
	for i < len(args) {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") || arg == "-" || arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "--") {
			// A group of short options: -W and -X take an argument, and -c
			// and -m the rest of the command line.
			n := 1
			program := false
			for k := 1; k < len(arg); k++ {
				if arg[k] == 'c' || arg[k] == 'm' {
					program = true
					break
				}
				if arg[k] == 'W' || arg[k] == 'X' {
					if k == len(arg)-1 {
						n = 2
					}
					break
				}
			}
			if program {
				break
			}
			end := min(i+n, len(args))
			rest = append(rest, args[i:end]...)
			i = end
			continue
		}
		name, value, hasValue := strings.Cut(arg, "=")
		var list *[]string
		switch name {
		case "--sandbox", "--sandbox-log", "--allow-exec":
			if hasValue {
				return nil, nil, fmt.Errorf("%s takes no value", name)
			}
			found = true
			flags.log = flags.log || name == "--sandbox-log"
			flags.exec = flags.exec || name == "--allow-exec"
			i++
			continue
		case "--allow-read":
			list = &flags.read
		case "--allow-write":
			list = &flags.write
		case "--allow-net":
			list = &flags.net
		case "--allow-env":
			list = &flags.env
		case "--confine":
		case "--check-hash-based-pycs": // python3's one long option with an argument
			end := min(i+2, len(args))
			rest = append(rest, args[i:end]...)
			i = end
			continue
		default:
			rest = append(rest, arg)
			i++
			continue
		}
		found = true
		i++
		if !hasValue {
			if i == len(args) {
				return nil, nil, fmt.Errorf("%s needs a value", name)
			}
			value = args[i]
			i++
		}
		if value == "" || !hasValue && strings.HasPrefix(value, "-") {
			return nil, nil, fmt.Errorf("%s needs a value", name)
		}
		switch name {
		case "--confine":
			if value != "none" {
				return nil, nil, fmt.Errorf("--confine %s: the only value is none", value)
			}
			flags.noConfine = true
			continue
		case "--allow-net":
			// orochi --allow-net app.py would open the prompt, with a host
			// of that name.
			if _, err := os.Stat(value); err == nil && !hasValue {
				return nil, nil, fmt.Errorf("--allow-net %s: this is a file, not a host (write --allow-net=%s if it is a host)", value, value)
			}
		case "--allow-env":
			if strings.Contains(value, "=") || strings.Contains(strings.TrimSuffix(value, "*"), "*") {
				return nil, nil, fmt.Errorf("--allow-env %s: this is no name of a variable, nor the beginning of one with a *", value)
			}
		}
		*list = append(*list, value)
	}
	rest = append(rest, args[i:]...)
	if !found {
		return nil, args, nil
	}
	return &flags, rest, nil
}

// sandboxState is what the first process hands the second.
type sandboxState struct {
	Args     []string `json:"args"` // the command line of python3
	OrigArgs []string `json:"orig_args"`
	Code     []string `json:"code,omitempty"`
	Read     []string `json:"read,omitempty"`
	Write    []string `json:"write,omitempty"`
	Net      []string `json:"net,omitempty"`
	Exec     bool     `json:"exec,omitempty"`
	Log      bool     `json:"log,omitempty"`
	CacheDir string   `json:"cache_dir,omitempty"`
	// Search is where the interpreter looks for the standard library and the
	// packages, and Above the directories above the entries, the program, the
	// working directory and the home directory. Code that resolves a path
	// (os.path.realpath) or makes sure that a directory is there (os.makedirs)
	// asks about each directory on the way: the log does not tell of that, let
	// alone advise to allow all that is in them.
	Search []string `json:"search,omitempty"`
	Above  []string `json:"above,omitempty"`

	// files are vm.SandboxConfig.HostFiles, which go beside the rest
	// (CommandConfinement.Secret).
	files map[string][]byte
}

// config is the sandbox of the interpreter.
func (s *sandboxState) config() vm.SandboxConfig {
	cfg := vm.SandboxConfig{
		Code: s.Code, Read: s.Read, Write: s.Write, Net: s.Net, Exec: s.Exec,
		OwnProcess: true, PrivateNames: true, HostFiles: s.files,
	}
	if s.Log {
		cfg.Refused = newRefusalLog(os.Stderr, append(s.Search, s.Above...)).refused
	}
	return cfg
}

// sandboxFail ends the command before the program has started.
func sandboxFail(err error) {
	fmt.Fprintf(os.Stderr, "orochi: %v\n", err)
	os.Exit(2)
}

// startSandboxed is the first process of a command line with flags: it does
// not return.
func startSandboxed(flags *sandboxFlags, args []string, cacheDir string) {
	if runtime.GOOS == "windows" {
		sandboxFail(errors.New("the sandbox is not implemented on Windows"))
	}
	environ := os.Environ()
	paths, status := vm.Py_CommandPaths(args, os.Stdin, os.Stdout, os.Stderr, stdlib.FS, cacheDir)
	if paths == nil {
		os.Exit(status)
	}
	state, err := newSandboxState(flags, paths, os.Getenv)
	if err != nil {
		sandboxFail(err)
	}
	if paths.Module == "orochi.serve" {
		if state.files, err = serverFiles(paths.Args); err != nil {
			sandboxFail(err)
		}
	}
	known := []string{sandboxAbs(""), sandboxAbs(paths.Script), sandboxHome(os.Getenv), os.Getenv("HOME")}
	for _, path := range append(append(known, state.Read...), state.Write...) {
		if real, err := filepath.EvalSymlinks(path); err == nil && filepath.IsAbs(path) {
			state.Above = append(state.Above, filepath.Dir(path), filepath.Dir(real))
		}
	}
	state.OrigArgs = os.Args
	state.Args = append([]string(nil), args...)
	if paths.Executable != "" {
		// The second process finds it without a search of $PATH, whose
		// directories it may not see.
		state.Args[0] = paths.Executable
	}
	state.CacheDir = cacheDir
	state.Search = append(append(append(state.Search, paths.SearchPath...), paths.Prefixes...), paths.BasePrefixes...)
	environ, withheld := sandboxEnviron(environ, flags.env)
	if flags.log && len(withheld) > 0 {
		fmt.Fprintf(os.Stderr, "orochi: sandbox: the program does not see these environment variables (--allow-env NAME): %s\n", strings.Join(withheld, " "))
	}
	// The errors of the entries first, with the names of the flags.
	sb, err := vm.NewSandbox(state.config())
	if err != nil {
		sandboxFail(err)
	}
	sb.Release()
	payload, err := json.Marshal(state)
	if err != nil {
		sandboxFail(err)
	}
	c := state.confinement(environ)
	c.Payload = payload
	if len(state.files) != 0 {
		if c.Secret, err = json.Marshal(state.files); err != nil {
			sandboxFail(err)
		}
	}
	if flags.noConfine {
		err = hostapi.RestartCommand(c)
	} else {
		err = hostapi.ConfineCommand(c)
		if err != nil {
			err = fmt.Errorf("the operating system cannot confine the program: %w\n(--confine none leaves this out: the program is then held by the checks of the interpreter alone)", err)
		}
	}
	sandboxFail(err)
}

// confinement is what the operating system is to confine the process to.
func (s *sandboxState) confinement(environ []string) hostapi.CommandConfinement {
	c := hostapi.CommandConfinement{
		Code: s.Code, Read: s.Read, Write: s.Write, Net: len(s.Net) != 0, Exec: s.Exec,
		Environ: environ,
	}
	if s.CacheDir != "" {
		// The interpreter's own cache of the standard library.
		c.Own = append(c.Own, s.CacheDir)
	}
	return c
}

// resumeSandboxed is the second process: it returns the sandbox of the
// interpreter and the state, or nil when this process is no second one.
func resumeSandboxed() (*vm.Sandbox, *sandboxState) {
	var state sandboxState
	ok, err := hostapi.ResumeCommand(func(payload, secret []byte) (hostapi.CommandConfinement, error) {
		if err := json.Unmarshal(payload, &state); err != nil {
			return hostapi.CommandConfinement{}, err
		}
		if len(secret) != 0 {
			if err := json.Unmarshal(secret, &state.files); err != nil {
				return hostapi.CommandConfinement{}, err
			}
		}
		return state.confinement(nil), nil
	})
	if err != nil {
		sandboxFail(fmt.Errorf("the sandbox of the program: %w", err))
	}
	if !ok {
		return nil, nil
	}
	sb, err := vm.NewSandbox(state.config())
	if err != nil {
		sandboxFail(err)
	}
	return sb, &state
}

// newSandboxState adds to the entries of flags what the program needs in any
// case: its installed packages, whose files are no secret, the standard
// library where it is not in the executable, and the modules of the program's
// own directory and of PYTHONPATH. Of those directories, but for one of
// PYTHONPATH in which packages are installed, it may read the files of code
// only: settings and secrets often lie beside a program (.env).
func newSandboxState(flags *sandboxFlags, paths *vm.CommandPaths, getenv func(string) string) (*sandboxState, error) {
	switch paths.Module {
	case "orochi.install", "orochi.sync":
		// Their Go code reaches files and the network past the sandbox, which
		// refuses it (internal/installer).
		return nil, fmt.Errorf("-m %s does not run in the sandbox", paths.Module)
	}
	s := &sandboxState{Net: flags.net, Exec: flags.exec, Log: flags.log}
	var err error
	if s.Read, err = sandboxEntries("--allow-read", flags.read); err != nil {
		return nil, err
	}
	if s.Write, err = sandboxEntries("--allow-write", flags.write); err != nil {
		return nil, err
	}
	home := sandboxHome(getenv)
	// What the flags give decides over what the program has anyway: a
	// directory of packages below one of --allow-write can be written.
	explicit := append(append([]string(nil), s.Read...), s.Write...)
	for i, p := range explicit {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			explicit[i] = real
		}
	}
	given := func(real string) bool {
		for _, dir := range explicit {
			if sandboxHolds(dir, real) {
				return true
			}
		}
		return false
	}
	// code allows the import of modules from path: from its files of code,
	// or from path itself when that is an archive.
	code := func(path string) {
		real, err := filepath.EvalSymlinks(sandboxAbs(path))
		if err != nil {
			return
		}
		st, err := os.Stat(real)
		switch {
		case err != nil || given(real):
		case st.Mode().IsRegular():
			s.Read = append(s.Read, real)
		case !st.IsDir():
		case sandboxHolds(real, home):
			// The home directory, or one above it: too much to open for a
			// script that lies there.
			if s.Log {
				fmt.Fprintf(os.Stderr, "orochi: sandbox: the program cannot import modules from %s, which holds your home directory; allow it with --allow-read\n", real)
			}
		default:
			s.Code = append(s.Code, real)
		}
	}
	read := func(path string) {
		if path == "" {
			return
		}
		if real, err := filepath.EvalSymlinks(sandboxAbs(path)); err == nil && !sandboxHolds(real, home) && !given(real) {
			s.Read = append(s.Read, real)
		}
	}

	if paths.Script != "" {
		st, err := os.Stat(paths.Script)
		if err != nil {
			return nil, fmt.Errorf("can't open file %q: %w", paths.Script, errors.Unwrap(err))
		}
		if !st.IsDir() {
			if !st.Mode().IsRegular() {
				return nil, fmt.Errorf("can't run %q in a sandbox: it is not a regular file", paths.Script)
			}
			read(paths.Script)
		}
	}
	if paths.HasProgram {
		code(paths.Program)
	}
	pythonPath := map[string]bool{}
	for _, p := range paths.PythonPath {
		pythonPath[sandboxAbs(p)] = true
		if installed, _ := filepath.Glob(filepath.Join(sandboxGlobQuote(sandboxAbs(p)), "*.dist-info")); len(installed) != 0 && !(paths.HasProgram && sandboxSame(p, paths.Program)) {
			read(p) // the target of an installer (pip install --target)
		} else {
			code(p)
		}
	}
	for _, p := range paths.SearchPath {
		if !pythonPath[sandboxAbs(p)] {
			read(p)
		}
	}
	read(paths.Startup)
	// The description of the terminal, for the prompt.
	if term := getenv("TERM"); term != "" && !strings.Contains(term, "/") {
		dirs := append([]string{getenv("TERMINFO"), filepath.Join(home, ".terminfo")}, filepath.SplitList(getenv("TERMINFO_DIRS"))...)
		for _, dir := range append(dirs, "/etc/terminfo", "/lib/terminfo", "/usr/lib/terminfo", "/usr/share/terminfo") {
			for _, sub := range []string{term[:1], fmt.Sprintf("%02x", term[0])} {
				file := filepath.Join(dir, sub, term)
				if _, err := os.Stat(file); err == nil && filepath.IsAbs(dir) {
					read(file)
					code(dir) // to see that it is there
				}
			}
		}
	}

	// The installed packages, as the site module finds them.
	if !paths.Site {
		return s, nil
	}
	prefixes := paths.Prefixes
	userSite := paths.UserSite
	if bin := filepath.Dir(paths.Executable); paths.Executable != "" {
		for _, dir := range []string{bin, filepath.Dir(bin)} {
			cfg := filepath.Join(dir, "pyvenv.cfg")
			data, err := os.ReadFile(cfg)
			if err != nil {
				continue
			}
			read(cfg)
			if sandboxSystemSite(string(data)) {
				prefixes = append(append([]string(nil), prefixes...), paths.BasePrefixes...)
			} else {
				userSite = false
			}
			break
		}
	}
	for _, prefix := range prefixes {
		if prefix != "" {
			read(filepath.Join(prefix, paths.SitePackages))
		}
	}
	if userSite {
		base := getenv("PYTHONUSERBASE")
		if base == "" && home != "" {
			base = filepath.Join(home, ".local")
		}
		if base != "" {
			read(filepath.Join(base, paths.SitePackages))
		}
	}
	return s, nil
}

// serverFiles reads the certificate and its key that args, the arguments of -m
// orochi.serve, name. The server is Go code and gets them with
// CommandConfinement.Secret: the process may not read the files, and Python code
// does not see the key.
func serverFiles(args []string) (map[string][]byte, error) {
	files := map[string][]byte{}
	for i := 0; i < len(args) && args[i] != "--"; i++ {
		flag, name, ok := strings.Cut(args[i], "=")
		// argparse takes the beginning of a flag for the flag.
		if len(flag) < 3 || !strings.HasPrefix("--certfile", flag) && !strings.HasPrefix("--keyfile", flag) {
			continue
		}
		if !ok {
			if i++; i == len(args) {
				break // argparse tells of it
			}
			name = args[i]
		}
		if _, ok := files[name]; ok {
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", flag, name, errors.Unwrap(err))
		}
		files[name] = data
	}
	return files, nil
}

// sandboxEntries makes the paths of the flag name absolute, and checks that
// they are there.
func sandboxEntries(name string, paths []string) ([]string, error) {
	var out []string
	for _, p := range paths {
		abs := sandboxAbs(p)
		if _, err := os.Stat(abs); err != nil {
			return nil, fmt.Errorf("%s %s: %w", name, p, errors.Unwrap(err))
		}
		out = append(out, abs)
	}
	return out, nil
}

// sandboxAbs is p as an absolute path; "" is the working directory.
func sandboxAbs(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// sandboxSame reports whether the paths p and q are of the same file.
func sandboxSame(p, q string) bool {
	a, err := os.Stat(sandboxAbs(p))
	if err != nil {
		return false
	}
	b, err := os.Stat(sandboxAbs(q))
	return err == nil && os.SameFile(a, b)
}

// sandboxGlobQuote is p as a pattern of filepath.Glob that matches p alone.
func sandboxGlobQuote(p string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(p)
}

// sandboxHome is the home directory of the user, without links, or "".
func sandboxHome(getenv func(string) string) string {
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

// sandboxHolds reports whether the directory dir is path or holds it.
func sandboxHolds(dir, path string) bool {
	return path != "" && (dir == "/" || path == dir || strings.HasPrefix(path, dir+"/"))
}

// sandboxSystemSite reports whether the virtual environment of pyvenv.cfg has
// the packages of its base too, as the site module reads it.
func sandboxSystemSite(cfg string) bool {
	system := true
	for line := range strings.Lines(cfg) {
		key, value, ok := strings.Cut(line, "=")
		if ok && strings.ToLower(strings.TrimSpace(key)) == "include-system-site-packages" {
			system = strings.ToLower(strings.TrimSpace(value)) == "true"
		}
	}
	return system
}

// sandboxPlainEnv are the variables that every program sees: they say where
// and how it runs, and hold no secret. Those of Go's runtime and of orochi
// are for the process itself. The proxies (HTTP_PROXY) are not among them, as
// their URLs can have a password.
var sandboxPlainEnv = []string{
	"PATH", "HOME", "USER", "LOGNAME", "SHELL", "PWD", "TMPDIR", "TZ",
	"LANG", "LANGUAGE", "LC_*", "TERM", "COLORTERM", "NO_COLOR", "FORCE_COLOR",
	"TERMINFO", "TERMINFO_DIRS", "COLUMNS", "LINES", "VIRTUAL_ENV", "PYTHON*", "__PYVENV_LAUNCHER__",
	"GOGC", "GOMAXPROCS", "GOMEMLIMIT", "GOTRACEBACK", "GODEBUG", "OROCHI_*",
}

// sandboxEnviron returns the variables of environ that the program may see,
// those of sandboxPlainEnv and of allowed, and the names of the others.
func sandboxEnviron(environ, allowed []string) (visible, withheld []string) {
	matches := func(name string) bool {
		for _, list := range [][]string{sandboxPlainEnv, allowed} {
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
			withheld = append(withheld, sandboxPrintable(name))
		}
	}
	return visible, withheld
}

// writeSandboxUsage writes the error of the flags and their description.
func writeSandboxUsage(w io.Writer, err error) {
	fmt.Fprintf(w, "orochi: %v\n%s", err, sandboxUsage)
}
