// Command orochi-stdlib writes a Go package that embeds only the modules of
// Python's standard library that a program needs, for orochi.Options.Stdlib.
//
// Usage:
//
//	go run github.com/i2y/orochi/cmd/orochi-stdlib -o dir [flags] [file.py | dir ...]
//
// It writes three files to the directory given by -o:
//
//   - stdlib.zip: the chosen modules' sources and CPython's LICENSE and,
//     unless -pyc=false, their compiled bytecode, with the names and in the
//     form of package stdlib's (json/__pycache__/__init__.orochi-314.pyc);
//   - stdlib.go: a package, named by -pkg, whose FS is a zip reader over the
//     embedded stdlib.zip;
//   - modules.txt: the chosen modules, with their sizes and why each was
//     chosen.
//
// The chosen modules are the union of these:
//
//   - start-up: the modules that an interpreter imports from the library's
//     files before it runs any code, with the site module if -site is given;
//   - the imports of the files given, and of the .py files under the
//     directories given, and those of every chosen module, followed
//     transitively: import and from-import statements anywhere in a file,
//     relative ones resolved against the module's package, from pkg import
//     name adding pkg.name when that is a submodule, and the calls of
//     importlib.import_module and __import__ whose first argument is a string
//     constant, found with Python's ast module in an orochi interpreter; but
//     not those in the body of an if __name__ == "__main__" block of a module
//     that is imported, which never runs on import, only in the blocks of the
//     program's files and of the module that -m runs as __main__;
//   - the packages of every chosen module;
//   - the modules of -m and -include;
//   - the modules of the library that the programs of -run imported.
//
// Modules that are not in the standard library are not followed: built-in
// modules, the program's own modules and third-party ones. -exclude leaves
// modules out, and the imports that only they make. The imports inside
// functions, which run only when the function is called, reach much of the
// library from a few modules: a program that imports nothing gets 163 of the
// 561 modules (docs/go-api.md, "A library of the modules a program needs").
//
// The analysis cannot see imports whose names are computed at run time:
// codecs, for one, are looked up by name (encodings.<name>), so a program
// that uses another codec than UTF-8 needs it with -include (-include
// encodings.latin_1, or encodings.* for all). A -run sees the imports of the
// paths that the program took in that run only.
//
// The flags are:
//
//	-o dir
//		the directory to write to (required)
//	-pkg name
//		the name of the package (default: the base name of the directory)
//	-pyc
//		add the compiled bytecode (default true)
//	-site
//		choose the start-up modules of an interpreter that imports site,
//		as Options.Site does
//	-m mod
//		add the module mod, and mod.__main__ for a package, as python -m
//		runs it (repeatable)
//	-include list
//		add the modules of a comma-separated list; pkg.* adds the package
//		pkg and all its submodules (repeatable)
//	-exclude list
//		leave out the modules of a comma-separated list, with their
//		submodules; excluding a start-up module is an error (repeatable)
//	-run 'file.py [args]'
//		run the program under orochi with the whole library, and add
//		the library's modules it imported (repeatable); the value is
//		split into words as a POSIX shell splits them, with its quotes
//		and backslashes but no expansions
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
)

// config is what the command line asks for.
type config struct {
	out     string
	pkg     string
	pyc     bool
	site    bool
	modules []string // -m
	include []string
	exclude []string
	runs    []run
	paths   []string // the files and directories given

	// command is the command line, for the comment of stdlib.go, and
	// version is orochi's module version.
	command string
	version string

	// The standard streams of the programs of -run.
	stdin          io.Reader
	stdout, stderr io.Writer
}

// listFlag is a repeatable flag whose values are comma-separated lists.
type listFlag struct{ list *[]string }

func (f listFlag) String() string {
	if f.list == nil {
		return ""
	}
	return strings.Join(*f.list, ",")
}

func (f listFlag) Set(value string) error {
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			*f.list = append(*f.list, item)
		}
	}
	return nil
}

// repeatedFlag is a repeatable flag.
type repeatedFlag struct{ list *[]string }

func (f repeatedFlag) String() string {
	if f.list == nil {
		return ""
	}
	return strings.Join(*f.list, " ")
}

func (f repeatedFlag) Set(value string) error {
	*f.list = append(*f.list, value)
	return nil
}

// A run is the program of a -run flag.
type run struct {
	value string   // the flag's value
	args  []string // its words: file.py and its arguments
}

// runFlag is the repeatable flag -run.
type runFlag struct{ list *[]run }

func (f runFlag) String() string {
	if f.list == nil {
		return ""
	}
	var values []string
	for _, r := range *f.list {
		values = append(values, r.value)
	}
	return strings.Join(values, " ")
}

func (f runFlag) Set(value string) error {
	args, err := shellWords(value)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errors.New("no program")
	}
	*f.list = append(*f.list, run{value: value, args: args})
	return nil
}

// shellWords splits s into words as a POSIX shell does, without its
// expansions. Unquoted spaces, tabs and newlines separate the words. A
// backslash outside quotes keeps the character after it, except that a
// backslash and a newline are removed. Single quotes keep every character
// up to the next single quote. Double quotes keep every character up to the
// next unescaped double quote; in them, a backslash keeps a $, `, ", \ or
// newline after it (and a backslash and a newline are removed), and is
// kept itself before any other character. Quotes make a word even when it
// is empty: two quotes with nothing between them make the empty word.
// These are the rules that shellQuote quotes for.
func shellWords(s string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case ' ', '\t', '\n':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		case '\\':
			i++
			if i == len(s) {
				return nil, errors.New("a backslash ends it")
			}
			if s[i] != '\n' {
				word.WriteByte(s[i])
				inWord = true
			}
		case '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return nil, errors.New("a single quote is not closed")
			}
			word.WriteString(s[i+1 : i+1+end])
			i += 1 + end
			inWord = true
		case '"':
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("$`\"\\\n", s[i+1]) >= 0 {
					i++
					if s[i] == '\n' {
						continue
					}
				}
				word.WriteByte(s[i])
			}
			if i == len(s) {
				return nil, errors.New("a double quote is not closed")
			}
			inWord = true
		default:
			word.WriteByte(c)
			inWord = true
		}
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, nil
}

// shellQuote returns word as a shell word: itself if it is made of
// letters, digits and -_./,=:+@% only, and else in single quotes, in which
// each single quote of word becomes these four characters:
//
//	'\''
func shellQuote(word string) string {
	if word != "" && !strings.ContainsFunc(word, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./,=:+@%", r))
	}) {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

func parseArgs(args []string, stderr io.Writer) (*config, error) {
	cfg := &config{command: commandLine(args)}
	flags := flag.NewFlagSet("orochi-stdlib", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: orochi-stdlib -o dir [flags] [file.py | dir ...]")
		flags.PrintDefaults()
	}
	flags.StringVar(&cfg.out, "o", "", "the `directory` to write stdlib.zip, stdlib.go and modules.txt to")
	flags.StringVar(&cfg.pkg, "pkg", "", "the `name` of the package (default: the base name of the directory)")
	flags.BoolVar(&cfg.pyc, "pyc", true, "add the compiled bytecode")
	flags.BoolVar(&cfg.site, "site", false, "choose the start-up modules of an interpreter that imports site (Options.Site)")
	flags.Var(repeatedFlag{&cfg.modules}, "m", "add the `module`, and its __main__ for a package (repeatable)")
	flags.Var(listFlag{&cfg.include}, "include", "add the modules of a comma-separated `list`; pkg.* adds a package with its submodules")
	flags.Var(listFlag{&cfg.exclude}, "exclude", "leave out the modules of a comma-separated `list`, with their submodules")
	flags.Var(runFlag{&cfg.runs}, "run", "run `'file.py [args]'`, split as a shell splits it, with the whole library and add the modules it imported (repeatable)")
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	cfg.paths = flags.Args()
	if cfg.out == "" {
		flags.Usage()
		return nil, errors.New("no output directory: give -o")
	}
	return cfg, nil
}

// commandLine returns args as the command line of orochi-stdlib, each
// quoted as a shell word where it needs to be.
func commandLine(args []string) string {
	words := []string{"orochi-stdlib"}
	for _, arg := range args {
		words = append(words, shellQuote(arg))
	}
	return strings.Join(words, " ")
}

// orochiVersion returns the version of the module github.com/i2y/orochi
// that the command was built from, "(devel)" in the module itself.
func orochiVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "(unknown)"
	}
	mod := &info.Main
	if mod.Path != "github.com/i2y/orochi" {
		mod = nil
		for _, dep := range info.Deps {
			if dep.Path == "github.com/i2y/orochi" {
				mod = dep
			}
		}
	}
	switch {
	case mod == nil:
		return "(unknown)"
	case mod.Replace != nil && mod.Replace.Version != "":
		return mod.Replace.Version
	case mod.Replace != nil:
		return mod.Version + " replaced by " + filepath.ToSlash(mod.Replace.Path)
	}
	return mod.Version
}

func main() {
	log.SetFlags(0)
	log.SetPrefix("orochi-stdlib: ")
	cfg, err := parseArgs(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	if err != nil {
		log.Fatal(err)
	}
	cfg.version = orochiVersion()
	cfg.stdin, cfg.stdout, cfg.stderr = os.Stdin, os.Stdout, os.Stderr
	summary, err := generate(cfg)
	if err != nil {
		log.Fatal(err)
	}
	log.Print(summary)
}
