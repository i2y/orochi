//go:build darwin || linux

// The linux terminal operations of termios.go: what the tc* functions of
// the C library do (termios(3)), over the ioctls of golang.org/x/sys/unix,
// and the constants of the linux headers. orochi: the baud rates that the
// C library encodes into c_cflag of the kernel termios are the ones the
// kernel keeps in c_ispeed and c_ospeed, which the ioctls carry already.

package vm

import (
	"golang.org/x/sys/unix"
)

// The indexes and flags of termios.go (linux's <termios.h>).
const (
	termiosNCCS   = 19
	termiosVMIN   = 6
	termiosVTIME  = 5
	termiosICANON = 0x0002
	termiosVSTOP  = 8
	termiosVSTART = 9
)

// The actions of tcsetattr, tcflush and tcflow (linux's <termios.h>).
const (
	tcTCSANOW   = 0
	tcTCSADRAIN = 1
	tcTCSAFLUSH = 2

	tcTCIFLUSH  = 0
	tcTCOFLUSH  = 1
	tcTCIOFLUSH = 2

	tcTCOOFF = 0
	tcTCOON  = 1
	tcTCIOFF = 2
	tcTCION  = 3
)

// termiosTcgetattr behaves as tcgetattr: the TCGETS ioctl.
func termiosTcgetattr(fd int) (*unix.Termios, int) {
	mode, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return nil, int(err.(unix.Errno))
	}
	return mode, 0
}

// termiosTcsetattr behaves as tcsetattr: the TCSETS, TCSETSW or TCSETSF
// ioctl of the action, EINVAL for another.
func termiosTcsetattr(fd int, when int, mode *unix.Termios) int {
	var cmd uint
	switch when {
	case tcTCSANOW:
		cmd = unix.TCSETS
	case tcTCSADRAIN:
		cmd = unix.TCSETSW
	case tcTCSAFLUSH:
		cmd = unix.TCSETSF
	default:
		return int(unix.EINVAL)
	}
	if err := unix.IoctlSetTermios(fd, cmd, mode); err != nil {
		return int(err.(unix.Errno))
	}
	return 0
}

// termiosTcsendbreak behaves as tcsendbreak: the TCSBRK ioctl with a
// zero argument, the duration unused.
func termiosTcsendbreak(fd, duration int) int {
	if err := unix.IoctlSetInt(fd, unix.TCSBRK, 0); err != nil {
		return int(err.(unix.Errno))
	}
	return 0
}

// termiosTcdrain behaves as tcdrain: the TCSBRK ioctl with an argument
// of one.
func termiosTcdrain(fd int) int {
	if err := unix.IoctlSetInt(fd, unix.TCSBRK, 1); err != nil {
		return int(err.(unix.Errno))
	}
	return 0
}

// termiosTcflush behaves as tcflush: the TCFLSH ioctl of the queue
// selector, EINVAL for an invalid one.
func termiosTcflush(fd, queue int) int {
	if queue != tcTCIFLUSH && queue != tcTCOFLUSH && queue != tcTCIOFLUSH {
		return int(unix.EINVAL)
	}
	if err := unix.IoctlSetInt(fd, unix.TCFLSH, queue); err != nil {
		return int(err.(unix.Errno))
	}
	return 0
}

// termiosTcflow behaves as tcflow: the TCXONC ioctl of the action,
// EINVAL for an invalid one.
func termiosTcflow(fd, action int) int {
	if action != tcTCOOFF && action != tcTCOON && action != tcTCIOFF && action != tcTCION {
		return int(unix.EINVAL)
	}
	if err := unix.IoctlSetInt(fd, unix.TCXONC, action); err != nil {
		return int(err.(unix.Errno))
	}
	return 0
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
func termiosCfgetispeed(mode *unix.Termios) uint64 { return uint64(mode.Ispeed) }
func termiosCfgetospeed(mode *unix.Termios) uint64 { return uint64(mode.Ospeed) }

// termiosCfsetispeed and termiosCfsetospeed are cfsetispeed and
// cfsetospeed: they set the fields of the structure.
func termiosCfsetispeed(mode *unix.Termios, speed int64) { mode.Ispeed = uint32(speed) }
func termiosCfsetospeed(mode *unix.Termios, speed int64) { mode.Ospeed = uint32(speed) }

// termiosTcflag converts the long of the list to tcflag_t.
func termiosTcflag(num int64) uint32 { return uint32(num) }

// termiosConstants are the constants of the termios module on linux:
// the termios_constants table of Modules/termios.c as the headers of
// linux define them.
var termiosConstants = []struct {
	name  string
	value int64
}{
	{"B0", unix.B0},
	{"B50", unix.B50},
	{"B75", unix.B75},
	{"B110", unix.B110},
	{"B134", unix.B134},
	{"B150", unix.B150},
	{"B200", unix.B200},
	{"B300", unix.B300},
	{"B600", unix.B600},
	{"B1200", unix.B1200},
	{"B1800", unix.B1800},
	{"B2400", unix.B2400},
	{"B4800", unix.B4800},
	{"B9600", unix.B9600},
	{"B19200", unix.B19200},
	{"B38400", unix.B38400},
	{"B57600", unix.B57600},
	{"B115200", unix.B115200},
	{"B230400", unix.B230400},
	{"B460800", unix.B460800},
	{"B500000", unix.B500000},
	{"B576000", unix.B576000},
	{"B921600", unix.B921600},
	{"B1000000", unix.B1000000},
	{"B1152000", unix.B1152000},
	{"B1500000", unix.B1500000},
	{"B2000000", unix.B2000000},
	{"B2500000", unix.B2500000},
	{"B3000000", unix.B3000000},
	{"B3500000", unix.B3500000},
	{"B4000000", unix.B4000000},

	{"CBAUDEX", unix.CBAUDEX},

	{"TCSANOW", 0},
	{"TCSADRAIN", 1},
	{"TCSAFLUSH", 2},

	{"TCIFLUSH", 0},
	{"TCOFLUSH", 1},
	{"TCIOFLUSH", 2},

	{"TCOOFF", 0},
	{"TCOON", 1},
	{"TCIOFF", 2},
	{"TCION", 3},

	{"IGNBRK", unix.IGNBRK},
	{"BRKINT", unix.BRKINT},
	{"IGNPAR", unix.IGNPAR},
	{"PARMRK", unix.PARMRK},
	{"INPCK", unix.INPCK},
	{"ISTRIP", unix.ISTRIP},
	{"INLCR", unix.INLCR},
	{"IGNCR", unix.IGNCR},
	{"ICRNL", unix.ICRNL},
	{"IUCLC", unix.IUCLC},
	{"IXON", unix.IXON},
	{"IXANY", unix.IXANY},
	{"IXOFF", unix.IXOFF},
	{"IMAXBEL", unix.IMAXBEL},
	{"IUTF8", unix.IUTF8},

	{"OPOST", unix.OPOST},
	{"OLCUC", unix.OLCUC},
	{"ONLCR", unix.ONLCR},
	{"OCRNL", unix.OCRNL},
	{"ONOCR", unix.ONOCR},
	{"ONLRET", unix.ONLRET},
	{"OFILL", unix.OFILL},
	{"OFDEL", unix.OFDEL},
	{"NLDLY", unix.NLDLY},
	{"CRDLY", unix.CRDLY},
	{"TABDLY", unix.TABDLY},
	{"BSDLY", unix.BSDLY},
	{"VTDLY", unix.VTDLY},
	{"FFDLY", unix.FFDLY},

	{"NL0", unix.NL0},
	{"NL1", unix.NL1},
	{"CR0", unix.CR0},
	{"CR1", unix.CR1},
	{"CR2", unix.CR2},
	{"CR3", unix.CR3},
	{"TAB0", unix.TAB0},
	{"TAB1", unix.TAB1},
	{"TAB2", unix.TAB2},
	{"TAB3", unix.TAB3},
	{"BS0", unix.BS0},
	{"BS1", unix.BS1},
	{"VT0", unix.VT0},
	{"VT1", unix.VT1},
	{"FF0", unix.FF0},
	{"FF1", unix.FF1},

	{"CSIZE", unix.CSIZE},
	{"CSTOPB", unix.CSTOPB},
	{"CREAD", unix.CREAD},
	{"PARENB", unix.PARENB},
	{"PARODD", unix.PARODD},
	{"HUPCL", unix.HUPCL},
	{"CLOCAL", unix.CLOCAL},
	{"CIBAUD", unix.CIBAUD},
	{"CRTSCTS", unix.CRTSCTS},

	{"CS5", unix.CS5},
	{"CS6", unix.CS6},
	{"CS7", unix.CS7},
	{"CS8", unix.CS8},

	{"ISIG", unix.ISIG},
	{"ICANON", unix.ICANON},
	{"XCASE", unix.XCASE},
	{"ECHO", unix.ECHO},
	{"ECHOE", unix.ECHOE},
	{"ECHOK", unix.ECHOK},
	{"ECHONL", unix.ECHONL},
	{"ECHOCTL", unix.ECHOCTL},
	{"ECHOPRT", unix.ECHOPRT},
	{"ECHOKE", unix.ECHOKE},
	{"FLUSHO", unix.FLUSHO},
	{"NOFLSH", unix.NOFLSH},
	{"TOSTOP", unix.TOSTOP},
	{"PENDIN", unix.PENDIN},
	{"IEXTEN", unix.IEXTEN},
	{"EXTPROC", unix.EXTPROC},

	{"VINTR", unix.VINTR},
	{"VQUIT", unix.VQUIT},
	{"VERASE", unix.VERASE},
	{"VKILL", unix.VKILL},
	{"VEOF", unix.VEOF},
	{"VTIME", unix.VTIME},
	{"VMIN", unix.VMIN},
	{"VSWTC", unix.VSWTC},
	{"VSWTCH", unix.VSWTC},
	{"VSTART", unix.VSTART},
	{"VSTOP", unix.VSTOP},
	{"VSUSP", unix.VSUSP},
	{"VEOL", unix.VEOL},
	{"VREPRINT", unix.VREPRINT},
	{"VDISCARD", unix.VDISCARD},
	{"VWERASE", unix.VWERASE},
	{"VLNEXT", unix.VLNEXT},
	{"VEOL2", unix.VEOL2},

	{"CBAUD", unix.CBAUD},
	{"TIOCEXCL", unix.TIOCEXCL},
	{"TIOCGPGRP", unix.TIOCGPGRP},
	{"TIOCGWINSZ", unix.TIOCGWINSZ},
	{"TIOCMBIC", unix.TIOCMBIC},
	{"TIOCMBIS", unix.TIOCMBIS},
	{"TIOCMGET", unix.TIOCMGET},
	{"TIOCMSET", unix.TIOCMSET},
	{"TIOCM_CAR", unix.TIOCM_CAR},
	{"TIOCM_CD", unix.TIOCM_CD},
	{"TIOCM_CTS", unix.TIOCM_CTS},
	{"TIOCM_DSR", unix.TIOCM_DSR},
	{"TIOCM_DTR", unix.TIOCM_DTR},
	{"TIOCM_LE", unix.TIOCM_LE},
	{"TIOCM_RI", unix.TIOCM_RI},
	{"TIOCM_RNG", unix.TIOCM_RNG},
	{"TIOCM_RTS", unix.TIOCM_RTS},
	{"TIOCM_SR", unix.TIOCM_SR},
	{"TIOCM_ST", unix.TIOCM_ST},
	{"TIOCNOTTY", unix.TIOCNOTTY},
	{"TIOCOUTQ", unix.TIOCOUTQ},
	{"TIOCPKT", unix.TIOCPKT},
	{"TIOCSCTTY", unix.TIOCSCTTY},
	{"TIOCSETD", unix.TIOCSETD},
	{"TIOCSPGRP", unix.TIOCSPGRP},
	{"TIOCSTI", unix.TIOCSTI},
	{"TIOCSWINSZ", unix.TIOCSWINSZ},
	{"TCGETS", unix.TCGETS},
	{"TCSETS", unix.TCSETS},
	{"TCSETSF", unix.TCSETSF},
	{"TCSETSW", unix.TCSETSW},
	{"TCFLSH", unix.TCFLSH},
	{"TCXONC", unix.TCXONC},
	{"TCSBRK", unix.TCSBRK},
	{"TIOCCONS", unix.TIOCCONS},
	{"TIOCGETD", unix.TIOCGETD},
	{"TIOCGSERIAL", unix.TIOCGSERIAL},
	{"TIOCSSERIAL", unix.TIOCSSERIAL},

	{"NCCS", 19},
	{"FIONREAD", unix.TIOCINQ},

	{"_POSIX_VDISABLE", 0},
}
