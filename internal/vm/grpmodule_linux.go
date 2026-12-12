//go:build darwin || linux

// The linux group database of grpmodule.go: /etc/group, read as glibc's
// files source of NSS reads it. orochi: the other sources of
// nsswitch.conf (systemd, sss, ...) are left out, so entries that only
// they would provide are missing, and getgr*_r never block on a network
// service.

package vm

import (
	"os"
	"strconv"
	"strings"
)

// parseGroupLine parses one line of /etc/group into an entry: the four
// colon-separated fields name, passwd, gid and the comma-separated
// members. Lines that do not parse (empty lines, comments, bad ids, too
// few fields) have ok false, as nss_files skips them.
func parseGroupLine(line string) (entry grpEntry, ok bool) {
	line = strings.TrimLeft(line, " \t\v\f\r")
	if line == "" || line[0] == '#' {
		return grpEntry{}, false
	}
	fields := strings.SplitN(line, ":", 4)
	if len(fields) < 4 {
		return grpEntry{}, false
	}
	gid, err := strconv.ParseUint(fields[2], 10, 32)
	if err != nil {
		return grpEntry{}, false
	}
	entry = grpEntry{
		grName:   fields[0],
		grPasswd: fields[1],
		grGid:    uint32(gid),
	}
	// The members are comma-separated; nss_files drops empty fields.
	if fields[3] != "" {
		for _, member := range strings.Split(fields[3], ",") {
			if member != "" {
				entry.grMem = append(entry.grMem, member)
			}
		}
	}
	return entry, true
}

// readGroupEntries returns every entry of /etc/group.
func readGroupEntries() []*grpEntry {
	data, err := os.ReadFile("/etc/group")
	if err != nil {
		return nil
	}
	var entries []*grpEntry
	for _, line := range strings.Split(string(data), "\n") {
		if entry, ok := parseGroupLine(line); ok {
			entries = append(entries, &entry)
		}
	}
	return entries
}

// posix_getgrgid_r is nss_files's getgrgid_r: the first entry of
// /etc/group whose gid is gid, with found false when there is none.
func posix_getgrgid_r(gid uint32) (p *grpEntry, found bool) {
	for _, entry := range readGroupEntries() {
		if entry.grGid == gid {
			return entry, true
		}
	}
	return nil, false
}

// posix_getgrnam_r is nss_files's getgrnam_r: the first entry of
// /etc/group whose name is name, with found false when there is none.
func posix_getgrnam_r(name string) (p *grpEntry, found bool) {
	for _, entry := range readGroupEntries() {
		if entry.grName == name {
			return entry, true
		}
	}
	return nil, false
}

// posix_getgrent_all is the getgrent iteration over /etc/group: every
// entry in the file's order.
func posix_getgrent_all() []*grpEntry {
	return readGroupEntries()
}
