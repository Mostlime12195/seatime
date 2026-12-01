package textbox

import (
	"fmt"
	"io"
	"sort"
	"time"
)

// Test reads the text box of whatever app is in front for a while and
// writes what it could read, in plain words: for a person to run once and
// see which apps answer. It prints numbers and app names to out only;
// nothing is recorded or sent.
//
// With ask, a missing permission is asked for there and then (the
// system's own window, which names the program that asks): right when the
// daemon runs this for the person, wrong from a terminal, where the
// system would name the terminal.
func Test(out io.Writer, d time.Duration, wake, ask bool) {
	test(system(), out, d, wake, ask, Every, time.Now)
}

type seen struct {
	read            bool
	lo, hi, step    int
	asked, noAnswer bool
}

func test(r reader, out io.Writer, d time.Duration, wake, ask bool, every time.Duration, clock func() time.Time) {
	say := func(f string, a ...any) { fmt.Fprintf(out, f+"\n", a...) }
	say("SeaTime reads the message box of AI apps through the system's screen-reader interface:")
	say("how many characters are in it and where the cursor is. Never the text.")
	say("")
	if r == nil {
		say("Result: this system's interface could not be used (not macOS, or it is not as SeaTime expects).")
		return
	}
	if !r.Trusted(false) {
		say("Permission: NOT given. macOS has not allowed SeaTime to read other apps.")
		if ask {
			r.Trusted(true)
			say("  macOS should be showing a window now: \"seatime\" would like to control this computer using")
			say("  accessibility features. Click \"Open System Settings\" in it.")
		}
		say("  In System Settings > Privacy & Security > Accessibility, switch on \"seatime\".")
		say("  Then run this again.")
		say("")
		say("Result: nothing could be read.")
		return
	}
	say("Permission: given.")
	say("")
	say("For the next %d seconds: click into the message box of each AI app (Claude, Codex, Cursor),", int(d.Seconds()))
	say("type a few letters, delete some, paste something. Each change shows here.")
	say("")
	apps := map[string]*seen{}
	var lastName string
	var last Box
	lastOK := false
	for end := clock().Add(d); clock().Before(end); time.Sleep(every) {
		pid, ok := r.Front()
		if !ok {
			continue
		}
		name := r.Name(pid)
		a := apps[name]
		if a == nil {
			a = &seen{}
			apps[name] = a
		}
		b, ok := r.Box(pid, wake)
		stamp := clock().Format("15:04:05")
		switch {
		case ok:
			if !a.read {
				a.read, a.lo, a.hi = true, b.Chars, b.Chars
			}
			a.lo, a.hi = min(a.lo, b.Chars), max(a.hi, b.Chars)
			if lastOK && name == lastName && b.Same {
				a.step = max(a.step, b.Chars-last.Chars)
			}
			if !lastOK || name != lastName || b.Chars != last.Chars || b.Cursor != last.Cursor {
				say("  %s  %s: text box with %d characters, cursor after %d", stamp, name, b.Chars, b.Cursor)
			}
		case b.Woken:
			a.asked = true
			say("  %s  %s: no text box to read; asked it to turn its screen-reader support on", stamp, name)
		default:
			if lastOK || name != lastName {
				say("  %s  %s: no text box to read here", stamp, name)
			}
			a.noAnswer = true
		}
		lastName, last, lastOK = name, b, ok
	}
	say("")
	say("Result:")
	var names []string
	for n := range apps {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		a := apps[n]
		switch {
		case a.read && a.asked:
			say("  %-16s read, after SeaTime asked it to turn its screen-reader support on: %d to %d characters, biggest step in one second +%d", n, a.lo, a.hi, a.step)
		case a.read:
			say("  %-16s read: %d to %d characters, biggest step in one second +%d", n, a.lo, a.hi, a.step)
		case a.asked:
			say("  %-16s NOT read, also after SeaTime asked it to turn its screen-reader support on", n)
		case wake:
			say("  %-16s NOT read: it showed no text box", n)
		default:
			say("  %-16s NOT read: it showed no text box. Run again with --wake to let SeaTime ask the app to turn its screen-reader support on", n)
		}
	}
	if len(names) == 0 {
		say("  no app was in front")
	}
	if wake {
		say("")
		say("An app that was asked keeps its screen-reader support on until it is quit. A code editor (Cursor, VS Code)")
		say("may have switched to its screen-reader mode: quit and open it again to undo that.")
	}
}
