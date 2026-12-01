package daemon

import (
	"context"
	"fmt"
	"net/http"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
	"time"

	"seatime/internal/client/config"
	"seatime/internal/client/logx"
	"seatime/internal/client/setup"
	"seatime/internal/client/textbox"
	"seatime/internal/client/toolinput"
	"seatime/internal/client/tray"
)

// An AI tool that is an app has no terminal to count keys in. Where the
// system lets SeaTime read other apps' text boxes (package textbox), the
// daemon has the message box of the tool's own window read while that
// window is in front: its length and the cursor's place, never its text.
// The numbers go on the session's typing records (package toolinput),
// which are written as before; nothing else changes.

// boxes is the daemon's feed of readings, made on first use.
func (d *Daemon) boxes() *textbox.Feed {
	d.boxOnce.Do(func() {
		if d.Boxes == nil {
			exe := d.HookBin
			if exe == "" {
				exe = setup.HookBinary()
			}
			d.Boxes = &textbox.Feed{Exe: exe, Logf: logx.Printf}
		}
		d.Boxes.Want, d.Boxes.Got = d.boxAsk, d.boxGot
	})
	return d.Boxes
}

func (d *Daemon) boxLoop(ctx context.Context) {
	if !textbox.Supported {
		return
	}
	d.boxes().Run(ctx)
}

// boxWake remembers which processes are code editors: those are not asked
// to turn their screen-reader support on.
type boxWake struct {
	mu     sync.Mutex
	editor map[int]bool
	mode   string
	read   time.Time
}

// boxAsk is which windows to read now: those of the tools that are
// watched through their own window.
func (d *Daemon) boxAsk() textbox.Ask {
	w := &d.boxWake
	w.mu.Lock()
	defer w.mu.Unlock()
	if time.Since(w.read) > 30*time.Second {
		w.mode, w.read = config.Load().AppTyping, time.Now()
	}
	if w.mode == "off" {
		return textbox.Ask{}
	}
	a := textbox.Ask{PIDs: d.tools().FrontPIDs()}
	if w.editor == nil || len(w.editor) > 4096 {
		w.editor = map[int]bool{}
	}
	for _, pid := range a.PIDs {
		ed, known := w.editor[pid]
		if !known {
			ed = textbox.CodeEditor(pid)
			w.editor[pid] = ed
		}
		if w.mode == "all" || !ed {
			a.Wake = append(a.Wake, pid)
		}
	}
	return a
}

func (d *Daemon) boxGot(r textbox.Reading) {
	t := d.tools()
	if !r.OK || r.New {
		t.Box(r.PID, toolinput.Box{}, false) // not the box read before: nothing to compare with
	}
	if r.OK {
		t.Box(r.PID, toolinput.Box{Chars: r.Chars, Cursor: r.Cursor}, true)
	}
}

// boxState is what the icon needs to know: whether the person has yet to
// allow SeaTime to read apps.
func (d *Daemon) boxState() string {
	if !textbox.Supported {
		return ""
	}
	return d.boxes().State()
}

// handleTrayApps is the icon's "Show typing in AI apps": the system asks
// the person (its own window, naming SeaTime), and the settings page
// where the switch is opens.
func (d *Daemon) handleTrayApps(w http.ResponseWriter, r *http.Request) {
	if !trayRequest(w, r, http.MethodPost) {
		return
	}
	rep := tray.Reply{Result: tray.Failed}
	if textbox.Supported {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		f := d.boxes()
		if err := exec.CommandContext(ctx, f.Exe, "textbox", "--ask").Run(); err != nil {
			logx.Printf("text boxes: asking for the permission: %v", err)
		} else {
			rep.Result = tray.Asked
			if runtime.GOOS == "darwin" {
				_ = exec.CommandContext(ctx, "/usr/bin/open", "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility").Run()
			}
			go func() { // look again as soon as the switch may be on
				for i := 0; i < 24; i++ {
					time.Sleep(5 * time.Second)
					if f.State() == textbox.StateOn {
						return
					}
					f.Kick()
				}
			}()
		}
	}
	trayAnswer(w, rep)
}

// handleBoxTest runs the one-run test (`seatime doctor --apps`) from the
// daemon, so that it has what the system allows the daemon, and passes
// its words on as they come.
func (d *Daemon) handleBoxTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	if !authorize(w, r) {
		return
	}
	seconds, _ := strconv.Atoi(r.URL.Query().Get("seconds"))
	seconds = min(max(seconds, 5), 600)
	// (--ask: the person is running the test, so a missing permission is asked for now, in SeaTime's name)
	args := []string{"textbox", "--test", "--ask", "--seconds", strconv.Itoa(seconds)}
	if r.URL.Query().Get("wake") != "" {
		args = append(args, "--wake")
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	cmd := exec.CommandContext(r.Context(), d.boxes().Exe, args...)
	cmd.Stdout = flushWriter{w}
	cmd.Stderr = flushWriter{w}
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(w, "\nResult: the reading process failed (%v). Nothing else of SeaTime is affected.\n", err)
	}
}

type flushWriter struct{ w http.ResponseWriter }

func (f flushWriter) Write(b []byte) (int, error) {
	n, err := f.w.Write(b)
	if fl, ok := f.w.(http.Flusher); ok {
		fl.Flush()
	}
	return n, err
}
