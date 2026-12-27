package installer

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// The expected values come from CPython 3.14 and from distlib as pip 26.1.2
// vendors it.

func TestGetExportEntry(t *testing.T) {
	for spec, want := range map[string]string{
		"a = b.c:d":           "<ExportEntry a = b.c:d []>",
		"a=b":                 "<ExportEntry a = b:None []>",
		"a = b:c.d [x, y]":    "<ExportEntry a = b:c.d ['x', 'y']>",
		"é = mod:fn":          "<ExportEntry é = mod:fn []>",
		"a-b.c = x.y:z [ex1]": "<ExportEntry a-b.c = x.y:z ['ex1']>",
		"no equals":           "None",
		"a = b:c:d":           "error Invalid specification 'a = b:c:d'",
		"a = b [x":            "error Invalid specification 'a = b [x'",
		"a = b:":              "<ExportEntry a = b:None []>",
	} {
		e, err := getExportEntry(spec)
		got := "None"
		switch {
		case err != nil:
			got = "error " + err.Error()
		case e != nil:
			got = e.String()
		}
		if got != want {
			t.Errorf("get_export_entry(%q) = %s, want %s", spec, got, want)
		}
	}
}

func TestCSVAndLines(t *testing.T) {
	rows := [][]string{{"a,b", `c"d`, "e"}, {"x y", "", " "}, {"p\nq", "1", "2"}}
	want := "\"a,b\",\"c\"\"d\",e\r\nx y,, \r\n\"p\nq\",1,2\r\n"
	if got := string(writeCSV(rows)); got != want {
		t.Errorf("writeCSV = %q, want %q", got, want)
	}
	if got := pySplitLines("a\x1cb c\r\nd\re\n"); !reflect.DeepEqual(got, []string{"a", "b", "c", "d", "e"}) {
		t.Errorf("splitlines = %q", got)
	}
	back, err := readCSV("a,sha256=x,3\r\nb,,\n")
	if err != nil || !reflect.DeepEqual(back, [][]string{{"a", "sha256=x", "3"}, {"b", "", ""}}) {
		t.Errorf("readCSV = %q, %v", back, err)
	}
}

func TestEntryPointsAndNames(t *testing.T) {
	eps := parseEntryPoints("# c\n[console_scripts]\n a = b:c \n\n[gui_scripts]\nd=e:f\nbad line\n")
	want := []entryPoint{{"console_scripts", "a", "b:c"}, {"gui_scripts", "d", "e:f"}}
	if !reflect.DeepEqual(eps, want) {
		t.Errorf("parseEntryPoints = %v, want %v", eps, want)
	}
	for in, want := range map[string]string{"Foo_Bar": "foo-bar", "a..b--c": "a-b-c", "X": "x"} {
		if got := canonicalizeName(in); got != want {
			t.Errorf("canonicalize_name(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckMemberName(t *testing.T) {
	for _, name := range []string{"a/b.py", "a-1.0.data/scripts/x", "a/./b"} {
		if err := checkMemberName("w.whl", name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, name := range []string{"/etc/passwd", "../x", "a/../../x", "a/..", "a\x00b"} {
		if err := checkMemberName("w.whl", name); err == nil {
			t.Errorf("%q was accepted", name)
		}
	}
}

func TestShebang(t *testing.T) {
	maxLen := 127
	if runtime.GOOS == "darwin" {
		maxLen = 512
	}
	long := "/" + strings.Repeat("x", maxLen)
	for exe, want := range map[string]string{
		"/venv/bin/python":       "#!/venv/bin/python\n",
		"/my venv/bin/python":    "#!/bin/sh\n'''exec' \"/my venv/bin/python\" \"$0\" \"$@\"\n' '''\n",
		long:                     "#!/bin/sh\n'''exec' " + long + " \"$0\" \"$@\"\n' '''\n",
		long[:maxLen-3]:          "#!" + long[:maxLen-3] + "\n",
		"/usr/bin/env my python": "#!/bin/sh\n'''exec' /usr/bin/env \"my python\" \"$0\" \"$@\"\n' '''\n",
	} {
		r := &Request{Executable: exe}
		if got := string(r.shebang()); got != want {
			t.Errorf("shebang of %q = %q, want %q", exe, got, want)
		}
	}
}

// compress_for_rename removes a directory whose files are all removed as a
// whole, and lists the files of the others.
func TestCompressForRename(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"pkg/a.py", "pkg/sub/b.py", "pkg/__pycache__/a.pyc", "mixed/x.py", "mixed/keep.txt"} {
		p := filepath.Join(dir, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, nil, 0o644)
	}
	var paths []string
	for _, f := range []string{"pkg/a.py", "pkg/sub/b.py", "pkg/__pycache__/a.pyc", "mixed/x.py"} {
		paths = append(paths, filepath.Join(dir, f))
	}
	got := fmt.Sprint(compressForRename(paths, nil))
	want := fmt.Sprint([]string{filepath.Join(dir, "mixed/x.py"), filepath.Join(dir, "pkg") + string(filepath.Separator)})
	if got != want {
		t.Errorf("compress_for_rename = %s, want %s", got, want)
	}
}
