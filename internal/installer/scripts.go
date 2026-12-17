package installer

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
)

// entryRE is distlib's ENTRY_RE (util.py), with Python's Unicode \w, \s
// and \S, compiled on first use.
var entryRE = sync.OnceValue(func() *regexp.Regexp {
	w := `[\p{L}\p{N}_]`
	s := `[\t\n\v\f\r \x1c-\x1f\x85\p{Z}]`
	S := `[^\t\n\v\f\r \x1c-\x1f\x85\p{Z}]`
	return regexp.MustCompile(`(?P<name>([^\[]` + S + `*))` +
		s + `*=` + s + `*(?P<callable>(` + w + `+)([:\.]` + w + `+)*)` +
		s + `*(\[` + s + `*(?P<flags>[\p{L}\p{N}_-]+(=` + w + `+)?(,` + s + `*` + w + `+(=` + w + `+)?)*)` + s + `*\])?`)
})

// exportEntry is distlib's ExportEntry.
type exportEntry struct {
	name, prefix string
	suffix       *string
	flags        []string
}

func (e *exportEntry) String() string {
	suffix := "None"
	if e.suffix != nil {
		suffix = *e.suffix
	}
	flags := pyListRepr(e.flags)
	return fmt.Sprintf("<ExportEntry %s = %s:%s %s>", e.name, e.prefix, suffix, flags)
}

// getExportEntry is distlib's get_export_entry: nil for a specification
// that is not an entry.
func getExportEntry(spec string) (*exportEntry, error) {
	m := entryRE().FindStringSubmatchIndex(spec)
	if m == nil {
		if strings.ContainsAny(spec, "[]") {
			return nil, fmt.Errorf("Invalid specification '%s'", spec)
		}
		return nil, nil
	}
	group := func(name string) (string, bool) {
		i := entryRE().SubexpIndex(name)
		if m[2*i] < 0 {
			return "", false
		}
		return spec[m[2*i]:m[2*i+1]], true
	}
	name, _ := group("name")
	callable, _ := group("callable")
	e := &exportEntry{name: name}
	switch strings.Count(callable, ":") {
	case 0:
		e.prefix = callable
	case 1:
		p, s, _ := strings.Cut(callable, ":")
		e.prefix, e.suffix = p, &s
	default:
		return nil, fmt.Errorf("Invalid specification '%s'", spec)
	}
	if flags, ok := group("flags"); ok {
		for _, f := range strings.Split(flags, ",") {
			e.flags = append(e.flags, strings.TrimSpace(f))
		}
	} else if strings.ContainsAny(spec, "[]") {
		return nil, fmt.Errorf("Invalid specification '%s'", spec)
	}
	return e, nil
}

// consoleScriptSpecs is pip's get_console_script_specs, with its versioned
// scripts of pip and easy_install.
func (w *wheelInstall) consoleScriptSpecs() []string {
	var specs []string
	console := append([]entryPoint(nil), w.console...)
	pop := func(name string) (string, bool) {
		for i, ep := range console {
			if ep.name == name {
				console = append(console[:i], console[i+1:]...)
				return ep.value, true
			}
		}
		return "", false
	}
	removeMatching := func(re *regexp.Regexp) {
		kept := console[:0]
		for _, ep := range console {
			if !re.MatchString(ep.name) {
				kept = append(kept, ep)
			}
		}
		console = kept
	}
	ensurepip, hasEnsurepip := w.req.EnsurepipOptions, w.req.EnsurepipOptionsSet
	if pipScript, ok := pop("pip"); ok {
		if !hasEnsurepip {
			specs = append(specs, "pip = "+pipScript)
		}
		if ensurepip != "altinstall" {
			specs = append(specs, fmt.Sprintf("pip%s = %s", w.req.PyMajor, pipScript))
		}
		specs = append(specs, fmt.Sprintf("pip%s = %s", w.req.PyMajorMinor, pipScript))
		removeMatching(regexp.MustCompile(`^pip(\d+(\.\d+)?)?$`))
	}
	if eiScript, ok := pop("easy_install"); ok {
		if !hasEnsurepip {
			specs = append(specs, "easy_install = "+eiScript)
		}
		specs = append(specs, fmt.Sprintf("easy_install-%s = %s", w.req.PyMajorMinor, eiScript))
		removeMatching(regexp.MustCompile(`^easy_install(-\d+\.\d+)?$`))
	}
	for _, ep := range console {
		specs = append(specs, ep.name+" = "+ep.value)
	}
	return specs
}

// scriptTemplate is PipScriptMaker.script_template.
const scriptTemplate = "import sys\n" +
	"from %s import %s\n" +
	"if __name__ == '__main__':\n" +
	"    sys.argv[0] = sys.argv[0].removesuffix('.exe')\n" +
	"    sys.exit(%s())\n"

// shebang is distlib's ScriptMaker._get_shebang for sys.executable on a
// POSIX system: the executable quoted when it has a space, and the /bin/sh
// launcher when it has a space or is too long for the kernel.
func (r *Request) shebang() []byte {
	exe := r.Executable
	if strings.Contains(exe, " ") && !strings.HasPrefix(exe, `"`) {
		if strings.HasPrefix(exe, "/usr/bin/env ") {
			env, rest, _ := strings.Cut(exe, " ")
			if strings.Contains(rest, " ") && !strings.HasPrefix(rest, `"`) {
				exe = env + ` "` + rest + `"`
			}
		} else {
			exe = `"` + exe + `"`
		}
	}
	maxLen := 127
	if runtime.GOOS == "darwin" {
		maxLen = 512
	}
	simple := runtime.GOOS == "windows" || (!strings.Contains(exe, " ") && len(exe)+3 <= maxLen)
	if simple {
		return []byte("#!" + exe + "\n")
	}
	return []byte("#!/bin/sh\n'''exec' " + exe + ` "$0" "$@"` + "\n' '''\n")
}

// makeScripts writes the scripts of the console and GUI entry points to the
// staging directory, as PipScriptMaker.make_multiple does, and returns their
// final paths.
func (w *wheelInstall) makeScripts() ([]string, error) {
	var out []string
	scriptsDir := w.scheme.Scripts
	umask := os.FileMode(w.req.Umask)
	// write_binary_file creates the file (0o666 & ~umask); set_mode adds
	// 0o555.
	mode := (0o666&^umask | 0o555) & 0o7777
	make1 := func(spec string, console bool) error {
		entry, err := getExportEntry(spec)
		if err != nil {
			return err
		}
		if entry == nil {
			return fmt.Errorf("invalid script entry point: %s", spec)
		}
		if entry.suffix == nil {
			return fmt.Errorf("Invalid script entry point: %s - A callable suffix is required. See https://packaging.python.org/specifications/entry-points/#use-for-scripts for more information.", entry)
		}
		dest := filepath.Join(scriptsDir, entry.name)
		if dest == filepath.Clean(scriptsDir) || !isWithinDirectory(scriptsDir, dest) {
			return fmt.Errorf("Invalid script entry point name %s: the script would be installed outside the scripts directory (%s).", pyStrRepr(entry.name), scriptsDir)
		}
		importName, _, _ := strings.Cut(*entry.suffix, ".")
		text := fmt.Sprintf(scriptTemplate, entry.prefix, importName, *entry.suffix)
		data := append(w.req.shebang(), text...)
		if _, err := w.stageFile(dest, data, mode); err != nil {
			return err
		}
		out = append(out, dest)
		if console {
			w.scripts = append(w.scripts, dest)
		}
		return nil
	}
	for _, spec := range w.consoleScriptSpecs() {
		if err := make1(spec, true); err != nil {
			return nil, err
		}
	}
	for _, ep := range w.gui {
		if err := make1(ep.name+" = "+ep.value, false); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// pyStrRepr returns repr() of a str.
func pyStrRepr(s string) string {
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"`
	}
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "'", `\'`) + "'"
}
