//go:build darwin || linux

// The linux password database of pwdmodule.go: /etc/passwd, read as
// glibc's files source of NSS reads it. orochi: the other sources of
// nsswitch.conf (systemd, sss, ...) are left out, so entries that only
// they would provide are missing, and getpw*_r never block on a network
// service.

package vm

import (
	"os"
	"strconv"
	"strings"
)

// parsePasswdLine parses one line of /etc/passwd into an entry: the
// seven colon-separated fields name, passwd, uid, gid, gecos, dir and
// shell. Lines that do not parse (empty lines, comments, bad ids, too
// few fields) have ok false, as nss_files skips them.
func parsePasswdLine(line string) (entry pwdEntry, ok bool) {
	line = strings.TrimLeft(line, " \t\v\f\r")
	if line == "" || line[0] == '#' {
		return pwdEntry{}, false
	}
	fields := strings.SplitN(line, ":", 7)
	if len(fields) < 7 {
		return pwdEntry{}, false
	}
	uid, err := strconv.ParseUint(fields[2], 10, 32)
	if err != nil {
		return pwdEntry{}, false
	}
	gid, err := strconv.ParseUint(fields[3], 10, 32)
	if err != nil {
		return pwdEntry{}, false
	}
	return pwdEntry{
		pwName:   fields[0],
		pwPasswd: fields[1],
		pwUid:    uint32(uid),
		pwGid:    uint32(gid),
		pwGecos:  fields[4],
		pwDir:    fields[5],
		pwShell:  fields[6],
	}, true
}

// readPasswdEntries returns every entry of /etc/passwd.
func readPasswdEntries() []*pwdEntry {
	data, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return nil
	}
	var entries []*pwdEntry
	for _, line := range strings.Split(string(data), "\n") {
		if entry, ok := parsePasswdLine(line); ok {
			entries = append(entries, &entry)
		}
	}
	return entries
}

// posix_getpwuid_r is nss_files's getpwuid_r: the first entry of
// /etc/passwd whose uid is uid, with found false when there is none.
func posix_getpwuid_r(uid uint32) (p *pwdEntry, found bool) {
	for _, entry := range readPasswdEntries() {
		if entry.pwUid == uid {
			return entry, true
		}
	}
	return nil, false
}

// posix_getpwnam_r is nss_files's getpwnam_r: the first entry of
// /etc/passwd whose name is name, with found false when there is none.
func posix_getpwnam_r(name string) (p *pwdEntry, found bool) {
	for _, entry := range readPasswdEntries() {
		if entry.pwName == name {
			return entry, true
		}
	}
	return nil, false
}

// posix_getpwent_all is the getpwent iteration over /etc/passwd: every
// entry in the file's order.
func posix_getpwent_all() []*pwdEntry {
	return readPasswdEntries()
}
