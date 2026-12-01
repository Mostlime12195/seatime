package event

import (
	"slices"
	"testing"
	"time"
)

// A typing record written at 12:00:40 (a time that ends an 8 s step of the
// clock).
//
// On a Linux terminal, beats 33, 30, 24 and 2 s before it: the first
// input of four 8 s steps, at 12:00:07, :10, :16 and :38. Each stands for
// the time from its second to the end of its step: 7-8, 10-16, 16-24 (the
// two touch: 10-24) and 38-40.
//
// Anywhere else a beat is the last input one 5 s reading found, and
// stands for the 5 s that end with it: 12:00:03-08, :06-11 (joined:
// 3-11), :12-17 and :34-39.
func TestSpans(t *testing.T) {
	ts := time.Date(2026, 11, 30, 12, 0, 40, 250e6, time.UTC)
	base := ts.Unix() - 40
	rel := func(sp [][2]int64) (out [][2]int64) {
		for _, s := range sp {
			out = append(out, [2]int64{s[0] - base, s[1] - base})
		}
		return out
	}
	beats := []int{33, 30, 24, 2}
	linux := ToolInput{Src: ToolTerminal, StepS: 8, OverMS: 60_000, WatchedMS: 60_000, Beats: beats}
	if got, want := rel(linux.Spans(ts)), [][2]int64{{7, 8}, {10, 24}, {38, 40}}; !slices.Equal(got, want) {
		t.Fatalf("linux terminal: %v, want %v", got, want)
	}
	mac := ToolInput{Src: ToolTerminal, StepS: 5, OverMS: 60_000, WatchedMS: 60_000, Beats: beats}
	if got, want := rel(mac.Spans(ts)), [][2]int64{{3, 11}, {12, 17}, {34, 39}}; !slices.Equal(got, want) {
		t.Fatalf("5 s readings: %v, want %v", got, want)
	}
	if linux.InputMS() != 32_000 || mac.InputMS() != 20_000 {
		t.Fatalf("input: %d and %d ms", linux.InputMS(), mac.InputMS())
	}
	// never more than the time looked at
	if in := (ToolInput{StepS: 8, OverMS: 3_000, Beats: []int{0}}).InputMS(); in != 3_000 {
		t.Fatalf("one beat in 3 s: %d ms", in)
	}
	if (ToolInput{Beats: []int{1}}).Spans(ts) != nil {
		t.Fatal("spans with no step")
	}
}

func typing(ts time.Time, overMS, watchedMS int64, beats ...int) Event {
	return Event{TS: ts, Kind: Typing, Harness: "claude-code", SessionID: "s",
		ToolInput: &ToolInput{Src: ToolTerminal, StepS: 8, OverMS: overMS, WatchedMS: watchedMS, Beats: beats}}
}

// A session's prompts at 12:00:00.3 and 12:05:00.5, and a third, pasted,
// at 12:09. The device wrote a typing record at each prompt and two while
// the second prompt was written. The second prompt's input is those
// records joined: every beat after the first prompt, in seconds before
// the second, over the 300.2 s between them, all watched. The record that
// ends at the first prompt belongs to the first. The pasted prompt has one
// record with no beat: watched, and nothing came.
func TestToolInputBeforeAPrompt(t *testing.T) {
	day := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	p0, p1, p2 := day.Add(300*time.Millisecond), day.Add(5*time.Minute+500*time.Millisecond), day.Add(9*time.Minute)
	recs := []Event{
		typing(p0, 60_000, 60_000, 10, 0),
		typing(day.Add(3*time.Minute), 179_700, 179_700, 1),
		typing(day.Add(3*time.Minute+30*time.Second), 30_000, 30_000, 26, 18, 10, 2),
		typing(p1, 90_500, 90_500, 0),
		typing(p2, 239_500, 239_500),
		{TS: day.Add(4 * time.Minute), Kind: Tool, SessionID: "s"},
	}
	in := ToolInputBefore(recs, p0, p1)
	if in == nil || in.Src != ToolTerminal || in.StepS != 8 || in.OverMS != 300_200 || in.WatchedMS != 300_200 ||
		!slices.Equal(in.Beats, []int{121, 116, 108, 100, 92, 0}) {
		t.Fatalf("the typed prompt: %+v", in)
	}
	if in := ToolInputBefore(recs, p1, p2); in == nil || in.OverMS != 239_500 || in.WatchedMS != 239_500 || len(in.Beats) != 0 || in.InputMS() != 0 {
		t.Fatalf("the pasted prompt: %+v", in)
	}
	// the session's first prompt: from where its records begin
	if in := ToolInputBefore(recs[:1], time.Time{}, p0); in == nil || in.OverMS != 60_000 || !slices.Equal(in.Beats, []int{10, 0}) {
		t.Fatalf("the first prompt: %+v", in)
	}
	// no typing record for that time: not measured, never "no input"
	if in := ToolInputBefore(recs[:1], p0, p1); in != nil {
		t.Fatalf("with no record after the first prompt: %+v", in)
	}
	if in := ToolInputBefore(nil, p0, p1); in != nil {
		t.Fatalf("with no records: %+v", in)
	}
}

// The daemon did not answer at the first prompt (12:00:00.3), so no record
// ends there: the next one, at 12:03, covers ten minutes and holds a beat
// from before that prompt. Only the beats after the prompt count for the
// second one, and of the record's watched time only what must lie after
// it. The same at the far end: a record written 20 s after the second
// prompt gives it the beat before the prompt and not the one after.
func TestToolInputBeforeTakesOnlyWhatLiesBetweenThePrompts(t *testing.T) {
	day := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	p0, p1 := day.Add(300*time.Millisecond), day.Add(5*time.Minute+500*time.Millisecond)
	recs := []Event{
		typing(day.Add(3*time.Minute), 600_000, 590_000, 200, 1),
		typing(day.Add(5*time.Minute+20*time.Second), 140_000, 140_000, 25, 5),
	}
	in := ToolInputBefore(recs, p0, p1)
	if in == nil || in.OverMS != 300_200 || in.WatchedMS != 169_700+120_500 || !slices.Equal(in.Beats, []int{121, 5}) {
		t.Fatalf("%+v", in)
	}
	// a previous prompt three hours back: an hour is looked at, no more
	late := day.Add(3 * time.Hour)
	in = ToolInputBefore([]Event{typing(late, 3_600_000, 3_600_000, 4000, 30)}, p0, late)
	if in == nil || in.OverMS != 3_600_000 || in.WatchedMS != 3_600_000 || !slices.Equal(in.Beats, []int{30}) {
		t.Fatalf("after three hours: %+v", in)
	}
}
