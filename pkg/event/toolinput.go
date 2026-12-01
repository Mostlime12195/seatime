package event

import (
	"slices"
	"time"
)

// ToolInput is what a typing record (Typing) says: the input that reached
// the AI tool itself, not the computer as a whole, from the session's
// record before it (an hour back at most) to the record's own time. Times
// and counts only: never a key, a text or the name of a program. It
// changes no hours.
//
// A session with no typing records was not measured: an older client, a
// tool with no terminal of its own while the front-window check is off,
// or no daemon.
//
// Two things can be added with no change to a server that knows this
// record, because it keeps and replays both as they come: another way of
// measuring (a new word in Src) and another number about the input (a new
// name in Numbers). Any other new field needs a new record-fields level
// (Fields), and the server first.
type ToolInput struct {
	// Src says how the input was measured. ToolTerminal: the last-input
	// clock of the terminal the tool runs in (inside tmux, the pane's).
	// ToolFront: the computer's keyboard and mouse input while the tool's
	// own window was in front, only while the front-window check is on.
	// A reader that does not know a word shows it as it is.
	Src string `json:"src"`
	// StepS is how many seconds one beat stands for: the clock cannot say
	// more often than that whether input came. 8 for a Linux terminal (the
	// kernel moves the clock once per 8 s of wall time), 5 elsewhere (how
	// often the daemon reads).
	StepS int `json:"step_s"`
	// OverMS is how long the time looked at was, and WatchedMS how much of
	// it the daemon was reading the clock. The rest is not known: the
	// session began before the daemon knew its terminal, the daemon was
	// not running, or the computer slept.
	OverMS    int64 `json:"over_ms"`
	WatchedMS int64 `json:"watched_ms,omitempty"`
	// Beats are the moments input was seen to reach the tool, each as whole
	// seconds before the record's time, oldest first: one for each reading
	// of the clock that found it moved. None: the tool was watched and
	// nothing came.
	Beats []int `json:"beats,omitempty"`
	// Numbers are more numbers about the input over the same time, by
	// name, as Src can give them. This version writes none. A name is a
	// fixed word of the client's and a value is a number: never a key, and
	// never text. A reader keeps the names it does not know.
	Numbers map[string]int64 `json:"numbers,omitempty"`
}

// FieldsTyping is the record-fields level (api.SyncResp.RecordFields) from
// which a server knows typing records and their ToolInput.
const FieldsTyping = 1

// Fields is the newest record-fields level this version knows.
const Fields = FieldsTyping

// The clocks a ToolInput is read from.
const (
	ToolTerminal = "terminal"
	ToolFront    = "front window"
)

// ToolInputBack is how far back one ToolInput looks at most.
const ToolInputBack = time.Hour

// InputMS is the time the beats stand for: a step each, and never more
// than the time looked at.
func (t ToolInput) InputMS() int64 {
	return min(int64(len(t.Beats))*int64(t.StepS)*1000, max(t.OverMS, 0))
}

// Spans are the stretches of time the beats stand for, oldest first, for
// a record written at ts: [from, to) pairs in unix seconds, joined where
// they touch. A server can count typing time from them.
//
// A Linux terminal's beat is the first input of its 8 s step of wall
// time, so it stands for the time from that second to the end of the
// step. Any other beat is the last input seen in one reading, so it
// stands for the step that ends with it.
func (t ToolInput) Spans(ts time.Time) [][2]int64 {
	var out [][2]int64
	sent, step := ts.Unix(), int64(t.StepS)
	if step <= 0 {
		return nil
	}
	for _, b := range t.Beats {
		at := sent - int64(b)
		from, to := at-step+1, at+1
		if t.Src == ToolTerminal && step == 8 {
			from, to = at, at-at%8+8
		}
		if n := len(out); n > 0 && from <= out[n-1][1] {
			out[n-1][1] = max(out[n-1][1], to)
			continue
		}
		out = append(out, [2]int64{from, to})
	}
	return out
}

// ToolInputBefore joins a session's typing records into the input that
// reached the tool before a prompt sent at sent: from the session's
// previous prompt (from), an hour back at most. With no previous prompt
// (zero from) it goes back to where the records themselves begin. Beats
// come out in seconds before sent. A typing record that reaches across
// either end counts as watched only what must lie inside. Numbers are not
// joined: they stay on their own records. nil when no typing record
// covers any of that time: not measured.
func ToolInputBefore(typing []Event, from, sent time.Time) *ToolInput {
	back := sent.Add(-ToolInputBack)
	open := from.IsZero()
	if open || from.Before(back) {
		from = back
	}
	var out *ToolInput
	var first time.Time // where the records begin
	var watched int64
	var at []int64
	for _, r := range typing {
		t := r.ToolInput
		if r.Kind != Typing || t == nil || !r.TS.After(from) {
			continue
		}
		lo := r.TS.Add(-time.Duration(max(t.OverMS, 0)) * time.Millisecond)
		if !lo.Before(sent) {
			continue
		}
		if out == nil {
			out = &ToolInput{}
		}
		if first.IsZero() || lo.Before(first) {
			first = lo
		}
		out.Src, out.StepS = t.Src, max(out.StepS, t.StepS)
		in := minTime(r.TS, sent).Sub(maxTime(lo, from)).Milliseconds()
		watched += max(t.WatchedMS-(max(t.OverMS, 0)-in), 0)
		for _, b := range t.Beats {
			if a := r.TS.Unix() - int64(b); a > from.Unix() && a <= sent.Unix() {
				at = append(at, a)
			}
		}
	}
	if out == nil {
		return nil
	}
	if open && first.After(from) {
		from = first
	}
	out.OverMS = sent.Sub(from).Milliseconds()
	out.WatchedMS = min(watched, out.OverMS)
	slices.Sort(at)
	for _, a := range slices.Compact(at) {
		out.Beats = append(out.Beats, int(sent.Unix()-a))
	}
	return out
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
