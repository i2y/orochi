//go:build darwin || linux

package orochi

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSandboxLocale checks that the locale of a sandboxed run is its own,
// and that its code cannot read files of the host with the variables that
// name the directories of the locales.
func TestSandboxLocale(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"LC_NUMERIC", "LC_MESSAGES", "LC_CTYPE"} {
		os.MkdirAll(filepath.Join(dir, "secret"), 0o755)
		if err := os.WriteFile(filepath.Join(dir, "secret", name), []byte("s\ne\n3\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out := runSandboxed(t, Sandbox{}, nil, map[string]string{"DIR": dir}, `
import locale, os
for name in 'PATH_LOCALE', 'LOCPATH':
    os.environ[name] = DIR
for category in locale.LC_NUMERIC, locale.LC_ALL:
    try:
        print(locale.setlocale(category, 'secret'), locale.localeconv())
    except locale.Error as e:
        print(e)
print(locale.setlocale(locale.LC_ALL, 'C'), locale.localeconv()['decimal_point'], f'{1234567:n}')
`)
	if want := "unsupported locale setting\nunsupported locale setting\nC . 1234567\n"; out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}
