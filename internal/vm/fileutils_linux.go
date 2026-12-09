// What Python/fileutils.c (see fileutils.go) and the C library it calls do
// on linux: glibc (2.42).

package vm

import (
	"encoding/binary"
	"os"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	_PY_READ_MAX  = maxSsize // PY_SSIZE_T_MAX
	_PY_WRITE_MAX = maxSsize
)

// The ioctl requests of <asm/ioctls.h>, which depend on the architecture.
var (
	FIOCLEX  = linux_ioctl(0x5451, 0x6601, 0x20006601)
	FIONCLEX = linux_ioctl(0x5450, 0x6602, 0x20006602)
	FIONBIO  = linux_ioctl(0x5421, 0x667e, 0x8004667e)
)

// linux_ioctl returns the ioctl request of the architecture: generic (the
// asm-generic values), mips, or ppc (powerpc and sparc).
func linux_ioctl(generic, mips, ppc uint) uint {
	switch runtime.GOARCH {
	case "mips", "mipsle", "mips64", "mips64le":
		return mips
	case "ppc64", "ppc64le", "sparc64":
		return ppc
	}
	return generic
}

// defined_O_PATH says whether <fcntl.h> defines O_PATH.
const defined_O_PATH = true

// isatty is isatty(3) of glibc: 1 when tcgetattr() succeeds for fd, else
// 0 with errno set.
func isatty(ts *ThreadState, fd int) int {
	if _, err := unix.IoctlGetTermios(fd, unix.TCGETS); err != nil {
		ts.errno = posix_errno(err)
		return 0
	}
	return 1
}

// UTF-8 of glibc: sequences of up to 6 bytes, characters up to
// 0x7FFFFFFF (see is_valid_wide_char).
const (
	libc_utf8_max_len      = 6
	libc_utf8_max     rune = 0x7fffffff
)

// The types of the auxiliary vector's entries (<elf.h>).
const (
	AT_CLKTCK = 17 // Frequency of times()
	AT_SECURE = 23 // Boolean, was exec setuid-like?
)

// sysconf_SC_CLK_TCK is sysconf(_SC_CLK_TCK): the kernel's AT_CLKTCK
// (GLRO(dl_clktck)), or SYSTEM_CLK_TCK (100) without one.
func sysconf_SC_CLK_TCK() int64 {
	if v, ok := libc_getauxval(AT_CLKTCK); ok && v != 0 {
		return int64(v)
	}
	return 100
}

// libc_getauxval returns the value of the auxiliary vector's entry typ.
func libc_getauxval(typ uintptr) (uintptr, bool) {
	auxv, err := unix.Auxv()
	if err != nil {
		return 0, false
	}
	for _, kv := range auxv {
		if kv[0] == typ {
			return kv[1], true
		}
	}
	return 0, false
}

// sysconf_SC_OPEN_MAX is sysconf(_SC_OPEN_MAX): __getdtablesize(), the
// soft limit of RLIMIT_NOFILE as an int. orochi: getrlimit() of
// RLIMIT_NOFILE does not fail, so glibc's OPEN_MAX fallback is left out;
// Go's runtime raises the soft limit to the hard limit when the program
// starts (package os), where CPython keeps the limit it inherits.
func sysconf_SC_OPEN_MAX() int64 {
	var ru unix.Rlimit
	unix.Getrlimit(unix.RLIMIT_NOFILE, &ru)
	return int64(int32(ru.Cur))
}

// close_range is close_range(2): C's arguments are unsigned int.
func close_range(first uint32, last uint32, flags int) int {
	if err := unix.CloseRange(uint(first), uint(last), uint(flags)); err != nil {
		return -1
	}
	return 0
}

// closefrom is glibc's closefrom(): close_range(lowfd, ~0U, 0), else
// __closefrom_fallback(), which closes the descriptors that /proc/self/fd
// lists. orochi: when that fails too, glibc aborts the process
// (__fortify_fail); this panics, as ceval.go's Py_FatalError does.
func closefrom(lowfd int) {
	l := max(0, lowfd)

	if close_range(uint32(l), ^uint32(0), 0) == 0 {
		return
	}

	if !closefrom_fallback(l, true) {
		panic("*** closefrom failed to close a file descriptor ***: terminated")
	}
}

// Fallback code: iterates over /proc/self/fd, closing each file descriptor
// that fall on the criteria.  If DIRFD_FALLBACK is set, a failure on
// /proc/self/fd open will trigger a fallback that tries to close a file
// descriptor before proceed.
func closefrom_fallback(from int, dirfd_fallback bool) bool {
	ret := false

	dirfd, err := unix.Open("/proc/self/fd", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		/* The closefrom should work even when process can't open new files.  */
		if err == unix.ENOENT || !dirfd_fallback {
			return false
		}

		for i := from; i < INT_MAX; i++ {
			err := unix.Close(i)
			if err == nil || err != unix.EBADF {
				break
			}
		}

		dirfd, err = unix.Open("/proc/self/fd", unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			return false
		}
	}

	var buffer [1024]byte
	for {
		n, err := unix.Getdents(dirfd, buffer[:])
		if err != nil {
			goto err
		} else if n == 0 {
			break
		}

		/* If any file descriptor is closed it resets the /proc/self position
		   read again from the start (otherwise further descriptors might be
		   skipped).  */
		closed := false
		for begin := 0; begin < n; {
			// struct dirent64: d_ino (8 bytes), d_off (8), d_reclen (2),
			// d_type (1), d_name.
			d_reclen := int(binary.NativeEndian.Uint16(buffer[begin+16:]))
			dname := buffer[begin+19 : begin+d_reclen]
			begin += d_reclen

			if dname[0] == '.' {
				continue
			}

			fd := 0
			for _, c := range dname {
				if c-'0' >= 10 {
					break
				}
				fd = 10*fd + int(c-'0')
			}

			if fd == dirfd || fd < from {
				continue
			}

			/* We ignore close errors because EBADF, EINTR, and EIO means the
			   descriptor has been released.  */
			unix.Close(fd)
			closed = true
		}

		if closed {
			if _, err := unix.Seek(dirfd, 0, 0); err != nil {
				goto err
			}
		}
	}

	ret = true
err:
	unix.Close(dirfd)
	return ret
}

/* Closes all file descriptors in [first, last], ignoring errors. */
// HAVE_CLOSE_RANGE and HAVE_CLOSEFROM (USE_CLOSEFROM) are defined, not
// HAVE_FDWALK.
func _Py_closerange(first int, last int) {
	first = max(first, 0)
	if close_range(uint32(first), uint32(last), 0) == 0 {
		/* close_range() ignores errors when it closes file descriptors.
		 * Possible reasons of an error return are lack of kernel support
		 * or denial of the underlying syscall by a seccomp sandbox on Linux.
		 * Fallback to other methods in case of any error. */
	} else if int64(last) >= sysconf_SC_OPEN_MAX() {
		/* Any errors encountered while closing file descriptors are ignored */
		closefrom(first)
	} else {
		for i := first; i <= last; i++ {
			/* Ignore errors */
			unix.Close(i)
		}
	}
}

// fopen_mode returns the flags of open() for the mode of fopen(), as
// glibc's _IO_new_file_fopen() reads it; ok is false (EINVAL) when it does
// not start with r, w or a. orochi: the flags that change the FILE only
// (m, c, and the ccs= of a wide stream) are left out.
func fopen_mode(mode string) (oflags int, ok bool) {
	var omode, oflag int

	if mode == "" {
		return 0, false
	}
	switch mode[0] {
	case 'r':
		omode = unix.O_RDONLY
	case 'w':
		omode = unix.O_WRONLY
		oflag = unix.O_CREAT | unix.O_TRUNC
	case 'a':
		omode = unix.O_WRONLY
		oflag = unix.O_CREAT | unix.O_APPEND
	default:
		return 0, false
	}
loop:
	for i := 1; i < 7 && i < len(mode); i++ {
		switch mode[i] {
		case 0, ',':
			break loop
		case '+':
			omode = unix.O_RDWR
		case 'x':
			oflag |= unix.O_EXCL
		case 'e':
			oflag |= unix.O_CLOEXEC
		default:
			/* Ignore.  */
		}
	}
	return omode | oflag, true
}

// libc_C_ctype returns the LC_CTYPE of glibc's C locale (_nl_C_LC_CTYPE),
// whose codeset is ASCII.
func libc_C_ctype() *libc_ctype {
	return &libc_ctype{name: "C", codeset: "ANSI_X3.4-1968", enc: libc_enc_ascii}
}

// libc_codeset_enc returns how glibc converts in the codeset: a codeset
// other than ASCII, UTF-8 and ISO-8859-1 converts with a gconv module
// that orochi does not translate.
func libc_codeset_enc(codeset string) libc_encoding {
	switch codeset {
	case "ANSI_X3.4-1968":
		return libc_enc_ascii
	case "UTF-8":
		return libc_enc_utf8
	case "ISO-8859-1":
		return libc_enc_bytes
	}
	return libc_enc_unsupported
}

// Paths of glibc's locales.
const (
	libc_locale_path  = "/usr/lib/locale"                // _nl_default_locale_path
	libc_archive_path = "/usr/lib/locale/locale-archive" // ARCHIVE_NAME
	libc_alias_path   = "/usr/share/locale"              // LOCALE_ALIAS_PATH
)

// The parts of a locale name (intl/loadinfo.h).
const (
	XPG_NORM_CODESET = 1
	XPG_CODESET      = 2
	XPG_TERRITORY    = 4
	XPG_MODIFIER     = 8
)

// libc_setlocale_ctype is setlocale(LC_CTYPE, locale) of glibc
// (setlocale() and _nl_find_locale()), environ being the environment: it
// returns the locale, or nil when the locale cannot be loaded (setlocale()
// fails, and the locale stays as it was).
// orochi: the comparison of the codeset of the name with that of a
// locale's data (__gconv_compare_alias()) compares the normalized names
// (_nl_normalize_codeset()), where glibc looks both names up in the alias
// list of its gconv modules.
func libc_setlocale_ctype(environ []string, locale string) *libc_ctype {
	var locale_path []string

	// The directories of LOCPATH, which the dynamic linker removes from
	// the environment of a setuid program (AT_SECURE).
	if locpath_var, ok := getenv(environ, "LOCPATH"); ok && locpath_var != "" {
		if secure, _ := libc_getauxval(AT_SECURE); secure == 0 {
			for _, dir := range strings.Split(locpath_var, ":") {
				if dir != "" {
					locale_path = append(locale_path, dir)
				}
			}
			locale_path = append(locale_path, libc_locale_path)
		}
	}

	// _nl_find_locale()
	cloc_name := locale
	name_present := func(name string, ok bool) bool { return ok && name != "" }
	if cloc_name == "" {
		/* The user decides which locale to use by setting environment
		   variables.  */
		var ok bool
		cloc_name, ok = getenv(environ, "LC_ALL")
		if !name_present(cloc_name, ok) {
			cloc_name, ok = getenv(environ, "LC_CTYPE")
		}
		if !name_present(cloc_name, ok) {
			cloc_name, ok = getenv(environ, "LANG")
		}
		if !name_present(cloc_name, ok) {
			cloc_name = "C"
		}
	}

	if cloc_name == "C" || cloc_name == "POSIX" {
		/* We need not load anything.  The needed data is contained in
		   the library itself.  */
		return libc_C_ctype()
	} else if !libc_valid_locale_name(cloc_name) {
		return nil // EINVAL
	}

	name := cloc_name

	/* We really have to load some data.  First we try the archive,
	   but only if there was no LOCPATH environment variable specified.  */
	if locale_path == nil {
		if codeset, ok := libc_load_locale_from_archive(name); ok {
			return &libc_ctype{name: name, codeset: codeset, enc: libc_codeset_enc(codeset)}
		}

		/* Nothing in the archive with the given name.  Expanding it as
		   an alias and retry.  */
		alias, ok := libc_expand_alias(name)
		if ok {
			cloc_name = alias
			if codeset, ok := libc_load_locale_from_archive(cloc_name); ok {
				return &libc_ctype{name: name, codeset: codeset, enc: libc_codeset_enc(codeset)}
			}
		}

		/* Nothing in the archive.  Set the default path to search below.  */
		locale_path = []string{libc_locale_path}
		if !ok {
			/* It is no alias.  */
			cloc_name = name
		}
	} else {
		/* We really have to load some data.  First see whether the name is
		   an alias.  Please note that this makes it impossible to have "C"
		   or "POSIX" as aliases.  */
		alias, ok := libc_expand_alias(name)
		if ok {
			cloc_name = alias
		} else {
			/* It is no alias.  */
			cloc_name = name
		}
	}

	/* LOCALE can consist of up to four recognized parts for the XPG syntax:

			language[_territory[.codeset]][@modifier]

	   Beside the first all of them are allowed to be missing.  If the
	   full specified locale is not found, the less specific one are
	   looked for.  */
	mask, language, territory, codeset, hasCodeset, normalized_codeset, modifier :=
		libc_explode_name(cloc_name)

	var locale_codeset string
	found := false
	for _, file := range libc_l10nflist(locale_path, mask, language, territory, codeset,
		normalized_codeset, modifier) {
		if locale_codeset, found = libc_load_locale(file); found {
			break
		}
	}
	if !found {
		return nil
	}

	/* The LC_CTYPE category allows to check whether a locale really
	   uses UTF-8 or not.  */
	if hasCodeset {
		if _nl_normalize_codeset(codeset) != _nl_normalize_codeset(locale_codeset) {
			/* The codesets are not identical, don't use the locale.  */
			return nil
		}
	}

	return &libc_ctype{name: name, codeset: locale_codeset, enc: libc_codeset_enc(locale_codeset)}
}

// Checks that the locale name neither extremely long, nor contains a
// ".." path component (to prevent directory traversal).
func libc_valid_locale_name(name string) bool {
	/* Not set.  */
	namelen := len(name)
	/* Name too long.  The limit is arbitrary and prevents stack overflow
	   issues later.  */
	if namelen > 255 {
		return false
	}
	/* Directory traversal attempt.  */
	if strings.Contains(name, "/../") {
		return false
	}
	if name == ".." {
		return false
	}
	if namelen >= 3 && (strings.HasPrefix(name, "../") || strings.HasSuffix(name, "/..")) {
		return false
	}
	/* If there is a slash in the name, it must start with one.  */
	if strings.Contains(name, "/") && name[0] != '/' {
		return false
	}
	return true
}

// libc_explode_name is _nl_explode_name(): the parts of the locale name
// and the mask of those present.
func libc_explode_name(name string) (mask int, language, territory, codeset string,
	hasCodeset bool, normalized_codeset, modifier string) {
	/* Now we determine the single parts of the locale name.  First
	   look for the language.  Termination symbols are `_', '.', and `@'.  */
	cp := strings.IndexAny(name, "_.@")
	if cp < 0 {
		cp = len(name)
	}
	language = name[:cp]

	if cp == 0 {
		/* This does not make sense: language has to be specified.  Use
		   this entry as it is without exploding.  Perhaps it is an alias.  */
		language = name
		cp = len(name)
	} else {
		if cp < len(name) && name[cp] == '_' {
			/* Next is the territory.  */
			cp++
			start := cp
			for cp < len(name) && name[cp] != '.' && name[cp] != '@' {
				cp++
			}
			territory = name[start:cp]

			mask |= XPG_TERRITORY
		}

		if cp < len(name) && name[cp] == '.' {
			/* Next is the codeset.  */
			cp++
			start := cp
			for cp < len(name) && name[cp] != '@' {
				cp++
			}
			codeset = name[start:cp]
			hasCodeset = true

			mask |= XPG_CODESET

			if codeset != "" {
				normalized_codeset = _nl_normalize_codeset(codeset)
				// C compares the normalized codeset with the rest of
				// the name, the modifier not yet cut off.
				if name[start:] != normalized_codeset {
					mask |= XPG_NORM_CODESET
				}
			}
		}
	}

	if cp < len(name) && name[cp] == '@' {
		/* Next is the modifier.  */
		modifier = name[cp+1:]

		if modifier != "" {
			mask |= XPG_MODIFIER
		}
	}

	if mask&XPG_TERRITORY != 0 && territory == "" {
		mask &^= XPG_TERRITORY
	}

	if hasCodeset && codeset == "" {
		mask &^= XPG_CODESET
	}

	return
}

// _nl_normalize_codeset returns the codeset's letters in lower case and
// its digits, with "iso" before a codeset of digits only.
func _nl_normalize_codeset(codeset string) string {
	only_digit := true
	for i := 0; i < len(codeset); i++ {
		c := codeset[i]
		if isalnum_C(c) && !('0' <= c && c <= '9') {
			only_digit = false
		}
	}

	var b strings.Builder
	if only_digit {
		b.WriteString("iso")
	}
	for i := 0; i < len(codeset); i++ {
		c := codeset[i]
		if 'A' <= c && c <= 'Z' {
			b.WriteByte(c + 'a' - 'A')
		} else if 'a' <= c && c <= 'z' || '0' <= c && c <= '9' {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// isalnum_C is isalnum() in the C locale.
func isalnum_C(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

// libc_l10nflist returns the LC_CTYPE files that _nl_find_locale() tries,
// in order, for the parts of a locale name in the directories dirs: those
// of the list that _nl_make_l10nflist() makes.
func libc_l10nflist(dirs []string, mask int, language, territory, codeset,
	normalized_codeset, modifier string) []string {
	path := func(dir string, mask int) string {
		p := dir + "/" + language
		if mask&XPG_TERRITORY != 0 {
			p += "_" + territory
		}
		if mask&XPG_CODESET != 0 {
			p += "." + codeset
		}
		if mask&XPG_NORM_CODESET != 0 {
			p += "." + normalized_codeset
		}
		if mask&XPG_MODIFIER != 0 {
			p += "@" + modifier
		}
		return p + "/LC_CTYPE"
	}

	var files []string
	cnt := mask
	if len(dirs) == 1 {
		/* The file of the whole name is not looked up when the name
		   has an unnormalized codeset. */
		if !(mask&XPG_CODESET != 0 && mask&XPG_NORM_CODESET != 0) {
			files = append(files, path(dirs[0], mask))
		}
		cnt = mask - 1
	}
	for ; cnt >= 0; cnt-- {
		if cnt&^mask == 0 && !(cnt&XPG_CODESET != 0 && cnt&XPG_NORM_CODESET != 0) {
			/* Iterate over all elements of the DIRLIST.  */
			for _, dir := range dirs {
				files = append(files, path(dir, cnt))
			}
		}
	}
	return files
}

// libc_load_locale is _nl_load_locale() of LC_CTYPE: it reads the file
// (LOCALE/LC_CTYPE/SYS_LC_CTYPE when it is a directory) and returns its
// CODESET.
func libc_load_locale(file string) (string, bool) {
	st, err := os.Stat(file)
	if err != nil {
		return "", false
	}
	if st.IsDir() {
		/* LOCALE/LC_foo is a directory; open LOCALE/LC_foo/SYS_LC_foo
		   instead.  */
		file += "/SYS_LC_CTYPE"
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", false
	}
	return libc_intern_locale_data(data)
}

// libc_intern_locale_data is _nl_intern_locale_data() of LC_CTYPE: it
// checks the data of a locale's LC_CTYPE and returns its CODESET, the
// string of item 14. orochi: glibc also requires the data to have
// _NL_ITEM_INDEX (_NL_NUM_LC_CTYPE) strings (89 in glibc 2.42); this
// requires the strings up to CODESET only, since the number changes with
// glibc's versions.
func libc_intern_locale_data(data []byte) (string, bool) {
	const LIMAGIC_LC_CTYPE = 0x20090720 ^ 0 // LIMAGIC (LC_CTYPE)
	const CODESET_INDEX = 14                // _NL_ITEM_INDEX (CODESET)
	if len(data) < 8 || libc_uint32(data, 0) != LIMAGIC_LC_CTYPE {
		/* Bad data file.  */
		return "", false
	}
	nstrings := int(libc_uint32(data, 4))
	if nstrings <= CODESET_INDEX || 8+nstrings*4 >= len(data) {
		/* Insufficient data.  */
		return "", false
	}
	idx := int(libc_uint32(data, 8+CODESET_INDEX*4))
	if idx > len(data) {
		return "", false
	}
	codeset := string(data[idx:])
	return codeset[:strlen(codeset)], true
}

// libc_uint32 reads the uint32 at off of data in the machine's byte
// order.
func libc_uint32(data []byte, off int) uint32 {
	return binary.NativeEndian.Uint32(data[off:])
}

// libc_load_locale_from_archive is _nl_load_locale_from_archive() of
// LC_CTYPE: it looks the locale name up in glibc's locale archive and
// returns the CODESET of its LC_CTYPE.
func libc_load_locale_from_archive(name string) (string, bool) {
	return libc_archive_lookup(libc_archive_path, libc_archive_name(name))
}

// libc_archive_name returns the name of the locale name in the archive.
func libc_archive_name(name string) string {
	/* If the name contains a codeset, then we normalize the name before
	   doing the lookup.  */
	if p := strings.IndexByte(name, '.'); p >= 0 && p+1 < len(name) && name[p+1] != '@' {
		rest := strings.IndexByte(name[p+1:], '@')
		if rest < 0 {
			rest = len(name)
		} else {
			rest += p + 1
		}
		normalized_codeset := _nl_normalize_codeset(name[p+1 : rest])
		name = name[:p+1] + normalized_codeset + name[rest:]
	}
	return name
}

// libc_archive_lookup looks the normalized locale name up in the locale
// archive archfname and returns the CODESET of its LC_CTYPE.
func libc_archive_lookup(archfname string, name string) (string, bool) {
	fd, err := unix.Open(archfname, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		/* Cannot open the archive, for whatever reason.  */
		return "", false
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Size < 56 || st.Size > int64(maxSsize) {
		return "", false
	}
	archive, err := unix.Mmap(fd, 0, int(st.Size), unix.PROT_READ, unix.MAP_PRIVATE)
	if err != nil {
		return "", false
	}
	defer unix.Munmap(archive)

	// struct locarhead: namehash_offset, namehash_used and namehash_size
	// follow the magic and the serial.
	u32 := func(off uint64) (uint64, bool) {
		if off+4 > uint64(len(archive)) {
			return 0, false
		}
		return uint64(libc_uint32(archive, int(off))), true
	}
	namehash_offset, _ := u32(8)
	namehash_size, _ := u32(16)
	if namehash_size < 3 {
		return "", false
	}

	/* Search in the hash table.  */
	hval := libc_compute_hashval(name)
	idx := uint64(hval) % namehash_size
	incr := 1 + uint64(hval)%(namehash_size-2)

	// orochi: glibc's loop ends at a free entry, which an archive always
	// has (localedef keeps the table at most 75% full); this one also
	// ends after namehash_size entries.
	var locrec_offset uint64
	for tries := uint64(0); ; tries++ {
		if tries == namehash_size {
			return "", false
		}
		// struct namehashent: hashval, name_offset, locrec_offset.
		ent := namehash_offset + idx*12
		hashval, ok1 := u32(ent)
		name_offset, ok2 := u32(ent + 4)
		locrec, ok3 := u32(ent + 8)
		if !ok1 || !ok2 || !ok3 {
			return "", false
		}
		if name_offset == 0 {
			/* Not found.  */
			return "", false
		}

		if hashval == uint64(hval) && name_offset < uint64(len(archive)) {
			entry := string(archive[name_offset:min(uint64(len(archive)), name_offset+uint64(len(name))+1)])
			if entry == name+"\x00" {
				/* Found the entry.  */
				locrec_offset = locrec
				break
			}
		}

		idx += incr
		if idx >= namehash_size {
			idx -= namehash_size
		}
	}

	/* We found an entry.  It might be a placeholder for a removed one.  */
	if locrec_offset == 0 {
		return "", false
	}

	// struct locrecent: refs, then record[LC_CTYPE] (offset, len).
	offset, ok1 := u32(locrec_offset + 4)
	length, ok2 := u32(locrec_offset + 8)
	if !ok1 || !ok2 || offset+length > uint64(len(archive)) {
		return "", false
	}
	return libc_intern_locale_data(archive[offset : offset+length])
}

// libc_compute_hashval is compute_hashval() of locale/hashval.h.
func libc_compute_hashval(key string) uint32 {
	hval := uint32(len(key))
	for i := 0; i < len(key); i++ {
		hval = (hval << 9) | (hval >> (32 - 9))
		hval += uint32(key[i])
	}
	if hval != 0 {
		return hval
	}
	return ^uint32(0)
}

// libc_expand_alias is _nl_expand_alias(): the value of the locale alias
// name in glibc's locale.alias, compared without case. orochi: glibc
// reads a line into a buffer of 400 bytes and ignores the rest; this reads
// whole lines.
func libc_expand_alias(name string) (string, bool) {
	data, err := os.ReadFile(libc_alias_path + "/locale.alias")
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.FieldsFunc(line, isspace_C)
		/* A leading '#' signals a comment line.  */
		if len(fields) < 2 || fields[0][0] == '#' {
			continue
		}
		if libc_strcasecmp(fields[0], name) {
			return fields[1], true
		}
	}
	return "", false
}

// isspace_C is isspace() in the C locale.
func isspace_C(c rune) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

// libc_strcasecmp reports whether strcasecmp() in the C locale finds a
// and b equal.
func libc_strcasecmp(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
