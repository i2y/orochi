//go:build linux

// The group database of grpmodule.go on linux (database_linux.go).

package vm

// posix_getgrgid_r is the first entry of group(5) with a group number.
func posix_getgrgid_r(ts *ThreadState, gid uint32) (p *grpEntry, found bool) {
	p = group_database.by_id(system_resolver.begin(ts), gid)
	return p, p != nil
}

// posix_getgrnam_r is the first entry of group(5) with a name.
func posix_getgrnam_r(ts *ThreadState, name string) (p *grpEntry, found bool) {
	p = group_database.by_name(system_resolver.begin(ts), name)
	return p, p != nil
}

// posix_getgrent_all is every entry of group(5), in its order.
func posix_getgrent_all(ts *ThreadState) []*grpEntry {
	return group_database.all(system_resolver.begin(ts))
}
