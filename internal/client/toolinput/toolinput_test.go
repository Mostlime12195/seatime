package toolinput

import (
	"errors"
	"slices"
	"testing"
	"time"

	"seatime/pkg/event"
)

// a fake terminal: its clock, and whether the tool's process lives
type fakeTerm struct {
	clock int64
	rdev  uint64
	gone  bool // the device
	dead  bool // the tool
}

type rig struct {
	w    *Watcher
	now  time.Time
	term *fakeTerm
	recs []Rec // what Tick gave, in order
}

func newRig(stepS int) *rig {
	r := &rig{now: time.Unix(1_800_000_000, 0), term: &fakeTerm{rdev: 34819}}
	r.term.clock = r.now.Unix() - 300 // typed in the shell, long before the tool
	r.w = &Watcher{Now: func() time.Time { return r.now }, StepS: stepS,
		Stat: func(path string) (int64, uint64, error) {
			if path != "/dev/pts/3" || r.term.gone {
				return 0, 0, errors.New("no such device")
			}
			return r.term.clock, r.term.rdev, nil
		},
		Alive: func(pid int) bool { return pid == 920 && !r.term.dead }}
	return r
}

// run moves the clock on in 5 s steps, reading at each and taking the
// records that are due, as the daemon does; key(i) says whether a key
// reaches the terminal just before reading i.
func (r *rig) run(n int, key func(i int) bool) {
	for i := 0; i < n; i++ {
		r.now = r.now.Add(Every)
		if key != nil && key(i) {
			r.term.clock = r.now.Unix() - 1
		}
		r.recs = append(r.recs, r.w.Tick()...)
	}
}

func reg() Reg {
	return Reg{Harness: "claude-code", Session: "s", TTY: "/dev/pts/3", Rdev: 34819, PID: 920}
}

func (r *rig) prompt(t *testing.T) Rec {
	t.Helper()
	rec, ok := r.w.Prompt("claude-code", "s", r.now)
	if !ok {
		t.Fatal("no record at the prompt")
	}
	return rec
}

func all(c bool) func(int) bool { return func(int) bool { return c } }

// A session starts at T. For a minute nothing is typed (the agent would be
// off; the person reads): no record. Then keys reach the tool's terminal
// for a minute: twelve readings find the clock moved. The first of them
// is a record at once, with the 65 s since the session began, all
// watched. After that a record goes out every 30 s and no more often:
// six beats, then five. The prompt is sent 10 s after the last key and
// takes the 5 s since the last record, with no beat. Every beat is in
// exactly one record. What was typed in the same terminal before the tool
// told the daemon about it is not a beat.
func TestTypingRecordsWhileAPromptIsWritten(t *testing.T) {
	r := newRig(5)
	r.w.Tell(reg())
	start := r.now
	r.run(12, nil)
	if len(r.recs) != 0 {
		t.Fatalf("a record with no input and no prompt: %+v", r.recs)
	}
	r.run(12, all(true))
	r.run(2, nil)
	type want struct {
		at    time.Duration
		over  int64
		beats []int
	}
	wants := []want{
		{65 * time.Second, 65_000, []int{1}},
		{95 * time.Second, 30_000, []int{26, 21, 16, 11, 6, 1}},
		{125 * time.Second, 30_000, []int{26, 21, 16, 11, 6}},
	}
	if len(r.recs) != len(wants) {
		t.Fatalf("%d records, want %d: %+v", len(r.recs), len(wants), r.recs)
	}
	for i, w := range wants {
		g := r.recs[i]
		if g.Harness != "claude-code" || g.Session != "s" || !g.At.Equal(start.Add(w.at)) || g.In.Src != event.ToolTerminal || g.In.StepS != 5 ||
			g.In.OverMS != w.over || g.In.WatchedMS != w.over || !slices.Equal(g.In.Beats, w.beats) {
			t.Errorf("record %d: %+v, want %+v", i, g, w)
		}
	}
	if in := r.prompt(t).In; in.OverMS != 5_000 || in.WatchedMS != 5_000 || len(in.Beats) != 0 {
		t.Fatalf("the prompt's record: %+v", in)
	}
	if _, ok := r.w.Prompt("claude-code", "s", r.now); ok {
		t.Fatal("a second record up to the same prompt")
	}
	// the next prompt is pasted 3 minutes later: one record, which says
	// the tool was watched all that time and nothing reached it
	r.run(36, nil)
	if len(r.recs) != len(wants) {
		t.Fatalf("a record with no input and no prompt: %+v", r.recs[len(wants):])
	}
	if in := r.prompt(t).In; in.OverMS != 180_000 || in.WatchedMS != 180_000 || len(in.Beats) != 0 || in.InputMS() != 0 {
		t.Fatalf("the pasted prompt's record: %+v", in)
	}
}

// The key that sends the prompt moves the clock a moment before the hook
// tells the daemon: the daemon reads the clock then, so that key is a
// beat at 0 in the prompt's record, which ends at the prompt's own time.
func TestTheSendingKeyIsABeat(t *testing.T) {
	r := newRig(8)
	r.w.Tell(reg())
	r.run(4, nil)
	r.now = r.now.Add(2 * time.Second)
	r.term.clock = r.now.Unix()
	sent := r.now.Add(200 * time.Millisecond)
	r.now = r.now.Add(300 * time.Millisecond)
	rec, ok := r.w.Prompt("claude-code", "s", sent)
	if !ok || !rec.At.Equal(sent) || !slices.Equal(rec.In.Beats, []int{0}) || rec.In.StepS != 8 || rec.In.OverMS != 22_200 {
		t.Fatalf("%+v %v", rec, ok)
	}
}

// The tool quits and the person goes on typing in the same terminal's
// shell: those keys are not the tool's, and the terminal is no longer
// read. A terminal whose device is gone, or is now another device, is not
// read either.
func TestToolGoneStopsTheWatch(t *testing.T) {
	for name, end := range map[string]func(*fakeTerm){
		"the tool quit":       func(f *fakeTerm) { f.dead = true },
		"the terminal closed": func(f *fakeTerm) { f.gone = true },
		"another device":      func(f *fakeTerm) { f.rdev = 34820 },
	} {
		r := newRig(5)
		r.w.Tell(reg())
		r.run(4, func(i int) bool { return i == 1 })
		end(r.term)
		r.run(6, all(true))
		if len(r.recs) != 1 || len(r.recs[0].In.Beats) != 1 {
			t.Fatalf("%s: %+v", name, r.recs)
		}
		if in := r.prompt(t).In; len(in.Beats) != 0 || in.WatchedMS != 10_000 || in.OverMS != 40_000 {
			t.Fatalf("%s: %+v", name, in)
		}
	}
}

// The computer sleeps for ten minutes (no readings). That time is not
// watched: the prompt's record says 35 s of 640 s were, and a typed check
// counts the rest as time the person may have typed.
func TestSleepIsNotWatched(t *testing.T) {
	r := newRig(5)
	r.w.Tell(reg())
	r.run(4, nil)
	r.now = r.now.Add(10 * time.Minute)
	r.run(4, nil)
	if in := r.prompt(t).In; in.OverMS != 640_000 || in.WatchedMS != 35_000 || len(in.Beats) != 0 {
		t.Fatalf("%+v", in)
	}
}

// A session the daemon was never told about has no clock, and neither has
// one told only a terminal that is not there: no record, never "no input".
func TestNoClockNoRecord(t *testing.T) {
	r := newRig(5)
	if _, ok := r.w.Prompt("claude-code", "other", r.now); ok {
		t.Fatal("a record for a session never heard of")
	}
	r.w.Tell(Reg{Harness: "claude-code", Session: "s", TTY: "/dev/pts/9", Rdev: 1, PID: 920})
	r.w.Tell(Reg{Harness: "claude-code", Session: "bare"})
	r.run(3, all(true))
	for _, s := range []string{"s", "bare"} {
		if _, ok := r.w.Prompt("claude-code", s, r.now); ok || len(r.recs) != 0 {
			t.Fatalf("a record for %q, which has neither a terminal that is there nor a window", s)
		}
	}
	// the same session id under another tool is another session
	r.w.Tell(reg())
	if _, ok := r.w.Prompt("codex", "s", r.now.Add(time.Second)); ok {
		t.Fatal("a record for another tool's session")
	}
}

// A tool with no terminal, the front-window check on. The hook gave the
// processes that own the tool's window (900 and below). The computer sees
// input in every 5 s reading for a minute: for the first 30 s the tool's
// window (900) is in front, then a game (800) is. Six beats, not twelve:
// one in a record at once, five in the next, 30 s later. Then the front
// window cannot be read for 20 s: not watched.
func TestFrontWindowBeats(t *testing.T) {
	r := newRig(5)
	r.w.Tell(Reg{Harness: "cursor", Session: "s", Chain: []int{930, 920, 900}})
	if !r.w.WantsFront() {
		t.Fatal("no front window wanted")
	}
	read := func(front int, idle time.Duration) {
		r.now = r.now.Add(Every)
		r.w.Front(front)
		r.w.OSInput(r.now, idle)
		r.recs = append(r.recs, r.w.Tick()...)
	}
	read(900, time.Hour) // the first reading: nothing to compare with
	for i := 0; i < 6; i++ {
		read(900, time.Second)
	}
	for i := 0; i < 6; i++ {
		read(800, time.Second)
	}
	for i := 0; i < 4; i++ {
		r.now = r.now.Add(Every)
		r.w.OSInput(r.now, time.Second) // the front window was not asked
	}
	last, ok := r.w.Prompt("cursor", "s", r.now)
	if !ok || len(r.recs) != 2 {
		t.Fatalf("%+v %v", r.recs, ok)
	}
	a, b, c := r.recs[0].In, r.recs[1].In, last.In
	if a.Src != event.ToolFront || a.StepS != 5 || !slices.Equal(a.Beats, []int{1}) || a.OverMS != 10_000 || a.WatchedMS != 5_000 {
		t.Fatalf("first record: %+v", a)
	}
	if !slices.Equal(b.Beats, []int{26, 21, 16, 11, 6}) || b.OverMS != 30_000 || b.WatchedMS != 30_000 {
		t.Fatalf("second record: %+v", b)
	}
	if len(c.Beats) != 0 || c.OverMS != 45_000 || c.WatchedMS != 25_000 {
		t.Fatalf("the prompt's record: %+v", c)
	}
	// a terminal session is not touched by the computer's input
	r.w.Tell(reg())
	read(900, time.Second)
	if in := r.prompt(t).In; len(in.Beats) != 0 {
		t.Fatalf("the computer's input became a terminal beat: %+v", in)
	}
}

// Nothing is kept for longer than Keep, a session with no hook for a day
// is dropped, and with nothing to watch a tick does nothing.
func TestKeepAndForget(t *testing.T) {
	r := newRig(5)
	if len(r.w.Tick()) != 0 {
		t.Fatal("a record with no session")
	}
	r.w.Tell(reg())
	r.run(1, all(true))
	r.run(1, all(true)) // a beat that no record takes: the last record is 5 s old
	if len(r.recs) != 1 {
		t.Fatalf("%+v", r.recs)
	}
	r.now = r.now.Add(Keep + time.Minute)
	if recs := r.w.Tick(); len(recs) != 0 {
		t.Fatalf("a beat from more than an hour ago went out: %+v", recs)
	}
	if in := r.prompt(t).In; len(in.Beats) != 0 || in.OverMS != Keep.Milliseconds() {
		t.Fatalf("after an hour: %+v", in)
	}
	r.now = r.now.Add(forget)
	r.w.Tick()
	if _, ok := r.w.Prompt("claude-code", "s", r.now); ok {
		t.Fatal("a session with no hook for a day is still held")
	}
}

// A real ticker's readings are not 5 s apart to the millisecond. With keys
// at every reading for three minutes, a record still goes out every sixth
// reading, and each says all of its time was watched.
func TestUnevenReadings(t *testing.T) {
	r := newRig(5)
	r.w.Tell(reg())
	for i := 0; i < 36; i++ {
		r.now = r.now.Add(Every - 7*time.Millisecond + time.Duration(i%3)*5*time.Millisecond)
		r.term.clock = r.now.Unix() - 1
		r.recs = append(r.recs, r.w.Tick()...)
	}
	if len(r.recs) != 6 {
		t.Fatalf("%d records in three minutes, want 6", len(r.recs))
	}
	for i, rec := range r.recs {
		if rec.In.WatchedMS != rec.In.OverMS || i > 0 && (len(rec.In.Beats) != 6 || rec.At.Sub(r.recs[i-1].At).Round(time.Second) != Flush) {
			t.Fatalf("record %d: %+v, %v after the one before", i, rec, rec.At.Sub(r.recs[max(i-1, 0)].At))
		}
	}
}
