//go:build linux || darwin

package wrap

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"seatime/internal/client/keys"
	"seatime/internal/client/presence"
)

// The test binary plays every part: the test itself holds a terminal as a
// terminal program would, starts itself in it as the wrapping process
// (WRAP_TEST_DIR set), which starts itself as the second process (the
// "wrap --inner" arguments), which starts itself as the tool (EnvMark set,
// as Run sets it for a tool).
func TestMain(m *testing.M) {
	switch {
	case len(os.Args) > 3 && os.Args[1] == "wrap" && os.Args[2] == "--inner":
		os.Exit(Inner(os.Args[4], os.Args[5:]))
	case os.Getenv(EnvMark) != "":
		tool(os.Getenv("WRAP_TEST_TOOL"))
	case os.Getenv("WRAP_TEST_DIR") != "":
		real := os.Args[0]
		if r := os.Getenv("WRAP_TEST_REAL"); r != "" {
			real = r
		}
		code, err := Run(Options{Self: os.Args[0], Real: real, Args: []string{"an arg"}, Dir: os.Getenv("WRAP_TEST_DIR")})
		if err != nil {
			fmt.Fprintf(os.Stderr, "NOTSTARTED %v\n", err)
			os.Exit(99)
		}
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// tool is a terminal program in raw mode that gives back every byte it
// reads, unchanged.
func tool(mode string) {
	old, err := unix.IoctlGetTermios(0, getAttr)
	if err != nil {
		fmt.Println("NOTTY")
		os.Exit(3)
	}
	raw := *old
	raw.Iflag &^= unix.ICRNL | unix.IXON | unix.ISTRIP | unix.INLCR | unix.IGNCR
	raw.Oflag &^= unix.OPOST
	raw.Lflag &^= unix.ECHO | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cc[unix.VMIN], raw.Cc[unix.VTIME] = 1, 0
	unix.IoctlSetTermios(0, setAttr, &raw)
	size := func() string {
		ws, _ := unix.IoctlGetWinsize(1, unix.TIOCGWINSZ)
		return fmt.Sprintf("%dx%d", ws.Col, ws.Row)
	}
	sig := make(chan os.Signal, 4)
	signal.Notify(sig, unix.SIGWINCH, unix.SIGCONT)
	go func() {
		for s := range sig {
			if s == unix.SIGCONT {
				fmt.Print("<CONT>")
			} else {
				fmt.Printf("<SIZE %s>", size())
			}
		}
	}()
	tty, err := os.Readlink("/proc/self/fd/0")
	if err != nil { // no /proc on macOS: the device is named after its number
		var st unix.Stat_t
		if unix.Fstat(0, &st) == nil {
			tty = fmt.Sprintf("/dev/ttys%03d", unix.Minor(uint64(st.Rdev)))
		}
	}
	fmt.Printf("<READY %s %s args=%d mark=%s>", size(), tty, len(os.Args)-1, os.Getenv(EnvMark))
	buf := make([]byte, 4096)
	for {
		n, err := os.Stdin.Read(buf)
		if n > 0 {
			switch b := buf[:n]; {
			case mode == "stop" && bytes.Equal(b, []byte{0x1a}):
				unix.Kill(os.Getpid(), unix.SIGTSTP)
			case bytes.Equal(b, []byte{0x04}):
				os.Exit(7)
			case bytes.Equal(b, []byte{0x14}):
				unix.Kill(os.Getpid(), unix.SIGTERM)
			default:
				os.Stdout.Write(b)
			}
		}
		if err != nil {
			os.Exit(4)
		}
	}
}

type term struct {
	t      *testing.T
	master *os.File
	cmd    *exec.Cmd
	got    []byte
	dir    string
}

// start runs the wrapping process in a terminal of 80x24 the test holds.
func start(t *testing.T, mode string, env ...string) *term {
	t.Helper()
	m, slavePath, err := openPTY()
	if err != nil {
		t.Skipf("no terminal here: %v", err)
	}
	slave, err := os.OpenFile(slavePath, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no terminal here: %v", err)
	}
	defer slave.Close()
	unix.IoctlSetWinsize(m, unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 80})
	unix.SetNonblock(m, true) // so that a read here can give up
	x := &term{t: t, master: os.NewFile(uintptr(m), "master"), dir: t.TempDir()}
	x.cmd = exec.Command(os.Args[0])
	x.cmd.Env = append(append(os.Environ(), "WRAP_TEST_DIR="+x.dir, "WRAP_TEST_TOOL="+mode), env...)
	x.cmd.Stdin, x.cmd.Stdout, x.cmd.Stderr = slave, slave, slave
	x.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := x.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.cmd.Process.Kill(); x.master.Close() })
	return x
}

// until reads the terminal until what came holds want.
func (x *term) until(want string) string {
	x.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	buf := make([]byte, 65536)
	for !bytes.Contains(x.got, []byte(want)) {
		if time.Now().After(deadline) {
			x.t.Fatalf("waited for %q, got %q", want, x.got)
		}
		x.master.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, _ := x.master.Read(buf)
		x.got = append(x.got, buf[:n]...)
	}
	i := bytes.Index(x.got, []byte(want)) + len(want)
	out := string(x.got[:i])
	x.got = x.got[i:]
	return out
}

// take reads the next n bytes from the terminal.
func (x *term) take(n int) []byte {
	x.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	buf := make([]byte, 65536)
	for len(x.got) < n {
		if time.Now().After(deadline) {
			x.t.Fatalf("waited for %d bytes, got %d", n, len(x.got))
		}
		x.master.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		k, _ := x.master.Read(buf)
		x.got = append(x.got, buf[:k]...)
	}
	out := x.got[:n]
	x.got = x.got[n:]
	return out
}

func (x *term) exit() (code int, sig syscall.Signal) {
	x.t.Helper()
	done := make(chan error, 1)
	go func() { done <- x.cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		x.t.Fatal("the wrapping process did not end")
	}
	ws := x.cmd.ProcessState.Sys().(syscall.WaitStatus)
	if ws.Signaled() {
		return -1, ws.Signal()
	}
	return ws.ExitStatus(), 0
}

func TestEveryByteGoesThroughUnchangedAndIsCounted(t *testing.T) {
	x := start(t, "echo")
	ready := x.until(">")
	if !strings.Contains(ready, "<READY 80x24 ") || !strings.Contains(ready, "args=1 mark=1>") {
		t.Fatalf("the tool did not find its terminal as the person's: %q", ready)
	}
	// every byte value, in pieces of every size, except the two this
	// tool takes as commands
	r := rand.New(rand.NewSource(7))
	var all []byte
	for i := 0; i < 300; i++ {
		b := make([]byte, 1+r.Intn(700))
		for j := range b {
			for b[j] = byte(r.Intn(256)); b[j] == 0x04 || b[j] == 0x14; b[j] = byte(r.Intn(256)) {
			}
		}
		if len(b) == 1 {
			b = append(b, 'x') // never a command by itself
		}
		all = append(all, b...)
		if _, err := x.master.Write(b); err != nil {
			t.Fatal(err)
		}
		if got := x.take(len(b)); !bytes.Equal(got, b) {
			t.Fatalf("piece %d: %d bytes sent, came back different at %d", i, len(b), firstDiff(got, b))
		}
	}
	// the counts file is there, for the tool's terminal, and holds counts
	var tty string
	fmt.Sscanf(ready[strings.Index(ready, "<READY"):], "<READY 80x24 %s", &tty)
	_, rdev, err := presence.TerminalClock(tty)
	if err != nil {
		t.Fatalf("the tool's terminal %q: %v", tty, err)
	}
	x.master.Write([]byte("\r"))
	x.take(1)
	_, c, ok := keys.Read(x.dir, tty, rdev, presence.Alive)
	if !ok || c.Keys+c.Burst+c.Other+c.Deletes == 0 {
		t.Fatalf("no counts for %s: %+v %v", tty, c, ok)
	}
	x.master.Write([]byte{0x04})
	if code, sig := x.exit(); code != 7 || sig != 0 {
		t.Fatalf("exit code %d signal %v, want the tool's 7", code, sig)
	}
	if es, _ := os.ReadDir(x.dir); len(es) != 0 {
		t.Fatalf("the counts file outlived the tool: %v", es)
	}
}

func TestBytesComeBackInOrder(t *testing.T) {
	x := start(t, "echo")
	x.until(">")
	want := bytes.Repeat([]byte("0123456789abcdef\x1b[200~\x00\xff\r\n"), 4000) // more than any buffer on the way
	go x.master.Write(want)
	var got []byte
	buf := make([]byte, 65536)
	deadline := time.Now().Add(20 * time.Second)
	for len(got) < len(want) && time.Now().Before(deadline) {
		x.master.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		n, _ := x.master.Read(buf)
		got = append(got, buf[:n]...)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%d bytes came back, %d were sent; first difference at %d", len(got), len(want), firstDiff(got, want))
	}
}

func firstDiff(a, b []byte) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

func TestResizeReachesTheTool(t *testing.T) {
	x := start(t, "echo")
	x.until(">")
	unix.IoctlSetWinsize(int(x.master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 40, Col: 132})
	x.until("<SIZE 132x40>")
}

func TestAToolKilledByASignalEndsTheSameWay(t *testing.T) {
	x := start(t, "echo")
	x.until(">")
	x.master.Write([]byte{0x14})
	if code, sig := x.exit(); sig != unix.SIGTERM {
		t.Fatalf("exit code %d signal %v, want killed by SIGTERM as the tool was", code, sig)
	}
}

func TestASignalSentToTheWrapperReachesTheTool(t *testing.T) {
	x := start(t, "echo")
	x.until(">")
	x.cmd.Process.Signal(unix.SIGTERM)
	if code, sig := x.exit(); sig != unix.SIGTERM {
		t.Fatalf("exit code %d signal %v, want killed by SIGTERM", code, sig)
	}
}

func TestClosingTheTerminalEndsTheTool(t *testing.T) {
	x := start(t, "echo")
	ready := x.until(">")
	var tty string
	fmt.Sscanf(ready[strings.Index(ready, "<READY"):], "<READY 80x24 %s", &tty)
	x.master.Close() // the terminal window is closed
	x.exit()
	for i := 0; ; i++ {
		if _, _, err := presence.TerminalClock(tty); err != nil {
			break // the tool's terminal is gone, and the tool with it
		}
		if i > 50 {
			t.Fatalf("%s is still there", tty)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestAStoppedToolComesBack(t *testing.T) {
	x := start(t, "stop")
	x.until(">")
	x.master.Write([]byte{0x1a}) // the tool stops itself, as on Ctrl-Z
	x.until("<CONT>")            // nothing here can stop a job (no shell), so it goes straight on
	x.master.Write([]byte("still here"))
	x.until("still here")
	x.master.Write([]byte{0x04})
	if code, _ := x.exit(); code != 7 {
		t.Fatalf("exit code %d", code)
	}
}

func TestNothingIsStartedWhenItCannotBeWrapped(t *testing.T) {
	// no terminal: Run says so before anything is started
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "WRAP_TEST_DIR="+t.TempDir(), "WRAP_TEST_TOOL=echo")
	out, _ := cmd.CombinedOutput()
	if cmd.ProcessState.ExitCode() != 99 || !strings.Contains(string(out), "NOTSTARTED") || strings.Contains(string(out), "READY") {
		t.Fatalf("exit %d: %q", cmd.ProcessState.ExitCode(), out)
	}
	// a counts folder that cannot be made: the same, and the terminal is left as it was
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o600)
	x := start(t, "echo", "WRAP_TEST_DIR="+filepath.Join(file, "under-a-file"))
	x.until("NOTSTARTED")
	if code, _ := x.exit(); code != 99 {
		t.Fatalf("exit code %d", code)
	}
	// a tool that cannot be run: the same
	x = start(t, "echo", "WRAP_TEST_REAL="+file)
	x.until("NOTSTARTED")
	if code, _ := x.exit(); code != 99 {
		t.Fatalf("exit code %d", code)
	}
	if es, _ := os.ReadDir(x.dir); len(es) != 0 {
		t.Fatalf("a counts file was left: %v", es)
	}
}
