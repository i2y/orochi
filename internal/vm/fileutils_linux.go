// What Python/fileutils.c (see fileutils.go) and the C library it calls do
// on linux. The C library functions are written here from their documented
// behavior (the man pages, POSIX and locale(7)), to behave as those of the
// C library CPython runs with on linux (glibc 2.42).

package vm

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"runtime"
	"strconv"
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

// isatty behaves as isatty(3): 1 when the terminal attributes of fd can be
// read (as tcgetattr does), else 0 with errno set.
func isatty(ts *ThreadState, fd int) int {
	if _, err := unix.IoctlGetTermios(fd, unix.TCGETS); err != nil {
		ts.errno = posix_errno(err)
		return 0
	}
	return 1
}

// The UTF-8 of the C library of linux: sequences of up to 6 bytes,
// characters up to 0x7FFFFFFF (see is_valid_wide_char).
const (
	libc_utf8_max_len      = 6
	libc_utf8_max     rune = 0x7fffffff
)

// The types of the auxiliary vector's entries (<elf.h>).
const (
	AT_CLKTCK = 17 // Frequency of times()
	AT_SECURE = 23 // Boolean, was exec setuid-like?
)

// sysconf_SC_CLK_TCK is sysconf(_SC_CLK_TCK): the clock tick rate that the
// kernel passes in the auxiliary vector (AT_CLKTCK), or 100 without one.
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

// sysconf_SC_OPEN_MAX is sysconf(_SC_OPEN_MAX): the soft limit of
// RLIMIT_NOFILE as an int. orochi: getrlimit() of RLIMIT_NOFILE does not
// fail, so the fixed fallback of the C library is left out;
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

// closefrom closes every descriptor from lowfd on, ignoring errors
// (closefrom(3)). orochi: its caller has tried close_range(2), so this is
// for a kernel or a seccomp filter without it: it closes the descriptors
// that /proc/self/fd lists (proc(5)), or without /proc every number up to
// the hard limit. Those of the Go runtime and of orochi itself stay open, as
// in runtime_closerange, whose ranges end below them: this has no end.
func closefrom(lowfd int) {
	lowfd = max(lowfd, 0)
	// lowfd is to be closed anyway; first, so that there is a descriptor for
	// the directory when the process has none left.
	if !hidden_fd(lowfd) {
		unix.Close(lowfd)
	}
	if closefrom_proc(lowfd) {
		return
	}
	for fd, end := lowfd, posixsubprocess_max_fd(); fd < end; fd++ {
		if !hidden_fd(fd) {
			unix.Close(fd)
		}
	}
}

// closefrom_proc closes the descriptors from lowfd on that /proc/self/fd
// lists, but the hidden ones, and returns false when it cannot be read. The directory's entries
// that are not closed yet stay in the listing (POSIX, readdir).
func closefrom_proc(lowfd int) bool {
	dir, err := unix.Open("/proc/self/fd", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer unix.Close(dir)
	buf := make([]byte, 8192)
	for {
		n, err := unix.Getdents(dir, buf)
		if err != nil {
			return false
		}
		if n == 0 {
			return true
		}
		for b := buf[:n]; len(b) > 0; {
			reclen, entry := posix_parse_dirent(b)
			if reclen == 0 {
				return false
			}
			b = b[reclen:]
			// "." and ".." are no numbers.
			if fd, err := strconv.Atoi(entry.d_name); err == nil && fd >= lowfd && fd != dir && !hidden_fd(fd) {
				unix.Close(fd)
			}
		}
	}
}

// fopen_mode returns the flags of open(2) for the mode of fopen(3), with
// its extensions "e" (O_CLOEXEC) and "x" (O_EXCL); ok is false (EINVAL) when
// it does not start with r, w or a. As observed, other characters are
// ignored, and all but the first seven, and what follows a comma (",ccs=").
// orochi: a coded character set that the C library does not know is not an
// error here.
func fopen_mode(mode string) (oflags int, ok bool) {
	if mode == "" {
		return 0, false
	}
	switch mode[0] {
	case 'r':
		oflags = unix.O_RDONLY
	case 'w':
		oflags = unix.O_WRONLY | unix.O_CREAT | unix.O_TRUNC
	case 'a':
		oflags = unix.O_WRONLY | unix.O_CREAT | unix.O_APPEND
	default:
		return 0, false
	}
	mode, _, _ = strings.Cut(mode[1:min(len(mode), 7)], ",")
	for _, c := range mode {
		switch c {
		case '+':
			oflags = oflags&^unix.O_ACCMODE | unix.O_RDWR
		case 'e':
			oflags |= unix.O_CLOEXEC
		case 'x':
			oflags |= unix.O_EXCL
		}
	}
	return oflags, true
}

// The files of the locales: the directory that has one per locale, or the
// archive of localedef(1), and the file of the aliases.
const (
	libc_locale_dir     = "/usr/lib/locale"
	libc_locale_archive = libc_locale_dir + "/locale-archive"
	libc_locale_alias   = "/usr/share/locale/locale.alias"
)

// libc_setlocale_ctype is setlocale(LC_CTYPE, locale) with the environment
// environ (nil: the process's): the locale, or nil when it cannot be set.
// The rules are setlocale(3)'s and locale(7)'s; the details were observed
// with the C library on many names and sets of installed locales.
func libc_setlocale_ctype(environ []string, locale string) *libc_ctype {
	name := locale
	for _, variable := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if name != "" {
			break
		}
		name, _ = getenv(environ, variable)
	}
	if name == "" || name == "C" || name == "POSIX" {
		return libc_C_ctype()
	}
	if len(name) > 255 || name == ".." || strings.Contains(name, "/") {
		return nil
	}
	codeset, ok := libc_find_ctype(environ, name)
	if !ok {
		return nil
	}
	return &libc_ctype{name: name, codeset: codeset, enc: libc_codeset_enc(codeset)}
}

// libc_find_ctype returns the codeset of the LC_CTYPE data installed for
// the locale name. The directories of LOCPATH come before the system's and
// keep the archive out; ld.so(8) lists LOCPATH among the variables that a
// setuid program ignores.
func libc_find_ctype(environ []string, name string) (codeset string, ok bool) {
	locpath, _ := getenv(environ, "LOCPATH")
	if secure, _ := libc_getauxval(AT_SECURE); secure != 0 {
		locpath = ""
	}
	if locpath == "" {
		if codeset, ok = libc_archive_ctype(libc_locale_archive, name); ok {
			return codeset, true
		}
	}
	if alias := libc_expand_alias(libc_locale_alias, name); alias != "" {
		name = alias
		if locpath == "" {
			if codeset, ok = libc_archive_ctype(libc_locale_archive, name); ok {
				return codeset, true
			}
		}
	}

	want, candidates := libc_locale_candidates(name)
	dirs := append(strings.Split(locpath, ":"), libc_locale_dir)
	for _, candidate := range candidates {
		for _, dir := range dirs {
			if dir == "" {
				continue
			}
			f, err := os.Open(dir + "/" + candidate + "/LC_CTYPE")
			if err != nil {
				continue
			}
			var size int64
			if st, err := f.Stat(); err == nil {
				size = st.Size()
			}
			codeset, ok = libc_ctype_codeset(io.NewSectionReader(f, 0, size))
			f.Close()
			if ok {
				// The first data found counts, even with another codeset than
				// the one that the name asks for.
				return codeset, want == "" || libc_codeset_key(want) == libc_codeset_key(codeset)
			}
		}
	}
	return "", false
}

// libc_locale_candidates returns the codeset that the locale name
// language[_territory][.codeset][@modifier] asks for ("" for none), and the
// names of the directories that can have it, the best first: a modifier
// counts more than a territory, and that more than how the codeset is
// written, where a directory without the codeset comes last. A name with an
// empty codeset has none.
func libc_locale_candidates(name string) (codeset string, candidates []string) {
	i := strings.IndexAny(name, "_.@")
	if i <= 0 {
		return "", []string{name}
	}
	language, rest := name[:i], name[i:]
	rest, modifier, _ := strings.Cut(rest, "@")
	territory, codeset, hasCodeset := strings.Cut(rest, ".")
	if hasCodeset && codeset == "" {
		return "", nil
	}

	modifiers, territories, codesets := []string{""}, []string{""}, []string{""}
	if modifier != "" {
		modifiers = []string{"@" + modifier, ""}
	}
	if len(territory) > 1 { // with its "_"
		territories = []string{territory, ""}
	}
	if hasCodeset {
		codesets = []string{"." + codeset, "." + libc_normalize_codeset(codeset), ""}
	}
	for _, m := range modifiers {
		for _, t := range territories {
			for _, c := range codesets {
				candidates = append(candidates, language+t+c+m)
			}
		}
	}
	return codeset, candidates
}

// libc_normalize_codeset returns the spelling of codeset in the names that
// localedef(1) gives installed locales: its letters, in lower case, and its
// digits, after "iso" when there are only digits.
func libc_normalize_codeset(codeset string) string {
	var b []byte
	letters := false
	for _, c := range []byte(codeset) {
		switch {
		case c >= 'A' && c <= 'Z':
			c += 'a' - 'A'
			fallthrough
		case c >= 'a' && c <= 'z':
			letters = true
			fallthrough
		case c >= '0' && c <= '9':
			b = append(b, c)
		}
	}
	if !letters && len(b) > 0 {
		return "iso" + string(b)
	}
	return string(b)
}

// libc_codeset_key returns what the spellings of a codeset have in common
// that name the same one to the C library: "UTF-8" and "utf8", "ISO-8859-1",
// "ISO_8859-1" and "iso88591", but not "UTF_8". orochi: the C library also
// knows the other names that iconv -l lists ("latin1", "ujis").
func libc_codeset_key(codeset string) string {
	key := strings.ReplaceAll(strings.ToUpper(codeset), "-", "")
	if rest, ok := strings.CutPrefix(key, "ISO_"); ok {
		key = "ISO" + rest
	}
	return key
}

// libc_expand_alias returns the locale that the alias file path gives for
// name, or "": the file has lines of an alias, whose case does not count, and
// its locale, and of comments, which start with "#". orochi: the first line
// of an alias counts, where the C library takes any of them.
func libc_expand_alias(path string, name string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0][0] != '#' && strings.EqualFold(f[0], name) {
			return f[1]
		}
	}
	return ""
}

// The formats of the locale files were derived from files that localedef(1)
// wrote for small locales. All numbers are 32-bit, in the byte order of the
// machine, and the offsets are from the start of the file.
//
// An LC_CTYPE file is a magic number, the number of its items, and the
// offset of each; the string of nl_langinfo(CODESET) is item 14, as the
// CODESET of <langinfo.h> says.
//
// An archive starts with a magic number; its words 2 and 4 are the offset
// and the number of the slots of a hash table, 5 and 6 the offset and the
// size of the names. A slot is the hash of a name, the offset of the name
// and that of its record, which is 0 when the locale was deleted; a slot
// without a name is free. A record is a number and the offset and the size
// of each category's data, LC_CTYPE's first, which is the file LC_CTYPE.
const (
	libc_ctype_magic   = 0x20090720
	libc_ctype_CODESET = 14
	libc_archive_magic = 0xde020109
	libc_file_max      = 1 << 24 // of what is read of a table at most
)

// libc_locale_read reads n bytes at off of r, or returns nil when r does
// not have them.
func libc_locale_read(r *io.SectionReader, off, n int64) []byte {
	if n > libc_file_max || off > r.Size() || n > r.Size()-off {
		return nil
	}
	b := make([]byte, n)
	if _, err := r.ReadAt(b, off); err != nil && err != io.EOF {
		return nil
	}
	return b
}

// libc_locale_word returns the 32-bit word i of b.
func libc_locale_word(b []byte, i int) int64 {
	return int64(binary.NativeEndian.Uint32(b[4*i:]))
}

// libc_ctype_codeset returns the codeset of the LC_CTYPE data r, or false
// when they are not such data.
func libc_ctype_codeset(r *io.SectionReader) (string, bool) {
	head := libc_locale_read(r, 0, 8)
	if head == nil || libc_locale_word(head, 0) != libc_ctype_magic {
		return "", false
	}
	n := libc_locale_word(head, 1)
	items := libc_locale_read(r, 8, 4*n)
	if items == nil || n <= libc_ctype_CODESET {
		return "", false
	}
	for i := range int(n) {
		if libc_locale_word(items, i) > r.Size() {
			return "", false // a truncated file
		}
	}
	off := libc_locale_word(items, libc_ctype_CODESET)
	name := libc_locale_read(r, off, min(r.Size()-off, 256))
	end := bytes.IndexByte(name, 0)
	if end < 0 {
		return "", false
	}
	return string(name[:end]), true
}

// libc_archive_ctype returns the codeset of the locale name in the archive
// path, or false when the archive does not have it, or is not one that this
// understands. The archive has whole names, with the codeset normalized.
func libc_archive_ctype(path string, name string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", false
	}
	r := io.NewSectionReader(f, 0, st.Size())
	head := libc_locale_read(r, 0, 56)
	if head == nil || libc_locale_word(head, 0) != libc_archive_magic {
		return "", false
	}
	slots := libc_locale_read(r, libc_locale_word(head, 2), 12*libc_locale_word(head, 4))
	names_off := libc_locale_word(head, 5)
	names := libc_locale_read(r, names_off, libc_locale_word(head, 6))

	if base, rest, ok := strings.Cut(name, "."); ok {
		codeset, modifier, at := strings.Cut(rest, "@")
		name = base + "." + libc_normalize_codeset(codeset)
		if at {
			name += "@" + modifier
		}
	}
	want := []byte(name + "\x00")
	for ; len(slots) > 0; slots = slots[12:] {
		off, rec := libc_locale_word(slots, 1)-names_off, libc_locale_word(slots, 2)
		if rec == 0 || off < 0 || off > int64(len(names)) || !bytes.HasPrefix(names[off:], want) {
			continue
		}
		data := libc_locale_read(r, rec, 12)
		if data == nil {
			return "", false
		}
		off, size := libc_locale_word(data, 1), libc_locale_word(data, 2)
		if off > r.Size() || size > r.Size()-off {
			return "", false
		}
		return libc_ctype_codeset(io.NewSectionReader(f, off, size))
	}
	return "", false
}

// libc_C_ctype returns the LC_CTYPE of the C locale of the C library (the
// built-in one), whose codeset is ASCII.
func libc_C_ctype() *libc_ctype {
	return &libc_ctype{name: "C", codeset: "ANSI_X3.4-1968", enc: libc_enc_ascii}
}

// libc_codeset_enc returns how the C library converts in the codeset: a
// codeset other than ASCII, UTF-8 and ISO-8859-1 converts with a module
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

// fs_encoding_is_utf8 says whether _Py_DecodeLocaleEx and encode_locale_ex
// with current_locale 0 are UTF-8: where the UTF-8 Mode is on
// (_PyRuntime.preconfig.utf8_mode >= 1). Otherwise they use the locale, as
// _Py_FORCE_UTF8_FS_ENCODING is not defined on linux and USE_FORCE_ASCII
// is: with glibc check_force_ascii is 0 for every locale, as the C locale
// (codeset ANSI_X3.4-1968) decodes none of the bytes 0x80-0xff, so
// decode_ascii and encode_ascii are not needed.
// orochi: the caller without a thread state (ts nil: Py_EncodeLocale of
// initconfig_unix.go) has found with run_locale_ctype that the run is
// UTF-8; _PyRuntime's pre-configuration is the run's (see
// _Py_device_encoding).
func fs_encoding_is_utf8(ts *ThreadState) bool {
	if ts == nil {
		return true
	}
	if rt := ts.interp.config.runtime; rt != nil {
		return rt.preconfig.Utf8Mode >= 1
	}
	// An interpreter made without a configuration reads a zero
	// pre-configuration (utf8_mode 0).
	return false
}

// run_locale_ctype returns the LC_CTYPE locale of the run of runtime where
// Py_DecodeLocale and Py_EncodeLocale use it, and nil where they are
// UTF-8: without a run, in the UTF-8 Mode (see fs_encoding_is_utf8) and in
// a UTF-8 locale.
func run_locale_ctype(runtime *_PyRuntimeState) *libc_ctype {
	if runtime == nil || runtime.preconfig.Utf8Mode >= 1 || runtime.lc_ctype.name == "" {
		return nil
	}
	enc := libc_codeset_enc(runtime.lc_ctype.codeset)
	if enc == libc_enc_utf8 {
		return nil
	}
	return &libc_ctype{name: runtime.lc_ctype.name, codeset: runtime.lc_ctype.codeset, enc: enc}
}
