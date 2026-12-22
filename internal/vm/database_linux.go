//go:build linux

// The databases of nsswitch.conf(5) other than hosts: which source answers a
// lookup, and the readers of passwd(5), group(5), services(5) and
// protocols(5). What the manual pages leave open follows from experiments
// with the C library.
//
// orochi: the sources are files and, for passwd and group, compat. The
// others are modules of the C library that a program loads (systemd, sss,
// ldap, db, ...). There is no C library here, so they are unavailable, as
// one that is not installed is, and what only they know is not found.

package vm

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
	"time"
)

/* --- sources ------------------------------------------------------------------ */

// sources_of returns the sources of a database (database_sources), and
// remembers them until nsswitch.conf changes. A change within the resolution
// of the file's times would go unseen, so a file that changed in the last
// seconds is read again. ok is false when the file is not valid.
func (l *name_lookup) sources_of(database string, defaults ...string) (sources []name_source, ok bool) {
	r := l.r
	id := identify_file(r.nsswitchPath)
	r.mu.Lock()
	if r.sourcesFile != id {
		r.sources, r.sourcesFile = nil, id
	}
	sources, ok = r.sources[database]
	r.mu.Unlock()
	if ok {
		return sources, true
	}
	sources, errno := l.database_sources(database, defaults...)
	age := time.Since(time.Unix(id.ctime.Unix()))
	if errno == 0 && age > 2*time.Second && !l.stop.interrupted() && identify_file(r.nsswitchPath) == id {
		r.mu.Lock()
		if r.sourcesFile == id {
			if r.sources == nil {
				r.sources = map[string][]name_source{}
			}
			r.sources[database] = sources
		}
		r.mu.Unlock()
	}
	return sources, errno == 0
}

// find_entry asks the sources of a database for one entry. ask returns
// false for a source that does not exist here, and nil with the status of a
// source that does not have the entry. merge joins the entries of two
// sources for the action merge; it is nil for a database that has none, in
// which such a lookup fails.
func find_entry[E any](l *name_lookup, database string, merge func(a, b *E) *E, ask func(source string) (*E, service_status, bool)) *E {
	sources, ok := l.sources_of(database, "files")
	if !ok {
		return nil
	}
	var found *E
	merging := false // found waits for what the next source has
	for _, s := range sources {
		e, status, exists := ask(s.name)
		if !exists {
			if s.actions[statusUnavailable] != actionContinue {
				break
			}
			continue
		}
		switch {
		case merging && status == statusSuccess:
			found = merge(found, e)
		case merging:
			status = statusSuccess
		default:
			found = e
		}
		merging = false
		switch s.actions[status] {
		case actionReturn:
			return found
		case actionMerge:
			if status == statusSuccess {
				if merge == nil {
					return nil
				}
				merging = true
			}
		}
	}
	return found
}

// list_entries calls list for the sources of a database whose entries make
// up its list, one after the other. list returns the status at the end of a
// source.
//
// A source is opened, which succeeds when it exists, and the action for this
// says whether its entries count: with [SUCCESS=continue] the list goes on
// with the next source, if there is one.
func list_entries(l *name_lookup, database string, exists func(source string) bool, list func(source string) service_status) {
	sources, ok := l.sources_of(database, "files")
	if !ok {
		return
	}
	for i, s := range sources {
		if !exists(s.name) {
			if s.actions[statusUnavailable] != actionContinue {
				return
			}
			continue
		}
		if s.actions[statusSuccess] == actionContinue && i+1 < len(sources) {
			continue
		}
		if s.actions[list(s.name)] == actionReturn {
			return
		}
	}
}

// has_files reports whether the lookups in a database get to the source
// files, for the databases that no other source here has.
func (l *name_lookup) has_files(database string) bool {
	yes := true
	return find_entry(l, database, nil, func(source string) (*bool, service_status, bool) {
		return &yes, statusSuccess, source == "files"
	}) != nil
}

/* --- numbers -------------------------------------------------------------------- */

// parse_id parses a user, group or protocol number: decimal, of 32 bits.
// Spaces and a plus sign may precede it, and a minus sign may precede 0.
func parse_id(text []byte) (uint32, bool) {
	s := strings.TrimLeft(string(text), " \t\n\v\f\r")
	s, negative := strings.CutPrefix(s, "-")
	n, err := strconv.ParseUint(strings.TrimPrefix(s, "+"), 10, 32)
	if negative && (n != 0 || strings.HasPrefix(s, "+")) {
		return 0, false
	}
	return uint32(n), err == nil
}

/* --- passwd and group ------------------------------------------------------------- */

// account is what the lines of passwd(5) and group(5) have in common.
type account struct {
	name string
	id   uint32
	// nis is set for a line that includes or excludes entries of NIS: its
	// name starts with '+' or '-'. The source files lists such a line, but
	// no lookup finds it.
	nis bool
}

// split_account cuts a line of passwd(5) or group(5) into n fields, the last
// of which may have colons. It returns nil for an empty line and a comment,
// and one field for a line for NIS that has only a name: "+", "-user:".
func split_account(line []byte, n int) (fields [][]byte, nis bool) {
	if i := bytes.IndexByte(line, 0); i >= 0 {
		line = line[:i] // a NUL ends a string
	}
	for len(line) > 0 && is_space(line[0]) {
		line = line[1:]
	}
	if len(line) == 0 || line[0] == '#' {
		return nil, false
	}
	fields = bytes.SplitN(line, []byte(":"), n)
	nis = line[0] == '+' || line[0] == '-'
	if nis && len(fields) == 2 && len(fields[1]) == 0 {
		fields = fields[:1]
	}
	return fields, nis
}

// account_id parses the number in field i. In a line for NIS an empty one is
// 0, if there is another field after it.
func account_id(fields [][]byte, i int, nis bool) (uint32, bool) {
	if i >= len(fields) {
		return 0, false
	}
	if nis && len(fields[i]) == 0 && i+1 < len(fields) {
		return 0, true
	}
	return parse_id(fields[i])
}

// parse_passwd_line parses a line of passwd(5):
//
//	name:password:UID:GID:GECOS:directory:shell
//
// The fields after the GID may be missing. ok is false for a line that is
// none.
func parse_passwd_line(line []byte) (p *pwdEntry, a account, ok bool) {
	f, nis := split_account(line, 7)
	if f == nil {
		return nil, a, false
	}
	p = &pwdEntry{pwName: string(f[0])}
	if nis && len(f) == 1 {
		p.pwNameOnly = true
		return p, account{name: p.pwName, nis: true}, true
	}
	uid, ok1 := account_id(f, 2, nis)
	gid, ok2 := account_id(f, 3, nis)
	if !ok1 || !ok2 {
		return nil, a, false
	}
	p.pwPasswd, p.pwUid, p.pwGid = string(f[1]), uid, gid
	for i, s := range []*string{&p.pwGecos, &p.pwDir, &p.pwShell} {
		if 4+i < len(f) {
			*s = string(f[4+i])
		}
	}
	return p, account{p.pwName, uid, nis}, true
}

// parse_group_line parses a line of group(5):
//
//	name:password:GID:user,user...
//
// The users may be missing. Spaces before a user and empty names do not
// count.
func parse_group_line(line []byte) (g *grpEntry, a account, ok bool) {
	f, nis := split_account(line, 4)
	if f == nil {
		return nil, a, false
	}
	g = &grpEntry{grName: string(f[0])}
	if nis && len(f) == 1 {
		g.grNameOnly = true
		return g, account{name: g.grName, nis: true}, true
	}
	gid, ok := account_id(f, 2, nis)
	if !ok {
		return nil, a, false
	}
	g.grPasswd, g.grGid = string(f[1]), gid
	if len(f) == 4 {
		for _, user := range bytes.Split(f[3], []byte(",")) {
			if user = bytes.TrimLeft(user, " \t\n\v\f\r"); len(user) != 0 {
				g.grMem = append(g.grMem, string(user))
			}
		}
	}
	return g, account{g.grName, gid, nis}, true
}

// merge_groups is the action merge of nsswitch.conf(5): the group with the
// members that both sources have for it, one after the other.
func merge_groups(a, b *grpEntry) *grpEntry {
	if a.grName != b.grName || a.grGid != b.grGid {
		return a
	}
	a.grMem = append(a.grMem, b.grMem...)
	return a
}

// account_database is the database of users or of groups.
type account_database[E any] struct {
	name  string
	path  func(r *resolver) string
	parse func(line []byte) (*E, account, bool)
	merge func(a, b *E) *E
	// idStops tells whether a line "+name" of the source compat ends a
	// lookup by number, as "+" does.
	idStops bool
	// netgroupStops tells the same of a line "+@netgroup" and the list.
	netgroupStops bool
}

var passwd_database = account_database[pwdEntry]{
	name: "passwd", path: func(r *resolver) string { return r.passwdPath },
	parse: parse_passwd_line, idStops: true, netgroupStops: true,
}

var group_database = account_database[grpEntry]{
	name: "group", path: func(r *resolver) string { return r.groupPath },
	parse: parse_group_line, merge: merge_groups,
}

// account_verdict is what a line means to a search.
type account_verdict int

const (
	verdictSkip account_verdict = iota
	verdictTake
	verdictAbsent      // there is no such entry in the source
	verdictUnavailable // the source would have to ask NIS
)

// may_have_name reports whether a line of passwd(5) or group(5) can matter to
// a lookup of a name: it starts with the name, or it is for NIS.
func may_have_name(line []byte, name string) bool {
	line = bytes.TrimLeft(line, " \t\n\v\f\r")
	return len(line) > 0 && (line[0] == '+' || line[0] == '-' || bytes.HasPrefix(line, []byte(name)))
}

// may_have_id reports the same for a lookup of a number, the third field.
func may_have_id(line []byte, id uint32) bool {
	line = bytes.TrimLeft(line, " \t\n\v\f\r")
	if len(line) > 0 && (line[0] == '+' || line[0] == '-') {
		return true
	}
	if i := bytes.IndexByte(line, 0); i >= 0 {
		line = line[:i]
	}
	_, rest, _ := bytes.Cut(line, []byte(":"))
	_, rest, _ = bytes.Cut(rest, []byte(":"))
	number, _, _ := bytes.Cut(rest, []byte(":"))
	n, ok := parse_id(number)
	return ok && n == id
}

// scan reads the file of the database until judge decides on a line. It
// parses only the lines that may matter. A file that cannot be read is an
// unavailable source.
func (d *account_database[E]) scan(l *name_lookup, may func(line []byte) bool, judge func(e *E, a account) account_verdict) (found *E, status service_status) {
	status = statusNotFound
	err := l.each_line(d.path(l.r), func(line []byte, _ bool) bool {
		if !may(line) {
			return true
		}
		e, a, ok := d.parse(line)
		if !ok {
			return true
		}
		switch judge(e, a) {
		case verdictSkip:
			return true
		case verdictTake:
			found, status = e, statusSuccess
		case verdictUnavailable:
			status = statusUnavailable
		}
		return false
	})
	if err != nil && found == nil {
		status = statusUnavailable
	}
	return found, status
}

func (d *account_database[E]) exists(source string) bool {
	return source == "files" || source == "compat"
}

// by_name finds the first entry of a name.
//
// The source compat reads "-name" as the end of the search for that name.
// For "+name" and "+" it would ask the source of passwd_compat or
// group_compat, NIS unless the file says otherwise, which is unavailable.
// There are no netgroups without NIS either, so that lines with an '@' say
// nothing about a name.
func (d *account_database[E]) by_name(l *name_lookup, name string) *E {
	return find_entry(l, d.name, d.merge, func(source string) (*E, service_status, bool) {
		if !d.exists(source) {
			return nil, statusUnavailable, false
		}
		may := func(line []byte) bool { return may_have_name(line, name) }
		e, status := d.scan(l, may, func(e *E, a account) account_verdict {
			switch {
			case !a.nis:
				if a.name == name {
					return verdictTake
				}
			case source == "files":
			case a.name == "+", a.name[0] == '+' && a.name[1:] == name:
				return verdictUnavailable
			case a.name[1:] == name && name != "":
				return verdictAbsent
			}
			return verdictSkip
		})
		return e, status, true
	})
}

// by_id finds the first entry of a number.
func (d *account_database[E]) by_id(l *name_lookup, id uint32) *E {
	return find_entry(l, d.name, d.merge, func(source string) (*E, service_status, bool) {
		if !d.exists(source) {
			return nil, statusUnavailable, false
		}
		may := func(line []byte) bool { return may_have_id(line, id) }
		e, status := d.scan(l, may, func(e *E, a account) account_verdict {
			switch {
			case !a.nis:
				if a.id == id {
					return verdictTake
				}
			case source == "compat" && a.name[0] == '+' && (a.name == "+" || d.idStops):
				return verdictUnavailable
			}
			return verdictSkip
		})
		return e, status, true
	})
}

// ends_list reports whether a line for NIS ends the list of the source
// compat.
func (d *account_database[E]) ends_list(a account) bool {
	return a.name[0] == '+' && (d.netgroupStops || !strings.HasPrefix(a.name, "+@"))
}

// all returns the entries in the order of the sources and of the files,
// duplicates included.
func (d *account_database[E]) all(l *name_lookup) (out []*E) {
	list_entries(l, d.name, d.exists, func(source string) service_status {
		_, status := d.scan(l, func([]byte) bool { return true }, func(e *E, a account) account_verdict {
			switch {
			case !a.nis || source == "files":
				out = append(out, e)
			case d.ends_list(a):
				return verdictUnavailable
			}
			return verdictSkip
		})
		return status
	})
	return out
}

// group_list is getgrouplist(3) and the list of initgroups(3): base, then the
// numbers of the groups that have the user as a member, in the order of the
// file. Lines with the same number each count, but a source adds nothing that
// base or the sources before it have.
//
// The sources are those of the line initgroups of nsswitch.conf(5). Without
// one they are those of group, and then a source that succeeds does not end
// the list. Observed: a source succeeds also for a user who is in none of its
// groups, and unlike the other lookups this one reads the files when
// nsswitch.conf is not valid.
func (l *name_lookup) group_list(user string, base uint32) []uint32 {
	d := &group_database
	groups := []uint32{base}
	sources, ok := l.sources_of("initgroups")
	own := sources != nil
	if ok && !own {
		sources, ok = l.sources_of(d.name, "files")
	}
	if !ok {
		sources = []name_source{new_name_source("files")}
	}
	may := func(line []byte) bool { return bytes.IndexByte(line, '+') >= 0 || bytes.Contains(line, []byte(user)) }
	for _, s := range sources {
		if !d.exists(s.name) {
			if s.actions[statusUnavailable] == actionReturn {
				break
			}
			continue
		}
		known := len(groups)
		d.scan(l, may, func(g *grpEntry, a account) account_verdict {
			if s.name == "compat" && a.nis {
				if d.ends_list(a) {
					return verdictUnavailable
				}
				return verdictSkip
			}
			if slices.Contains(g.grMem, user) && !slices.Contains(groups[:known], g.grGid) {
				groups = append(groups, g.grGid)
			}
			return verdictSkip
		})
		if own && s.actions[statusSuccess] == actionReturn {
			break
		}
	}
	return groups
}

/* --- services and protocols --------------------------------------------------------- */

// service_line is a line of services(5): name port/protocol alias...
type service_line struct {
	name     []byte
	aliases  []byte // separated by spaces
	port     uint16
	protocol []byte // may be empty
}

// has reports whether a name is that of the service or one of its aliases.
func (s service_line) has(name string) bool {
	return string(s.name) == name || has_name(s.aliases, name)
}

// each_service calls f for the lines of services(5), until it returns false.
func (l *name_lookup) each_service(f func(s service_line) bool) {
	if !l.has_files("services") {
		return
	}
	l.each_line(l.r.servicesPath, func(line []byte, _ bool) bool {
		name, rest := next_field(before_comment(line))
		target, aliases := next_field(rest)
		// The protocol may be missing at the end of a line.
		number, protocol, given := bytes.Cut(target, []byte("/"))
		port, ok := parse_c_number(string(number))
		if len(name) == 0 || !ok || !given && len(aliases) != 0 {
			return true
		}
		return f(service_line{name, aliases, uint16(port), bytes.TrimLeft(protocol, "/")})
	})
}

// has_name reports whether a name is one of the words of names.
func has_name(names []byte, name string) bool {
	for {
		var word []byte
		if word, names = next_field(names); len(word) == 0 {
			return false
		}
		if string(word) == name {
			return true
		}
	}
}

// field_texts returns the words of names. Only the spaces of ASCII separate
// them.
func field_texts(names []byte) (out []string) {
	for {
		var word []byte
		if word, names = next_field(names); len(word) == 0 {
			return out
		}
		out = append(out, string(word))
	}
}

// find_service returns the first service that matches, nil without one. A
// protocol that is NULL stands for any.
func (l *name_lookup) find_service(protocol cstring, matches func(s service_line) bool) (found *servent) {
	l.each_service(func(s service_line) bool {
		if !protocol.isNULL() && string(s.protocol) != c_string(protocol.s) || !matches(s) {
			return true
		}
		found = &servent{s_name: string(s.name), s_port: int(htons(s.port)), s_proto: string(s.protocol)}
		found.s_aliases = field_texts(s.aliases)
		return false
	})
	return found
}

// find_protocol returns the first protocol of protocols(5) that has a name:
// name number alias...
func (l *name_lookup) find_protocol(name string) (found *protoent) {
	if !l.has_files("protocols") {
		return nil
	}
	l.each_line(l.r.protocolsPath, func(line []byte, _ bool) bool {
		first, rest := next_field(before_comment(line))
		number, aliases := next_field(rest)
		n, ok := parse_id(number)
		if len(first) == 0 || !ok || string(first) != name && !has_name(aliases, name) {
			return true
		}
		// The number is an int in C.
		found = &protoent{p_name: string(first), p_proto: int(int32(n))}
		found.p_aliases = field_texts(aliases)
		return false
	})
	return found
}

/* --- the functions of the C library ------------------------------------- */

func libc_getservbyname(ts *ThreadState, name string, proto cstring) *servent {
	name = c_string(name)
	return system_resolver.begin(ts).find_service(proto, func(s service_line) bool { return s.has(name) })
}

// libc_getservbyport takes the port in the byte order of the network.
func libc_getservbyport(ts *ThreadState, port int, proto cstring) *servent {
	want := ntohs(uint16(port))
	return system_resolver.begin(ts).find_service(proto, func(s service_line) bool { return s.port == want })
}

func libc_getprotobyname(ts *ThreadState, name string) *protoent {
	return system_resolver.begin(ts).find_protocol(c_string(name))
}
