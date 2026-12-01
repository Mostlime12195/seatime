package daemon

import (
	"context"
	"errors"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"seatime/internal/client/config"
	"seatime/internal/client/localauth"
	"seatime/internal/client/store"
	"seatime/internal/client/textbox"
	"seatime/internal/client/toolinput"
	"seatime/pkg/event"
)

// typingRecords are the typing records in the daemon's log, in order.
func typingRecords(t *testing.T, d *Daemon) []event.Event {
	t.Helper()
	evs, err := d.Store.Events(store.Query{Kinds: []event.Kind{event.Typing}})
	if err != nil {
		t.Fatal(err)
	}
	return evs
}

// toolSession starts an AI session in a git repo under the daemon's home,
// so that the session has a project.
func toolSession(t *testing.T, d *Daemon, session string, at time.Time) string {
	t.Helper()
	dir := filepath.Join(os.Getenv("SEATIME_FAKE_HOME"), "app")
	os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[remote \"origin\"]\n\turl = https://github.com/me/app.git\n"), 0o644)
	e, err := d.Pipeline.EmitEvent(event.Event{TS: at, Kind: event.SessionStart, Harness: "claude-code", SessionID: session, CWD: dir})
	if err != nil || e.Project == "" {
		t.Fatalf("session start: %+v %v", e, err)
	}
	return e.Project
}

// A hook tells the running daemon which terminal its tool runs in, and the
// daemon reads that terminal's clock every 5 s. Keys reach the terminal
// in three of the readings. The first is a typing record in the log at
// once, the other two follow in one record 30 s later, and the prompt's
// hook has the daemon write the record up to the prompt before it
// answers: no beat, 20 s watched. All three are the session's project's,
// in the chain, with no key and no text. A pasted prompt two minutes
// later leaves one record with no beat. Without the install's secret
// nothing is told, and a session the daemon has no clock for gets no
// record rather than one that says "no input".
func TestTypingRecordsAreWrittenAsInputComes(t *testing.T) {
	d, h := testDaemon(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	cfg := config.Config{WakaPort: ln.Addr().(*net.TCPAddr).Port}

	now := time.Unix(1_800_000_000, 0)
	clock := now.Unix() - 600
	d.Tool = &toolinput.Watcher{Now: func() time.Time { return now }, StepS: 8,
		Stat: func(path string) (int64, uint64, error) {
			if path != "/dev/pts/3" {
				return 0, 0, errors.New("no such device")
			}
			return clock, 34819, nil
		},
		Alive: func(int) bool { return true }}
	project := toolSession(t, d, "s", now)
	d.Store.SetMeta(store.MetaRecordFields, "1")
	tell := ToolAsk{Harness: "claude-code", Session: "s", TTY: "/dev/pts/3", Rdev: 34819, PID: 920}
	if !TellTool(cfg, tell) {
		t.Fatal("the daemon did not answer")
	}
	start := now
	for i := 0; i < 12; i++ {
		now = now.Add(toolinput.Every)
		if i == 3 || i == 5 || i == 7 {
			clock = now.Unix() - 2
		}
		d.ToolOnce()
		want := map[int]int{3: 1, 9: 2}
		for at, n := range want {
			if i == at && len(typingRecords(t, d)) != n {
				t.Fatalf("after reading %d: %d typing records, want %d", i, len(typingRecords(t, d)), n)
			}
		}
	}
	ask := tell
	ask.At = now.UnixMilli()
	if !TellTool(cfg, ask) {
		t.Fatal("the daemon did not answer the prompt's hook")
	}
	got := typingRecords(t, d)
	type want struct {
		at            time.Duration
		over, watched int64
		beats         []int
	}
	wants := []want{
		{20 * time.Second, 20_000, 20_000, []int{2}},
		{50 * time.Second, 30_000, 30_000, []int{22, 12}},
		{60 * time.Second, 10_000, 10_000, nil},
	}
	if len(got) != len(wants) {
		t.Fatalf("%d typing records, want %d: %+v", len(got), len(wants), got)
	}
	for i, w := range wants {
		e := got[i]
		if !e.TS.Equal(start.Add(w.at)) || e.Project != project || e.Harness != "claude-code" || e.SessionID != "s" || e.Text != "" || e.CWD != "" ||
			e.ToolInput == nil || e.ToolInput.Src != event.ToolTerminal || e.ToolInput.StepS != 8 || e.ToolInput.OverMS != w.over ||
			e.ToolInput.WatchedMS != w.watched || !slices.Equal(e.ToolInput.Beats, w.beats) {
			t.Errorf("typing record %d: %+v %+v, want %+v", i, e, e.ToolInput, w)
		}
	}
	// a prompt pasted two minutes later
	for i := 0; i < 24; i++ {
		now = now.Add(toolinput.Every)
		d.ToolOnce()
	}
	ask.At = now.UnixMilli()
	TellTool(cfg, ask)
	got = typingRecords(t, d)
	if len(got) != 4 || len(got[3].ToolInput.Beats) != 0 || got[3].ToolInput.OverMS != 120_000 || got[3].ToolInput.WatchedMS != 120_000 {
		t.Fatalf("after a pasted prompt: %+v", got)
	}
	// a session with no clock
	if !TellTool(cfg, ToolAsk{Harness: "cursor", Session: "s", At: now.UnixMilli()}) || len(typingRecords(t, d)) != 4 {
		t.Fatal("a typing record for a session with no clock")
	}
	if _, err := d.Store.VerifyChain(); err != nil {
		t.Fatal(err)
	}

	secret, _ := localauth.Secret()
	body := `{"harness":"claude-code","session":"x","tty":"/dev/pts/3","rdev":34819,"pid":920,"at":1}`
	for name, c := range map[string]struct {
		q    req
		code int
	}{
		"no secret":           {req{path: "/seatime/tool", body: body}, 401},
		"a page in a browser": {req{path: "/seatime/tool", body: body, auth: "Bearer " + secret, origin: "https://evil.example"}, 403},
		"another host name":   {req{path: "/seatime/tool", body: body, auth: "Bearer " + secret, host: "evil.example"}, 403},
		"a GET":               {req{method: "GET", path: "/seatime/tool", auth: "Bearer " + secret}, 405},
		"a path outside /dev": {req{path: "/seatime/tool", body: `{"session":"s","tty":"/etc/passwd","pid":920}`, auth: "Bearer " + secret}, 400},
		"no session":          {req{path: "/seatime/tool", body: `{"tty":"/dev/pts/3","pid":920}`, auth: "Bearer " + secret}, 400},
		"with the secret":     {req{path: "/seatime/tool", body: body, auth: "Bearer " + secret}, 200},
	} {
		if w := do(h, c.q); w.Code != c.code {
			t.Errorf("%s: %d, want %d", name, w.Code, c.code)
		}
	}
	srv.Close()
	if TellTool(cfg, ask) {
		t.Fatal("an answer with no daemon")
	}
}

// A device writes typing records only once the server has said it knows
// them. Until then the daemon reads the clock and drops what it read: the
// log gains nothing, and what was typed before the server said so is not
// sent later.
func TestNoTypingRecordsForAServerThatDoesNotKnowThem(t *testing.T) {
	d, _ := testDaemon(t)
	now := time.Unix(1_800_000_000, 0)
	clock := now.Unix() - 600
	d.Tool = &toolinput.Watcher{Now: func() time.Time { return now }, StepS: 8,
		Stat:  func(string) (int64, uint64, error) { return clock, 34819, nil },
		Alive: func(int) bool { return true }}
	toolSession(t, d, "s", now)
	d.Tool.Tell(toolinput.Reg{Harness: "claude-code", Session: "s", TTY: "/dev/pts/3", Rdev: 34819, PID: 920})
	typeFor := func(n int) {
		for i := 0; i < n; i++ {
			now = now.Add(toolinput.Every)
			clock = now.Unix() - 1
			d.ToolOnce()
		}
	}
	typeFor(12)
	if rec, ok := d.Tool.Prompt("claude-code", "s", now); ok {
		d.typing(rec)
	}
	if got := typingRecords(t, d); len(got) != 0 {
		t.Fatalf("typing records for an older server: %+v", got)
	}
	d.Store.SetMeta(store.MetaRecordFields, "1")
	typeFor(6)
	got := typingRecords(t, d)
	if len(got) != 1 || !slices.Equal(got[0].ToolInput.Beats, []int{26, 21, 16, 11, 6, 1}) || got[0].ToolInput.OverMS != 30_000 {
		t.Fatalf("once the server knows them: %+v", got)
	}
}

type frontIs int

func (f frontIs) FrontPID(context.Context) (int, error) { return int(f), nil }
func (frontIs) Parent(int) (int, error)                 { return 0, errors.New("not asked") }

// The front window's process, read for the idle recorder's 5 s slices,
// also goes to the sessions that are watched through it: with the tool's
// window (900) in front and input since the reading before, a beat. With
// the front-window check off, nothing is asked and nothing is a beat.
func TestFrontWindowFeedsTheToolTrail(t *testing.T) {
	d, _ := testDaemon(t)
	now := time.Unix(1_800_000_000, 0)
	d.Tool = &toolinput.Watcher{Now: func() time.Time { return now }}
	d.Tool.Tell(toolinput.Reg{Harness: "cursor", Session: "s", Chain: []int{930, 900}})
	run := func(cfg config.Config) event.ToolInput {
		front := d.frontNow(cfg, frontIs(900))
		for i := 0; i < 4; i++ {
			now = now.Add(toolinput.Every)
			front(context.Background())
			d.Tool.OSInput(now, time.Second)
		}
		rec, ok := d.Tool.Prompt("cursor", "s", now)
		if !ok {
			t.Fatal("no record")
		}
		return rec.In
	}
	if in := run(config.Config{}); len(in.Beats) != 0 || in.WatchedMS != 0 {
		t.Fatalf("with the check off: %+v", in)
	}
	if in := run(config.Config{FrontWindowCheck: true}); len(in.Beats) != 4 || in.WatchedMS != 15_000 || in.Src != event.ToolFront {
		t.Fatalf("with the check on: %+v", in)
	}
	// the slices' own answer is as before: no chain saved by a prompt, not told
	if _, ok := d.frontNow(config.Config{FrontWindowCheck: true}, frontIs(900))(context.Background()); ok {
		t.Fatal("front slices answered with no chain saved")
	}
	d.Store.SetMeta(store.MetaFrontChain, "930,900")
	if front, ok := d.frontNow(config.Config{FrontWindowCheck: true}, frontIs(900))(context.Background()); !ok || !front {
		t.Fatal("front slices: the tool's window not seen in front")
	}
}

// A tool with a window of its own: the daemon asks for that window's text
// box to be read, hands the readings to the session, and the numbers are
// on its typing record. The record's time and beats are as without them.
func TestTextBoxReadingsReachTheTypingRecord(t *testing.T) {
	d, _ := testDaemon(t)
	d.Store.SetMeta(store.MetaRecordFields, "1")
	const sid = "app-session"
	toolSession(t, d, sid, time.Now().Add(-time.Minute))
	d.tools().Tell(toolinput.Reg{Harness: "claude-code", Session: sid, Chain: []int{4242, 4200}})
	ask := d.boxAsk()
	if !slices.Equal(ask.PIDs, []int{4200, 4242}) || !slices.Equal(ask.Wake, ask.PIDs) {
		t.Fatalf("asked for %+v", ask)
	}
	d.boxGot(textbox.Reading{PID: 4200, OK: true, New: true, Chars: 2, Cursor: 2})
	d.boxGot(textbox.Reading{PID: 4200, OK: true, Chars: 30, Cursor: 30})
	d.boxGot(textbox.Reading{PID: 7, OK: true, Chars: 999}) // no tool's window
	rec, ok := d.tools().Prompt("claude-code", sid, time.Now())
	if !ok {
		t.Fatal("no record at the prompt")
	}
	d.typing(rec)
	recs := typingRecords(t, d)
	if len(recs) != 1 || recs[0].ToolInput.Src != event.ToolFront {
		t.Fatalf("records: %+v", recs)
	}
	want := map[string]int64{"box_chars": 30, "box_cursor": 30, "box_added": 28, "box_removed": 0, "box_jump": 28}
	if !maps.Equal(recs[0].ToolInput.Numbers, want) {
		t.Fatalf("numbers: got %v want %v", recs[0].ToolInput.Numbers, want)
	}
}
