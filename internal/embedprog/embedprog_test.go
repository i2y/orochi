package embedprog

import (
	"bytes"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/elf"
	"debug/macho"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// targets are the systems that Embed writes executables for.
var targets = []struct{ goos, goarch string }{
	{"darwin", "arm64"}, {"darwin", "amd64"}, {"linux", "arm64"}, {"linux", "amd64"},
}

// buildShow builds testdata/show for a system and returns its file.
func buildShow(t *testing.T, goos, goarch string, flags ...string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "show")
	cmd := exec.Command("go", append(append([]string{"build", "-o", file}, flags...), "./testdata/show")...)
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build for %s/%s: %v\n%s", goos, goarch, err, out)
	}
	return file
}

// program is what the tests embed.
func program(size int) *Program {
	return &Program{Entry: "app.py", Module: "app", Args: []string{"a b", "é"}, Packages: []string{".site-packages"},
		Sandbox: &Sandbox{Read: []string{"/data"}, Exec: true}, Zip: strings.Repeat("0123456789", size/10)}
}

const shown = `app.py app ["a b" "é"] [".site-packages"] &{Read:[/data] Write:[] Net:[] Env:[] Exec:true Log:false NoConfine:false} `

// embed is Embed with the content of a file, and checks that a second call
// gives the same bytes.
func embed(t *testing.T, file string, p *Program) []byte {
	t.Helper()
	var results [2][]byte
	for i := range results {
		exe, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if results[i], err = Embed(t.Context(), exe, p); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(results[0], results[1]) {
		t.Error("two results for the same input are not equal")
	}
	return results[0]
}

// run runs an executable with content data and returns its output and status.
func run(t *testing.T, data []byte) (stdout, stderr string, status int) {
	t.Helper()
	// A file of its own each time: macOS remembers the signature of a file.
	file := filepath.Join(t.TempDir(), "program")
	if err := os.WriteFile(file, data, 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	cmd := exec.Command(file)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if cmd.ProcessState == nil {
			t.Fatal(err)
		}
	}
	return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
}

// TestEmbed puts programs into executables for each system, and runs those of
// this one.
func TestEmbed(t *testing.T) {
	for _, target := range targets {
		t.Run(target.goos+"_"+target.goarch, func(t *testing.T) {
			own := target.goos == runtime.GOOS && target.goarch == runtime.GOARCH
			for _, flags := range [][]string{nil, {"-ldflags=-s -w"}} {
				file := buildShow(t, target.goos, target.goarch, flags...)
				plain, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				if has, err := HasProgram(plain); has || err != nil {
					t.Errorf("%v: HasProgram of the executable without one: %v, %v", flags, has, err)
				}
				if own {
					if out, errOut, status := run(t, plain); out != "none\n" || status != 0 {
						t.Errorf("%v: without a program: %q, %q, status %d", flags, out, errOut, status)
					}
				}
				for _, size := range []int{0, 10, 100_000, 3_000_000} {
					exe := embed(t, file, program(size))
					if has, err := HasProgram(exe); !has || err != nil {
						t.Errorf("%v: HasProgram of the executable with one: %v, %v", flags, has, err)
					}
					if target.goos == "darwin" {
						checkMachO(t, exe)
					} else if f, err := elf.NewFile(bytes.NewReader(exe)); err != nil {
						t.Error(err)
					} else if f.Section(".text") == nil || !bytes.Equal(exe[:0x40], plain[:0x40]) {
						t.Errorf("%v: the ELF header has changed", flags)
					}
					if info, err := buildinfo.Read(bytes.NewReader(exe)); err != nil || !strings.HasSuffix(info.Path, "testdata/show") {
						t.Errorf("%v: the build information: %v, %v", flags, info, err)
					}
					if _, err := Embed(t.Context(), bytes.Clone(exe), program(0)); err == nil || !strings.Contains(err.Error(), "a program in it already") {
						t.Errorf("%v: a second program: %v", flags, err)
					}
					if !own {
						continue
					}
					out, errOut, status := run(t, exe)
					if want := shown + strings.TrimSpace(strings.Join([]string{strconv.Itoa(size), program(size).Zip[:min(size, 20)]}, " ")); status != 0 || strings.TrimSpace(strings.SplitN(out, "\n", 2)[0]) != want {
						t.Errorf("%v, %d bytes: %q, %q, status %d, want %q", flags, size, out, errOut, status, want)
					}
					if strings.Contains(out, "open:") {
						t.Errorf("%v: the executable is still open: %q", flags, out)
					}
				}
			}
		})
	}
}

// checkMachO checks the parts of a Mach-O file that the kernel and codesign
// read: the last segment ends where the file does, and the signature has the
// hash of each page in front of it.
func checkMachO(t *testing.T, exe []byte) {
	t.Helper()
	f, err := macho.NewFile(bytes.NewReader(exe))
	if err != nil {
		t.Fatal(err)
	}
	linkedit := f.Segment("__LINKEDIT")
	if linkedit.Offset+linkedit.Filesz != uint64(len(exe)) || linkedit.Memsz < linkedit.Filesz || linkedit.Memsz%linkeditPageSize != 0 {
		t.Errorf("__LINKEDIT: %+v in a file of %d bytes", linkedit.SegmentHeader, len(exe))
	}
	signatures := 0
	for _, l := range f.Loads {
		raw := l.Raw()
		if binary.LittleEndian.Uint32(raw) != machoCodeSign {
			continue
		}
		signatures++
		off, size := int(binary.LittleEndian.Uint32(raw[8:])), int(binary.LittleEndian.Uint32(raw[12:]))
		if off+size != len(exe) || size != signatureSize(off) {
			t.Fatalf("the signature is at %d with %d bytes, in a file of %d", off, size, len(exe))
		}
		hashes := exe[off+superBlobSize+hashesOffset:]
		for page := 0; page*signPageSize < off; page++ {
			if sum := sha256.Sum256(exe[page*signPageSize : min((page+1)*signPageSize, off)]); !bytes.Equal(sum[:], hashes[page*32:page*32+32]) {
				t.Fatalf("the hash of page %d is wrong", page)
			}
		}
	}
	if signatures != 1 {
		t.Errorf("%d signatures", signatures)
	}
}

// TestCodesign checks the signature with codesign, for both architectures, and
// signs the file with it again.
func TestCodesign(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("needs codesign of macOS")
	}
	codesign := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("/usr/bin/codesign", args...).CombinedOutput(); err != nil {
			t.Errorf("codesign %q: %v\n%s", args, err, out)
		}
	}
	for _, goarch := range []string{"arm64", "amd64"} {
		plain := buildShow(t, "darwin", goarch)
		again := buildShow(t, "darwin", goarch, "-ldflags=-s -w")
		codesign("--force", "--sign", "-", again) // a runtime that codesign signed
		for _, runtimeFile := range []string{plain, again} {
			file := filepath.Join(t.TempDir(), "program")
			if err := os.WriteFile(file, embed(t, runtimeFile, program(1_000_000)), 0o755); err != nil {
				t.Fatal(err)
			}
			codesign("--verify", "--strict", file)
			codesign("--force", "--sign", "-", file)
			codesign("--verify", "--strict", file)
			if goarch != runtime.GOARCH {
				continue
			}
			if out, err := exec.Command(file).CombinedOutput(); err != nil || !strings.HasPrefix(string(out), shown+"1000000 0123") {
				t.Errorf("after another signature: %v, %q", err, out)
			}
		}
	}
}

// TestDamaged checks that an executable whose program is gone or another one
// says so, and ends with status 2.
func TestDamaged(t *testing.T) {
	file := buildShow(t, runtime.GOOS, runtime.GOARCH)
	exe := embed(t, file, program(100_000))
	at, err := findPlace(exe)
	if err != nil {
		t.Fatal(err)
	}
	offset := int(binary.LittleEndian.Uint64(exe[at+32:]))
	size := int(binary.LittleEndian.Uint64(exe[at+40:]))
	set := func(at int, b ...byte) func([]byte) []byte {
		return func(exe []byte) []byte {
			copy(exe[at:], b)
			return exe
		}
	}
	for _, tc := range []struct {
		name, want string
		change     func([]byte) []byte
	}{
		{"another id", "what is in its place is something else", set(offset+20, 1, 2, 3)},
		{"another magic", "what is in its place is something else", set(offset, 'x')},
		{"sizes", "its sizes are wrong", set(offset+32, 0xff, 0xff, 0xff)},
		{"huge sizes", "its sizes are wrong", set(offset+32, bytes.Repeat([]byte{0xff}, 16)...)},
		{"description", "its description cannot be read", set(offset+partSize, '[')},
		{"behind the end", "the file ends before it", set(at+38, 1)},
		{"overflow", "the file ends before it", set(at+32, bytes.Repeat([]byte{0xff}, 8)...)},
		{"another program", "what is in its place is something else", set(at+16, 1, 2, 3)},
	} {
		changed := tc.change(bytes.Clone(exe))
		if runtime.GOOS == "darwin" {
			// The kernel ends a process whose file is not the signed one.
			m, err := readMachO(changed)
			if err != nil {
				t.Fatal(err)
			}
			if changed, err = m.sign(t.Context(), changed[:m.end]); err != nil {
				t.Fatal(err)
			}
		}
		out, errOut, status := run(t, changed)
		if status != 2 || out != "" || strings.Count(errOut, "\n") != 1 || !strings.Contains(errOut, "cut off, stripped or replaced") || !strings.Contains(errOut, tc.want) {
			t.Errorf("%s: status %d, %q, %q", tc.name, status, out, errOut)
		}
	}
	if runtime.GOOS != "darwin" {
		for _, n := range []int{offset, offset + 10, offset + size - 1} {
			if out, errOut, status := run(t, exe[:n]); status != 2 || out != "" || !strings.Contains(errOut, "the file ends before it") {
				t.Errorf("cut off at %d: status %d, %q, %q", n, status, out, errOut)
			}
		}
	}
}

// TestRuntimeErrors checks the errors for files that are no executables of
// orochi.
func TestRuntimeErrors(t *testing.T) {
	for _, tc := range []struct{ name, want, data string }{
		{"empty", "no place for a program", ""},
		{"text", "no place for a program", "#!/bin/sh\n"},
		{"two places", "two places", string(place[:]) + string(place[:])},
		{"no executable", "no executable for macOS or Linux", string(place[:])},
		{"universal", "a universal binary", "\xca\xfe\xba\xbe" + string(place[:])},
		{"ELF, 32 bits", "64-bit", "\x7fELF\x01\x01" + strings.Repeat("\x00", 60) + string(place[:])},
		{"ELF, an object", "no executable", "\x7fELF\x02\x01" + strings.Repeat("\x00", 10) + "\x01" + strings.Repeat("\x00", 60) + string(place[:])},
		{"Mach-O, a library", "no executable", "\xcf\xfa\xed\xfe\x0c\x00\x00\x01\x00\x00\x00\x00\x06" + strings.Repeat("\x00", 60) + string(place[:])},
	} {
		if _, err := Embed(t.Context(), []byte(tc.data), program(10)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error with %q", tc.name, err, tc.want)
		}
	}
}

// TestDamagedMachO changes each number in the header of a Mach-O file, and
// cuts the file off: readMachO returns an error or a machO within the file.
func TestDamagedMachO(t *testing.T) {
	for _, goarch := range []string{"arm64", "amd64"} {
		exe, err := os.ReadFile(buildShow(t, "darwin", goarch))
		if err != nil {
			t.Fatal(err)
		}
		size := machoHeader + int(binary.LittleEndian.Uint32(exe[20:]))
		check := func(exe []byte) {
			m, err := readMachO(exe)
			if err != nil {
				return
			}
			if m.end > len(exe) || m.end < m.linkeditOff || m.linkeditOff < 0 || m.codeSign+codeSignSize > len(exe) || m.uuid+16 > len(exe) {
				t.Fatalf("%+v in a file of %d bytes", m, len(exe))
			}
		}
		for at := 0; at+4 <= size; at += 4 {
			old := binary.LittleEndian.Uint32(exe[at:])
			for _, v := range []uint32{0, 1, 7, 8, old + 1, old - 1, 0x7fffffff, 0x80000000, 0xffffffff} {
				binary.LittleEndian.PutUint32(exe[at:], v)
				check(exe)
			}
			binary.LittleEndian.PutUint32(exe[at:], old)
		}
		for n := range size {
			check(exe[:n])
		}
		if _, err := readMachO(exe[:len(exe)-1]); err == nil {
			t.Error("a file that lacks its last byte is taken")
		}
		if _, err := readMachO(append(exe, 0)); err == nil {
			t.Error("a file with a byte behind its last segment is taken")
		}
	}
}
