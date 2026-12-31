//go:build darwin || linux

package main

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// refusedSources are modules that no import runs, most of them refused before
// they are parsed, and some with an encoding of their own that run.
var refusedSources = map[string]string{
	"null":       "x = 1\x00\n",
	"nullend":    "x = 1\n\x00",
	"nullremark": "x = 1  # \x00\n",
	"nullbroken": "x = (\x00\n",
	"nowhere":    "# coding: nowhere\nx = 1\n",
	"notext":     "# coding: hex\nx = 1\n",
	"notutf8":    "x = 1\ny = '\xff'\n",
	"notsjis":    "# coding: shift_jis\nx = '\x81'\n",
	"bomlatin":   "\xef\xbb\xbf# coding: latin-1\nx = 1\n",
	"bomutf8":    "\xef\xbb\xbf# coding: utf-8\nx = '\xc3\xa9'\n",
	"utf16":      "\xff\xfex\x00 \x00=\x00 \x001\x00\n\x00",
	"utf16be":    "\xfe\xff\x00x\x00 \x00=\x00 \x001\x00\n",
	"cookie16":   "# coding: utf-16\nx = 1\n",
	"latin":      "# coding: latin-1\nx = '\xe9'\n",
	"sjis":       "# coding: shift_jis\nx = '\x93\xfa'\n",
	"digits":     "x = " + strings.Repeat("9", 5000) + "\n",
	"nested":     "x = " + strings.Repeat("(", 300) + strings.Repeat(")", 300) + "\n",
	"parse":      "x = = 1\n",
	"compile":    "x = 1\nreturn x\n",
}

// TestRefusedSources imports modules that are refused, of the program and of a
// package, from an executable of each builder: the import raises the exception
// that it raises with orochi main.py, as no bytecode takes the place of the
// source.
func TestRefusedSources(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	root := tempDir(t)
	src, site := filepath.Join(root, "src"), filepath.Join(root, "site")
	var program strings.Builder
	program.WriteString(`import os, sys
if "PACKAGES" in os.environ:
    sys.path.append(os.environ["PACKAGES"])
def show(name, e):
    print(name, type(e).__name__, ascii(str(e)), [ascii(getattr(e, a, None)) for a in ("msg", "lineno", "offset", "end_lineno", "end_offset", "text")],
          os.path.basename(getattr(e, "filename", None) or "none"), name in sys.modules)
`)
	for _, name := range slices.Sorted(maps.Keys(refusedSources)) {
		writeTree(t, src, map[string]string{name + ".py": refusedSources[name]})
		writeTree(t, site, map[string]string{"kit/__init__.py": "", "kit/" + name + ".py": refusedSources[name]})
		for _, module := range []string{name, "kit." + name} {
			fmt.Fprintf(&program, "try:\n    import %s\n    print(%q, ascii(%s.x))\nexcept Exception as e:\n    show(%q, e)\n", module, module, module, module)
		}
	}
	writeTree(t, src, map[string]string{"main.py": program.String()})
	want := runMain(t, src, "PACKAGES="+site)
	for name := range refusedSources {
		fine := name == "bomutf8" || name == "latin" || name == "sjis"
		if ran := strings.Contains(want, "\n"+name+" '") || strings.HasPrefix(want, name+" '"); ran != fine {
			t.Errorf("orochi main.py: the import of %s runs: %v\n%s", name, ran, want)
		}
	}
	testBuilders(t, func(t *testing.T, b builder) {
		app := filepath.Join(root, "app-"+b.name)
		b.build(t, app, "-path", site, filepath.Join(src, "main.py"))
		r := runChild(t, root, app, app, nil)
		if r.stdout != want || r.stderr != "" || r.status != "exit status 0" {
			t.Errorf("%s: got\n%s\n%s\nwant\n%s", r.status, r.stdout, r.stderr, want)
		}
	})
}
