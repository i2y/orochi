package vm

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// The expected results of these tests were observed with C programs that
// call the C library's functions on linux.

func TestFileutilsFopenMode(t *testing.T) {
	const w, a = unix.O_WRONLY | unix.O_CREAT | unix.O_TRUNC, unix.O_WRONLY | unix.O_CREAT | unix.O_APPEND
	const wp, ap = unix.O_RDWR | unix.O_CREAT | unix.O_TRUNC, unix.O_RDWR | unix.O_CREAT | unix.O_APPEND
	for mode, want := range map[string]int{
		"r": unix.O_RDONLY, "rb": unix.O_RDONLY, "r+": unix.O_RDWR, "rb+": unix.O_RDWR, "r+b": unix.O_RDWR,
		"re": unix.O_CLOEXEC, "rbe": unix.O_CLOEXEC, "rq+": unix.O_RDWR, "w": w, "wx": w | unix.O_EXCL,
		"w+x": wp | unix.O_EXCL, "wbxe": w | unix.O_EXCL | unix.O_CLOEXEC, "a": a, "a+": ap, "ax": a | unix.O_EXCL,
		"r,ccs=UTF-8": 0, "r+,ccs=UTF-8": unix.O_RDWR, "r,+": 0, "wr+": wp,
		"rbbbbb+": unix.O_RDWR, "rbbbbbb+": 0, "rbbbbbbe": 0, "wbbbbbbx": w,
		"": -1, "q": -1, "b": -1, "+": -1, "x": -1, " r": -1, "R": -1,
	} {
		got, ok := fopen_mode(mode)
		if !ok {
			got = -1
		}
		if got != want {
			t.Errorf("fopen_mode(%q) = %#x, want %#x", mode, got, want)
		}
	}
}

func TestFileutilsClosefrom(t *testing.T) {
	// Far above the descriptors of the other tests.
	const low = 3000
	dup := func(from int) int {
		fd, err := unix.FcntlInt(0, unix.F_DUPFD_CLOEXEC, from)
		if err != nil {
			t.Skip("no descriptors so high: ", err)
		}
		return fd
	}
	isOpen := func(fd int) bool {
		_, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		return err == nil
	}
	below := dup(low - 500)
	defer unix.Close(below)
	var fds []int
	for i := range 1000 { // more than one getdents
		fds = append(fds, dup(low+i))
	}
	// Two that orochi has for itself stay open, the first number too.
	for _, i := range []int{0, 500} {
		own_fds_add(own_fd_entry{fd: fds[i]})
		defer unix.Close(fds[i])
		defer own_fds_remove(fds[i], nil)
	}
	closefrom(low)
	for i, fd := range fds {
		if hidden := i == 0 || i == 500; isOpen(fd) != hidden {
			t.Fatalf("descriptor %d: open %t, hidden from Python code %t", fd, !hidden, hidden)
		}
	}
	if !isOpen(below) {
		t.Errorf("descriptor %d below %d was closed", below, low)
	}
}

// fileutilsCtype returns LC_CTYPE data with the codeset, as localedef lays
// them out.
func fileutilsCtype(codeset string) []byte {
	const items = 20
	b := binary.NativeEndian.AppendUint32(nil, libc_ctype_magic)
	b = binary.NativeEndian.AppendUint32(b, items)
	for i := range items {
		off := 8 + 4*items
		if i > libc_ctype_CODESET {
			off += len(codeset) + 1
		}
		b = binary.NativeEndian.AppendUint32(b, uint32(off))
	}
	return append(b, codeset+"\x00"...)
}

// fileutilsArchive returns a locale archive with the locales, names with
// their codesets ("" for one that was deleted), in slots with free ones
// between them.
func fileutilsArchive(locales [][2]string) []byte {
	const head, slot, rec = 56, 12, 108
	slots := 3 * len(locales)
	var names, recs, data, table []byte
	namesOff := head + slots*slot
	namesLen := 0
	for _, l := range locales {
		namesLen += len(l[0]) + 1
	}
	recsOff := namesOff + namesLen
	dataOff := recsOff + rec*len(locales)
	u32 := binary.NativeEndian.AppendUint32
	for _, l := range locales {
		at := uint32(recsOff + len(recs))
		if l[1] == "" {
			at = 0
		}
		table = append(table, make([]byte, slot)...)
		table = u32(u32(u32(table, 0x12345678), uint32(namesOff+len(names))), at)
		table = append(table, make([]byte, slot)...)
		names = append(names, l[0]+"\x00"...)
		ctype := fileutilsCtype(l[1])
		r := u32(u32(u32(nil, 1), uint32(dataOff+len(data))), uint32(len(ctype)))
		recs = append(append(recs, r...), make([]byte, rec-len(r))...)
		data = append(data, ctype...)
	}
	b := make([]byte, 0, head)
	for _, v := range []int{libc_archive_magic, 0, head, len(locales), slots, namesOff, namesLen, namesLen, recsOff, len(locales)} {
		b = u32(b, uint32(v))
	}
	b = append(b[:len(b):len(b)], make([]byte, head-len(b))...)
	for _, part := range [][]byte{table, names, recs, data} {
		b = append(b, part...)
	}
	return b
}

func TestFileutilsLocaleArchive(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "locale-archive")
	archive := fileutilsArchive([][2]string{{"en_US.utf8", "UTF-8"}, {"de_DE", "ISO-8859-15"},
		{"de_DE.iso885915", "ISO-8859-15"}, {"fr_FR.utf8", ""}, {"ja_JP.eucjp", "EUC-JP"}, {"x.utf8@m", "UTF-8"}})
	if err := os.WriteFile(path, archive, 0o644); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"en_US.utf8": "UTF-8", "en_US.UTF-8": "UTF-8", "en_US.UTF_8": "UTF-8", "en_US.u.t.f8": "UTF-8",
		"de_DE": "ISO-8859-15", "de_DE.ISO-8859-15": "ISO-8859-15", "de_DE.8859-15": "ISO-8859-15",
		"ja_JP.EUC-JP": "EUC-JP", "x.UTF-8@m": "UTF-8",
		// Whole names only, and none that was deleted.
		"en_US": "", "en": "", "en_US.utf8@m": "", "en_US.utf": "", "de_DE@euro": "", "fr_FR.UTF-8": "",
		"n_US.utf8": "", "x.utf8": "", "de_DE.": "",
	} {
		if got, ok := libc_archive_ctype(path, name); got != want || ok != (want != "") {
			t.Errorf("%s: %q %v, want %q", name, got, ok, want)
		}
	}
	if _, ok := libc_archive_ctype(filepath.Join(dir, "missing"), "en_US.utf8"); ok {
		t.Error("a missing archive has a locale")
	}

	// A damaged archive has no locale, or the right one.
	check := func(what string, b []byte) {
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"en_US.utf8", "x.utf8@m"} {
			if got, ok := libc_archive_ctype(path, name); ok && got != "UTF-8" {
				t.Errorf("%s: %s has the codeset %q", what, name, got)
			}
		}
	}
	for n := range len(archive) {
		check("truncated", archive[:n])
	}
	codesets := len(archive) - 6*len(fileutilsCtype(""))
	for i := 0; i < codesets-64; i += 4 { // the header, the slots, the names
		for _, v := range []uint32{0, 1, 0x7fffffff, 0xffffffff, uint32(len(archive))} {
			b := append([]byte(nil), archive...)
			binary.NativeEndian.PutUint32(b[i:], v)
			os.WriteFile(path, b, 0o644)
			libc_archive_ctype(path, "en_US.utf8") // no panic
		}
	}
}

// TestFileutilsLocaleNames checks which of the installed locales a name
// takes, and the name that comes back. No system has the languages zq to zs.
func TestFileutilsLocaleNames(t *testing.T) {
	type dirs map[string]string
	damaged := string(fileutilsCtype("UTF-8")[:80])
	for _, c := range []struct {
		installed dirs // the codeset of each directory, or its data
		names     dirs // the codeset that a name gives, "" when it fails
	}{
		{dirs{"zq_US.utf8": "UTF-8"}, dirs{"zq_US.UTF-8": "UTF-8", "zq_US.utf8": "UTF-8", "zq_US.Utf-8": "UTF-8",
			"zq_US.UTF-8@euro": "UTF-8", "zq_US": "", "zq_US.UTF_8": "", "zq_US.ISO-8859-1": "", "zq_US@euro": "",
			"zq_GB.UTF-8": "", "zq.UTF-8": "", "ZQ_us.UTF-8": "", "zq_US.": "", "zq_US.utf-8/": ""}},
		{dirs{"zq_US.UTF-8": "UTF-8"}, dirs{"zq_US.UTF-8": "UTF-8", "zq_US.utf8": ""}},
		{dirs{"zq": "UTF-8"}, dirs{"zq_US": "UTF-8", "zq_US.UTF-8@euro": "UTF-8", "zq_": "UTF-8", "zq@": "UTF-8",
			"zq.": "", "zq.ISO-8859-1": "", "z": "", "_US": ""}},
		{dirs{"zr": "ISO-8859-1"}, dirs{"zr.ISO-8859-1": "ISO-8859-1", "zr.iso88591": "ISO-8859-1",
			"zr.ISO_8859-1": "ISO-8859-1", "zr.88591": "", "zr.ISO_8859_1": "", "zr.UTF-8": ""}},
		// Which one of two: the modifier, the territory, then the codeset.
		{dirs{"zq@m": "A", "zq_US.B": "B"}, dirs{"zq_US.A@m": "A", "zq_US.B@m": "", "zq_US.B": "B", "zq_US@m": "A"}},
		{dirs{"zq_US": "A", "zq.b": "B"}, dirs{"zq_US.A": "A", "zq_US.B": "", "zq.B": "B"}},
		{dirs{"zq_US.b": "A", "zq_US": "B"}, dirs{"zq_US.B": "", "zq_US": "B"}},
		{dirs{"zq_US.B": "B", "zq_US.b": "A"}, dirs{"zq_US.B": "B", "zq_US.b": ""}},
		// Files that are no LC_CTYPE data are passed over.
		{dirs{"zq_US.UTF-8": damaged, "zq_US.utf8": "UTF-8", "zs_FR": "\x00", "zr_DE": damaged, "zr": "D"},
			dirs{"zq_US.UTF-8": "UTF-8", "zs_FR": "", "zr_DE": "D"}},
		{dirs{"@euro": "A", ".utf8": "B", "a b": "C", "x@y.z": "D"},
			dirs{"@euro": "A", ".utf8": "B", "a b": "C", "x@y.z": "D", "..": "", ".": ""}},
	} {
		dir := t.TempDir()
		for name, data := range c.installed {
			if len(data) < 20 && data != "\x00" {
				data = string(fileutilsCtype(data))
			}
			os.Mkdir(filepath.Join(dir, name), 0o755)
			if err := os.WriteFile(filepath.Join(dir, name, "LC_CTYPE"), []byte(data), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for name, want := range c.names {
			got := libc_setlocale_ctype([]string{"LOCPATH=::" + dir}, name)
			switch {
			case got == nil && want != "":
				t.Errorf("%v: %q fails, want %s", c.installed, name, want)
			case got != nil && (got.codeset != want || got.name != name || got.enc != libc_codeset_enc(want)):
				t.Errorf("%v: %q = %v, want %q", c.installed, name, *got, want)
			}
		}
	}
}

func TestFileutilsLocaleEnvironment(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	for path, codeset := range map[string]string{a + "/zz_AA": "A", a + "/zz": "A", b + "/zz_BB": "B", b + "/zz_AA": "B"} {
		os.Mkdir(path, 0o755)
		os.WriteFile(path+"/LC_CTYPE", fileutilsCtype(codeset), 0o644)
	}
	long := "zz@" + strings.Repeat("m", 252)
	for _, c := range []struct{ env, want string }{
		{"", "C ANSI_X3.4-1968"}, {"LANG=", "C ANSI_X3.4-1968"}, {"LC_ALL=POSIX LANG=zz", "C ANSI_X3.4-1968"},
		{"LC_ALL=zz_AA LC_CTYPE=zz_BB LANG=zz", "zz_AA A"}, {"LC_CTYPE=zz_BB LANG=zz", "zz_BB B"},
		{"LC_ALL= LC_CTYPE= LANG=zz", "zz A"}, {"LC_ALL=yy LANG=zz", ""}, {"LC_TIME=zz LANGUAGE=zz", "C ANSI_X3.4-1968"},
		{"LC_ALL=" + long, long + " A"}, {"LC_ALL=" + long + "m", ""}, {"LC_ALL=" + a + "/zz", ""},
	} {
		got := libc_setlocale_ctype(append(strings.Fields(c.env), "LOCPATH="+a+":"+b), "")
		s := ""
		if got != nil {
			s = got.name + " " + got.codeset
		}
		if s != c.want {
			t.Errorf("%s: %q, want %q", c.env, s, c.want)
		}
	}
	// The best name counts more than the first directory.
	if got := libc_setlocale_ctype([]string{"LOCPATH=" + a + ":" + b}, "zz_BB"); got == nil || got.codeset != "B" {
		t.Errorf("zz_BB: %v", got)
	}
}

func TestFileutilsLocaleAlias(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locale.alias")
	os.WriteFile(path, []byte("# a comment line\ngerman de_DE\nfrench\tfr_FR.UTF-8  more\n  indented en_US\nalone\n#x y"), 0o644)
	for name, want := range map[string]string{"german": "de_DE", "GERMAN": "de_DE", "french": "fr_FR.UTF-8",
		"indented": "en_US", "alone": "", "#": "", "#x": "", "": "", "german@x": ""} {
		if got := libc_expand_alias(path, name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
	if got := libc_expand_alias(path+"x", "german"); got != "" {
		t.Errorf("without a file: %q", got)
	}
}
