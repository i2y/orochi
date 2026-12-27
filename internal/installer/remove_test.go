//go:build darwin || linux

package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// removeEnv is an environment with distributions whose RECORDs the test writes.
type removeEnv struct {
	t         *testing.T
	dir, site string
	req       *Request
}

func newRemoveEnv(t *testing.T) *removeEnv {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(dir, "env")
	e := &removeEnv{t: t, dir: dir, site: filepath.Join(env, "lib", "site-packages")}
	e.req = &Request{Prefix: env, CacheTag: "orochi-315", Scheme: Scheme{
		Purelib: e.site, Platlib: e.site, Scripts: filepath.Join(env, "bin"), Data: env, Headers: filepath.Join(env, "include"),
	}}
	return e
}

// write makes the file of the path rel to site-packages.
func (e *removeEnv) write(rel string) string {
	e.t.Helper()
	p := filepath.Join(e.site, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return p
}

// dist makes the distribution name 1.0 with the files, and more rows of its
// RECORD whose files it does not make.
func (e *removeEnv) dist(name string, files []string, rows ...string) {
	e.t.Helper()
	info := name + "-1.0.dist-info"
	record := info + "/METADATA,,\n" + info + "/RECORD,,\n" + strings.Join(append(rows, ""), ",,\n")
	for _, f := range files {
		e.write(f)
		record += f + ",,\n"
	}
	for f, data := range map[string]string{"METADATA": "Name: " + name + "\nVersion: 1.0\n", "RECORD": record} {
		if err := os.WriteFile(e.write(info+"/"+f), []byte(data), 0o644); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *removeEnv) tree() string {
	var out []string
	filepath.WalkDir(e.dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(e.dir, p)
			out = append(out, strings.ReplaceAll(rel, "env/lib/site-packages", "SITE"))
		}
		return nil
	})
	return strings.Join(out, "\n")
}

func names(res RemoveResult) string {
	var out []string
	for _, r := range res.Removed {
		out = append(out, r.Name+" "+r.Version)
	}
	return strings.Join(out, ", ")
}

func TestRemoveOthers(t *testing.T) {
	e := newRemoveEnv(t)
	e.dist("keep", []string{"shared/__init__.py", "keep.py", "../../bin/both"})
	// It has files of keep, one in the environment's bin, and rows for
	// what is not its own: directories, and files outside the environment,
	// one of which is in a directory whose name starts as the environment's.
	e.dist("Old_Name", []string{"shared/__init__.py", "shared/old.py", "old/a.py", "old/sub/b.py", "../../bin/old", "../../bin/both"},
		"../../../outside.txt", "../../../env2/file.txt", ".", "../..", "shared", "mine")
	e.write("old/__pycache__/a.orochi-315.pyc")
	e.write("shared/__pycache__/__init__.orochi-315.pyc")
	e.write("../../../outside.txt")
	e.write("../../../env2/file.txt")
	e.write("mine/data.txt")
	e.dist("partly", []string{"partly/a.py"})
	e.write("partly/notes.txt")
	e.write("norecord-2.0.dist-info/METADATA")
	os.WriteFile(filepath.Join(e.site, "norecord-2.0.dist-info/METADATA"), []byte("Name: norecord\nVersion: 2.0\n"), 0o644)
	before := e.tree()

	res := RemoveOthers(e.req, []string{"KEEP"}, true)
	if res.Error != "" || names(res) != "old-name 1.0, partly 1.0" || e.tree() != before {
		t.Errorf("dry run: %+v\n%s", res, e.tree())
	}
	res = RemoveOthers(e.req, []string{"KEEP"}, false)
	if res.Error != "" || names(res) != "old-name 1.0, partly 1.0" {
		t.Errorf("removed: %+v", res)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "norecord 2.0: its RECORD file was not found") {
		t.Errorf("warnings: %q", res.Warnings)
	}
	want := `env/bin/both
SITE/keep-1.0.dist-info/METADATA
SITE/keep-1.0.dist-info/RECORD
SITE/keep.py
SITE/mine/data.txt
SITE/norecord-2.0.dist-info/METADATA
SITE/partly/notes.txt
SITE/shared/__init__.py
SITE/shared/__pycache__/__init__.orochi-315.pyc
env2/file.txt
outside.txt`
	if got := e.tree(); got != want {
		t.Errorf("left:\n%s\nwant:\n%s", got, want)
	}
	if exists := func(p string) bool { _, err := os.Stat(filepath.Join(e.site, p)); return err == nil }; exists("old") {
		t.Error("the directory of the removed package is left")
	}
}

// TestRemoveLast checks that site-packages stays when the last file in it goes.
// TestRemoveKeepsEnvironment removes a distribution whose RECORD names the
// files that make the directory an environment, and scripts of its own whose
// names begin as theirs.
func TestRemoveKeepsEnvironment(t *testing.T) {
	e := newRemoveEnv(t)
	for _, f := range []string{"pyvenv.cfg", "bin/python3.15", "bin/python-tool", "bin/pythonish", "etc/pyvenv.cfg"} {
		e.write("../../" + f)
	}
	for _, link := range []string{"python", "python3"} {
		if err := os.Symlink("python3.15", filepath.Join(e.req.Scheme.Scripts, link)); err != nil {
			t.Fatal(err)
		}
	}
	e.dist("bad", []string{"bad.py"}, "../../pyvenv.cfg", "../../bin/python", "../../bin/python3", "../../bin/python3.15",
		"../../bin/python-tool", "../../bin/pythonish", "../../etc/pyvenv.cfg")
	if res := RemoveOthers(e.req, nil, false); res.Error != "" || names(res) != "bad 1.0" {
		t.Fatalf("%+v", res)
	}
	if got, want := e.tree(), "env/bin/python\nenv/bin/python3\nenv/bin/python3.15\nenv/pyvenv.cfg"; got != want {
		t.Errorf("left:\n%s\nwant:\n%s", got, want)
	}
}

func TestRemoveLast(t *testing.T) {
	e := newRemoveEnv(t)
	e.dist("single", []string{"single.py"})
	if res := RemoveOthers(e.req, nil, false); res.Error != "" || names(res) != "single 1.0" {
		t.Fatalf("%+v", res)
	}
	if entries, err := os.ReadDir(e.site); err != nil || len(entries) != 0 {
		t.Errorf("site-packages: %v, %v", entries, err)
	}
}

// TestRemoveFails checks that a package stays whole when a file of it cannot
// be moved, and that nothing is removed without a prefix.
func TestRemoveFails(t *testing.T) {
	e := newRemoveEnv(t)
	e.dist("aa", []string{"aa.py", "locked/b.py"})
	e.write("locked/other.txt")
	before := e.tree()
	if res := RemoveOthers(&Request{Scheme: e.req.Scheme}, nil, false); res.Error == "" || e.tree() != before {
		t.Errorf("without a prefix: %+v\n%s", res, e.tree())
	}
	if os.Getuid() == 0 {
		t.Skip("root writes to every directory")
	}
	locked := filepath.Join(e.site, "locked")
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)
	if res := RemoveOthers(e.req, nil, false); !strings.Contains(res.Error, "removing aa 1.0") || len(res.Removed) != 0 || e.tree() != before {
		t.Errorf("%+v\n%s\nwant:\n%s", res, e.tree(), before)
	}
}
