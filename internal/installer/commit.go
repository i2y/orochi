package installer

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// transaction moves the files of one package into place. Every change can
// be undone until commit: the files it replaces and the files of the
// version it uninstalls are renamed next to themselves (pip's
// StashedUninstallPathSet), the new files are renamed from the staging
// directory, and the directories it creates are recorded.
type transaction struct {
	moves   [][2]string // (original, stashed): files and directories moved aside
	placed  []string    // new files moved into place
	created []string    // directories created, outer ones first
}

func randomSuffix() string {
	var b [6]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// stash renames p next to itself, out of the way.
func (t *transaction) stash(p string) error {
	dir, base := filepath.Split(p)
	stashed := filepath.Join(dir, ".~orochi-"+randomSuffix()+"-"+base)
	if err := os.Rename(p, stashed); err != nil {
		return err
	}
	t.moves = append(t.moves, [2]string{p, stashed})
	return nil
}

func (t *transaction) mkdirAll(dir string) error {
	st, err := os.Stat(dir)
	if err == nil {
		if !st.IsDir() {
			return fmt.Errorf("%s exists and is not a directory", dir)
		}
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := t.mkdirAll(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0o777); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	t.created = append(t.created, dir)
	return nil
}

// place moves the staged file to dest. A file already at dest is stashed,
// as pip removes it before it writes.
func (t *transaction) place(staged, dest string) error {
	if err := t.mkdirAll(filepath.Dir(dest)); err != nil {
		return err
	}
	if st, err := os.Lstat(dest); err == nil {
		if st.IsDir() {
			return fmt.Errorf("cannot install %s: a directory is in the way", dest)
		}
		if err := t.stash(dest); err != nil {
			return err
		}
	}
	if err := os.Rename(staged, dest); err != nil {
		var lerr *os.LinkError
		if !errors.As(err, &lerr) || !errors.Is(lerr.Err, syscall.EXDEV) {
			return err
		}
		// Another file system than the staging directory's: copy.
		if err := copyFile(staged, dest); err != nil {
			os.Remove(dest)
			return err
		}
	}
	t.placed = append(t.placed, dest)
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Chmod(dst, st.Mode().Perm()); err != nil {
		return err
	}
	return os.Chtimes(dst, st.ModTime(), st.ModTime())
}

// rollback undoes the changes, newest first.
func (t *transaction) rollback() {
	for i := len(t.placed) - 1; i >= 0; i-- {
		os.Remove(t.placed[i])
	}
	for i := len(t.moves) - 1; i >= 0; i-- {
		m := t.moves[i]
		os.Rename(m[1], m[0])
	}
	for i := len(t.created) - 1; i >= 0; i-- {
		os.Remove(t.created[i]) // only if empty
	}
	*t = transaction{}
}

// commit removes the stashed files.
func (t *transaction) commit() error {
	var first error
	for _, m := range t.moves {
		if err := os.RemoveAll(m[1]); err != nil && first == nil {
			first = err
		}
	}
	*t = transaction{}
	return first
}

// commitWheel uninstalls the version that w replaces, then moves w's files
// into place. On an error nothing of either is changed. failAfter >= 0
// makes it fail before the file of that index, for the tests.
func (r *Request) commitWheel(w *wheelInstall, failAfter int) (err error) {
	var t transaction
	defer func() {
		if err != nil {
			t.rollback()
		}
	}()
	if w.pkg.Replace != nil {
		paths, err := r.uninstallPaths(*w.pkg.Replace, w.scheme.Scripts, r.Prefix)
		if err != nil {
			return err
		}
		for _, p := range paths {
			if err := t.stash(p); err != nil {
				return fmt.Errorf("%s: uninstalling %s %s: %v", w.pkg.Name, w.pkg.Replace.Name, w.pkg.Replace.Version, err)
			}
		}
	}
	// The files in the order in which pip writes them.
	for i, f := range w.files {
		if failAfter >= 0 && i == failAfter {
			return fmt.Errorf("%s: injected failure", w.pkg.Name)
		}
		if err := t.place(f.staged, f.dest); err != nil {
			return fmt.Errorf("%s: %v", w.pkg.Name, err)
		}
	}
	if err := t.commit(); err != nil {
		w.warnings = append(w.warnings, fmt.Sprintf("could not remove the files of the replaced version: %v", err))
	}
	return nil
}
