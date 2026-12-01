package presence

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"seatime/internal/client/idle"
)

// procTerminal finds the terminal of this process or its nearest ancestor
// (the AI tool's own terminal: the hook's stdin is a pipe) through /proc and
// reads its access time, which the kernel moves when keys arrive.
type procTerminal struct{}

func terminal() Terminal { return procTerminal{} }

func (procTerminal) Idle(context.Context) (time.Duration, error) {
	pid := os.Getpid()
	for i := 0; i < 6 && pid > 1; i++ {
		for _, fd := range []string{"0", "1", "2"} {
			dev, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/fd/" + fd)
			if err != nil || !(strings.HasPrefix(dev, "/dev/pts/") || strings.HasPrefix(dev, "/dev/tty")) {
				continue
			}
			var st syscall.Stat_t
			if err := syscall.Stat(dev, &st); err != nil {
				continue
			}
			return time.Since(time.Unix(st.Atim.Sec, st.Atim.Nsec)), nil
		}
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			break
		}
		if pid, err = ParseProcStatPPID(b); err != nil {
			break
		}
	}
	return 0, fmt.Errorf("no terminal: %w", ErrUnsupported)
}

// procOf reads a process's ids from /proc/<pid>/stat
// ("1234 (name) S ppid pgrp session tty_nr tpgid ...").
func procOf(pid int) (Proc, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return Proc{}, err
	}
	return ParseProcStat(pid, b)
}

// ParseProcStat reads the ids after the last ")" of /proc/<pid>/stat.
func ParseProcStat(pid int, stat []byte) (Proc, error) {
	s := string(stat)
	i := strings.LastIndex(s, ")")
	if i < 0 {
		return Proc{}, fmt.Errorf("proc stat: unexpected %q", s)
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 6 {
		return Proc{}, fmt.Errorf("proc stat: unexpected %q", s)
	}
	var n [5]int
	for j := range n {
		v, err := strconv.Atoi(f[j+1])
		if err != nil {
			return Proc{}, fmt.Errorf("proc stat: unexpected %q", s)
		}
		n[j] = v
	}
	return Proc{PID: pid, Parent: n[0], Group: n[1], TTY: uint64(uint32(n[3])), Front: n[4]}, nil
}

// TTYPath names a terminal by its device number as /proc gives it (the
// kernel's own encoding, the one stat returns): a pseudo terminal
// (major 136) or a virtual console (major 4). "" for any other device.
func TTYPath(dev uint64) string {
	major, minor := (dev>>8)&0xfff, (dev&0xff)|((dev>>12)&0xfff00)
	switch {
	case major == 136:
		return "/dev/pts/" + strconv.FormatUint(minor, 10)
	case major == 4 && minor < 64:
		return "/dev/tty" + strconv.FormatUint(minor, 10)
	}
	return ""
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
		return Term{}, false // not that device here (another /dev, a container)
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
	return int64(st.Atim.Sec), uint64(st.Rdev), nil
}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// The kernel moves a terminal's access time once per 8 s of wall time
// (tty_update_time in drivers/tty/tty_io.c), to the second of the first
// read in those 8 s.
const terminalStepS = 8

// x11Windows asks the X server for the active window's process. On Wayland
// it is not used: most compositors do not say which window is in front.
type x11Windows struct{ run run }

func windows(getenv func(string) string) Windows {
	if idle.Wayland(getenv) || getenv("DISPLAY") == "" {
		return nil
	}
	return x11Windows{run: execRun}
}

func (x x11Windows) FrontPID(ctx context.Context) (int, error) {
	out, err := x.run(ctx, "xprop", "-root", "_NET_ACTIVE_WINDOW")
	if err != nil {
		return 0, fmt.Errorf("xprop: %w", err)
	}
	id, err := ParseXpropActive(out)
	if err != nil {
		return 0, err
	}
	if out, err = x.run(ctx, "xprop", "-id", id, "_NET_WM_PID"); err != nil {
		return 0, fmt.Errorf("xprop: %w", err)
	}
	return ParseXpropPID(out)
}

func (x11Windows) Parent(pid int) (int, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, err
	}
	return ParseProcStatPPID(b)
}

// frontCheap: asking which window is in front starts no program here
// (xprop is a program).
const frontCheap = false
