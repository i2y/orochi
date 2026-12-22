//go:build darwin || linux

// The linux terminal operations of termios.go, over the ioctls of
// golang.org/x/sys/unix, and the constants of the linux headers.

package vm

import (
	"golang.org/x/sys/unix"
)

// The indexes and flags of termios.go (linux's <termios.h>).
const (
	termiosNCCS   = 32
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

// termiosMode is the struct termios of <termios.h>.
type termiosMode struct {
	Iflag  uint32
	Oflag  uint32
	Cflag  uint32
	Lflag  uint32
	Line   uint8
	Cc     [termiosNCCS]uint8
	Ispeed uint32
	Ospeed uint32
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
	{"XTABS", 6144},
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
	{"CDSUSP", 25},
	{"CEOF", 4},
	{"CEOL", 0},
	{"CEOT", 4},
	{"CERASE", 127},
	{"CFLUSH", 15},
	{"CINTR", 3},
	{"CKILL", 21},
	{"CLNEXT", 22},
	{"CQUIT", 28},
	{"CRPRNT", 18},
	{"CSTART", 17},
	{"CSTOP", 19},
	{"CSUSP", 26},
	{"CWERASE", 23},
	{"EXTA", 14},
	{"EXTB", 15},
	{"FIOASYNC", 21586},
	{"FIOCLEX", 21585},
	{"FIONBIO", 21537},
	{"FIONCLEX", 21584},
	{"FIONREAD", unix.TIOCINQ},
	{"IOCSIZE_MASK", 1073676288},
	{"IOCSIZE_SHIFT", 16},
	{"NCC", 8},
	{"NCCS", termiosNCCS},
	{"N_MOUSE", 2},
	{"N_PPP", 3},
	{"N_SLIP", 1},
	{"N_STRIP", 4},
	{"N_TTY", 0},
	{"TCFLSH", unix.TCFLSH},
	{"TCGETA", 21509},
	{"TCGETS", unix.TCGETS},
	{"TCSBRK", unix.TCSBRK},
	{"TCSBRKP", 21541},
	{"TCSETA", 21510},
	{"TCSETAF", 21512},
	{"TCSETAW", 21511},
	{"TCSETS", unix.TCSETS},
	{"TCSETSF", unix.TCSETSF},
	{"TCSETSW", unix.TCSETSW},
	{"TCXONC", unix.TCXONC},
	{"TIOCCONS", unix.TIOCCONS},
	{"TIOCEXCL", unix.TIOCEXCL},
	{"TIOCGETD", unix.TIOCGETD},
	{"TIOCGICOUNT", 21597},
	{"TIOCGLCKTRMIOS", 21590},
	{"TIOCGPGRP", unix.TIOCGPGRP},
	{"TIOCGSERIAL", unix.TIOCGSERIAL},
	{"TIOCGSOFTCAR", 21529},
	{"TIOCGWINSZ", unix.TIOCGWINSZ},
	{"TIOCINQ", 21531},
	{"TIOCLINUX", 21532},
	{"TIOCMBIC", unix.TIOCMBIC},
	{"TIOCMBIS", unix.TIOCMBIS},
	{"TIOCMGET", unix.TIOCMGET},
	{"TIOCMIWAIT", 21596},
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
	{"TIOCNXCL", 21517},
	{"TIOCOUTQ", unix.TIOCOUTQ},
	{"TIOCPKT", unix.TIOCPKT},
	{"TIOCPKT_DATA", 0},
	{"TIOCPKT_DOSTOP", 32},
	{"TIOCPKT_FLUSHREAD", 1},
	{"TIOCPKT_FLUSHWRITE", 2},
	{"TIOCPKT_NOSTOP", 16},
	{"TIOCPKT_START", 8},
	{"TIOCPKT_STOP", 4},
	{"TIOCSCTTY", unix.TIOCSCTTY},
	{"TIOCSERCONFIG", 21587},
	{"TIOCSERGETLSR", 21593},
	{"TIOCSERGETMULTI", 21594},
	{"TIOCSERGSTRUCT", 21592},
	{"TIOCSERGWILD", 21588},
	{"TIOCSERSETMULTI", 21595},
	{"TIOCSERSWILD", 21589},
	{"TIOCSER_TEMT", 1},
	{"TIOCSETD", unix.TIOCSETD},
	{"TIOCSLCKTRMIOS", 21591},
	{"TIOCSPGRP", unix.TIOCSPGRP},
	{"TIOCSSERIAL", unix.TIOCSSERIAL},
	{"TIOCSSOFTCAR", 21530},
	{"TIOCSTI", unix.TIOCSTI},
	{"TIOCSWINSZ", unix.TIOCSWINSZ},
	{"_POSIX_VDISABLE", 0},
}
