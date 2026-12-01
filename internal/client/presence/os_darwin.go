package presence

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// psTerminal asks ps which terminal this process's nearest ancestor with
// one uses, and reads that device's access time.
type psTerminal struct{ run run }

func terminal() Terminal { return psTerminal{run: execRun} }

func (t psTerminal) Idle(ctx context.Context) (time.Duration, error) {
	pid := os.Getpid()
	for i := 0; i < 6 && pid > 1; i++ {
		out, err := t.run(ctx, "/bin/ps", "-o", "tty=,ppid=", "-p", strconv.Itoa(pid))
		if err != nil {
			break
		}
		f := strings.Fields(string(out))
		if len(f) == 2 && f[0] != "??" && f[0] != "-" {
			var st syscall.Stat_t
			if err := syscall.Stat("/dev/"+f[0], &st); err == nil {
				return time.Since(time.Unix(st.Atimespec.Sec, st.Atimespec.Nsec)), nil
			}
		}
		if len(f) < 2 {
			break
		}
		if pid, err = strconv.Atoi(f[len(f)-1]); err != nil {
			break
		}
	}
	return 0, fmt.Errorf("no terminal: %w", ErrUnsupported)
}

// procOf asks the kernel for a process's ids (sysctl kern.proc.pid: no
// program is started, no permission is needed for the user's own
// processes).
func procOf(pid int) (Proc, error) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return Proc{}, err
	}
	p := Proc{PID: pid, Parent: int(k.Eproc.Ppid), Group: int(k.Eproc.Pgid), Front: int(k.Eproc.Tpgid)}
	if k.Eproc.Tdev != -1 { // NODEV
		p.TTY = uint64(uint32(k.Eproc.Tdev))
	}
	return p, nil
}

// TTYPath names a pseudo terminal by its device number: /dev/ttysNNN,
// where NNN is the minor number. The caller checks the device it finds
// there has that number.
func TTYPath(dev uint64) string {
	if dev == 0 {
		return ""
	}
	return fmt.Sprintf("/dev/ttys%03d", unix.Minor(dev))
}

func toolTerminal() (Term, bool) {
	var chain []Proc
	for pid, i := os.Getpid(), 0; pid > 1 && i < 16; i++ {
		p, err := procOf(pid)
		if err != nil {
			break
		}
		chain = append(chain, p)
		pid = p.Parent
	}
	pid, dev, ok := ToolOf(chain)
	path := TTYPath(dev)
	if !ok || path == "" {
		return Term{}, false
	}
	if _, rdev, err := terminalClock(path); err != nil || rdev != dev {
		return Term{}, false // not a pseudo terminal named that way
	}
	return Term{Path: path, Rdev: dev, PID: pid}, true
}

func terminalClock(path string) (int64, uint64, error) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return 0, 0, err
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFCHR {
		return 0, 0, fmt.Errorf("%s: not a terminal: %w", path, ErrUnsupported)
	}
	return st.Atimespec.Sec, uint64(uint32(st.Rdev)), nil
}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// macOS moves a terminal's access time at each read, so one reading tells
// apart what the daemon's own step does (believed from the kernel source;
// not yet seen on a real Mac).
const terminalStepS = 5

// macWindows asks Launch Services for the front app's process (lsappinfo;
// believed to need no permission prompt, unverified until a real Mac run).
type macWindows struct{ run run }

func windows(func(string) string) Windows { return macWindows{run: execRun} }

func (m macWindows) FrontPID(ctx context.Context) (int, error) {
	asn, err := m.run(ctx, "/usr/bin/lsappinfo", "front")
	if err != nil {
		return 0, fmt.Errorf("lsappinfo: %w", err)
	}
	out, err := m.run(ctx, "/usr/bin/lsappinfo", "info", "-only", "pid", strings.TrimSpace(string(asn)))
	if err != nil {
		return 0, fmt.Errorf("lsappinfo: %w", err)
	}
	return ParseLsappinfoPID(out)
}

func (m macWindows) Parent(pid int) (int, error) {
	out, err := m.run(context.Background(), "/bin/ps", "-o", "ppid=", "-p", strconv.Itoa(pid))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// frontCheap: asking which window is in front starts no program here
// (lsappinfo is a program).
const frontCheap = false
