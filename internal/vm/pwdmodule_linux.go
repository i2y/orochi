//go:build linux

// The password database of pwdmodule.go on linux (database_linux.go).

package vm

// posix_getpwuid_r is the first entry of passwd(5) with a user number.
func posix_getpwuid_r(ts *ThreadState, uid uint32) (p *pwdEntry, found bool) {
	p = passwd_database.by_id(system_resolver.begin(ts), uid)
	return p, p != nil
}

// posix_getpwnam_r is the first entry of passwd(5) with a name.
func posix_getpwnam_r(ts *ThreadState, name string) (p *pwdEntry, found bool) {
	p = passwd_database.by_name(system_resolver.begin(ts), name)
	return p, p != nil
}

// posix_getpwent_all is every entry of passwd(5), in its order.
func posix_getpwent_all(ts *ThreadState) []*pwdEntry {
	return passwd_database.all(system_resolver.begin(ts))
}
