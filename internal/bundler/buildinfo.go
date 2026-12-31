package bundler

import (
	"bytes"
	"encoding/binary"
	"runtime/debug"
)

// buildInfoMagic begins the build information in an executable of Go. The
// orochi command has it once more, as this string: what follows there is no
// build information.
const buildInfoMagic = "\xff Go buildinf:"

// readBuildInfo returns the build information of the Go executable exe, or nil
// when it has none. It is what debug/buildinfo.Read returns, but that has the
// readers of all formats of executables and of DWARF with it, which would make
// every start of the orochi command slower. Here the information is searched
// for: 16 bytes with the magic and flags, 16 bytes that are not used since Go
// 1.18, and then two strings with their lengths, the version of Go and what
// debug.ParseBuildInfo reads, between two marks of 16 bytes.
func readBuildInfo(exe []byte) *debug.BuildInfo {
	const align, header, inline, mark = 16, 32, 2, 16
	for at := 0; ; at += len(buildInfoMagic) {
		i := bytes.Index(exe[at:], []byte(buildInfoMagic))
		if i < 0 {
			return nil
		}
		at += i
		if at%align != 0 || len(exe)-at < header || exe[at+len(buildInfoMagic)+1]&inline == 0 {
			continue
		}
		rest := exe[at+header:]
		version, rest, ok := lengthString(rest)
		if !ok || !bytes.HasPrefix(version, []byte("go")) && !bytes.HasPrefix(version, []byte("devel")) {
			continue
		}
		text, _, ok := lengthString(rest)
		if !ok || len(text) <= 2*mark || text[len(text)-mark-1] != '\n' {
			continue
		}
		if info, err := debug.ParseBuildInfo(string(text[mark : len(text)-mark])); err == nil {
			info.GoVersion = string(version)
			return info
		}
	}
}

// lengthString splits data behind a string with its length in front.
func lengthString(data []byte) (s, rest []byte, ok bool) {
	n, size := binary.Uvarint(data)
	if size <= 0 || n > uint64(len(data)-size) {
		return nil, nil, false
	}
	return data[size : size+int(n)], data[size+int(n):], true
}
