package vm

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// TestLocaleWithoutData checks setlocale() with the name of a locale that is
// installed, but whose data orochi does not read.
func TestLocaleWithoutData(t *testing.T) {
	// The LC_CTYPE file of a locale: 15 strings, the last one its codeset.
	const n = 15
	data := binary.NativeEndian.AppendUint32(nil, libc_ctype_magic)
	data = binary.NativeEndian.AppendUint32(data, n)
	for range n {
		data = binary.NativeEndian.AppendUint32(data, 8+4*n)
	}
	data = append(data, "UTF-8\x00"...)
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "zz_ZZ.utf8"), 0o755)
	if err := os.WriteFile(filepath.Join(dir, "zz_ZZ.utf8", "LC_CTYPE"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	const zz = "zz_ZZ.UTF-8"
	const mixed = "LC_CTYPE=" + zz + ";LC_NUMERIC=C;LC_TIME=C;LC_COLLATE=C;LC_MONETARY=C;LC_MESSAGES=" + zz
	for _, c := range []struct {
		lang     string
		category lc_category
		name     string
		want     string // "" for an error
	}{
		{zz, LC_CTYPE, zz, zz},
		{zz, LC_MESSAGES, zz, zz},
		{zz, LC_CTYPE, "", zz},
		{zz, LC_NUMERIC, zz, ""},
		{zz, LC_TIME, zz, ""},
		{zz, LC_COLLATE, zz, ""},
		{zz, LC_MONETARY, zz, ""},
		{zz, LC_ALL, zz, ""},
		{zz, LC_NUMERIC, "", "C"},
		{zz, LC_ALL, "", mixed},
		{zz, LC_ALL, mixed, mixed},
		{zz, LC_ALL, "C.UTF-8", "C.UTF-8"},
		{"xx_XX.UTF-8", LC_ALL, "", ""},
		{"xx_XX.UTF-8", LC_NUMERIC, "", ""},
		{"C.UTF-8", LC_ALL, "", "C.UTF-8"},
	} {
		ts := newInitializedThreadState(t)
		libc_locale_runtime(ts).environ = []string{"LOCPATH=" + dir, "LANG=" + c.lang}
		before, _ := libc_setlocale(ts, LC_ALL, nil)
		got, ok := libc_setlocale(ts, c.category, &c.name)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("LANG=%s: setlocale(%d, %q): %q, %v, want %q", c.lang, c.category, c.name, got, ok, c.want)
		}
		if after, _ := libc_setlocale(ts, LC_ALL, nil); !ok && after != before {
			t.Errorf("setlocale(%d, %q) failed and changed the locale from %s to %s", c.category, c.name, before, after)
		}
	}
}
