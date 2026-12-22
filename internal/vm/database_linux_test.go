//go:build linux

// Tests of database_linux.go (passwd, group, services, protocols) with files
// of their own, of os.sysconf on linux, and comparisons with CPython. The
// expected results of the first are those of CPython with the same files.

package vm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func passwd_text(p *pwdEntry) string {
	switch {
	case p == nil:
		return "none"
	case p.pwNameOnly:
		return p.pwName + " only"
	}
	return fmt.Sprintf("%s:%s:%d:%d:%s:%s:%s", p.pwName, p.pwPasswd, p.pwUid, p.pwGid, p.pwGecos, p.pwDir, p.pwShell)
}

func group_text(g *grpEntry) string {
	switch {
	case g == nil:
		return "none"
	case g.grNameOnly:
		return g.grName + " only"
	}
	return fmt.Sprintf("%s:%s:%d:%q", g.grName, g.grPasswd, g.grGid, g.grMem)
}

func entry_texts[E any](entries []*E, text func(*E) string) string {
	var out []string
	for _, e := range entries {
		out = append(out, text(e))
	}
	return strings.Join(out, " | ")
}

func TestDatabasePasswdLines(t *testing.T) {
	r := new_test_resolver(t)
	for _, c := range [][2]string{
		{"a:x:1:2:g:/d:/s", "a:x:1:2:g:/d:/s"},
		{"a:x:1:2:g:/d:/s:extra", "a:x:1:2:g:/d:/s:extra"},
		{"a:x:1:2", "a:x:1:2:::"},
		{"a:x:1:2: g : /d : /s ", "a:x:1:2: g : /d : /s "},
		{" \ta::01:+2:g#h", "a::1:2:g#h::"},
		{"a:x: 010:-0:", "a:x:10:0:::"},
		{":x:1:2:", ":x:1:2:::"},
		{"a :x:4294967295:2", "a :x:4294967295:2:::"},
		{"a:x:1:2:g:/d:/s\x00zz", "a:x:1:2:g:/d:/s"},
		{"\xff:x:1:2:\xff", "\xff:x:1:2:\xff::"},
		{"", ""}, {"#a:x:1:2", ""}, {" #a:x:1:2", ""}, {"a", ""}, {"a:x:1", ""}, {"a:x:1:", ""}, {"a:x::2:", ""}, {"a:x:1::", ""},
		{"a:x:1 :2:", ""}, {"a:x:-1:2:", ""}, {"a:x:0x10:2:", ""}, {"a:x:1a:2:", ""}, {"a:x:4294967296:2:", ""},
		{"a:x:99999999999999999999:2:", ""}, {"a:x:-+0:2", ""}, {"a:x:1\x00:2:", ""}, {"a:x:1:2\r", ""},
		// The lines for NIS.
		{"+", "+ only"}, {"-a", "-a only"}, {"+a:", "+a only"}, {"+@net", "+@net only"},
		{"+::::::", "+::0:0:::"}, {"+a:x::2:", "+a:x:0:2:::"}, {"+a:x:1:2", "+a:x:1:2:::"},
		{"+::", ""}, {"+:::", ""}, {"+a:x", ""}, {"+a:x:z:2:", ""},
	} {
		r.write("passwd", c[0]+"\n")
		if got := entry_texts(passwd_database.all(r.lookup()), passwd_text); got != c[1] {
			t.Errorf("passwd line %q: got %q, want %q", c[0], got, c[1])
		}
	}
}

func TestDatabaseGroupLines(t *testing.T) {
	r := new_test_resolver(t)
	for _, c := range [][2]string{
		{"a:x:1:u,v", `a:x:1:["u" "v"]`},
		{"a:x:1:u,v:extra", `a:x:1:["u" "v:extra"]`},
		{"a:x:1", `a:x:1:[]`},
		{" a::1:,u,, \tv x ,  ,", `a::1:["u" "v x "]`},
		{"a:x:1:#u\x00,v", `a:x:1:["#u"]`},
		{"a:x:", ""}, {"a:x::u", ""}, {"a:x:1 :u", ""}, {"a:x:4294967296:u", ""}, {"#a:x:1:u", ""}, {"a", ""},
		{"+", "+ only"}, {"-a:", "-a only"}, {"+a:x::u", `+a:x:0:["u"]`}, {"+:::", `+::0:[]`}, {"+::", ""}, {"+a:x:zz:u", ""},
	} {
		r.write("group", c[0]+"\n")
		if got := entry_texts(group_database.all(r.lookup()), group_text); got != c[1] {
			t.Errorf("group line %q: got %q, want %q", c[0], got, c[1])
		}
	}
}

// TestDatabaseLookups checks which entry a lookup finds, with the last line
// of the files not ended.
func TestDatabaseLookups(t *testing.T) {
	r := new_test_resolver(t)
	check := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: got %s, want %s", what, got, want)
		}
	}
	user := func(name string) string { return passwd_text(passwd_database.by_name(r.lookup(), name)) }
	uid := func(id uint32) string { return passwd_text(passwd_database.by_id(r.lookup(), id)) }
	check("no file", user("a")+" "+uid(1), "none none")
	r.write("passwd", "+z:x:7:7\na:x:1:2\nb:x:2:3\na:x:3:4\nc:x:1:5\nlong:x:9:9:"+strings.Repeat("y", 3<<20)+"\nlast:x:4294967295:1")
	check("the first of a name", user("a"), "a:x:1:2:::")
	check("the first of a number", uid(1), "a:x:1:2:::")
	check("the second of a name by its number", uid(3), "a:x:3:4:::")
	check("a line for NIS by name", user("+z")+" "+user("z"), "none none")
	check("a line for NIS by number", uid(7), "none")
	check("another case", user("A"), "none")
	check("the last line", uid(4294967295), "last:x:4294967295:1:::")
	r.write("group", "#a:x:1:u\nab:x:12:u\n \ta:x: +01\x00:9\nb\x00:x:3:u\n:x:4:u\nc:x:5\x00,u\nd::6")
	gid := func(id uint32) string { return group_text(group_database.by_id(r.lookup(), id)) }
	gname := func(name string) string { return group_text(group_database.by_name(r.lookup(), name)) }
	check("a number with spaces, a plus sign and a NUL", gid(1)+" "+gname("a"), `a:x:1:[] a:x:1:[]`)
	check("a NUL in the name", gid(3)+" "+gname("b"), "none none")
	check("an empty name", gid(4)+" "+gname(""), `:x:4:["u"] :x:4:["u"]`)
	check("the other lines", gid(5)+" "+gid(6)+" "+gid(12), `c:x:5:[] d::6:[] ab:x:12:["u"]`)
	if p := passwd_database.by_name(r.lookup(), "long"); p == nil || len(p.pwGecos) != 3<<20 {
		t.Errorf("a line of 3 MiB is not read")
	}
	if err := os.Remove(filepath.Join(r.dir, "group")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(r.dir, "group"), 0o755); err != nil {
		t.Fatal(err)
	}
	check("a directory", group_text(group_database.by_id(r.lookup(), 1)), "none")
}

// TestDatabaseSources checks the line of a database in nsswitch.conf.
func TestDatabaseSources(t *testing.T) {
	r := new_test_resolver(t)
	r.write("passwd", "-a\na:x:1:2\nb:x:2:3\n")
	r.write("group", "-a\na:x:1:u\nb:x:2\n")
	const pa, pb, ga, gb = "a:x:1:2:::", "b:x:2:3:::", `a:x:1:["u"]`, `b:x:2:[]`
	const files, compat = "-a only | " + pa + " | " + pb, pa + " | " + pb
	for _, c := range []struct{ sources, all, a, one, group string }{
		{"files", files, pa, pa, ga},
		{"compat", compat, "none", pa, "none"},
		{"files compat", files + " | " + compat, pa, pa, ga},
		{"files files", files + " | " + files, pa, pa, ga},
		{"files [NOTFOUND=return] files", files, pa, pa, ga},
		{"systemd files", files, pa, pa, ga},
		{"systemd [UNAVAIL=return] files", "", "none", "none", "none"},
		{"files [SUCCESS=continue] files", files, pa, pa, ga},
		{"files [SUCCESS=continue]", files, pa, pa, ga},
		{"files [SUCCESS=continue] systemd", "", pa, pa, ga},
		{"files [SUCCESS=continue] compat", compat, "none", pa, "none"},
		// The default of distributions with systemd, for group.
		{"files [SUCCESS=merge] systemd", files, "none", "none", ga},
		{"files [SUCCESS=merge] files", files + " | " + files, "none", "none", `a:x:1:["u" "u"]`},
		{"files [SUCCESS=merge] compat", files + " | " + compat, "none", "none", ga},
		{"compat [SUCCESS=merge] files", compat + " | " + files, pa, "none", ga},
		{"files [", "", "none", "none", "none"},
		{"systemd", "", "none", "none", "none"},
		{"FILES", "", "none", "none", "none"},
		{"", "", "none", "none", "none"},
	} {
		r.write("nsswitch.conf", "passwd: "+c.sources+"\ngroup: "+c.sources+"\n")
		got := [4]string{
			entry_texts(passwd_database.all(r.lookup()), passwd_text), passwd_text(passwd_database.by_name(r.lookup(), "a")),
			passwd_text(passwd_database.by_id(r.lookup(), 1)), group_text(group_database.by_name(r.lookup(), "a")),
		}
		if want := [4]string{c.all, c.a, c.one, c.group}; got != want {
			t.Errorf("%q:\n got  %q\n want %q", c.sources, got, want)
		}
	}
	_ = gb

	// What compat does not find because it would have to ask NIS.
	r.write("nsswitch.conf", "passwd: compat\ngroup: compat\n")
	for _, c := range []struct{ line, users, groups, byName, byID string }{
		{"+", "", "", "none none", "none none"},
		{"+b", "", "", pa + " none", "none " + gb},
		{"+@net", "", ga + " | " + gb, pa + " " + pb, "none " + gb},
		{"-", compat, ga + " | " + gb, pa + " " + pb, pb + " " + gb},
		{"-b", compat, ga + " | " + gb, pa + " none", pb + " " + gb},
		{"-@net", compat, ga + " | " + gb, pa + " " + pb, pb + " " + gb},
	} {
		r.write("passwd", c.line+"\na:x:1:2\nb:x:2:3\n")
		r.write("group", c.line+"\na:x:1:u\nb:x:2\n")
		l := r.lookup()
		got := [4]string{
			entry_texts(passwd_database.all(l), passwd_text), entry_texts(group_database.all(l), group_text),
			passwd_text(passwd_database.by_name(l, "a")) + " " + passwd_text(passwd_database.by_name(l, "b")),
			passwd_text(passwd_database.by_id(l, 2)) + " " + group_text(group_database.by_id(l, 2)),
		}
		if want := [4]string{c.users, c.groups, c.byName, c.byID}; got != want {
			t.Errorf("compat with %q:\n got  %q\n want %q", c.line, got, want)
		}
	}
}

func TestDatabaseServicesProtocols(t *testing.T) {
	r := new_test_resolver(t)
	by_name := func(name string, protocol cstring) string {
		s := r.lookup().find_service(protocol, func(s service_line) bool { return s.has(name) })
		if s == nil {
			return "none"
		}
		return fmt.Sprintf("%s %d/%s %q", s.s_name, ntohs(uint16(s.s_port)), s.s_proto, s.s_aliases)
	}
	for _, c := range [][3]string{ // the line, the service n, and that of tcp
		{"n 9/tcp a b", `n 9/tcp ["a" "b"]`, `n 9/tcp ["a" "b"]`},
		{"\tn\t0x9/tcp\ta#b c", `n 9/tcp ["a"]`, `n 9/tcp ["a"]`},
		{"n 011//tcp\r", `n 9/tcp []`, `n 9/tcp []`},
		{"n 65545/tcp", `n 9/tcp []`, `n 9/tcp []`},
		{"n -0/tcp", `n 0/tcp []`, `n 0/tcp []`},
		{"n 9/TCP", `n 9/TCP []`, "none"},
		{"n 9/tcp a\u0085b\u00a0c", `n 9/tcp ["a\u0085b\u00a0c"]`, `n 9/tcp ["a\u0085b\u00a0c"]`},
		{"n 9/tcp/x", `n 9/tcp/x []`, "none"},
		{"n 9", `n 9/ []`, "none"},
		{"n 9/ tcp", `n 9/ ["tcp"]`, "none"},
		{"n 9 tcp", "none", "none"}, {"n 9 /tcp", "none", "none"}, {"n /tcp", "none", "none"}, {"n", "none", "none"},
		{"n 09/tcp", "none", "none"}, {"n -9/tcp", "none", "none"}, {"n 4294967296/tcp", "none", "none"},
		{"#n 9/tcp", "none", "none"}, {"n#x 9/tcp", "none", "none"}, {"n\x00 9/tcp", "none", "none"},
	} {
		r.write("services", c[0]+"\n")
		if got := [2]string{by_name("n", cstring{}), by_name("n", cstr("tcp"))}; got != [2]string{c[1], c[2]} {
			t.Errorf("services line %q: got %q, want %q", c[0], got, c[1:])
		}
	}
	for _, c := range [][3]string{ // the line, the protocol p, the protocol A
		{"p 9 A B # C", `p 9 ["A" "B"]`, `p 9 ["A" "B"]`},
		{" p\v09\fA", `p 9 ["A"]`, `p 9 ["A"]`},
		{"p 9 A\u00a0B", `p 9 ["A\u00a0B"]`, "none"},
		{"p 4294967295", "p -1 []", "none"},
		{"p 0x9", "none", "none"}, {"p -9", "none", "none"}, {"p 9x", "none", "none"}, {"p 4294967296", "none", "none"},
		{"p", "none", "none"}, {"#p 9", "none", "none"}, {"p 9/tcp", "none", "none"},
	} {
		r.write("protocols", c[0]+"\n")
		var got [2]string
		for i, name := range []string{"p", "A"} {
			got[i] = "none"
			if p := r.lookup().find_protocol(name); p != nil {
				got[i] = fmt.Sprintf("%s %d %q", p.p_name, p.p_proto, p.p_aliases)
			}
		}
		if got != [2]string{c[1], c[2]} {
			t.Errorf("protocols line %q: got %q, want %q", c[0], got, c[1:])
		}
	}

	// Only the spaces of ASCII end a name.
	r.write("services", "n\u00a0m 9/tcp\n")
	if got := r.lookup().service_name(9, "tcp"); got != "n\u00a0m" {
		t.Errorf("the service of port 9 is %q", got)
	}

	// The sources count for getaddrinfo and getnameinfo as well.
	r.write("services", "n 9/tcp\n")
	r.write("protocols", "p 9\n")
	for _, c := range []struct {
		sources string
		found   bool
	}{{"db files", true}, {"files", true}, {"nis [NOTFOUND=return] files", true}, {"files [SUCCESS=continue] nis", true},
		{"compat", false}, {"nis", false}, {"nis [UNAVAIL=return] files", false}, {"files [SUCCESS=merge] files", false}, {"files [", false}} {
		r.write("nsswitch.conf", "services: "+c.sources+"\nprotocols: "+c.sources+"\n")
		l := r.lookup()
		if got := []bool{by_name("n", cstring{}) != "none", l.find_protocol("p") != nil, len(l.service_ports("n")) == 1, l.service_name(9, "tcp") == "n"}; slices.Contains(got, !c.found) {
			t.Errorf("%q: found %v, want %v", c.sources, got, c.found)
		}
	}
}

// TestDatabaseGroupList checks getgrouplist(3). The expected lists are those
// of os.getgrouplist of CPython with the same files.
func TestDatabaseGroupList(t *testing.T) {
	r := new_test_resolver(t)
	const files = "-b\nb:x:2:u\na:x:1:u,u\nc:x:1:u\nd:x:3:v\nd:x:3:v\n+\ne:x:4:u,w\nf:x:4:u,w\ng:x:2:w\nh:x:99:u\n"
	const all, part, none = "[99 2 1 1 4 4] [99 3 3] [99 4 4 2] [99]", "[99 2 1 1] [99 3 3] [99] [99]", "[99] [99] [99] [99]"
	for _, c := range []struct{ nsswitch, group, want string }{
		{"", files, all},
		{"group: files\n", files, all},
		{"group: compat\n", files, part},
		{"group: nosuch\n", files, none},
		{"group: files files\n", files, all},
		{"group: compat files\n", files, all},
		{"group: compat [SUCCESS=return] files\n", files, all},
		{"group: nosuch [UNAVAIL=return] files\n", files, none},
		{"group: nosuch [UNAVAIL=merge] files\n", files, all},
		{"initgroups: compat files\n", files, part},
		{"initgroups: compat [SUCCESS=continue] files\n", files, all},
		{"initgroups: compat [SUCCESS=merge] files\n", files, all},
		{"initgroups: compat [NOTFOUND=continue UNAVAIL=continue] files\n", files, part},
		{"initgroups: nosuch files\n", files, all},
		{"group: files\ninitgroups: compat\n", files, part},
		{"initgroups: files\ngroup: nosuch\n", files, all},
		{"group: files\ninitgroups:\n", files, none},
		{"group: files\ninitgroups: nosuch\n", files, none},
		// A file that is not valid.
		{"group: nosuch\ninitgroups: files [\n", files, all},
		{"initgroups: nosuch\npasswd: files [\n", files, all},
		// The lines for NIS.
		{"group: files\n", "+b:::u\n-c:x:7:u\nb:x:2: u,v,w \n", "[99 0 7 2] [99 2] [99] [99]"},
		{"group: compat\n", "-c:x:7:u\n+@n\nb:x:2: u,v,w \n+b:x:3:u\na:x:1:u\n", "[99 2] [99 2] [99] [99]"},
		{"group: files\n", "a:x:4294967295:u:x\nb:x:zz:u\nc:x:3:v\\,u", "[99 3] [99] [99] [99]"},
	} {
		r.write("nsswitch.conf", c.nsswitch)
		r.write("group", c.group)
		var got []string
		for _, user := range []string{"u", "v", "w", ""} {
			got = append(got, fmt.Sprint(r.lookup().group_list(user, 99)))
		}
		if got := strings.Join(got, " "); got != c.want {
			t.Errorf("%q with %q:\n got  %s\n want %s", c.nsswitch, c.group, got, c.want)
		}
	}
	if err := os.Remove(filepath.Join(r.dir, "group")); err != nil {
		t.Fatal(err)
	}
	if got := r.lookup().group_list("u", 7); len(got) != 1 || got[0] != 7 {
		t.Errorf("without the file: %v", got)
	}
}

// TestDatabaseNsswitchNotValid checks that a line that is not valid counts
// for every database, when it is for one that the C library knows.
func TestDatabaseNsswitchNotValid(t *testing.T) {
	r := new_test_resolver(t)
	r.write("passwd", "a:x:1:2\n")
	r.write("services", "n 9/tcp\n")
	r.write("hosts", "10.0.0.1 h\n")
	for _, c := range []struct {
		nsswitch string
		found    bool
	}{
		{"ethers: files [\n", false}, {"shadow_compat: [ files [x\n", true}, {"gshadow: files [x=y]\n", false},
		{"passwd: files [\npasswd: files\n", false}, {"passwd: files\npasswd: files [\n", false},
		{" initgroups:files [\n", false}, {"hosts: files [\n", false}, {"hosts files\n", true},
		{"foo: files [\n", true}, {"automount: files [\n", true}, {"Ethers: files [\n", true},
		{"#ethers: files [\n", true}, {"ethers: files [", true}, {"ethers:\n", true}, {": files [\n", true},
	} {
		r.write("nsswitch.conf", c.nsswitch)
		l := r.lookup()
		_, errno := l.host_sources()
		if got := []bool{passwd_database.by_id(l, 1) != nil, len(passwd_database.all(l)) == 1, l.service_name(9, "tcp") == "n", errno == 0}; slices.Contains(got, !c.found) {
			t.Errorf("%q: found %v, want %v", c.nsswitch, got, c.found)
		}
	}
}

// TestDatabaseSourcesCache checks that a lookup sees a change of
// nsswitch.conf after its lines are remembered, also one of the same length.
func TestDatabaseSourcesCache(t *testing.T) {
	r := new_test_resolver(t)
	r.write("passwd", "a:x:1:2\n")
	r.write("nsswitch.conf", "passwd: files\n")
	found := func() bool { return passwd_database.by_name(r.lookup(), "a") != nil }
	if !found() || len(r.sources) != 0 {
		t.Errorf("a new file is not read, or remembered: %v", r.sources)
	}
	time.Sleep(2100 * time.Millisecond)
	if !found() || !found() || len(r.sources) != 1 {
		t.Errorf("the lines of an older file are not remembered: %v", r.sources)
	}
	for range 3 {
		r.write("nsswitch.conf", "passwd: nosuc\n")
		if found() {
			t.Error("the change of the file is not seen")
		}
		r.write("nsswitch.conf", "passwd: files\n")
		if !found() {
			t.Error("the second change of the file is not seen")
		}
	}
	if err := os.Remove(filepath.Join(r.dir, "nsswitch.conf")); err != nil || !found() || !found() {
		t.Errorf("a is not found without the file (%v)", err)
	}
	r.write("nsswitch.conf", "passwd: nosuc\n")
	if found() {
		t.Error("the new file is not seen")
	}
}

// TestDatabaseStop checks that a lookup of pwd and grp ends when the
// interpreter is stopped.
func TestDatabaseStop(t *testing.T) {
	ts := newTestThreadState(t)
	if _, found := posix_getpwuid_r(ts, 0); !found {
		t.Skip("there is no user 0")
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	ts.ctx, ts.cancelGrace = ctx, time.Minute
	c := cancel_new(ts)
	defer c.Release()
	cancel(errors.New("stop"))
	for c.stage.Load() == cancelNone {
		time.Sleep(time.Millisecond)
	}
	if _, found := posix_getpwuid_r(ts, 0); found {
		t.Error("the lookup of a stopped interpreter goes on")
	}
}

// TestDatabaseConcurrent makes lookups at the same time while the files are
// replaced. Each sees one state of a file. It is for the race detector too.
func TestDatabaseConcurrent(t *testing.T) {
	r := new_test_resolver(t)
	replace := func(name, content string) {
		r.write(name+".new", content)
		if err := os.Rename(filepath.Join(r.dir, name+".new"), filepath.Join(r.dir, name)); err != nil {
			t.Error(err)
		}
	}
	state := func(i int) {
		lines := strings.Repeat("filler:x:9:9:::\n", 5000*(i%2))
		replace("passwd", fmt.Sprintf("%sa:x:1:%d\n%sb:x:2:%d", lines, i, lines, i))
		replace("services", fmt.Sprintf("a %d/tcp b%d\n", i+1, i+1))
		replace("nsswitch.conf", []string{"passwd: files\n", "passwd: compat\n", "#\n"}[i%3])
	}
	state(0)
	stop := make(chan struct{})
	var writer, readers sync.WaitGroup
	writer.Go(func() {
		for i := 1; ; i++ {
			select {
			case <-stop:
				return
			default:
				state(i % 1000)
			}
		}
	})
	for range 4 {
		readers.Go(func() {
			for range 100 {
				l := r.lookup()
				if all := passwd_database.all(l); len(all) < 2 || all[len(all)-1].pwName != "b" || all[len(all)/2-1].pwGid != all[len(all)-1].pwGid {
					t.Errorf("%d users of two files", len(all))
				}
				if passwd_database.by_id(l, 2) == nil {
					t.Error("b is not found")
				}
				if s := l.find_service(cstring{}, func(s service_line) bool { return s.has("a") }); s == nil || s.s_aliases[0] != fmt.Sprintf("b%d", ntohs(uint16(s.s_port))) {
					t.Errorf("the service is %v", s)
				}
			}
		})
	}
	readers.Wait()
	close(stop)
	writer.Wait()
}

// FuzzDatabaseFiles checks that a reader finds every entry that it lists,
// for any content of the files.
func FuzzDatabaseFiles(f *testing.F) {
	for _, s := range []string{
		"a:x:1:2:g:/d:/s\n+\n-b::0:0:::\nb:x:2:3", "a:x:1:u,v\n+a:x::\n", "n 9/tcp a\nn 9/udp\nm 0x9", "p 9 A\nq 4294967295\n",
		"passwd: files [SUCCESS=merge] compat\ngroup: compat files\nservices: db files\n", "passwd:\ngroup: files [x\n",
	} {
		f.Add(s, s)
	}
	f.Fuzz(func(t *testing.T, content, nsswitch string) {
		r := new_test_resolver(t)
		for _, name := range []string{"passwd", "group", "services", "protocols"} {
			r.write(name, content)
		}
		l := r.lookup()
		for _, p := range passwd_database.all(l) {
			if strings.HasPrefix(p.pwName, "+") || strings.HasPrefix(p.pwName, "-") {
				continue
			}
			if q := passwd_database.by_name(l, p.pwName); q == nil || q.pwName != p.pwName {
				t.Errorf("%q is listed and not found", p.pwName)
			}
			if q := passwd_database.by_id(l, p.pwUid); q == nil || q.pwUid != p.pwUid {
				t.Errorf("%d is listed and not found", p.pwUid)
			}
		}
		for _, g := range group_database.all(l) {
			if strings.HasPrefix(g.grName, "+") || strings.HasPrefix(g.grName, "-") {
				continue
			}
			if q := group_database.by_name(l, g.grName); q == nil || q.grName != g.grName {
				t.Errorf("%q is listed and not found", g.grName)
			}
			if slices.Contains(g.grMem, "") {
				t.Errorf("%q has a member without a name", g.grName)
			}
		}
		l.each_service(func(s service_line) bool {
			if ports := l.service_ports(string(s.name)); len(ports) == 0 {
				t.Errorf("the service %q is listed and not found", s.name)
			}
			return false
		})
		l.find_protocol("p")
		r.write("nsswitch.conf", nsswitch)
		passwd_database.all(l)
		group_database.by_name(l, "a")
		group_database.by_id(l, 1)
		l.has_files("services")
	})
}

/* --- sysconf ------------------------------------------------------------------------ */

func TestSysconfProcessors(t *testing.T) {
	for list, want := range map[string]int{
		"0\n": 1, "0-3": 4, "0,2-5,7\n": 6, "3\n": 1, "0-1023\n": 1024, "0-3,\n": 4, "0-3,8-11,64-127\n": 72,
		"": 0, "\n": 0, "garbage\n": 0, "5-3\n": 0, "0-\n": 0, "-3\n": 0, "0-3,x\n": 0, "0-4294967295\n": 0,
	} {
		if got := count_cpu_list(list); got != want {
			t.Errorf("the list %q has %d processors, want %d", list, got, want)
		}
	}
	dir := t.TempDir()
	list, stat := filepath.Join(dir, "online"), filepath.Join(dir, "stat")
	if n := count_processors(list, stat); n < 1 {
		t.Errorf("without files: %d processors", n)
	}
	for _, c := range []struct {
		path, content string
		want          int
	}{{stat, "cpu  1 2\ncpu0 1\ncpu1 1\ncpu5 1\nintr 5\ncpux 1\n", 3}, {list, "x\n", 3}, {list, "0-7\n", 8}} {
		if err := os.WriteFile(c.path, []byte(c.content), 0o644); err != nil {
			t.Fatal(err)
		}
		if n := count_processors(list, stat); n != c.want {
			t.Errorf("with %q: %d processors, want %d", c.content, n, c.want)
		}
	}
}

/* --- the same as CPython -------------------------------------------------------------- */

// TestSysconfLinuxDifferential compares every name and number, but for the
// free memory, which changes, the open files, whose limit Go raises, and on
// x86-64 the caches.
func TestSysconfLinuxDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import os
print(sorted(os.sysconf_names.items()))
skip = {4, 86} | (set(range(185, 200)) if os.uname().machine == 'x86_64' else set())
for n in [*range(-5, 260), 999, 2**31 - 1]:
    if n not in skip:
        try:
            print(n, os.sysconf(n))
        except OSError as e:
            print(n, e.errno, e)
print(os.cpu_count(), os.sysconf('SC_AVPHYS_PAGES') > 0)
`)
}

// TestDatabaseDifferential compares the databases of the system.
func TestDatabaseDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import pwd, grp, socket
def show(f, *a):
    try:
        r = f(*a)
    except (KeyError, OSError) as e:
        r = type(e).__name__, str(e)
    print(f.__name__, a, r)
show(pwd.getpwall)
show(grp.getgrall)
for p in pwd.getpwall():
    show(pwd.getpwnam, p.pw_name)
for g in grp.getgrall():
    show(grp.getgrnam, g.gr_name)
for n in [*range(0, 130), 1000, 65534, 4294967295, -1]:
    show(pwd.getpwuid, n)
    show(grp.getgrgid, n)
for name in '', '+', 'Root', 'root ', '\udcff':
    show(pwd.getpwnam, name)
    show(grp.getgrnam, name)
def words(path):
    try:
        with open(path) as f:
            return sorted({w for line in f for w in line.split('#')[0].split()})
    except OSError:
        return []
for name in words('/etc/services') + ['', 'nosuch']:
    for proto in (), ('tcp',), ('udp',), ('sctp',), ('',):
        show(socket.getservbyname, name, *proto)
for port in [*range(0, 1100), 65535]:
    for proto in (), ('tcp',), ('udp',):
        show(socket.getservbyport, port, *proto)
for name in words('/etc/protocols') + ['', 'nosuch']:
    show(socket.getprotobyname, name)
`)
}

// TestSocketNamesNotUTF8 checks that a name of the resolver that is not
// UTF-8 raises UnicodeDecodeError, as in CPython.
func TestSocketNamesNotUTF8(t *testing.T) {
	ts := newInitializedThreadState(t)
	if v := sock_decode_hostname(ts, "h\u3042.example"); v.IsNULL() || PyErr_Occurred(ts) != nil {
		t.Error("a name in UTF-8 is not decoded")
	}
	if v := sock_decode_hostname(ts, "h\xff.example"); !v.IsNULL() || !PyErr_ExceptionMatches(ts, PyExc_UnicodeDecodeError) {
		t.Error("a name that is not UTF-8 does not raise UnicodeDecodeError")
	}
	PyErr_Clear(ts)
}
