//go:build linux

// The files of name resolution: nsswitch.conf(5), hosts(5), host.conf(5),
// services(5), resolv.conf(5) and gai.conf(5).
//
// Except for host.conf and gai.conf, a lookup reads the files that it needs
// again, so it sees every change of them. The files may hold anything, and
// may be of any size: they are read line by line, and what is not understood
// is skipped.

package vm

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

/* --- reading lines --------------------------------------------------------- */

// line_readers keeps the buffers of each_line for the next file.
var line_readers = sync.Pool{New: func() any { return bufio.NewReaderSize(nil, 16<<10) }}

// maxConfigLine is the length from which on a line is skipped.
const maxConfigLine = 16 << 20

// config_reader reads a file descriptor for bufio.
type config_reader struct {
	l  *name_lookup
	fd int
}

func (r config_reader) Read(b []byte) (int, error) {
	if r.l.stop.interrupted() {
		return 0, unix.EINTR
	}
	for {
		n, err := unix.Read(r.fd, b)
		switch {
		case err == unix.EINTR:
			continue
		case err != nil:
			return 0, err
		case n <= 0:
			return 0, io.EOF
		}
		return n, nil
	}
}

// each_line calls f for the lines of a file, without their newlines, until f
// returns false. ended is false for a last line without a newline. The error
// is that of opening or reading the file. A line is valid until f returns.
//
// orochi: a file that is no regular file, such as /dev/null or a FIFO, counts
// as empty, so that a lookup never waits for one.
func (l *name_lookup) each_line(path string, f func(line []byte, ended bool) bool) error {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	for err == unix.EINTR {
		fd, err = unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	}
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
	case unix.S_IFDIR:
		return unix.EISDIR
	default:
		return nil
	}

	r := line_readers.Get().(*bufio.Reader)
	r.Reset(config_reader{l, fd})
	defer func() {
		r.Reset(nil)
		line_readers.Put(r)
	}()
	var long []byte  // the start of a line that is longer than r's buffer
	tooLong := false // the line is skipped
	for {
		part, err := r.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			if tooLong = tooLong || len(long)+len(part) > maxConfigLine; !tooLong {
				long = append(long, part...)
			}
			continue
		}
		if err != nil && err != io.EOF {
			return err
		}
		line, ended := bytes.CutSuffix(part, []byte("\n"))
		if len(long) > 0 {
			line = append(long, line...)
			long = long[:0]
		}
		if !tooLong && (ended || len(line) > 0) && !f(line, ended) {
			return nil
		}
		tooLong = false
		if err == io.EOF {
			return nil
		}
	}
}

// read_interrupted reports whether an error of each_line is the end of the
// lookup.
func read_interrupted(err error) bool { return err == unix.EINTR }

// config_errno is the errno of an error of each_line.
func config_errno(err error) int {
	var errno unix.Errno
	if errors.As(err, &errno) {
		return int(errno)
	}
	return int(unix.EIO)
}

// is_space is isspace(3) in the C locale.
func is_space(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' }

// next_field cuts the first word off a line; the word is empty at the end.
func next_field(line []byte) (field, rest []byte) {
	i := 0
	for i < len(line) && is_space(line[i]) {
		i++
	}
	j := i
	for j < len(line) && !is_space(line[j]) {
		j++
	}
	return line[i:j], line[j:]
}

// before_comment is a line up to a '#', or to a NUL, which ends a string.
func before_comment(line []byte) []byte {
	if i := bytes.IndexAny(line, "#\x00"); i >= 0 {
		return line[:i]
	}
	return line
}

// equal_fold compares ASCII text without regard to the case of letters.
func equal_fold(a []byte, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i, c := range a {
		if lower_ascii(c) != lower_ascii(b[i]) {
			return false
		}
	}
	return true
}

func lower_ascii(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		c += 'a' - 'A'
	}
	return c
}

/* --- nsswitch.conf --------------------------------------------------------- */

// service_action is what to do after a source answered (nsswitch.conf(5)).
type service_action int

const (
	actionContinue service_action = iota
	actionReturn
	actionMerge
)

// name_source is a source in the line of a database.
type name_source struct {
	name    string
	actions [numServiceStatus]service_action
}

func new_name_source(name string) name_source {
	s := name_source{name: name}
	s.actions[statusSuccess] = actionReturn
	return s
}

// host_sources returns the sources of host names: the files, then DNS,
// unless nsswitch.conf says otherwise.
func (l *name_lookup) host_sources() ([]name_source, int) {
	return l.database_sources("hosts", "files", "dns")
}

// nsswitch_databases are the databases whose lines the C library reads: those
// of nsswitch.conf(5), gshadow, and the sources of compat.
var nsswitch_databases = []string{
	"aliases", "ethers", "group", "gshadow", "hosts", "initgroups", "netgroup", "networks", "passwd",
	"protocols", "publickey", "rpc", "services", "shadow", "group_compat", "passwd_compat", "shadow_compat",
}

// database_sources returns the sources in the line of a database in
// nsswitch.conf, the last one when there are several, and defaults without
// the file or the line. An empty line gives an empty slice that is not nil.
// The errno is not 0 when the file cannot be read although it is there, or
// when the line of any database is not valid: observed, then no lookup finds
// anything.
func (l *name_lookup) database_sources(database string, defaults ...string) ([]name_source, int) {
	var sources []name_source
	for _, name := range defaults {
		sources = append(sources, new_name_source(name))
	}
	valid := true
	err := l.each_line(l.r.nsswitchPath, func(line []byte, ended bool) bool {
		// A last line without its newline does not count.
		if !ended || bytes.HasPrefix(line, []byte("#")) {
			return true
		}
		if i := bytes.IndexByte(line, 0); i >= 0 {
			line = line[:i]
		}
		line = bytes.TrimLeftFunc(line, func(r rune) bool { return r < 0x80 && is_space(byte(r)) })
		end := bytes.IndexAny(line, ": \t\n\v\f\r")
		if end < 0 {
			end = len(line)
		}
		name, rest := string(line[:end]), line[end:]
		if !slices.Contains(nsswitch_databases, name) {
			return true
		}
		for len(rest) > 0 && (is_space(rest[0]) || rest[0] == ':') {
			rest = rest[1:]
		}
		list, ok := parse_name_sources(string(rest))
		if name == database {
			sources = list
		}
		valid = valid && ok
		return valid
	})
	switch {
	case err == nil:
	case err == unix.EISDIR || read_interrupted(err):
		return nil, config_errno(err)
	default:
		// A file that is missing or not readable is as an empty one.
	}
	if !valid {
		return nil, int(unix.EINVAL)
	}
	return sources, 0
}

// parse_name_sources parses the sources of a database: names, each with an
// optional [STATUS=action ...] after it. A bracket where a name should be
// ends the list.
func parse_name_sources(s string) (out []name_source, valid bool) {
	out = []name_source{}
	for {
		s = strings.TrimLeft(s, " \t\n\v\f\r")
		if s == "" {
			return out, true
		}
		end := strings.IndexAny(s, " \t\n\v\f\r[")
		if end == 0 {
			return out, true
		}
		if end < 0 {
			end = len(s)
		}
		source := new_name_source(s[:end])
		s = strings.TrimLeft(s[end:], " \t\n\v\f\r")
		if items, ok := strings.CutPrefix(s, "["); ok {
			var closed bool
			if items, s, closed = strings.Cut(items, "]"); !closed || !source.parse_actions(items) {
				return nil, false
			}
		}
		out = append(out, source)
	}
}

// parse_actions applies what is between the brackets of an item: one or more
// [!]STATUS=action, without regard to case. '!' is for every other status.
func (src *name_source) parse_actions(items string) bool {
	statuses := map[string]service_status{
		"success": statusSuccess, "notfound": statusNotFound,
		"unavail": statusUnavailable, "tryagain": statusTryAgain,
	}
	actions := map[string]service_action{
		"return": actionReturn, "continue": actionContinue, "merge": actionMerge,
	}
	items = strings.ToLower(items)
	any := false
	for {
		items = strings.TrimLeft(items, " \t\n\v\f\r")
		if items == "" {
			return any
		}
		name, rest, ok := strings.Cut(items, "=")
		if !ok {
			return false
		}
		rest = strings.TrimLeft(rest, " \t\n\v\f\r")
		end := strings.IndexAny(rest, " \t\n\v\f\r")
		if end < 0 {
			end = len(rest)
		}
		name = strings.TrimRight(name, " \t\n\v\f\r")
		name, others := strings.CutPrefix(name, "!")
		status, ok1 := statuses[name]
		action, ok2 := actions[rest[:end]]
		if !ok1 || !ok2 {
			return false
		}
		for i := range src.actions {
			if (service_status(i) == status) != others {
				src.actions[i] = action
			}
		}
		any = true
		items = rest[end:]
	}
}

/* --- hosts -------------------------------------------------------------------- */

// hosts_address returns the address of a line of the hosts file for a lookup
// of a family. IPv6 addresses that stand for an IPv4 address, the loopback
// address and the IPv4-mapped ones, count for AF_INET too.
func hosts_address(text []byte, family int) (netip.Addr, bool) {
	a, ok := parse_strict_address(string(text))
	if !ok {
		return a, false
	}
	switch family {
	case unix.AF_INET:
		if a == netip.IPv6Loopback() {
			a = netip.AddrFrom4([4]byte{127, 0, 0, 1})
		}
		a = a.Unmap()
		return a, a.Is4()
	case unix.AF_INET6:
		return a, a.Is6()
	}
	return a, true
}

// hosts_file_by_name looks a name up in the hosts file: the first line that
// has it, or every line with the option multi of host.conf(5). The canonical
// name is the first name of the first line.
func (l *name_lookup) hosts_file_by_name(name string, family int) lookup_result {
	multi := l.host_conf_multi()
	var host host_entry
	found := false
	err := l.each_line(l.r.hostsPath, func(line []byte, _ bool) bool {
		text, names := next_field(before_comment(line))
		if len(text) == 0 {
			return true
		}
		first, rest := next_field(names)
		matches := equal_fold(first, name)
		for r := rest; !matches; {
			var alias []byte
			if alias, r = next_field(r); len(alias) == 0 {
				break
			}
			matches = equal_fold(alias, name)
		}
		if !matches {
			return true
		}
		a, ok := hosts_address(text, family)
		if !ok {
			return true
		}
		host.addrs = append(host.addrs, a)
		host.aliases = append(host.aliases, strings.FieldsFunc(string(rest), func(r rune) bool { return r < 0x80 && is_space(byte(r)) })...)
		if !found {
			host.name = string(first)
		} else if string(first) != host.name {
			host.aliases = append(host.aliases, string(first))
		}
		found = true
		return multi
	})
	return hosts_result(host, found, err)
}

// hosts_file_by_address looks the names of an address up in the hosts file:
// those of the first line that has it. An IPv4 address and its IPv4-mapped
// IPv6 address are the same here.
func (l *name_lookup) hosts_file_by_address(want netip.Addr) lookup_result {
	host := host_entry{addrs: []netip.Addr{want}}
	found := false
	err := l.each_line(l.r.hostsPath, func(line []byte, _ bool) bool {
		text, names := next_field(before_comment(line))
		if len(text) == 0 {
			return true
		}
		family := unix.AF_UNSPEC
		if want.Is4() {
			family = unix.AF_INET
		}
		if a, ok := hosts_address(text, family); !ok || a.Unmap() != want.Unmap() {
			return true
		}
		first, rest := next_field(names)
		host.name = string(first)
		host.aliases = strings.FieldsFunc(string(rest), func(r rune) bool { return r < 0x80 && is_space(byte(r)) })
		found = true
		return false
	})
	return hosts_result(host, found, err)
}

func hosts_result(host host_entry, found bool, err error) lookup_result {
	switch {
	case read_interrupted(err):
		return lookup_interrupted()
	case found:
		return lookup_result{status: statusSuccess, host: host}
	case err != nil:
		return lookup_result{status: statusUnavailable, eai: EAI_NONAME}
	}
	return lookup_result{status: statusNotFound, eai: EAI_NONAME}
}

// host_conf_multi is the option multi of host.conf(5), or of the environment
// variable that overrides it. The process reads the file once.
//
// orochi: the C library reports lines that it does not understand on
// standard error; this does not.
func (l *name_lookup) host_conf_multi() bool {
	r := l.r
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.multiKnown {
		return r.multi
	}
	path := r.hostConfPath
	if p, ok := r.getenv("RESOLV_HOST_CONF"); ok {
		path = p
	}
	err := l.each_line(path, func(line []byte, _ bool) bool {
		keyword, rest := next_field(before_comment(line))
		if equal_fold(keyword, "multi") {
			if on, ok := parse_on_off(rest); ok {
				r.multi = on
			}
		}
		return true
	})
	if read_interrupted(err) {
		return r.multi
	}
	if v, ok := r.getenv("RESOLV_MULTI"); ok {
		if on, ok := parse_on_off([]byte(v)); ok {
			r.multi = on
		}
	}
	r.multiKnown = true
	return r.multi
}

// parse_on_off parses the value of an option. What follows on or off does
// not count.
func parse_on_off(value []byte) (on, ok bool) {
	word, _ := next_field(value)
	on = len(word) >= 2 && equal_fold(word[:2], "on")
	return on, on || len(word) >= 3 && equal_fold(word[:3], "off")
}

/* --- services ------------------------------------------------------------------- */

// parse_c_number parses a number of 32 bits that is written as in C: 80,
// 0x50, 0120. It may have a plus sign, and 0 a minus sign.
func parse_c_number(s string) (uint64, bool) {
	s, negative := strings.CutPrefix(s, "-")
	if !negative {
		s = strings.TrimPrefix(s, "+")
	}
	base := 10
	switch {
	case strings.HasPrefix(s, "0x"), strings.HasPrefix(s, "0X"):
		s, base = s[2:], 16
	case len(s) > 1 && s[0] == '0':
		base = 8
	}
	n, err := strconv.ParseUint(s, base, 32)
	return n, err == nil && !(negative && n != 0)
}

// service_ports returns the port of a service for every protocol that has
// it, by the first line for each. Names are case-sensitive.
func (l *name_lookup) service_ports(service string) map[string]uint16 {
	ports := map[string]uint16{}
	l.each_service(func(s service_line) bool {
		if _, known := ports[string(s.protocol)]; !known && s.has(service) {
			ports[string(s.protocol)] = s.port
		}
		return true
	})
	return ports
}

// service_name returns the name of the service of a port, "" without one.
func (l *name_lookup) service_name(port uint16, protocol string) string {
	s := l.find_service(cstr(protocol), func(s service_line) bool { return s.port == port })
	if s == nil {
		return ""
	}
	return s.s_name
}

/* --- resolv.conf ------------------------------------------------------------------ */

// The limits of resolv.conf(5).
const (
	maxNameservers = 3
	maxNdots       = 15
	maxDNSTimeout  = 30
	maxDNSAttempts = 5
)

// dns_config is what resolv.conf(5) and its environment variables say.
type dns_config struct {
	servers  []netip.AddrPort
	search   []string // "" is the root: the name as it is
	ndots    int
	timeout  int // in seconds
	attempts int

	rotate, edns0, trustAD, useTCP, oneByOne, noAAAA, noReload bool
}

// dns_settings reads resolv.conf. A missing file is as an empty one: the
// server is on this host, and the search list is the domain in the name of
// the host.
func (l *name_lookup) dns_settings() *dns_config {
	l.r.mu.Lock()
	fixed := l.r.fixedDNS
	l.r.mu.Unlock()
	if fixed != nil {
		return fixed
	}
	c := &dns_config{ndots: 1, timeout: 5, attempts: 2}
	haveSearch := false
	err := l.each_line(l.r.resolvPath, func(line []byte, _ bool) bool {
		// The keyword is at the start of the line, with a space or a tab
		// after it.
		keyword, rest := next_field(line)
		if len(line) == 0 || is_space(line[0]) || len(rest) == 0 || rest[0] != ' ' && rest[0] != '\t' {
			return true
		}
		words := strings.FieldsFunc(string(rest), func(r rune) bool { return r == ' ' || r == '\t' })
		if len(words) == 0 {
			return true
		}
		switch string(keyword) {
		case "nameserver":
			if a, ok := l.parse_nameserver(words[0]); ok && len(c.servers) < maxNameservers {
				c.servers = append(c.servers, netip.AddrPortFrom(a, l.r.dnsPort))
			}
		case "domain":
			c.search, haveSearch = []string{words[0]}, true
		case "search":
			c.search, haveSearch = words, true
		case "options":
			c.parse_options(string(rest))
		}
		return true
	})
	if len(c.servers) == 0 {
		c.servers = []netip.AddrPort{netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), l.r.dnsPort)}
	}
	if v, ok := l.r.getenv("LOCALDOMAIN"); ok {
		// One line of domains. A space at its start stands for the root.
		v, _, _ = strings.Cut(v, "\n")
		c.search, haveSearch = strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == '\t' }), true
		if v != "" && (v[0] == ' ' || v[0] == '\t') {
			c.search = append([]string{""}, c.search...)
		}
	}
	if !haveSearch {
		if host, err := l.r.hostname(); err == nil {
			if _, domain, _ := strings.Cut(host, "."); domain != "" {
				c.search = []string{domain}
			}
		}
	}
	for i, d := range c.search {
		c.search[i] = strings.TrimSuffix(d, ".")
	}
	if v, ok := l.r.getenv("RES_OPTIONS"); ok {
		c.parse_options(v)
	}
	if c.noReload && !read_interrupted(err) {
		l.r.mu.Lock()
		l.r.fixedDNS = c
		l.r.mu.Unlock()
	}
	return c
}

// parse_nameserver parses the address of a server. An IPv6 address may have
// a scope; one that is not valid is left out.
func (l *name_lookup) parse_nameserver(s string) (netip.Addr, bool) {
	a, scope, kind := l.parse_literal(s)
	if kind == notLiteral {
		return a, false
	}
	if scope != 0 {
		a = a.WithZone(strconv.FormatUint(uint64(scope), 10))
	}
	return a, true
}

// parse_options applies the words of an "options" line. Words that it does
// not know do nothing here: they are for what this resolver does not do, or
// are always so.
func (c *dns_config) parse_options(text string) {
	for {
		text = strings.TrimLeft(text, " \t")
		if text == "" {
			return
		}
		// The value of an option may have spaces before it.
		value := ""
		word := text
		if i := strings.IndexAny(text, " \t"); i >= 0 {
			word = text[:i]
		}
		name, _, hasValue := strings.Cut(word, ":")
		if hasValue {
			value = text[len(name)+1:]
		}
		text = text[len(word):]

		switch name {
		case "ndots", "timeout", "attempts":
			if !hasValue {
				continue
			}
		}
		switch name {
		case "ndots":
			// Observed: a negative number counts by its last four bits.
			c.ndots = min(parse_c_int(value), maxNdots) & maxNdots
		case "timeout":
			c.timeout = min(parse_c_int(value), maxDNSTimeout)
		case "attempts":
			c.attempts = min(parse_c_int(value), maxDNSAttempts)
		case "rotate":
			c.rotate = true
		case "edns0":
			c.edns0 = true
		case "trust-ad":
			c.trustAD = true
		case "use-vc":
			c.useTCP = true
		case "single-request", "single-request-reopen":
			c.oneByOne = true
		case "no-aaaa":
			c.noAAAA = true
		case "no-reload":
			c.noReload = true
		}
	}
}

// parse_c_int is the number at the start of s as atoi(3) reads it: 0 without
// one, and the low 32 bits of the nearest long for one that is too large.
func parse_c_int(s string) int {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	end := 0
	if s != "" && (s[0] == '-' || s[0] == '+') {
		end = 1
	}
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	n, _ := strconv.ParseInt(s[:end], 10, 64) // the nearest one when out of range
	return int(int32(n))
}

/* --- gai.conf --------------------------------------------------------------------- */

// prefix_value is a line of a table of gai.conf(5): a value for the
// addresses with a prefix.
type prefix_value struct {
	prefix netip.Prefix
	value  int
}

// address_policy is the tables that sort addresses (RFC 6724, section 2.1),
// and the scopes of IPv4 addresses (section 3.2).
type address_policy struct {
	labels      []prefix_value
	precedences []prefix_value
	scopes      []prefix_value // of IPv4-mapped addresses
	reload      bool
}

// The defaults, as the comments in the gai.conf of a Linux distribution give
// them: the tables of RFC 6724, except that site-local, unique local and
// Teredo addresses have labels but no precedences of their own.
var (
	default_labels = []prefix_value{
		{netip.MustParsePrefix("::1/128"), 0},
		{netip.MustParsePrefix("::/0"), 1},
		{netip.MustParsePrefix("2002::/16"), 2},
		{netip.MustParsePrefix("::/96"), 3},
		{netip.MustParsePrefix("::ffff:0:0/96"), 4},
		{netip.MustParsePrefix("fec0::/10"), 5},
		{netip.MustParsePrefix("fc00::/7"), 6},
		{netip.MustParsePrefix("2001:0::/32"), 7},
	}
	default_precedences = []prefix_value{
		{netip.MustParsePrefix("::1/128"), 50},
		{netip.MustParsePrefix("::/0"), 40},
		{netip.MustParsePrefix("2002::/16"), 30},
		{netip.MustParsePrefix("::/96"), 20},
		{netip.MustParsePrefix("::ffff:0:0/96"), 10},
	}
	default_scopes = []prefix_value{
		{netip.MustParsePrefix("::ffff:169.254.0.0/112"), scopeLinkLocal},
		{netip.MustParsePrefix("::ffff:127.0.0.0/104"), scopeLinkLocal},
		{netip.MustParsePrefix("::ffff:0.0.0.0/96"), scopeGlobal},
	}
)

// file_identity tells whether a file changed.
type file_identity struct {
	dev, ino     uint64
	size         int64
	mtime, ctime unix.Timespec
}

func identify_file(path string) file_identity {
	var st unix.Stat_t
	if unix.Stat(path, &st) != nil {
		return file_identity{}
	}
	return file_identity{uint64(st.Dev), st.Ino, st.Size, st.Mtim, st.Ctim}
}

// address_policy returns what gai.conf says. A process reads the file once,
// and again after a change when the file says "reload yes".
func (l *name_lookup) address_policy() *address_policy {
	r := l.r
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.policy != nil && !r.policy.reload {
		return r.policy
	}
	id := identify_file(r.gaiPath)
	if r.policy != nil && id == r.policyFile {
		return r.policy
	}
	p := &address_policy{}
	err := l.each_line(r.gaiPath, func(line []byte, _ bool) bool {
		p.parse_line(before_comment(line))
		return true
	})
	// The lines of a kind replace all defaults of that kind.
	if p.labels == nil {
		p.labels = default_labels
	}
	if p.precedences == nil {
		p.precedences = default_precedences
	}
	if p.scopes == nil {
		p.scopes = default_scopes
	}
	if !read_interrupted(err) {
		r.policy, r.policyFile = p, id
	}
	return p
}

func (p *address_policy) parse_line(line []byte) {
	keyword, rest := next_field(line)
	arg, rest := next_field(rest)
	word, _ := next_field(rest)
	if string(keyword) == "reload" {
		p.reload = string(arg) == "yes"
		return
	}
	value, ok := parse_decimal(string(word), 1<<31-1)
	if !ok {
		return
	}
	switch string(keyword) {
	case "label":
		if prefix, ok := parse_policy_prefix(string(arg)); ok {
			p.labels = append(p.labels, prefix_value{prefix, value})
		}
	case "precedence":
		if prefix, ok := parse_policy_prefix(string(arg)); ok {
			p.precedences = append(p.precedences, prefix_value{prefix, value})
		}
	case "scopev4":
		if prefix, ok := parse_scope_prefix(string(arg)); ok {
			p.scopes = append(p.scopes, prefix_value{prefix, value})
		}
	}
}

// parse_decimal parses a decimal number up to max, which may have a plus sign.
func parse_decimal(s string, max uint64) (int, bool) {
	n, err := strconv.ParseUint(strings.TrimPrefix(s, "+"), 10, 64)
	return int(n), err == nil && n <= max
}

// parse_policy_prefix parses an IPv6 address with an optional length.
func parse_policy_prefix(s string) (netip.Prefix, bool) {
	text, length, given := strings.Cut(s, "/")
	a, ok := parse_strict_address(text)
	if !ok || !a.Is6() {
		return netip.Prefix{}, false
	}
	bits := 128
	if given {
		if bits, ok = parse_decimal(length, 128); !ok {
			return netip.Prefix{}, false
		}
	}
	return netip.PrefixFrom(a, bits).Masked(), true
}

// parse_scope_prefix parses the prefix of a scopev4 line: an IPv4-mapped IPv6
// address, or an IPv4 address, whose length is then for its 32 bits.
func parse_scope_prefix(s string) (netip.Prefix, bool) {
	text, length, given := strings.Cut(s, "/")
	if a, ok := parse_strict_address(text); ok && a.Is4() {
		bits := 32
		if given {
			if bits, ok = parse_decimal(length, 32); !ok {
				return netip.Prefix{}, false
			}
		}
		return netip.PrefixFrom(v4_mapped(a), 96+bits).Masked(), true
	}
	p, ok := parse_policy_prefix(s)
	return p, ok && p.Bits() >= 96 && p.Addr().Is4In6()
}

// value_for returns the value of the longest prefix that matches, or def.
func value_for(table []prefix_value, a netip.Addr, def int) int {
	best := -1
	for _, e := range table {
		// netip compares an IPv4-mapped address with IPv6 prefixes only when
		// it is one of 16 bytes, which a is.
		if e.prefix.Bits() > best && prefix_matches(e.prefix, a) {
			best, def = e.prefix.Bits(), e.value
		}
	}
	return def
}
