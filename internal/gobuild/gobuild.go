// Package gobuild builds the Go programs that the commands of orochi write: the
// binary of a Python program (orochi-compile -o) and the orochi command with
// extension modules (orochi-build). A Build writes the program into a temporary
// module that requires orochi, and runs the go command there.
package gobuild

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/version"
)

// Module is the path of orochi's module.
const Module = version.Module

// Version returns the version of the module github.com/i2y/orochi that the
// command was built from (version.Describe), and whether the go command can
// fetch the module at that version: not for "(devel)", the version in the
// module itself without version control information, for a version that version
// control marks +dirty, or for a replaced module.
func Version() (v string, fetchable bool) {
	info, _ := debug.ReadBuildInfo()
	mod := version.Find(info)
	v = version.Describe(mod)
	return v, mod != nil && mod.Replace == nil && strings.HasPrefix(mod.Version, "v") && !strings.HasSuffix(mod.Version, "+dirty")
}

// File is a file of the module of a build. Name is slash-separated.
type File struct {
	Name string
	Data []byte
}

// Build is a build of a Go program that links orochi, in a temporary module of
// its own.
type Build struct {
	// Tool is the name of the command, for its messages and the name of the
	// temporary directory.
	Tool string
	// Version is the version of orochi that the module requires, and Checkout,
	// when it is not empty, the directory that replaces it (Checkout).
	Version  string
	Checkout string
	// Extensions are the packages of -with, which the files import by their
	// Path.
	Extensions []*Extension
	// Files are the files of the module, but its go.mod, go.sum and
	// default.pgo. The main package is that of the module's root.
	Files []File
	// Out is the absolute path of the binary.
	Out string
	// Keep keeps the temporary module, and prints its directory.
	Keep bool
	// Env is the environment of the go command (nil: the process's).
	Env []string
	// Log is where the messages and the output of the go command go.
	Log io.Writer
}

// Run builds the binary.
func (b *Build) Run() error {
	goTool, err := GoTool()
	if err != nil {
		return err
	}
	goMod, goSum, err := b.moduleFiles()
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", b.Tool+"-")
	if err != nil {
		return err
	}
	if b.Keep {
		fmt.Fprintf(b.Log, "%s: the module of the build is in %s\n", b.Tool, work)
	} else {
		defer os.RemoveAll(work)
	}
	files := append([]File{{"go.mod", goMod}}, b.Files...)
	if goSum != nil {
		files = append(files, File{"go.sum", goSum})
	}
	for _, f := range files {
		name := filepath.Join(work, filepath.FromSlash(f.Name))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(name, f.Data, 0o644); err != nil {
			return err
		}
	}
	if err := b.linkDirs(work, goMod); err != nil {
		return err
	}
	env := b.Env
	if env == nil {
		env = os.Environ()
	}
	// The module is a module of its own, not one of the go.work of a
	// workspace that the environment names.
	env = append(slices.Clip(env), "GOWORK=off")
	run := &goRunner{tool: goTool, dir: work, env: env}
	profile, err := b.profile(run)
	if err != nil {
		return err
	}
	if profile != nil {
		// go build uses the default.pgo of the main package's directory
		// (-pgo=auto), and records it as -pgo=default.pgo in the binary's
		// build information.
		if err := os.WriteFile(filepath.Join(work, "default.pgo"), profile, 0o644); err != nil {
			return err
		}
	}
	if err := b.resolve(run); err != nil {
		return err
	}
	// With -mod=mod the go command adds to the module's go.mod and go.sum
	// the requirements and checksums that the build needs, and only those:
	// go mod tidy would load the tests of the dependencies as well, and
	// with them modules that the build does not need (those of the tests
	// of modernc.org/libc), which a machine without network access may
	// not have.
	cmd := run.command("build", "-mod=mod", "-trimpath", "-o", b.Out)
	var output bytes.Buffer
	cmd.Stdout = io.MultiWriter(b.Log, &output)
	cmd.Stderr = cmd.Stdout
	if err := cmd.Run(); err != nil {
		for k, e := range b.Extensions {
			// The compiler names the variable as the generated main.go does.
			if bytes.Contains(output.Bytes(), []byte(ExtensionName(k)+".Module")) {
				return fmt.Errorf("go build: %v: the package %s must have a variable Module of the type *orochi.Module", err, e.Path)
			}
		}
		return fmt.Errorf("go build: %v", err)
	}
	return nil
}

// GoTool returns the path of the go command.
func GoTool() (string, error) {
	tool, err := exec.LookPath("go")
	if err != nil {
		return "", fmt.Errorf("building the binary needs the go command, which is not on PATH (%v): install Go from https://go.dev/dl/", err)
	}
	return tool, nil
}

// goRunner runs the go command in the module of a build.
type goRunner struct {
	tool, dir string
	env       []string
}

func (r *goRunner) command(args ...string) *exec.Cmd {
	cmd := exec.Command(r.tool, args...)
	cmd.Dir = r.dir
	cmd.Env = r.env
	return cmd
}

// output runs the go command with args and returns its standard output. The
// error has its standard error.
func (r *goRunner) output(args ...string) ([]byte, error) {
	cmd := r.command(args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return out, errors.New(msg)
	}
	return out, nil
}

// stream is output for a command that can take long: its messages, such as the
// names of the modules that it downloads, go to log as they come.
func (r *goRunner) stream(log io.Writer, args ...string) ([]byte, error) {
	cmd := r.command(args...)
	cmd.Stderr = log
	return cmd.Output()
}

// profile returns the profile that the orochi command is built with,
// cmd/orochi/default.pgo of the module github.com/i2y/orochi that the build
// uses: that of the checkout, or that of the version that the go.mod of the
// build requires, which go mod download fetches as the build would. It returns
// nil where the module has none.
func (b *Build) profile(run *goRunner) ([]byte, error) {
	dir := b.Checkout
	if dir == "" {
		out, err := run.output("mod", "download", "-json", Module+"@"+b.Version)
		var mod struct{ Dir, Error string }
		jsonErr := json.Unmarshal(out, &mod)
		if err != nil || jsonErr != nil || mod.Dir == "" {
			msg := strings.TrimSpace(mod.Error)
			if msg == "" && err != nil {
				msg = err.Error()
			}
			return nil, fmt.Errorf("go mod download %s@%s: %s", Module, b.Version, msg)
		}
		dir = mod.Dir
	}
	data, err := os.ReadFile(filepath.Join(dir, "cmd", "orochi", "default.pgo"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

// Checkout returns the absolute path of the checkout of orochi in dir, the
// directory of a go.mod of the module github.com/i2y/orochi, for -orochi.
func Checkout(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(abs, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("-orochi %s: %v", dir, err)
	}
	if modulePath(data) != Module {
		return "", fmt.Errorf("-orochi %s: the go.mod there is not that of %s", dir, Module)
	}
	return abs, nil
}

// modulePath returns the module path of the go.mod data, "" if it names none.
func modulePath(data []byte) string {
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			if path, err := strconv.Unquote(fields[1]); err == nil {
				return path
			}
			return fields[1]
		}
	}
	return ""
}

// GoDirective returns the go version of the go.mod data, "" if it has none.
func GoDirective(data []byte) string {
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "go" {
			return fields[1]
		}
	}
	return ""
}

// defaultGoVersion is the go version of the module of the build when no
// checkout gives one: that of orochi's go.mod (TestDefaultGoVersion), which
// the version of orochi that the module requires needs.
const defaultGoVersion = "1.27"

// checkoutLink is the name of the link to the checkout in the module of the
// build, which the replace directive names, so that the path of the checkout
// is not in the binary's build information. The links to the directories of
// extensions are named extensionLink and a number, for the same reason.
const (
	checkoutLink  = "orochi"
	extensionLink = "with"
)

// noVersion is the version of a required module that a directory replaces.
const noVersion = "v0.0.0-00010101000000-000000000000"

// replacement is a replace directive of the module of the build, and the link
// that it names.
type replacement struct{ module, dir, link string }

// replacements returns the replacements of the build: the checkout, and the
// modules of the extensions in directories.
func (b *Build) replacements() ([]replacement, error) {
	var list []replacement
	if b.Checkout != "" {
		list = append(list, replacement{Module, b.Checkout, checkoutLink})
	}
	for _, e := range b.Extensions {
		if e.Dir == "" {
			continue
		}
		k := slices.IndexFunc(list, func(r replacement) bool { return r.module == e.module })
		switch {
		case k >= 0 && list[k].dir == e.Dir:
		case e.module == Module:
			return nil, fmt.Errorf("-with %s: the package is in a checkout of orochi: give that checkout with -orochi too", e.Arg)
		case k >= 0:
			return nil, fmt.Errorf("-with %s: the module %s is in %s too", e.Arg, e.module, list[k].dir)
		default:
			list = append(list, replacement{e.module, e.Dir, fmt.Sprintf("%s%d", extensionLink, len(list)+1)})
		}
	}
	return list, nil
}

// moduleFiles returns the go.mod of the module of the build, and its go.sum,
// nil if the go command is to write it. The go.mod requires orochi at Version,
// or at any version with a checkout, which replaces it, and so for the
// extensions in directories. The go.sum starts with the lines of the go.sum of
// the replacements, whose dependencies the build has.
func (b *Build) moduleFiles() (goMod, goSum []byte, err error) {
	replaced, err := b.replacements()
	if err != nil {
		return nil, nil, err
	}
	goVersion := defaultGoVersion
	if b.Checkout != "" {
		data, err := os.ReadFile(filepath.Join(b.Checkout, "go.mod"))
		if err != nil {
			return nil, nil, err
		}
		if v := GoDirective(data); v != "" {
			goVersion = v
		}
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "// The module of the build of %s, which %s wrote.\n\nmodule app\n\ngo %s\n\n", filepath.Base(b.Out), b.Tool, goVersion)
	if b.Checkout == "" {
		fmt.Fprintf(&out, "require %s %s\n", Module, b.Version)
	}
	for _, r := range replaced {
		fmt.Fprintf(&out, "require %s %s\n\nreplace %s => ./%s\n", r.module, noVersion, r.module, r.link)
	}
	seen := map[string]bool{}
	for _, r := range replaced {
		data, err := os.ReadFile(filepath.Join(r.dir, "go.sum"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		for line := range bytes.Lines(data) {
			line = bytes.TrimSpace(line)
			if len(line) != 0 && !seen[string(line)] {
				seen[string(line)] = true
				goSum = append(append(goSum, line...), '\n')
			}
		}
	}
	return out.Bytes(), goSum, nil
}

// linkDirs makes the links to the replacements in the module work. Where the
// system cannot make a link (Windows without the privilege), the replace
// directive of go.mod names the directory's path instead.
func (b *Build) linkDirs(work string, goMod []byte) error {
	replaced, err := b.replacements()
	if err != nil {
		return err
	}
	changed := false
	for _, r := range replaced {
		if os.Symlink(r.dir, filepath.Join(work, r.link)) == nil {
			continue
		}
		goMod = bytes.Replace(goMod, []byte("=> ./"+r.link+"\n"), []byte("=> "+strconv.Quote(r.dir)+"\n"), 1)
		changed = true
	}
	if !changed {
		return nil
	}
	return os.WriteFile(filepath.Join(work, "go.mod"), goMod, 0o644)
}

// ShellQuote returns word as a shell word: itself if it is made of letters,
// digits and -_./,=:+@% only, and else in single quotes, in which each single
// quote of word becomes these four characters:
//
//	'\''
func ShellQuote(word string) string {
	if word != "" && !strings.ContainsFunc(word, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./,=:+@%", r))
	}) {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

// CommandLine returns args as a command line of the command tool, each quoted
// as a shell word where it needs to be, for the comments of generated files.
func CommandLine(tool string, args []string) string {
	words := []string{tool}
	for _, arg := range args {
		words = append(words, ShellQuote(arg))
	}
	return strings.Join(words, " ")
}
