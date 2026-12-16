// What Python/fileutils.c (see fileutils.go) and the C library it calls do
// on linux. The C library functions are written here from their documented
// behavior (the man pages, POSIX and locale(7)), to behave as those of the
// C library CPython runs with on linux (glibc 2.42).

package vm

import (
	"encoding/binary"
	"math/bits"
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

// closefrom behaves as closefrom(3): it closes every open descriptor that
// is lowfd or above (a negative lowfd is 0). It asks the kernel to close
// the range with close_range, else closes what /proc/self/fd lists.
// orochi: when neither works the C library aborts the process; this panics,
// as ceval.go's Py_FatalError does.
func closefrom(lowfd int) {
	l := max(0, lowfd)

	if close_range(uint32(l), ^uint32(0), 0) == 0 {
		return
	}

	if !closefrom_fallback(l, true) {
		panic("*** closefrom failed to close a file descriptor ***: terminated")
	}
}

// closefrom_fallback closes the descriptors from and above that
// /proc/self/fd lists, and reports whether it could list them. It fails
// when /proc is not mounted or the listing fails. When the directory cannot
// be opened for another reason and dirfd_fallback is set (most likely
// because no descriptor is free), it first closes one open descriptor from
// the range, which the closing is to take anyway, and opens again.
func closefrom_fallback(from int, dirfd_fallback bool) bool {
	dirfd, err := unix.Open("/proc/self/fd", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		if err == unix.ENOENT || !dirfd_fallback {
			return false
		}
		for fd := from; fd < INT_MAX; fd++ {
			if unix.Close(fd) != unix.EBADF {
				break
			}
		}
		dirfd, err = unix.Open("/proc/self/fd", unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			return false
		}
	}
	defer unix.Close(dirfd)

	// Read the whole list before closing anything: closing while reading
	// the directory could make it skip entries.
	var todo []int
	buf := make([]byte, 4096)
	for {
		n, err := unix.Getdents(dirfd, buf)
		if err != nil {
			return false
		}
		if n == 0 {
			break
		}
		for rest := buf[:n]; len(rest) > 0; {
			reclen, ent := posix_parse_dirent(rest)
			if reclen == 0 {
				return false
			}
			rest = rest[reclen:]
			if fd, err := strconv.Atoi(ent.d_name); err == nil && fd >= from && fd != dirfd {
				todo = append(todo, fd)
			}
		}
	}

	// The errors of closing do not matter: whatever they are, the
	// descriptor is released.
	for _, fd := range todo {
		unix.Close(fd)
	}
	return true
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

// fopen_mode returns the flags of open() for the mode of fopen(3): the
// first letter is r, w or a (anything else is invalid, ok false: EINVAL),
// and the letters after it may add '+' (read and write), 'x' (exclusive
// creation) and 'e' (close on exec); the scan ends at a ',' (the start of
// "ccs=") or after six letters, and other letters are ignored. orochi: the
// flags that change the FILE only (m, c, and the ccs= of a wide stream) are
// left out.
func fopen_mode(mode string) (oflags int, ok bool) {
	if mode == "" {
		return 0, false
	}
	var access, extra int
	switch mode[0] {
	case 'r':
		access = unix.O_RDONLY
	case 'w':
		access = unix.O_WRONLY
		extra = unix.O_CREAT | unix.O_TRUNC
	case 'a':
		access = unix.O_WRONLY
		extra = unix.O_CREAT | unix.O_APPEND
	default:
		return 0, false
	}
	flags := mode[1:]
	if len(flags) > 6 {
		flags = flags[:6]
	}
	if i := strings.IndexByte(flags, ','); i >= 0 {
		flags = flags[:i]
	}
	for _, c := range []byte(flags) {
		switch c {
		case 0:
			return access | extra, true
		case '+':
			access = unix.O_RDWR
		case 'x':
			extra |= unix.O_EXCL
		case 'e':
			extra |= unix.O_CLOEXEC
		}
	}
	return access | extra, true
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

// Where the locales of linux are: the directory of the locale
// directories, the archive that holds the locales installed in one file,
// and the directory of locale.alias (locale(7), localedef(1)).
const (
	libc_locale_path  = "/usr/lib/locale"
	libc_archive_path = "/usr/lib/locale/locale-archive"
	libc_alias_path   = "/usr/share/locale"
)

// The parts of a locale name, language[_territory][.codeset][@modifier],
// as bits of the mask that says which parts a name has. XPG_NORM_CODESET
// stands for the codeset in its normalized form, a spelling that differs
// from the one in the name.
const (
	XPG_NORM_CODESET = 1
	XPG_CODESET      = 2
	XPG_TERRITORY    = 4
	XPG_MODIFIER     = 8
)

// libc_setlocale_ctype behaves as setlocale(LC_CTYPE, locale) of the C
// library (setlocale(3), locale(7)), environ being the environment: it
// returns the locale, or nil when the locale cannot be loaded (setlocale()
// fails, and the locale stays as it was).
//
// The name is locale, or, when that is empty, the first of LC_ALL,
// LC_CTYPE and LANG that is set and not empty, else "C". "C" and "POSIX"
// are built in. Any other name must be a plausible name (see
// libc_valid_locale_name); an alias of locale.alias is replaced by its
// value; and the locale is looked up in the locale archive (only when
// LOCPATH is not in use) and then in the directories of LOCPATH followed by
// the default one: see libc_l10nflist for the files tried, and the codeset
// of the one found must agree with the codeset of the name when it has one.
//
// orochi: the comparison of the codeset of the name with that of a
// locale's data compares the normalized names, where the C library looks
// both names up in the list of aliases of its conversion modules.
func libc_setlocale_ctype(environ []string, locale string) *libc_ctype {
	dirs := libc_locpath_dirs(environ)

	name := locale
	if name == "" {
		for _, variable := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
			if v, ok := getenv(environ, variable); ok && v != "" {
				name = v
				break
			}
		}
		if name == "" {
			name = "C"
		}
	}
	if name == "C" || name == "POSIX" {
		return libc_C_ctype()
	}
	if !libc_valid_locale_name(name) {
		return nil
	}
	found := func(codeset string) *libc_ctype {
		return &libc_ctype{name: name, codeset: codeset, enc: libc_codeset_enc(codeset)}
	}

	// The name that the files are looked up with: the value of the alias,
	// if the name is one.
	target := name
	if dirs == nil {
		// Without LOCPATH, the archive comes first, by name and then by
		// the alias's value; then the default directory.
		if codeset, ok := libc_load_locale_from_archive(name); ok {
			return found(codeset)
		}
		if alias, ok := libc_expand_alias(name); ok {
			target = alias
			if codeset, ok := libc_load_locale_from_archive(alias); ok {
				return found(codeset)
			}
		}
		dirs = []string{libc_locale_path}
	} else if alias, ok := libc_expand_alias(name); ok {
		target = alias
	}

	mask, language, territory, codeset, hasCodeset, normalized_codeset, modifier :=
		libc_explode_name(target)

	var locale_codeset string
	loaded := false
	for _, file := range libc_l10nflist(dirs, mask, language, territory, codeset,
		normalized_codeset, modifier) {
		if locale_codeset, loaded = libc_load_locale(file); loaded {
			break
		}
	}
	if !loaded {
		return nil
	}

	// A locale with a codeset in its name must use that codeset.
	if hasCodeset && _nl_normalize_codeset(codeset) != _nl_normalize_codeset(locale_codeset) {
		return nil
	}
	return found(locale_codeset)
}

// libc_locpath_dirs returns the directories to search for locale files when
// LOCPATH names some (the ones of the colon-separated list, then the
// default directory), or nil when the default search applies. The C
// library ignores LOCPATH in a program that runs with raised privileges
// (AT_SECURE in the auxiliary vector).
func libc_locpath_dirs(environ []string) []string {
	locpath, ok := getenv(environ, "LOCPATH")
	if !ok || locpath == "" {
		return nil
	}
	if secure, _ := libc_getauxval(AT_SECURE); secure != 0 {
		return nil
	}
	var dirs []string
	for _, dir := range strings.Split(locpath, ":") {
		if dir != "" {
			dirs = append(dirs, dir)
		}
	}
	return append(dirs, libc_locale_path)
}

// libc_valid_locale_name reports whether name can be a locale name: at most
// 255 bytes, no ".." component, and, when it has a slash, an absolute path.
func libc_valid_locale_name(name string) bool {
	if len(name) > 255 {
		return false
	}
	if strings.Contains(name, "/") && name[0] != '/' {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

// libc_explode_name splits a locale name into its parts, language
// [_territory][.codeset][@modifier] (locale(7)), and returns them with the
// mask of the parts the name has (an empty part is not one). The codeset is
// returned as written and normalized, and hasCodeset says whether there was
// a '.' (even with nothing after it). XPG_NORM_CODESET is in the mask when
// the normalized codeset differs from what follows the '.' in the name,
// the modifier included. A name that starts with '_', '.' or '@' has no
// language to speak of and is returned whole as the language: it may be an
// alias.
func libc_explode_name(name string) (mask int, language, territory, codeset string,
	hasCodeset bool, normalized_codeset, modifier string) {
	pos := strings.IndexAny(name, "_.@")
	if pos < 0 {
		pos = len(name)
	}
	if pos == 0 {
		return 0, name, "", "", false, "", ""
	}
	language = name[:pos]

	// at reports whether the name continues with the separator c at pos.
	at := func(c byte) bool { return pos < len(name) && name[pos] == c }
	// field takes the text after the separator at pos up to one of the
	// bytes of stop, and moves pos there.
	field := func(stop string) string {
		start := pos + 1
		pos = start
		for pos < len(name) && !strings.ContainsRune(stop, rune(name[pos])) {
			pos++
		}
		return name[start:pos]
	}

	if at('_') {
		territory = field(".@")
		if territory != "" {
			mask |= XPG_TERRITORY
		}
	}
	if at('.') {
		codeset = field("@")
		hasCodeset = true
		if codeset != "" {
			mask |= XPG_CODESET
			normalized_codeset = _nl_normalize_codeset(codeset)
			// compared with the rest of the name, the modifier included
			if name[pos-len(codeset):] != normalized_codeset {
				mask |= XPG_NORM_CODESET
			}
		}
	}
	if at('@') {
		modifier = name[pos+1:]
		if modifier != "" {
			mask |= XPG_MODIFIER
		}
	}
	return
}

// _nl_normalize_codeset returns the normalized spelling of a codeset: its
// letters in lower case and its digits, without the other characters
// ("UTF-8" is "utf8"), with "iso" in front when there are no letters
// ("88591" is "iso88591").
func _nl_normalize_codeset(codeset string) string {
	var out strings.Builder
	hasLetter := false
	for i := 0; i < len(codeset); i++ {
		c := codeset[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if 'a' <= c && c <= 'z' {
			hasLetter = true
			out.WriteByte(c)
		} else if '0' <= c && c <= '9' {
			out.WriteByte(c)
		}
	}
	if !hasLetter {
		return "iso" + out.String()
	}
	return out.String()
}

// libc_l10nflist returns the LC_CTYPE files that the search for a locale
// tries, in order, for the parts of a locale name (as libc_explode_name
// returns them) in the directories dirs. The names are tried from the most
// to the least specific: with the modifier, then without; within those with
// the territory, then without; and within those with the codeset as written,
// then normalized, then none. The parts the mask lacks do not take part.
func libc_l10nflist(dirs []string, mask int, language, territory, codeset,
	normalized_codeset, modifier string) []string {
	// choices returns the alternatives for a part: present then absent
	// when the mask has it, only absent when it does not.
	choices := func(bit int) []bool {
		if mask&bit != 0 {
			return []bool{true, false}
		}
		return []bool{false}
	}
	var codesets []string
	if mask&XPG_CODESET != 0 {
		codesets = append(codesets, "."+codeset)
	}
	if mask&XPG_NORM_CODESET != 0 {
		codesets = append(codesets, "."+normalized_codeset)
	}
	codesets = append(codesets, "")

	var files []string
	for _, withModifier := range choices(XPG_MODIFIER) {
		for _, withTerritory := range choices(XPG_TERRITORY) {
			for _, cs := range codesets {
				name := language
				if withTerritory {
					name += "_" + territory
				}
				name += cs
				if withModifier {
					name += "@" + modifier
				}
				for _, dir := range dirs {
					files = append(files, dir+"/"+name+"/LC_CTYPE")
				}
			}
		}
	}
	return files
}

// libc_load_locale reads the LC_CTYPE data of a locale from file, which is
// the data itself or a directory that holds it as SYS_LC_CTYPE, and returns
// its codeset.
func libc_load_locale(file string) (string, bool) {
	st, err := os.Stat(file)
	if err != nil {
		return "", false
	}
	if st.IsDir() {
		file += "/SYS_LC_CTYPE"
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", false
	}
	return libc_intern_locale_data(data)
}

// The layout of the data of the LC_CTYPE category of a locale, as
// localedef writes it: a magic number, the number of strings, a table of
// offsets of the strings in the data, and the strings; the name of the
// codeset is the string of item 14 of the category (CODESET).
const (
	libc_ctype_magic       = 0x20090720
	libc_ctype_codeset_idx = 14
)

// libc_intern_locale_data checks the data of the LC_CTYPE category of a
// locale and returns its codeset. orochi: the C library also requires the
// whole table of strings of the version it was made with; this requires the
// strings up to the codeset only, since the number changes with its
// versions.
func libc_intern_locale_data(data []byte) (string, bool) {
	if len(data) < 8 || libc_uint32(data, 0) != libc_ctype_magic {
		return "", false
	}
	nstrings := int(libc_uint32(data, 4))
	if nstrings <= libc_ctype_codeset_idx || 8+nstrings*4 >= len(data) {
		return "", false
	}
	start := int(libc_uint32(data, 8+libc_ctype_codeset_idx*4))
	if start > len(data) {
		return "", false
	}
	codeset := string(data[start:])
	return codeset[:strlen(codeset)], true
}

// libc_uint32 reads the uint32 at off of data in the machine's byte
// order.
func libc_uint32(data []byte, off int) uint32 {
	return binary.NativeEndian.Uint32(data[off:])
}

// libc_load_locale_from_archive looks the locale name up in the locale
// archive of the system and returns the codeset of its LC_CTYPE.
func libc_load_locale_from_archive(name string) (string, bool) {
	return libc_archive_lookup(libc_archive_path, libc_archive_name(name))
}

// libc_archive_name returns the name that the archive keeps a locale under:
// the same with the codeset (what follows a '.' up to a '@') normalized.
func libc_archive_name(name string) string {
	head, tail, found := strings.Cut(name, ".")
	if !found || tail == "" || tail[0] == '@' {
		return name
	}
	codeset, modifier, hasModifier := strings.Cut(tail, "@")
	out := head + "." + _nl_normalize_codeset(codeset)
	if hasModifier {
		out += "@" + modifier
	}
	return out
}

// libc_archive_lookup looks the (normalized) locale name up in the locale
// archive archfname, a file that localedef writes: a header, a hash table
// of the names of the locales, and the data of the locales. It returns the
// codeset of the LC_CTYPE of the locale.
//
// The words of the header that matter here are 32 bits each: the offset of
// the hash table at byte 8, and its size (the number of slots) at byte 16.
// A slot has 12 bytes: the hash of the name, the offset of the name (0 for a
// free slot) and the offset of the record of the locale (0 for a locale
// that was removed). The record has the number of references, then for
// each category the offset and size of its data; the one of LC_CTYPE, the
// first category, is at bytes 4 and 8.
func libc_archive_lookup(archfname string, name string) (string, bool) {
	fd, err := unix.Open(archfname, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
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

	// word reads the 32-bit word at off of the archive, if it is in it.
	word := func(off uint64) (uint64, bool) {
		if off+4 > uint64(len(archive)) {
			return 0, false
		}
		return uint64(libc_uint32(archive, int(off))), true
	}
	// nameAt reports whether the archive has name, then a NUL, at off.
	nameAt := func(off uint64) bool {
		end := off + uint64(len(name))
		return end < uint64(len(archive)) && string(archive[off:end]) == name && archive[end] == 0
	}

	table, _ := word(8)
	slots, _ := word(16)
	if slots < 3 {
		return "", false
	}

	// Open addressing with double hashing: the first slot and the step
	// come from the hash. A free slot ends the search (a table has them,
	// but stop after the table's size in any case).
	hash := libc_compute_hashval(name)
	slot := uint64(hash) % slots
	step := 1 + uint64(hash)%(slots-2)
	for tries := uint64(0); tries < slots; tries++ {
		base := table + slot*12
		slotHash, ok1 := word(base)
		nameOff, ok2 := word(base + 4)
		record, ok3 := word(base + 8)
		if !ok1 || !ok2 || !ok3 || nameOff == 0 {
			return "", false
		}
		if slotHash == uint64(hash) && nameOff < uint64(len(archive)) && nameAt(nameOff) {
			if record == 0 {
				return "", false // the entry of a removed locale
			}
			offset, ok1 := word(record + 4)
			size, ok2 := word(record + 8)
			if !ok1 || !ok2 || offset+size > uint64(len(archive)) {
				return "", false
			}
			return libc_intern_locale_data(archive[offset : offset+size])
		}
		slot = (slot + step) % slots
	}
	return "", false
}

// libc_compute_hashval is the hash of the name of a locale in the archive:
// the length, then for each byte a rotation of the value left by 9 bits and
// the addition of the byte (the all-ones value stands for a result of 0).
func libc_compute_hashval(key string) uint32 {
	hash := uint32(len(key))
	for i := 0; i < len(key); i++ {
		hash = bits.RotateLeft32(hash, 9) + uint32(key[i])
	}
	if hash == 0 {
		return ^uint32(0)
	}
	return hash
}

// libc_expand_alias returns the value of the alias name in locale.alias
// (lines of a name and a value, the names compared without regard to case;
// lines that start with '#' are comments). orochi: the C library reads a
// line into a buffer of 400 bytes and ignores the rest; this reads whole
// lines.
func libc_expand_alias(name string) (string, bool) {
	data, err := os.ReadFile(libc_alias_path + "/locale.alias")
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.FieldsFunc(line, isspace_C)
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
// and b equal (only the ASCII letters have cases there).
func libc_strcasecmp(a, b string) bool {
	lower := func(c byte) byte {
		if 'A' <= c && c <= 'Z' {
			return c + 'a' - 'A'
		}
		return c
	}
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if lower(a[i]) != lower(b[i]) {
			return false
		}
	}
	return true
}

// fs_encoding_is_utf8 says whether _Py_DecodeLocaleEx and encode_locale_ex
// with current_locale 0 are UTF-8: where the UTF-8 Mode is on
// (_PyRuntime.preconfig.utf8_mode >= 1). Otherwise they use the locale, as
// _Py_FORCE_UTF8_FS_ENCODING is not defined on linux and USE_FORCE_ASCII
// is: with glibc check_force_ascii is 0 for every locale, as the C locale
// (codeset ANSI_X3.4-1968) decodes none of the bytes 0x80-0xff, so
// decode_ascii and encode_ascii are not needed.
// orochi: the caller without a thread state (ts nil: Py_EncodeLocale of
// initconfig_unix.go, which runs before the run's locale is known) cannot
// tell the run's pre-configuration and is UTF-8, as on darwin; _PyRuntime's
// pre-configuration is the run's (see _Py_device_encoding).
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
