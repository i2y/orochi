//go:build darwin || linux

// The darwin terminal operations of termios.go: what Apple's Libc's
// tc* functions do, over the ioctls of golang.org/x/sys/unix, and the
// constants of the darwin headers.

package vm

import (
	"golang.org/x/sys/unix"
)

// The indexes and flags of termios.go (darwin's <termios.h>).
const (
	termiosNCCS   = 20
	termiosVMIN   = 16
	termiosVTIME  = 17
	termiosICANON = 0x00000100
	termiosVSTOP  = 13
	termiosVSTART = 12
	// _POSIX_VDISABLE is unistd's on darwin.
	posixVDISABLE = 0xff
)

// The actions of tcsetattr, tcflush and tcflow (darwin's <termios.h>).
const (
	tcTCSANOW   = 0
	tcTCSADRAIN = 1
	tcTCSAFLUSH = 2
	tcTCSASOFT  = 0x10

	tcTCIFLUSH  = 1
	tcTCOFLUSH  = 2
	tcTCIOFLUSH = 3

	tcTCOOFF = 1
	tcTCOON  = 2
	tcTCIOFF = 3
	tcTCION  = 4
)

// termiosTcgetattr is Libc's tcgetattr: the TIOCGETA ioctl.
func termiosTcgetattr(fd int) (*unix.Termios, int) {
	mode, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		return nil, int(err.(unix.Errno))
	}
	return mode, 0
}

// termiosTcsetattr is Libc's tcsetattr: the TIOCSETA, TIOCSETAW or
// TIOCSETAF ioctl of the action, EINVAL for another.
func termiosTcsetattr(fd int, when int, mode *unix.Termios) int {
	var cmd uint
	switch when &^ tcTCSASOFT {
	case tcTCSANOW:
		cmd = unix.TIOCSETA
	case tcTCSADRAIN:
		cmd = unix.TIOCSETAW
	case tcTCSAFLUSH:
		cmd = unix.TIOCSETAF
	default:
		return int(unix.EINVAL)
	}
	if err := unix.IoctlSetTermios(fd, cmd, mode); err != nil {
		return int(err.(unix.Errno))
	}
	return 0
}

// termiosTcsendbreak is Libc's tcsendbreak: the TIOCSBRK ioctl, the
// duration unused.
func termiosTcsendbreak(fd, duration int) int {
	if err := unix.IoctlSetInt(fd, unix.TIOCSBRK, 0); err != nil {
		return int(err.(unix.Errno))
	}
	return 0
}

// termiosTcdrain is Libc's tcdrain: the TIOCDRAIN ioctl.
func termiosTcdrain(fd int) int {
	if err := unix.IoctlSetInt(fd, unix.TIOCDRAIN, 0); err != nil {
		return int(err.(unix.Errno))
	}
	return 0
}

// termiosTcflush is Libc's tcflush: the queue selector as FREAD and
// FWRITE (EINVAL for another) to the TIOCFLUSH ioctl.
func termiosTcflush(fd, queue int) int {
	var which int
	switch queue {
	case tcTCIFLUSH:
		which = 1 // FREAD
	case tcTCOFLUSH:
		which = 2 // FWRITE
	case tcTCIOFLUSH:
		which = 1 | 2 // FREAD | FWRITE
	default:
		return int(unix.EINVAL)
	}
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCFLUSH, which); err != nil {
		return int(err.(unix.Errno))
	}
	return 0
}

// termiosTcflow is Libc's tcflow: TIOCSTOP or TIOCSTART for the output
// actions, the VSTOP or VSTART character written for the input ones,
// EINVAL for another action.
func termiosTcflow(fd, action int) int {
	switch action {
	case tcTCOOFF, tcTCOON:
		cmd := uint(unix.TIOCSTOP)
		if action == tcTCOON {
			cmd = unix.TIOCSTART
		}
		if err := unix.IoctlSetInt(fd, cmd, 0); err != nil {
			return int(err.(unix.Errno))
		}
		return 0
	case tcTCIOFF, tcTCION:
		mode, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
		if err != nil {
			return int(err.(unix.Errno))
		}
		c := mode.Cc[termiosVSTART]
		if action == tcTCIOFF {
			c = mode.Cc[termiosVSTOP]
		}
		if c != posixVDISABLE {
			if err := writeByte(fd, c); err != 0 {
				return err
			}
		}
		return 0
	default:
		return int(unix.EINVAL)
	}
}

// writeByte writes the byte c to fd: the errno, 0 on success.
func writeByte(fd int, c byte) int {
	for {
		n, err := unix.Write(fd, []byte{c})
		if err == nil && n == 1 {
			return 0
		}
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return int(err.(unix.Errno))
		}
		return int(unix.EIO)
	}
}

// termiosTcgetwinsize is the TIOCGWINSZ ioctl.
func termiosTcgetwinsize(fd int) (*unix.Winsize, int) {
	w, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil {
		return nil, int(err.(unix.Errno))
	}
	return w, 0
}

// termiosTcsetwinsize is the TIOCSWINSZ ioctl.
func termiosTcsetwinsize(fd int, w *unix.Winsize) int {
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, w); err != nil {
		return int(err.(unix.Errno))
	}
	return 0
}

// termiosCfgetispeed and termiosCfgetospeed are cfgetispeed and
// cfgetospeed: the fields of the structure.
func termiosCfgetispeed(mode *unix.Termios) uint64 { return mode.Ispeed }
func termiosCfgetospeed(mode *unix.Termios) uint64 { return mode.Ospeed }

// termiosCfsetispeed and termiosCfsetospeed are cfsetispeed and
// cfsetospeed: they set the fields of the structure.
func termiosCfsetispeed(mode *unix.Termios, speed int64) int {
	mode.Ispeed = uint64(speed)
	return 0
}

func termiosCfsetospeed(mode *unix.Termios, speed int64) int {
	mode.Ospeed = uint64(speed)
	return 0
}

// termiosTcflag converts the long of the list to tcflag_t.
func termiosTcflag(num int64) uint64 { return uint64(num) }

// termiosConstants are the constants of the termios module on darwin:
// the termios_constants table of Modules/termios.c as the headers of
// darwin define them (the values are those of the xnu headers, checked
// against CPython 3.14.6 on darwin/arm64).
var termiosConstants = []struct {
	name  string
	value int64
}{
	{"ALTWERASE", 512},
	{"B0", 0},
	{"B110", 110},
	{"B115200", 115200},
	{"B1200", 1200},
	{"B134", 134},
	{"B14400", 14400},
	{"B150", 150},
	{"B1800", 1800},
	{"B19200", 19200},
	{"B200", 200},
	{"B230400", 230400},
	{"B2400", 2400},
	{"B28800", 28800},
	{"B300", 300},
	{"B38400", 38400},
	{"B4800", 4800},
	{"B50", 50},
	{"B57600", 57600},
	{"B600", 600},
	{"B7200", 7200},
	{"B75", 75},
	{"B76800", 76800},
	{"B9600", 9600},
	{"BRKINT", 2},
	{"BS0", 0},
	{"BS1", 32768},
	{"BSDLY", 32768},
	{"CCAR_OFLOW", 1048576},
	{"CCTS_OFLOW", 65536},
	{"CDSR_OFLOW", 524288},
	{"CDSUSP", 25},
	{"CDTR_IFLOW", 262144},
	{"CEOF", 4},
	{"CEOL", 255},
	{"CEOT", 4},
	{"CERASE", 127},
	{"CFLUSH", 15},
	{"CIGNORE", 1},
	{"CINTR", 3},
	{"CKILL", 21},
	{"CLNEXT", 22},
	{"CLOCAL", 32768},
	{"CQUIT", 28},
	{"CR0", 0},
	{"CR1", 4096},
	{"CR2", 8192},
	{"CR3", 12288},
	{"CRDLY", 12288},
	{"CREAD", 2048},
	{"CRPRNT", 18},
	{"CRTSCTS", 196608},
	{"CRTS_IFLOW", 131072},
	{"CS5", 0},
	{"CS6", 256},
	{"CS7", 512},
	{"CS8", 768},
	{"CSIZE", 768},
	{"CSTART", 17},
	{"CSTOP", 19},
	{"CSTOPB", 1024},
	{"CSUSP", 26},
	{"CWERASE", 23},
	{"ECHO", 8},
	{"ECHOCTL", 64},
	{"ECHOE", 2},
	{"ECHOK", 4},
	{"ECHOKE", 1},
	{"ECHONL", 16},
	{"ECHOPRT", 32},
	{"EXTA", 19200},
	{"EXTB", 38400},
	{"EXTPROC", 2048},
	{"FF0", 0},
	{"FF1", 16384},
	{"FFDLY", 16384},
	{"FIOASYNC", 2147772029},
	{"FIOCLEX", 536897025},
	{"FIONBIO", 2147772030},
	{"FIONCLEX", 536897026},
	{"FIONREAD", 1074030207},
	{"FLUSHO", 8388608},
	{"HUPCL", 16384},
	{"ICANON", 256},
	{"ICRNL", 256},
	{"IEXTEN", 1024},
	{"IGNBRK", 1},
	{"IGNCR", 128},
	{"IGNPAR", 4},
	{"IMAXBEL", 8192},
	{"INLCR", 64},
	{"INPCK", 16},
	{"ISIG", 128},
	{"ISTRIP", 32},
	{"IUTF8", 16384},
	{"IXANY", 2048},
	{"IXOFF", 1024},
	{"IXON", 512},
	{"MDMBUF", 1048576},
	{"NCCS", 20},
	{"NL0", 0},
	{"NL1", 256},
	{"NL2", 512},
	{"NL3", 768},
	{"NLDLY", 768},
	{"NOFLSH", 2147483648},
	{"NOKERNINFO", 33554432},
	{"OCRNL", 16},
	{"OFDEL", 131072},
	{"OFILL", 128},
	{"ONLCR", 2},
	{"ONLRET", 64},
	{"ONOCR", 32},
	{"ONOEOT", 8},
	{"OPOST", 1},
	{"OXTABS", 4},
	{"PARENB", 4096},
	{"PARMRK", 8},
	{"PARODD", 8192},
	{"PENDIN", 536870912},
	{"TAB0", 0},
	{"TAB1", 1024},
	{"TAB2", 2048},
	{"TAB3", 4},
	{"TABDLY", 3076},
	{"TCIFLUSH", 1},
	{"TCIOFF", 3},
	{"TCIOFLUSH", 3},
	{"TCION", 4},
	{"TCOFLUSH", 2},
	{"TCOOFF", 1},
	{"TCOON", 2},
	{"TCSADRAIN", 1},
	{"TCSAFLUSH", 2},
	{"TCSANOW", 0},
	{"TCSASOFT", 16},
	{"TIOCCONS", 2147775586},
	{"TIOCEXCL", 536900621},
	{"TIOCGETD", 1074033690},
	{"TIOCGPGRP", 1074033783},
	{"TIOCGSIZE", 1074295912},
	{"TIOCGWINSZ", 1074295912},
	{"TIOCMBIC", 2147775595},
	{"TIOCMBIS", 2147775596},
	{"TIOCMGET", 1074033770},
	{"TIOCMSET", 2147775597},
	{"TIOCM_CAR", 64},
	{"TIOCM_CD", 64},
	{"TIOCM_CTS", 32},
	{"TIOCM_DSR", 256},
	{"TIOCM_DTR", 2},
	{"TIOCM_LE", 1},
	{"TIOCM_RI", 128},
	{"TIOCM_RNG", 128},
	{"TIOCM_RTS", 4},
	{"TIOCM_SR", 16},
	{"TIOCM_ST", 8},
	{"TIOCNOTTY", 536900721},
	{"TIOCNXCL", 536900622},
	{"TIOCOUTQ", 1074033779},
	{"TIOCPKT", 2147775600},
	{"TIOCPKT_DATA", 0},
	{"TIOCPKT_DOSTOP", 32},
	{"TIOCPKT_FLUSHREAD", 1},
	{"TIOCPKT_FLUSHWRITE", 2},
	{"TIOCPKT_NOSTOP", 16},
	{"TIOCPKT_START", 8},
	{"TIOCPKT_STOP", 4},
	{"TIOCSCTTY", 536900705},
	{"TIOCSETD", 2147775515},
	{"TIOCSPGRP", 2147775606},
	{"TIOCSSIZE", 2148037735},
	{"TIOCSTI", 2147578994},
	{"TIOCSWINSZ", 2148037735},
	{"TOSTOP", 4194304},
	{"VDISCARD", 15},
	{"VDSUSP", 11},
	{"VEOF", 0},
	{"VEOL", 1},
	{"VEOL2", 2},
	{"VERASE", 3},
	{"VINTR", 8},
	{"VKILL", 5},
	{"VLNEXT", 14},
	{"VMIN", 16},
	{"VQUIT", 9},
	{"VREPRINT", 6},
	{"VSTART", 12},
	{"VSTATUS", 18},
	{"VSTOP", 13},
	{"VSUSP", 10},
	{"VT0", 0},
	{"VT1", 65536},
	{"VTDLY", 65536},
	{"VTIME", 17},
	{"VWERASE", 4},
	{"_POSIX_VDISABLE", 255},
}
