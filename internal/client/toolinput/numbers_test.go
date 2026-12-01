package toolinput

import (
	"maps"
	"testing"
	"time"

	"seatime/internal/client/keys"
	"seatime/pkg/event"
)

// wrapRig is a rig whose terminal SeaTime sits in front of: total is what
// the counts file says now.
func wrapRig() (*rig, *keys.Counts, *bool) {
	r := newRig(8)
	total, there := &keys.Counts{}, new(bool)
	*there = true
	r.w.Keys = func(tty string, rdev uint64) (keys.Head, keys.Counts, bool) {
		if tty != "/dev/pts/3" || rdev != 34819 || !*there {
			return keys.Head{}, keys.Counts{}, false
		}
		return keys.Head{Writer: 900, Rdev: rdev, Started: 1}, *total, true
	}
	return r, total, there
}

// A prompt is typed with a few corrections, then one is pasted. Each
// record says what was typed since the record before it, and the
// record at the prompt has everything up to the Enter that sent it.
func TestTypedAndPastedPromptsCarryTheirNumbers(t *testing.T) {
	r, total, _ := wrapRig()
	*total = keys.Counts{Keys: 40, Other: 3} // typed in the tool before SeaTime knew the session
	r.w.Tell(reg())
	r.run(4, func(i int) bool {
		total.Keys += 30
		total.Deletes += 2
		return true
	})
	if len(r.recs) != 1 || r.recs[0].In.Numbers[keys.NumKeys] != 30 || r.recs[0].In.Numbers[keys.NumDeletes] != 2 {
		t.Fatalf("first record: %+v", r.recs)
	}
	total.Other++ // Enter
	rec := r.prompt(t)
	want := map[string]int64{keys.NumKeys: 90, keys.NumDeletes: 6, keys.NumOther: 1, keys.NumPastes: 0, keys.NumPasted: 0, keys.NumBurst: 0}
	if !maps.Equal(rec.In.Numbers, want) {
		t.Fatalf("typed prompt: got %v want %v", rec.In.Numbers, want)
	}

	// the next prompt is pasted and sent within a few seconds
	r.now = r.now.Add(3 * time.Second)
	total.Pastes, total.Pasted, total.Other = 1, 1800, total.Other+1
	r.term.clock = r.now.Unix()
	rec = r.prompt(t)
	want = map[string]int64{keys.NumKeys: 0, keys.NumDeletes: 0, keys.NumOther: 1, keys.NumPastes: 1, keys.NumPasted: 1800, keys.NumBurst: 0}
	if !maps.Equal(rec.In.Numbers, want) || len(rec.In.Beats) != 1 {
		t.Fatalf("pasted prompt: got %v beats %v", rec.In.Numbers, rec.In.Beats)
	}
}

// Without SeaTime in front of the terminal a record has beats and no
// numbers, as before; and when the tool starts again without it, the
// numbers stop.
func TestNoNumbersWhereNothingCounts(t *testing.T) {
	r := newRig(8)
	r.w.Tell(reg())
	r.run(2, all(true))
	if rec := r.prompt(t); rec.In.Numbers != nil || len(r.recs) != 1 || r.recs[0].In.Numbers != nil {
		t.Fatalf("numbers with nothing to count them: %v %v", rec.In.Numbers, r.recs)
	}
	r2, total, there := wrapRig()
	r2.w.Tell(reg())
	total.Keys = 5
	r2.run(1, all(true))
	if len(r2.recs) != 1 || r2.recs[0].In.Numbers[keys.NumKeys] != 5 {
		t.Fatalf("got %+v", r2.recs)
	}
	*there = false
	r2.run(8, all(true))
	if len(r2.recs) != 2 || r2.recs[1].In.Numbers != nil || len(r2.recs[1].In.Beats) == 0 {
		t.Fatalf("got %+v", r2.recs)
	}
}

// A tool that starts a new session in the same terminal: the terminal is
// the new session's from then on. The old one writes what it had and is
// read no more, and nothing typed is counted twice or lost.
func TestATerminalBelongsToTheSessionHeardLast(t *testing.T) {
	r, total, _ := wrapRig()
	r.w.Tell(reg())
	total.Keys = 10
	r.run(1, all(true)) // a record for "s": 10 keys
	total.Keys = 16     // typed after it, then the tool begins session "s2"
	r.now = r.now.Add(2 * time.Second)
	next := reg()
	next.Session = "s2"
	r.w.Tell(next)
	total.Keys = 46
	r.run(12, all(true))
	var s, s2 int64
	for _, rec := range r.recs {
		switch rec.Session {
		case "s":
			s += rec.In.Numbers[keys.NumKeys]
		case "s2":
			s2 += rec.In.Numbers[keys.NumKeys]
		}
	}
	if s != 10 || s2 != 36 {
		t.Fatalf("keys: %d for the old session, %d for the new; records %+v", s, s2, r.recs)
	}
	for _, rec := range r.recs[1:] {
		if rec.Session == "s" && len(rec.In.Beats) > 1 {
			t.Fatalf("the old session was still read: %+v", rec)
		}
	}
}

// A tool with a window of its own: its text box is read every second
// while the window is in front. Typing grows it a few characters at a
// time; a paste grows it in one step; sending empties it.
func TestTextBoxNumbersOnFrontWindowRecords(t *testing.T) {
	r := newRig(5)
	r.w.Tell(Reg{Harness: "codex", Session: "app", Chain: []int{77, 70}})
	osTick := func(input bool) {
		r.now = r.now.Add(Every)
		r.w.Front(70)
		idle := 20 * time.Second
		if input {
			idle = time.Second
		}
		r.w.OSInput(r.now, idle)
		r.recs = append(r.recs, r.w.Tick()...)
	}
	osTick(false)
	r.w.Box(70, Box{}, true)
	for i := 1; i <= 12; i++ { // 12 characters, 3 a second, with one taken back
		r.w.Box(70, Box{Chars: i * 3, Cursor: i * 3}, true)
	}
	r.w.Box(70, Box{Chars: 35, Cursor: 35}, true)
	r.w.Box(99, Box{Chars: 5000}, true) // some other program's box is nobody's
	osTick(true)
	if len(r.recs) != 1 {
		t.Fatalf("records: %+v", r.recs)
	}
	want := map[string]int64{NumBoxChars: 35, NumBoxCursor: 35, NumBoxAdded: 36, NumBoxRemoved: 1, NumBoxJump: 3}
	if got := r.recs[0].In; !maps.Equal(got.Numbers, want) || got.Src != event.ToolFront {
		t.Fatalf("typed: got %v want %v", got.Numbers, want)
	}
	// focus leaves the box and comes back to it: no change is made up
	r.w.Box(70, Box{}, false)
	r.w.Box(70, Box{Chars: 35, Cursor: 0}, true)
	r.w.Box(70, Box{Chars: 935, Cursor: 935}, true) // a paste
	r.w.Box(70, Box{}, true)                        // sent
	r.now = r.now.Add(2 * time.Second)
	rec, ok := r.w.Prompt("codex", "app", r.now)
	want = map[string]int64{NumBoxChars: 0, NumBoxCursor: 0, NumBoxAdded: 900, NumBoxRemoved: 935, NumBoxJump: 900}
	if !ok || !maps.Equal(rec.In.Numbers, want) {
		t.Fatalf("pasted: got %v want %v", rec.In.Numbers, want)
	}
	// nothing read since: the next record has no numbers
	r.now = r.now.Add(time.Minute)
	if rec, ok := r.w.Prompt("codex", "app", r.now); !ok || rec.In.Numbers != nil {
		t.Fatalf("with no reading: %v", rec.In.Numbers)
	}
	if got := r.w.FrontPIDs(); len(got) != 2 || got[0] != 70 || got[1] != 77 {
		t.Fatalf("FrontPIDs: %v", got)
	}
}

// A tool ends and another starts in a terminal that gets the same name
// before the daemon has noticed: the new session counts from its own
// start, not from where the old tool's totals stood.
func TestANewToolInATerminalOfTheSameNameCountsFromItsStart(t *testing.T) {
	r, total, _ := wrapRig()
	r.w.Alive = func(pid int) bool { return pid == 920 || pid == 990 }
	r.w.Tell(reg())
	total.Keys = 200
	r.run(1, all(true))
	// the new tool: its own process, its own counts file, three keys in
	head := keys.Head{Writer: 950, Rdev: 34819, Started: 2}
	r.w.Keys = func(string, uint64) (keys.Head, keys.Counts, bool) { return head, *total, true }
	*total = keys.Counts{Keys: 3}
	r.now = r.now.Add(time.Second)
	next := reg()
	next.Session, next.PID = "s2", 990
	r.w.Tell(next)
	total.Keys = 15
	r.now = r.now.Add(4 * time.Second)
	r.term.clock = r.now.Unix()
	rec, ok := r.w.Prompt("claude-code", "s2", r.now)
	if !ok || rec.In.Numbers[keys.NumKeys] != 12 {
		t.Fatalf("got %v", rec.In.Numbers)
	}
}
