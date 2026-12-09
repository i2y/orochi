package vm

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// fileutilsArchive returns a locale archive as localedef writes one
// (locale/locarchive.h), whose locales have LC_CTYPE data with the
// codesets of locales, removed being a name whose entry was removed.
func fileutilsArchive(locales map[string]string, removed string) []byte {
	const namehash_size = 11
	le := binary.NativeEndian
	u32 := func(b []byte, v uint32) []byte { return le.AppendUint32(b, v) }

	head := make([]byte, 56)
	namehash := make([]byte, namehash_size*12)
	var strs, recs, data []byte
	const namehash_offset = 56
	const string_offset = namehash_offset + namehash_size*12
	// The offsets are fixed up once the sizes are known.
	type ent struct {
		name    string
		codeset string
	}
	var ents []ent
	for name, codeset := range locales {
		ents = append(ents, ent{name, codeset})
	}
	ents = append(ents, ent{removed, ""})
	for _, e := range ents {
		strs = append(strs, e.name+"\x00"...)
	}
	locrec_offset := string_offset + len(strs)
	data_offset := locrec_offset + len(ents)*(4+13*8)
	nameOff := string_offset
	for i, e := range ents {
		// LC_CTYPE: magic, nstrings (15), strindex[15], the codeset.
		var lc []byte
		lc = u32(lc, 0x20090720)
		lc = u32(lc, 15)
		for j := 0; j < 15; j++ {
			lc = u32(lc, uint32(8+15*4))
		}
		lc = append(lc, e.codeset+"\x00"...)
		var rec []byte
		rec = u32(rec, 1)
		rec = u32(rec, uint32(data_offset+len(data)))
		rec = u32(rec, uint32(len(lc)))
		rec = append(rec, make([]byte, 12*8)...)
		recs = append(recs, rec...)
		data = append(data, lc...)

		hval := libc_compute_hashval(e.name)
		idx := hval % namehash_size
		incr := 1 + hval%(namehash_size-2)
		for le.Uint32(namehash[idx*12+4:]) != 0 {
			idx = (idx + incr) % namehash_size
		}
		le.PutUint32(namehash[idx*12:], hval)
		le.PutUint32(namehash[idx*12+4:], uint32(nameOff))
		if e.name != removed {
			le.PutUint32(namehash[idx*12+8:], uint32(locrec_offset+i*(4+13*8)))
		}
		nameOff += len(e.name) + 1
	}
	le.PutUint32(head[0:], 0xde020109)
	le.PutUint32(head[8:], namehash_offset)
	le.PutUint32(head[12:], uint32(len(ents)))
	le.PutUint32(head[16:], namehash_size)
	le.PutUint32(head[20:], string_offset)
	le.PutUint32(head[32:], uint32(locrec_offset))
	out := append(head, namehash...)
	out = append(out, strs...)
	out = append(out, recs...)
	return append(out, data...)
}

func TestFileutilsLocaleArchive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locale-archive")
	archive := fileutilsArchive(map[string]string{
		"en_US.utf8": "UTF-8", "de_DE.iso88591": "ISO-8859-1", "ja_JP.eucjp": "EUC-JP",
		"C.utf8": "UTF-8", "fr_FR.utf8@euro": "UTF-8",
	}, "es_ES.utf8")
	if err := os.WriteFile(path, archive, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, codeset string }{
		{"en_US.utf8", "UTF-8"}, {"de_DE.iso88591", "ISO-8859-1"}, {"ja_JP.eucjp", "EUC-JP"},
		{"C.utf8", "UTF-8"}, {"fr_FR.utf8@euro", "UTF-8"}, {"es_ES.utf8", ""}, {"en_US", ""},
		{"xx", ""},
	} {
		codeset, ok := libc_archive_lookup(path, c.name)
		if codeset != c.codeset || ok != (c.codeset != "") {
			t.Errorf("%s: %q %v, want %q", c.name, codeset, ok, c.codeset)
		}
	}
	if _, ok := libc_archive_lookup(filepath.Join(t.TempDir(), "missing"), "en_US.utf8"); ok {
		t.Error("a missing archive")
	}

	// The names of the lookup have their codesets normalized.
	for name, want := range map[string]string{
		"en_US.UTF-8": "en_US.utf8", "de_DE.ISO-8859-1": "de_DE.iso88591",
		"fr_FR.UTF-8@euro": "fr_FR.utf8@euro", "x.88591": "x.iso88591", "x.@y": "x.@y",
		"x": "x", "x.": "x.",
	} {
		if got := libc_archive_name(name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}

	// The parts of names.
	for name, want := range map[string]string{
		"en_US.UTF-8@euro": "15 en US UTF-8 utf8 euro", "en_US.utf8": "6 en US utf8 utf8 ",
		"en_US.utf8@x": "15 en US utf8 utf8 x", "_x": "0 _x    ", "en.": "0 en    ",
		"en_@": "0 en    ",
	} {
		mask, language, territory, codeset, _, normalized, modifier := libc_explode_name(name)
		if got := fmt.Sprint(mask, " ", language, " ", territory, " ", codeset, " ", normalized, " ", modifier); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}

	// The files that the search of a directory tries.
	files := libc_l10nflist([]string{"/l"}, XPG_TERRITORY|XPG_CODESET|XPG_NORM_CODESET|XPG_MODIFIER,
		"en", "US", "UTF-8", "utf8", "euro")
	want := []string{"/l/en_US.UTF-8@euro/LC_CTYPE", "/l/en_US.utf8@euro/LC_CTYPE",
		"/l/en_US@euro/LC_CTYPE", "/l/en.UTF-8@euro/LC_CTYPE", "/l/en.utf8@euro/LC_CTYPE",
		"/l/en@euro/LC_CTYPE", "/l/en_US.UTF-8/LC_CTYPE", "/l/en_US.utf8/LC_CTYPE",
		"/l/en_US/LC_CTYPE", "/l/en.UTF-8/LC_CTYPE", "/l/en.utf8/LC_CTYPE", "/l/en/LC_CTYPE"}
	if len(files) != len(want) {
		t.Fatalf("%q", files)
	}
	for i := range want {
		if files[i] != want[i] {
			t.Errorf("file %d: %s, want %s", i, files[i], want[i])
		}
	}
}
