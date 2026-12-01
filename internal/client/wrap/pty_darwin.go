package wrap

import (
	"fmt"

	"golang.org/x/sys/unix"
)

const (
	getAttr      = unix.TIOCGETA
	setAttr      = unix.TIOCSETA
	setAttrDrain = unix.TIOCSETAW
)

// openPTY makes a new terminal pair: the side SeaTime holds, and the
// device the tool gets as its terminal. The device is /dev/ttysNNN, NNN
// being the minor number of the side SeaTime holds (what ptsname gives;
// not yet run on a Mac: when the device cannot be opened under that name,
// nothing is wrapped).
func openPTY() (master int, slave string, err error) {
	m, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, "", err
	}
	if err := unix.IoctlSetInt(m, unix.TIOCPTYGRANT, 0); err != nil {
		unix.Close(m)
		return -1, "", err
	}
	if err := unix.IoctlSetInt(m, unix.TIOCPTYUNLK, 0); err != nil {
		unix.Close(m)
		return -1, "", err
	}
	var st unix.Stat_t
	if err := unix.Fstat(m, &st); err != nil {
		unix.Close(m)
		return -1, "", err
	}
	return m, fmt.Sprintf("/dev/ttys%03d", unix.Minor(uint64(st.Rdev))), nil
}
