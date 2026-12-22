//go:build linux

// The DNS client of name resolution: a stub resolver (RFC 1034, section
// 5.3.1) with the message format of RFC 1035, section 4, and the search list
// and options of resolv.conf(5).

package vm

import (
	"encoding/binary"
	"math/rand/v2"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

/* --- names ------------------------------------------------------------------- */

const (
	maxDNSLabel = 63  // RFC 1035, section 2.3.4
	maxDNSName  = 253 // the text of a name of 255 bytes, without a final dot
)

// host_name_byte reports whether a name with c in it is asked for and
// accepted in an answer. RFC 952 and RFC 1123, section 2.1, have letters,
// digits, hyphens and dots; underscores are in use too.
func host_name_byte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		c == '-' || c == '_' || c == '.'
}

// is_host_name reports whether a name, without a final dot, may be the name
// of a host.
func is_host_name(name string) bool {
	if name == "" || name[0] == '-' {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !host_name_byte(name[i]) {
			return false
		}
	}
	return true
}

// append_dns_name appends a name in the format of RFC 1035, section 3.1. ok
// is false when a label or the name has a length that is not valid.
func append_dns_name(b []byte, name string) (_ []byte, ok bool) {
	if len(name) > maxDNSName {
		return b, false
	}
	for more := name != ""; more; {
		var label string
		label, name, more = strings.Cut(name, ".")
		if label == "" || len(label) > maxDNSLabel {
			return b, false
		}
		b = append(append(b, byte(len(label))), label...)
	}
	return append(b, 0), true
}

// read_dns_name reads a name at an offset of a message (RFC 1035, sections
// 3.1 and 4.1.4) and returns the offset after it. The name has no final dot;
// that of the root is ".". Bytes in a label that cannot be in the name of a
// host are written as \DDD (section 5.1), so that a dot in a label does not
// look like one between labels.
func read_dns_name(msg []byte, off int) (name string, next int, ok bool) {
	var b strings.Builder
	next = -1
	limit := off // a pointer is to an earlier place, so this ends
	for size := 0; ; {
		if off >= len(msg) {
			return "", 0, false
		}
		n := int(msg[off])
		switch n & 0xc0 {
		case 0x00:
			off++
			if n == 0 {
				if next < 0 {
					next = off
				}
				if b.Len() == 0 {
					return ".", next, true
				}
				return b.String(), next, true
			}
			if size += n + 1; size > maxDNSName+1 || off+n > len(msg) {
				return "", 0, false
			}
			if b.Len() > 0 {
				b.WriteByte('.')
			}
			for _, c := range msg[off : off+n] {
				if host_name_byte(c) && c != '.' {
					b.WriteByte(c)
				} else {
					b.Write([]byte{'\\', '0' + c/100, '0' + c/10%10, '0' + c%10})
				}
			}
			off += n
		case 0xc0:
			if off+2 > len(msg) {
				return "", 0, false
			}
			to := int(binary.BigEndian.Uint16(msg[off:]) & 0x3fff)
			if next < 0 {
				next = off + 2
			}
			if to >= limit {
				return "", 0, false
			}
			off, limit = to, to
		default:
			return "", 0, false
		}
	}
}

/* --- messages ------------------------------------------------------------------ */

const (
	dnsHeaderSize = 12
	dnsClassIN    = 1
	dnsFlagQR     = 1 << 15 // a response
	dnsFlagTC     = 1 << 9  // truncated
	dnsFlagRD     = 1 << 8  // recursion desired
	dnsFlagAD     = 1 << 5  // RFC 6840, section 5.7

	dnsTypeA     = 1
	dnsTypeCNAME = 5
	dnsTypePTR   = 12
	dnsTypeAAAA  = 28 // RFC 3596
	dnsTypeOPT   = 41 // RFC 6891

	// dnsUDPSize is the size of a response over UDP that is asked for with
	// EDNS: one that a path does not fragment.
	dnsUDPSize = 1232
)

// dns_outcome is what became of a question.
type dns_outcome int

const (
	dnsNoAnswer      dns_outcome = iota // no server answered in time
	dnsFound                            // the answer has what was asked for
	dnsNoName                           // the name does not exist
	dnsNoData                           // the name has no records of the type
	dnsUnusable                         // the answer has records, but none to use
	dnsBadQuestion                      // the servers do not take the question
	dnsServerFailure                    // the servers failed (SERVFAIL)
	dnsRefused                          // the servers do not answer (REFUSED, NOTIMP)
	dnsFailedForGood                    // a server failed over TCP
)

// unavailable reports whether the servers gave no answer about the name, so
// that asking another server, or asking later, can help.
func (o dns_outcome) unavailable() bool {
	return o == dnsNoAnswer || o == dnsServerFailure || o == dnsRefused
}

// eai is the error of getaddrinfo for an outcome.
func (o dns_outcome) eai() int {
	switch {
	case o.unavailable(), o == dnsFailedForGood:
		return EAI_AGAIN
	case o == dnsNoData:
		return EAI_NODATA
	}
	return EAI_NONAME
}

// dns_question is a question, and what became of it.
type dns_question struct {
	name  string // without a final dot
	qtype uint16

	id      uint16
	message []byte
	// done is set when a server answered the question, for better or worse.
	done    bool
	outcome dns_outcome

	// canonical is the name at the end of the aliases (CNAME) that start at
	// name, and aliases are those before it.
	canonical string
	aliases   []string
	addrs     []netip.Addr // of A and AAAA records
	target    string       // of the first PTR record
}

// prepare makes the message of q; it returns false when the name is too
// long.
func (q *dns_question) prepare(c *dns_config) bool {
	flags := uint16(dnsFlagRD)
	if c.trustAD {
		flags |= dnsFlagAD
	}
	additional := uint16(0)
	if c.edns0 {
		additional = 1
	}
	q.id = uint16(rand.Uint32())
	b := make([]byte, 0, dnsHeaderSize+len(q.name)+2+4+11)
	for _, v := range []uint16{q.id, flags, 1, 0, 0, additional} {
		b = binary.BigEndian.AppendUint16(b, v)
	}
	b, ok := append_dns_name(b, q.name)
	if !ok {
		return false
	}
	b = binary.BigEndian.AppendUint16(b, q.qtype)
	b = binary.BigEndian.AppendUint16(b, dnsClassIN)
	if c.edns0 {
		// RFC 6891, section 6.1.2: the root, OPT, the size, no flags, no
		// options.
		b = append(b, 0)
		b = binary.BigEndian.AppendUint16(b, dnsTypeOPT)
		b = binary.BigEndian.AppendUint16(b, dnsUDPSize)
		b = append(b, 0, 0, 0, 0, 0, 0)
	}
	q.message = b
	return true
}

// answered_by reports whether msg is a response to q: with its id and its
// question, so that a response that is late or that was made up is not
// taken for it.
func (q *dns_question) answered_by(msg []byte) bool {
	if len(msg) < dnsHeaderSize || binary.BigEndian.Uint16(msg) != q.id ||
		binary.BigEndian.Uint16(msg[2:])&dnsFlagQR == 0 || binary.BigEndian.Uint16(msg[4:]) != 1 {
		return false
	}
	// The name cannot be a compressed one, as no name is before it. The case
	// of its letters does not count.
	question, _ := append_dns_name(nil, q.name)
	question = binary.BigEndian.AppendUint16(question, q.qtype)
	question = binary.BigEndian.AppendUint16(question, dnsClassIN)
	end := dnsHeaderSize + len(question)
	return end <= len(msg) && equal_fold(msg[dnsHeaderSize:end], string(question))
}

// take reads the response msg, which answers q.
func (q *dns_question) take(msg []byte) {
	// RFC 1035, section 4.1.1.
	const (
		noError  = 0
		servFail = 2
		nxDomain = 3
		notImp   = 4
		refused  = 5
	)
	switch rcode := msg[3] & 0x0f; rcode {
	case noError:
	case nxDomain:
		q.done, q.outcome = true, dnsNoName
		return
	case servFail:
		q.outcome = dnsServerFailure
		return
	case notImp, refused:
		q.outcome = dnsRefused
		return
	default:
		q.done, q.outcome = true, dnsBadQuestion
		return
	}
	count := int(binary.BigEndian.Uint16(msg[6:]))
	if count == 0 {
		q.done, q.outcome = true, dnsNoData
		return
	}

	// The records by their owners, whose case does not count. When one of
	// them is cut off or missing, no part of the answer is used.
	q.done, q.outcome = true, dnsUnusable
	aliasOf := map[string]string{}
	addrs := map[string][]netip.Addr{}
	targets := map[string]string{}
	asked, off, _ := read_dns_name(msg, dnsHeaderSize)
	off += 4
	for ; count > 0; count-- {
		owner, next, ok := read_dns_name(msg, off)
		if !ok || next+10 > len(msg) {
			return
		}
		rtype := binary.BigEndian.Uint16(msg[next:])
		class := binary.BigEndian.Uint16(msg[next+2:])
		size := int(binary.BigEndian.Uint16(msg[next+8:]))
		data := next + 10
		if off = data + size; off > len(msg) {
			return
		}
		if class != dnsClassIN {
			continue
		}
		owner = strings.ToLower(owner)
		switch {
		case rtype == dnsTypeCNAME || rtype == q.qtype && rtype == dnsTypePTR:
			name, end, ok := read_dns_name(msg, data)
			if !ok || end != off {
				return
			}
			m := aliasOf
			if rtype == dnsTypePTR {
				m = targets
			}
			if _, known := m[owner]; !known {
				m[owner] = name
			}
		case rtype == q.qtype && (rtype == dnsTypeA && size == 4 || rtype == dnsTypeAAAA && size == 16):
			a, _ := netip.AddrFromSlice(msg[data:off])
			addrs[owner] = append(addrs[owner], a)
		}
	}

	// Follow the aliases. A name that no host can have is not told. The case
	// of the letters is that of the response.
	q.canonical, q.aliases = asked, nil
	owner := strings.ToLower(asked)
	for range len(aliasOf) {
		name, ok := aliasOf[owner]
		if !ok {
			break
		}
		if name == "." || is_host_name(name) {
			q.aliases = append(q.aliases, q.canonical)
			q.canonical = name
		}
		owner = strings.ToLower(name)
	}
	if _, more := aliasOf[owner]; more {
		return // a loop
	}
	if q.addrs = addrs[owner]; len(q.addrs) > 0 {
		q.outcome = dnsFound
	}
	if name, ok := targets[owner]; ok && (name == "." || is_host_name(name)) {
		q.target, q.outcome = name, dnsFound
	}
}

/* --- asking the servers ----------------------------------------------------------- */

// dns_ask asks the servers of c in turn until every question is answered. It
// returns false when the interpreter stops the lookup.
func (l *name_lookup) dns_ask(c *dns_config, questions ...*dns_question) bool {
	sockets := dns_sockets{}
	defer sockets.close()
	first := 0
	if c.rotate {
		first = int(l.r.rotation.Add(1)-1) % len(c.servers)
	}
	for range c.attempts {
		for i := range c.servers {
			var open []*dns_question
			for _, q := range questions {
				if !q.done {
					open = append(open, q)
				}
			}
			if len(open) == 0 {
				return true
			}
			server := c.servers[(first+i)%len(c.servers)]
			if !l.dns_ask_server(c, server, sockets, open) {
				return false
			}
		}
	}
	return true
}

// dns_sockets are the UDP sockets of a lookup: one for each server, or for
// each server and question when the questions are asked one by one (question
// is nil otherwise). They stay open until the lookup ends, so that a response
// that needs longer than the timeout counts in the next attempt.
type dns_sockets map[dns_socket_key]int

type dns_socket_key struct {
	server   netip.AddrPort
	question *dns_question
}

func (s dns_sockets) close() {
	for _, fd := range s {
		unix.Close(fd)
	}
}

// forget closes a socket after an error.
func (s dns_sockets) forget(key dns_socket_key) {
	unix.Close(s[key])
	delete(s, key)
}

// dns_ask_server asks one server: over UDP, all questions at once unless an
// option says one by one, and over TCP when a response is truncated or an
// option says so (RFC 7766).
func (l *name_lookup) dns_ask_server(c *dns_config, server netip.AddrPort, sockets dns_sockets, questions []*dns_question) bool {
	timeout := time.Duration(max(c.timeout, 1)) * time.Second
	if !c.useTCP {
		if c.oneByOne {
			for i, q := range questions {
				if !l.dns_ask_udp(sockets, dns_socket_key{server, q}, questions[i:i+1], timeout) {
					return false
				}
			}
		} else if !l.dns_ask_udp(sockets, dns_socket_key{server, nil}, questions, timeout) {
			return false
		}
	}
	for _, q := range questions {
		if c.useTCP || q.outcome == dnsTruncated {
			q.outcome = dnsNoAnswer
			if !l.dns_ask_tcp(server, q, timeout) {
				return false
			}
		}
	}
	return true
}

// dnsTruncated is the outcome over UDP when TCP has to be used. It does not
// leave dns_ask_server.
const dnsTruncated dns_outcome = -1

// wait waits for an event of a socket until a deadline. more is false when
// the interpreter stops the lookup, and ready is false after the deadline.
func (l *name_lookup) wait(fd int, events int16, deadline time.Time) (ready, more bool) {
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return false, !l.stop.interrupted()
		}
		fds := []unix.PollFd{{Fd: int32(fd), Events: events}}
		errno := l.ts.errno
		n := poll_intr(l.ts, l.stop, fds, int(left/time.Millisecond)+1)
		failed := l.ts.errno
		l.ts.errno = errno
		switch {
		case n > 0:
			return true, true
		case n < 0 && l.stop.interrupted():
			return false, false
		case n < 0 && failed != int(unix.EINTR):
			return false, true
		}
	}
}

// dns_socket opens a socket to a server. The connection of a TCP socket may
// still be in progress.
func dns_socket(server netip.AddrPort, socktype int) (int, error) {
	family := unix.AF_INET6
	if server.Addr().Is4() {
		family = unix.AF_INET
	}
	fd, err := unix.Socket(family, socktype|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, 0)
	if err != nil {
		return -1, err
	}
	err = unix.Connect(fd, unix_sockaddr(server.Addr(), 0, server.Port()))
	if err != nil && err != unix.EINPROGRESS && err != unix.EINTR {
		unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

// dns_ask_udp sends questions to a server and waits for the responses. It
// returns false when the interpreter stops the lookup.
func (l *name_lookup) dns_ask_udp(sockets dns_sockets, key dns_socket_key, questions []*dns_question, timeout time.Duration) bool {
	open := make([]*dns_question, len(questions))
	copy(open, questions)
	for _, q := range open {
		q.outcome = dnsNoAnswer
	}
	fd, known := sockets[key]
	if !known {
		var err error
		if fd, err = dns_socket(key.server, unix.SOCK_DGRAM); err != nil {
			return true
		}
		sockets[key] = fd
	}
	deadline := time.Now().Add(timeout)
	for _, q := range open {
		if _, err := unix.Write(fd, q.message); err != nil && err != unix.EAGAIN && err != unix.EINTR {
			sockets.forget(key)
			return true // as when nothing listens there
		}
	}
	buf := make([]byte, 4096)
	for len(open) > 0 {
		ready, more := l.wait(fd, unix.POLLIN, deadline)
		if !ready {
			return more
		}
		n, _, flags, _, err := unix.Recvmsg(fd, buf, nil, 0)
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err != nil {
			sockets.forget(key)
			return true // nothing listens there
		}
		msg := buf[:n]
		for i, q := range open {
			if !q.answered_by(msg) {
				continue
			}
			if flags&unix.MSG_TRUNC != 0 || binary.BigEndian.Uint16(msg[2:])&dnsFlagTC != 0 {
				q.outcome = dnsTruncated
			} else {
				q.take(msg)
			}
			open = append(open[:i], open[i+1:]...)
			break
		}
	}
	return true
}

// dns_ask_tcp asks a server a question over TCP: each message has its length
// before it (RFC 1035, section 4.2.2).
func (l *name_lookup) dns_ask_tcp(server netip.AddrPort, q *dns_question, timeout time.Duration) bool {
	fd, err := dns_socket(server, unix.SOCK_STREAM)
	if err != nil {
		return true
	}
	defer unix.Close(fd)
	deadline := time.Now().Add(timeout)
	out := binary.BigEndian.AppendUint16(nil, uint16(len(q.message)))
	out = append(out, q.message...)
	for len(out) > 0 {
		ready, more := l.wait(fd, unix.POLLOUT, deadline)
		if !ready {
			return more
		}
		n, err := unix.SendmsgN(fd, out, nil, nil, unix.MSG_NOSIGNAL)
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err != nil {
			return true
		}
		out = out[n:]
	}
	in := make([]byte, 0, 2+4096)
	for {
		want := 2
		if len(in) >= 2 {
			want += int(binary.BigEndian.Uint16(in))
		}
		if len(in) >= 2 && len(in) >= want {
			if msg := in[2:want]; q.answered_by(msg) {
				q.take(msg)
				// Observed: over TCP every response counts, and no other
				// server is asked.
				q.done = true
				switch q.outcome {
				case dnsServerFailure:
					q.outcome = dnsFailedForGood
				case dnsRefused:
					q.outcome = dnsBadQuestion
				}
			}
			return true
		}
		ready, more := l.wait(fd, unix.POLLIN, deadline)
		if !ready {
			return more
		}
		if cap(in) < want {
			in = append(make([]byte, 0, want), in...)
		}
		n, err := unix.Read(fd, in[len(in):want])
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err != nil || n <= 0 {
			return true
		}
		in = in[:len(in)+n]
	}
}

/* --- lookups --------------------------------------------------------------------------- */

// dns_answer is what the servers say about the addresses of one name.
type dns_answer struct {
	outcome dns_outcome
	host    host_entry
}

// dns_addresses asks for the addresses of a name, given in full and without
// a final dot. more is false when the interpreter stops the lookup.
func (l *name_lookup) dns_addresses(c *dns_config, name string, family int) (ans dns_answer, more bool) {
	var questions []*dns_question
	if family != unix.AF_INET6 || c.noAAAA {
		// With the option no-aaaa this tells whether the name exists.
		questions = append(questions, &dns_question{name: name, qtype: dnsTypeA})
	}
	if family != unix.AF_INET && !c.noAAAA {
		questions = append(questions, &dns_question{name: name, qtype: dnsTypeAAAA})
	}
	for _, q := range questions {
		if !q.prepare(c) {
			return dns_answer{outcome: dnsBadQuestion}, true
		}
	}
	if !l.dns_ask(c, questions...) {
		return ans, false
	}

	if family == unix.AF_INET6 && c.noAAAA && questions[0].outcome == dnsFound {
		return dns_answer{outcome: dnsNoData}, true
	}
	first := questions[0].outcome
	ans.outcome = first
	if first == dnsNoAnswer || first.unavailable() && c.oneByOne {
		return ans, true // the second question does not count then
	}
	for _, q := range questions {
		if q.outcome == dnsFound {
			if len(ans.host.addrs) == 0 {
				ans.host.name, ans.host.aliases = q.canonical, q.aliases
			}
			ans.host.addrs = append(ans.host.addrs, q.addrs...)
		}
	}
	if len(ans.host.addrs) > 0 {
		ans.outcome = dnsFound
		return ans, true
	}
	// The more telling one of two answers without addresses.
	if len(questions) == 2 {
		switch second := questions[1].outcome; {
		case first == dnsUnusable || second == dnsUnusable:
			ans.outcome = dnsUnusable
		case (first == dnsNoData || first.unavailable()) && !second.unavailable():
			ans.outcome = second
		}
	}
	return ans, true
}

// dns_by_name looks a host up in the DNS, with the search list of
// resolv.conf(5): a name with at least ndots dots is first tried as it is,
// and any other name at the end. A name that ends in a dot is complete.
func (l *name_lookup) dns_by_name(name string, family int, plain bool) lookup_result {
	complete := strings.HasSuffix(name, ".")
	name = strings.TrimSuffix(name, ".")
	if !is_host_name(name) {
		return lookup_failure(statusNotFound, EAI_NONAME)
	}
	c := l.dns_settings()

	var (
		asked        bool        // the name was asked for as it is
		first        dns_outcome // that of the name as it is, when tried first
		last         dns_outcome = dnsNoName
		noData, fail bool        // for the names of the search list
	)
	// try asks for one name. It returns false when the search is over, with
	// the result.
	try := func(name string) (lookup_result, bool) {
		ans, more := l.dns_addresses(c, name, family)
		if !more {
			return lookup_interrupted(), false
		}
		last = ans.outcome
		switch ans.outcome {
		case dnsFound:
			return lookup_result{status: statusSuccess, host: ans.host}, false
		case dnsUnusable:
			status, eai := statusTryAgain, EAI_NONAME
			if plain {
				eai = EAI_NODATA
			}
			if family == unix.AF_UNSPEC {
				status = statusNotFound
			}
			return lookup_failure(status, eai), false
		}
		return lookup_result{}, true
	}

	asIsFirst := complete || strings.Count(name, ".") >= c.ndots
	if asIsFirst {
		if res, more := try(name); !more {
			return res
		}
		asked, first = true, last
	}
	if !complete {
		for _, domain := range c.search {
			full := name + "." + domain
			if domain == "" {
				asked, full = true, name // the root
			}
			if res, more := try(full); !more {
				return res
			}
			noData = noData || last == dnsNoData
			fail = fail || last == dnsServerFailure || last == dnsFailedForGood
			if last == dnsNoAnswer || last == dnsRefused || last == dnsBadQuestion {
				// The servers do not answer such questions now: no more of
				// the list.
				break
			}
		}
		if !asked {
			if res, more := try(name); !more {
				return res
			}
		}
	}

	// Nothing was found. The error is that of the name as it is when it was
	// tried first; else a name of the search list that exists counts more
	// than a server that failed, and that more than the last outcome.
	worst := last
	switch {
	case asIsFirst:
		worst = first
	case noData:
		worst = dnsNoData
	case fail:
		worst = dnsServerFailure
	}
	status := statusNotFound
	if last.unavailable() {
		status = statusUnavailable
	}
	eai := worst.eai()
	if plain && eai == EAI_AGAIN && !last.unavailable() {
		eai = EAI_NONAME // gethostbyname takes the last outcome into account
	}
	return lookup_failure(status, eai)
}

// reverse_dns_name is the name in the DNS for an address (RFC 1035, section
// 3.5; RFC 3596, section 2.5).
func reverse_dns_name(a netip.Addr) string {
	const digits = "0123456789abcdef"
	var b []byte
	if a.Is4() {
		v := a.As4()
		return netip.AddrFrom4([4]byte{v[3], v[2], v[1], v[0]}).String() + ".in-addr.arpa"
	}
	v := a.As16()
	for i := len(v) - 1; i >= 0; i-- {
		b = append(b, digits[v[i]&0xf], '.', digits[v[i]>>4], '.')
	}
	return string(b) + "ip6.arpa"
}

// dns_by_address looks the name of an address up in the DNS. An IPv6 address
// that embeds an IPv4 address is looked up as that one, and the result has
// that address.
func (l *name_lookup) dns_by_address(a netip.Addr) lookup_result {
	if a.Is6() {
		v := a.As16()
		switch {
		case a.IsUnspecified():
			return lookup_failure(statusNotFound, EAI_NONAME)
		case a.Is4In6():
			a = a.Unmap()
		case [12]byte(v[:12]) == ([12]byte{}) && !a.IsLoopback():
			a = netip.AddrFrom4([4]byte(v[12:]))
		}
	}
	c := l.dns_settings()
	q := &dns_question{name: reverse_dns_name(a), qtype: dnsTypePTR}
	if !q.prepare(c) {
		return lookup_failure(statusNotFound, EAI_NONAME)
	}
	if !l.dns_ask(c, q) {
		return lookup_interrupted()
	}
	if q.outcome == dnsFound {
		return lookup_result{status: statusSuccess, host: host_entry{name: q.target, addrs: []netip.Addr{a}}}
	}
	// Unlike for a name, a failure of the servers has the status "not found"
	// here, with the error of a temporary failure.
	res := lookup_failure(statusNotFound, q.outcome.eai())
	switch q.outcome {
	case dnsBadQuestion:
		res.herr = NO_RECOVERY
	case dnsUnusable:
		res.status, res.herr = statusUnavailable, 0
	}
	return res
}
