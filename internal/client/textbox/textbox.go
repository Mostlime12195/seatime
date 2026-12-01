// Package textbox reads the text box that has the keyboard in an AI
// tool's own window, through the system's screen-reader interface: how
// many characters it holds and where the cursor is. It never reads the
// text, and never a box in a window that is not a watched tool's.
//
// The reading is done by a second process (`seatime textbox`, the same
// binary), started by the daemon while a tool with a window of its own is
// in use, and only where the system lets it (on macOS, once the person
// has allowed SeaTime under Accessibility). The system's interface is
// called from that process alone: if it fails there, the daemon, the
// icon and the tools are not touched, and after a few failures it is not
// started again.
//
// What the daemon sends it, one JSON line each time it changes: which
// processes own a watched tool's window (Ask). What it sends back, one
// JSON line per change: the box's numbers (Reading).
package textbox

import (
	"bufio"
	"encoding/json"
	"io"
	"slices"
	"sync"
	"time"
)

// Every is how often the box is read while a watched window is in front.
const Every = time.Second

// Ask is what the daemon wants read.
type Ask struct {
	// PIDs: the processes whose windows are the tools'.
	PIDs []int `json:"pids"`
	// Wake: those of them whose app may be asked to turn its
	// screen-reader support on when it shows no text box without it.
	Wake []int `json:"wake,omitempty"`
}

// Reading is one line from the reading process.
type Reading struct {
	// Denied: the system does not let SeaTime read other apps (yet). The
	// process then ends.
	Denied bool `json:"denied,omitempty"`
	// PID is the front app's process; OK says a text box of its has the
	// keyboard, with Chars characters and the cursor after Cursor of them.
	// New: it is another box than at the reading before.
	PID    int  `json:"pid,omitempty"`
	OK     bool `json:"ok,omitempty"`
	Chars  int  `json:"chars,omitempty"`
	Cursor int  `json:"cursor,omitempty"`
	New    bool `json:"new,omitempty"`
}

// reader is the system's side.
type reader interface {
	// Trusted reports whether this process may read other apps. With ask,
	// the system may show its own question to the person.
	Trusted(ask bool) bool
	// Front is the process of the app that has the keyboard.
	Front() (pid int, ok bool)
	// Box reads the text box that has the keyboard in pid's app. With
	// wake, an app that shows none may be asked to turn its screen-reader
	// support on (it then shows one from the next reading on).
	Box(pid int, wake bool) (b Box, ok bool)
	// Name is the app's name, for the test's printout only.
	Name(pid int) string
}

// Box is what is read of a text box.
type Box struct {
	Chars, Cursor int
	Same          bool // the same box as at the reading before
	Woken         bool // the app was just asked to turn its screen-reader support on
}

// Allow lets the system ask the person to allow SeaTime to read other apps
// (on macOS, its own window that leads to the Accessibility settings) and
// reports whether it is allowed already.
func Allow() bool {
	r := system()
	return r != nil && r.Trusted(true)
}

// Serve is the reading process: it reads asks from in and writes readings
// to out until in ends.
func Serve(in io.Reader, out io.Writer) error { return serve(system(), in, out, Every) }

func serve(r reader, in io.Reader, out io.Writer, every time.Duration) error {
	enc := json.NewEncoder(out)
	if r == nil || !r.Trusted(false) {
		return enc.Encode(Reading{Denied: true})
	}
	var mu sync.Mutex
	var ask Ask
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			var a Ask
			if json.Unmarshal(sc.Bytes(), &a) == nil {
				mu.Lock()
				ask = a
				mu.Unlock()
			}
		}
	}()
	t := time.NewTicker(every)
	defer t.Stop()
	var last Reading
	for {
		select {
		case <-done:
			return nil
		case <-t.C:
		}
		mu.Lock()
		a := ask
		mu.Unlock()
		if len(a.PIDs) == 0 {
			continue
		}
		now := Reading{}
		if pid, ok := r.Front(); ok && slices.Contains(a.PIDs, pid) {
			now.PID = pid
			if b, ok := r.Box(pid, slices.Contains(a.Wake, pid)); ok {
				now.OK, now.Chars, now.Cursor, now.New = true, b.Chars, b.Cursor, !b.Same
			}
		} else if !r.Trusted(false) {
			return enc.Encode(Reading{Denied: true}) // taken away while running
		}
		if now.PID == 0 && last.OK {
			now.PID = last.PID // the tool's window is no longer in front: its box is not being read
		}
		if now.PID == 0 || now.PID == last.PID && now.OK == last.OK && now.Chars == last.Chars && now.Cursor == last.Cursor && !now.New {
			continue
		}
		if err := enc.Encode(now); err != nil {
			return err
		}
		last = now
	}
}
