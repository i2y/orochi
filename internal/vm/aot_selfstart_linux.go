package vm

import (
	"os"
	"strconv"
	"strings"
)

// readProcessInfo returns the process pid, which /proc tells (proc(5)), or
// false when there is none or it is another user's.
func readProcessInfo(pid int) (processInfo, bool) {
	if pid <= 0 {
		return processInfo{}, false
	}
	dir := "/proc/" + strconv.Itoa(pid) + "/"
	stat, err := os.ReadFile(dir + "stat")
	if err != nil {
		return processInfo{}, false
	}
	// pid (comm) state ppid ...: comm may have spaces and parentheses.
	_, rest, _ := strings.Cut(string(stat[strings.LastIndexByte(string(stat), ')')+1:]), " ")
	fields := strings.Fields(rest)
	if len(fields) < 2 {
		return processInfo{}, false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return processInfo{}, false
	}
	list := func(name string) []string {
		data, err := os.ReadFile(dir + name)
		if err != nil || len(data) == 0 {
			return nil
		}
		return strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
	}
	return processInfo{pid: pid, ppid: ppid, exe: dir + "exe", args: list("cmdline"), env: list("environ")}, true
}
