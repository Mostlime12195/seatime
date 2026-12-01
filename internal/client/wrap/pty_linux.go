package wrap

import (
	"strconv"

	"golang.org/x/sys/unix"
)

const (
	getAttr      = unix.TCGETS
	setAttr      = unix.TCSETS
	setAttrDrain = unix.TCSETSW
)

// openPTY makes a new terminal pair: the side SeaTime holds, and the
// device the tool gets as its terminal.
func openPTY() (master int, slave string, err error) {
	m, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, "", err
	}
	if err := unix.IoctlSetPointerInt(m, unix.TIOCSPTLCK, 0); err != nil {
		unix.Close(m)
		return -1, "", err
	}
	n, err := unix.IoctlGetUint32(m, unix.TIOCGPTN)
	if err != nil {
		unix.Close(m)
		return -1, "", err
	}
	return m, "/dev/pts/" + strconv.FormatUint(uint64(n), 10), nil
}
