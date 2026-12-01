//go:build linux || darwin

package wrap

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"seatime/internal/client/keys"
	"seatime/internal/client/presence"
)

// Supported: this system can wrap a tool.
const Supported = true

// Exec runs the tool directly, in place of this process: what happens
// whenever wrapping is not possible.
func Exec(real string, args []string) error {
	return syscall.Exec(real, append([]string{real}, args...), os.Environ())
}

// Check reports whether a terminal for a tool can be made here, without
// starting anything.
func Check() error {
	master, slave, err := openPTY()
	if err != nil {
		return err
	}
	defer unix.Close(master)
	fd, err := unix.Open(slave, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("%s: %w", slave, err)
	}
	unix.Close(fd)
	if _, _, err := presence.TerminalClock(slave); err != nil {
		return err
	}
	return nil
}

type proxy struct {
	in, out int // the person's terminal
	master  int // SeaTime's side of the tool's terminal
	orig    *unix.Termios
	raw     *unix.Termios

	mu      sync.Mutex
	counter keys.Counter
	broken  bool // counting failed: the bytes still flow
	file    *keys.File
	wq      chan wreq

	tool int // the tool's process group (0: not known yet)
}

type wreq struct {
	now  bool
	done chan struct{}
}

// Run starts the tool behind a terminal of its own and returns its exit
// code when it is over. An error means the tool was not started and the
// terminal is as it was: the caller runs the tool directly.
func Run(o Options) (code int, err error) {
	p := &proxy{in: 0, out: 1, master: -1, wq: make(chan wreq, 1)}
	if p.orig, err = unix.IoctlGetTermios(p.in, getAttr); err != nil {
		return 0, fmt.Errorf("input is not a terminal: %w", err)
	}
	if _, err := unix.IoctlGetTermios(p.out, getAttr); err != nil {
		return 0, fmt.Errorf("output is not a terminal: %w", err)
	}
	var si, so, se unix.Stat_t
	if unix.Fstat(p.in, &si) != nil || unix.Fstat(p.out, &so) != nil || si.Rdev != so.Rdev {
		return 0, errors.New("input and output are not one terminal")
	}
	if fg, err := unix.IoctlGetInt(p.in, unix.TIOCGPGRP); err != nil || fg != unix.Getpgrp() {
		return 0, errors.New("not in the terminal's foreground")
	}
	size, err := unix.IoctlGetWinsize(p.in, unix.TIOCGWINSZ)
	if err != nil {
		return 0, err
	}
	master, slavePath, err := openPTY()
	if err != nil {
		return 0, fmt.Errorf("new terminal: %w", err)
	}
	p.master = master
	slaveFD, err := unix.Open(slavePath, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		unix.Close(master)
		return 0, fmt.Errorf("new terminal %s: %w", slavePath, err)
	}
	slave := os.NewFile(uintptr(slaveFD), slavePath)
	fail := func(err error) (int, error) {
		slave.Close()
		unix.Close(master)
		return 0, err
	}
	// the tool finds its terminal as it would have found the person's
	if err := unix.IoctlSetTermios(slaveFD, setAttr, p.orig); err != nil {
		return fail(err)
	}
	if err := unix.IoctlSetWinsize(slaveFD, unix.TIOCSWINSZ, size); err != nil {
		return fail(err)
	}
	_, rdev, err := presence.TerminalClock(slavePath)
	if err != nil {
		return fail(err)
	}
	if p.file, err = keys.Create(o.Dir, slavePath, keys.Head{Writer: os.Getpid(), Rdev: rdev, Started: time.Now().UnixMilli()}); err != nil {
		return fail(fmt.Errorf("counts file: %w", err)) // nothing to count into: no reason to be in the way
	}
	statusR, statusW, err := os.Pipe()
	if err != nil {
		p.file.Close()
		return fail(err)
	}
	cmd := exec.Command(o.Self, append([]string{"wrap", "--inner", "--", o.Real}, o.Args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	if unix.Fstat(2, &se) != nil || se.Rdev != si.Rdev || se.Mode&unix.S_IFMT != unix.S_IFCHR {
		cmd.Stderr = os.Stderr // sent somewhere else: it still goes there
	}
	cmd.ExtraFiles = []*os.File{statusW}
	cmd.Env = append(os.Environ(), EnvMark+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}

	raw := *p.orig
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cflag &^= unix.CSIZE | unix.PARENB
	raw.Cflag |= unix.CS8
	raw.Cc[unix.VMIN], raw.Cc[unix.VTIME] = 1, 0
	p.raw = &raw

	sig := make(chan os.Signal, 16)
	signal.Notify(sig, unix.SIGWINCH, unix.SIGHUP, unix.SIGTERM, unix.SIGINT, unix.SIGQUIT, unix.SIGCONT)
	undo := func() {
		signal.Stop(sig)
		_ = unix.IoctlSetTermios(p.in, setAttr, p.orig)
		p.file.Close()
	}
	if err := unix.IoctlSetTermios(p.in, setAttr, p.raw); err != nil {
		undo()
		statusR.Close()
		statusW.Close()
		return fail(err)
	}
	if err := cmd.Start(); err != nil {
		undo()
		statusR.Close()
		statusW.Close()
		return fail(err)
	}
	slave.Close()
	statusW.Close()

	outDone := make(chan struct{})
	go func() { defer close(outDone); copyOut(p.master, p.out) }()
	go p.writeLoop()
	go p.copyIn()

	lines := make(chan string, 8)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(statusR)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	exited := make(chan int, 1)
	go func() {
		err := cmd.Wait()
		var ee *exec.ExitError
		switch {
		case err == nil:
			exited <- 0
		case errors.As(err, &ee) && ee.ExitCode() >= 0:
			exited <- ee.ExitCode()
		default:
			exited <- 1
		}
	}()

	// the first word from the other half: the tool is running, or it
	// could not be started
	first, ok := <-lines
	if n, isStart := strings.CutPrefix(first, "start "); ok && isStart {
		p.tool, _ = strconv.Atoi(n)
	} else {
		<-exited
		undo()
		unix.Close(master)
		return 0, errors.New("the tool could not be started behind its own terminal")
	}

	code, killedBy := 0, 0
	for done := false; !done; {
		select {
		case l, ok := <-lines:
			if !ok {
				lines = nil
				break
			}
			switch {
			case l == "stop":
				p.suspend()
			case strings.HasPrefix(l, "exit "):
				code, _ = strconv.Atoi(l[5:])
			case strings.HasPrefix(l, "signal "):
				killedBy, _ = strconv.Atoi(l[7:])
			}
		case s := <-sig:
			switch s {
			case unix.SIGWINCH:
				p.resize()
			case unix.SIGCONT:
				p.resume()
			default:
				// what was sent to this process was meant for the tool
				_ = unix.Kill(-p.tool, s.(syscall.Signal))
				if s == unix.SIGHUP || s == unix.SIGTERM {
					_ = unix.Kill(-p.tool, unix.SIGCONT)
				}
			}
		case c := <-exited:
			// the other half has gone: with the tool's result on the
			// way, or without one
			for lines != nil {
				l, ok := <-lines
				if !ok {
					break
				}
				if strings.HasPrefix(l, "exit ") {
					code, _ = strconv.Atoi(l[5:])
				} else if strings.HasPrefix(l, "signal ") {
					killedBy, _ = strconv.Atoi(l[7:])
				} else {
					continue
				}
				c = 0
			}
			if c != 0 && code == 0 && killedBy == 0 {
				code = c
			}
			done = true
		}
	}
	// what the tool wrote last is on its way to the screen
	select {
	case <-outDone:
	case <-time.After(300 * time.Millisecond):
	}
	signal.Stop(sig)
	_ = unix.IoctlSetTermios(p.in, setAttrDrain, p.orig)
	p.write()
	p.file.Close()
	if killedBy != 0 {
		// end the way the tool did, so the shell says the same
		switch s := syscall.Signal(killedBy); s {
		case unix.SIGINT, unix.SIGTERM, unix.SIGHUP, unix.SIGKILL, unix.SIGPIPE, unix.SIGALRM, unix.SIGUSR1, unix.SIGUSR2:
			signal.Reset(s)
			_ = unix.Kill(os.Getpid(), s)
			time.Sleep(200 * time.Millisecond)
		}
		return 128 + killedBy, nil
	}
	return code, nil
}

// suspend: the tool has stopped (Ctrl-Z). The person's terminal goes back
// to how it was and this process stops too, so the shell takes over.
// When the shell brings it back (`fg`), so is the tool.
func (p *proxy) suspend() {
	_ = unix.IoctlSetTermios(p.in, setAttrDrain, p.orig)
	_ = unix.Kill(os.Getpid(), unix.SIGTSTP)
	time.Sleep(30 * time.Millisecond) // stopped here; a shell that cannot stop a job goes straight on
	p.resume()
}

func (p *proxy) resume() {
	_ = unix.IoctlSetTermios(p.in, setAttr, p.raw)
	p.resize()
	if p.tool > 0 {
		_ = unix.Kill(-p.tool, unix.SIGCONT)
	}
}

// resize gives the tool's terminal the size of the person's.
func (p *proxy) resize() {
	if size, err := unix.IoctlGetWinsize(p.in, unix.TIOCGWINSZ); err == nil {
		_ = unix.IoctlSetWinsize(p.master, unix.TIOCSWINSZ, size)
	}
}

// copyIn passes what is typed on to the tool, counting it first.
func (p *proxy) copyIn() {
	buf := make([]byte, 32<<10)
	for {
		start := time.Now()
		n, err := read(p.in, buf)
		if n > 0 {
			p.count(buf[:n], time.Since(start))
			if writeAll(p.master, buf[:n]) != nil {
				return
			}
		}
		if err != nil || n == 0 {
			return
		}
	}
}

// count never fails the caller: the bytes go on whatever happens here.
func (p *proxy) count(b []byte, waited time.Duration) {
	defer func() {
		if recover() != nil {
			p.mu.Lock()
			p.broken = true
			p.mu.Unlock()
		}
	}()
	p.mu.Lock()
	if p.broken {
		p.mu.Unlock()
		return
	}
	flush := p.counter.Feed(b, waited)
	p.mu.Unlock()
	if !flush {
		select {
		case p.wq <- wreq{}:
		default: // a write is already due; it takes the totals as they are then
		}
		return
	}
	// Enter, a paste or a burst: the totals are in the file before the
	// tool gets the bytes, so a record written at the prompt has them.
	// A file that cannot be written in time is not waited for.
	r := wreq{now: true, done: make(chan struct{})}
	t := time.NewTimer(25 * time.Millisecond)
	defer t.Stop()
	select {
	case p.wq <- r:
		select {
		case <-r.done:
		case <-t.C:
		}
	case <-t.C:
	}
}

func (p *proxy) write() {
	p.mu.Lock()
	c := p.counter.Counts()
	p.mu.Unlock()
	_ = p.file.Write(c)
}

// writeLoop writes the totals at most once per keys.WriteEvery, and at
// once when asked to.
func (p *proxy) writeLoop() {
	var last time.Time
	var later <-chan time.Time
	for {
		select {
		case r := <-p.wq:
			if since := time.Since(last); r.now || since >= keys.WriteEvery {
				p.write()
				last, later = time.Now(), nil
			} else if later == nil {
				later = time.After(keys.WriteEvery - since)
			}
			if r.done != nil {
				close(r.done)
			}
		case <-later:
			p.write()
			last, later = time.Now(), nil
		}
	}
}

// copyOut passes what the tool writes on to the person's terminal. It
// does not look at it. When that terminal is gone, it goes on reading and
// drops what it reads: a tool that outlives its terminal is never left
// waiting to write.
func copyOut(from, to int) {
	buf := make([]byte, 64<<10)
	gone := false
	for {
		n, err := read(from, buf)
		if n > 0 && !gone && writeAll(to, buf[:n]) != nil {
			gone = true
		}
		if err != nil || n == 0 {
			return
		}
	}
}

func read(fd int, b []byte) (int, error) {
	for {
		n, err := unix.Read(fd, b)
		switch err {
		case unix.EINTR:
			continue
		case unix.EAGAIN:
			wait(fd, false)
			continue
		}
		return max(n, 0), err
	}
}

func writeAll(fd int, b []byte) error {
	for len(b) > 0 {
		n, err := unix.Write(fd, b)
		switch err {
		case nil:
			b = b[n:]
		case unix.EINTR:
		case unix.EAGAIN:
			wait(fd, true)
		default:
			return err
		}
	}
	return nil
}

// wait is for a terminal some other program left in non-blocking mode.
func wait(fd int, write bool) {
	var set unix.FdSet
	set.Zero()
	set.Set(fd)
	r, w := &set, (*unix.FdSet)(nil)
	if write {
		r, w = nil, &set
	}
	if _, err := unix.Select(fd+1, r, w, nil, &unix.Timeval{Usec: 200000}); err != nil && err != unix.EINTR {
		time.Sleep(5 * time.Millisecond)
	}
}

// Inner is the second process: it leads the tool's terminal, starts the
// tool in that terminal's foreground and waits for it, as a shell would.
// It tells the first process, on file 3, that the tool started, each time
// it stops, and how it ended.
func Inner(real string, args []string) int {
	status := os.NewFile(3, "status")
	tool, err := os.StartProcess(real, append([]string{real}, args...), &os.ProcAttr{
		Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
		Env:   os.Environ(),
		Sys:   &syscall.SysProcAttr{Setpgid: true, Foreground: true, Ctty: 0},
	})
	if err != nil {
		fmt.Fprintln(status, "nostart")
		return 127
	}
	fmt.Fprintf(status, "start %d\n", tool.Pid)
	sig := make(chan os.Signal, 8)
	signal.Notify(sig, unix.SIGHUP, unix.SIGTERM, unix.SIGINT, unix.SIGQUIT)
	go func() {
		for s := range sig {
			_ = unix.Kill(-tool.Pid, s.(syscall.Signal))
			_ = unix.Kill(-tool.Pid, unix.SIGCONT)
		}
	}()
	for {
		var ws unix.WaitStatus
		_, err := unix.Wait4(tool.Pid, &ws, unix.WUNTRACED, nil)
		switch {
		case err == unix.EINTR:
		case err != nil:
			fmt.Fprintln(status, "exit 1")
			return 0
		case ws.Stopped():
			fmt.Fprintln(status, "stop")
		case ws.Exited():
			fmt.Fprintf(status, "exit %d\n", ws.ExitStatus())
			return 0
		case ws.Signaled():
			fmt.Fprintf(status, "signal %d\n", int(ws.Signal()))
			return 0
		}
	}
}
