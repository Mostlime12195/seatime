package server

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"seatime/internal/server/store"
	"seatime/pkg/api"
	"seatime/pkg/chain"
	"seatime/pkg/event"
	"seatime/pkg/promptcheck"
)

// Two prompts of 900 words pass the check as the 15-minute kind, and the
// agent works for 20 minutes on each. The first came after 10 s of
// keyboard and mouse input: at 200 words a minute that is 33 words, so it
// was not typed, and it counts for the shortest kind's 5 minutes. The
// second came after 10 minutes of input and counts its 15. A reviewer
// reads both numbers and the mark. With the setting at 0 nothing is
// compared, and both count 15.
func TestPromptThatWasNotTypedCountsAsTheShortestKind(t *testing.T) {
	p := passing()
	p["choice"] = 0.9
	e, _, _ := newCheckEnv(t, true, &fakeJudge{p: p})
	ctx := context.Background()
	rules := testRules()
	rules.Version = "test-typed"
	rules.Kinds = []promptcheck.KindRule{{Name: "choice", Label: "choice", Minutes: 15}, {Name: "small", Minutes: 5}}
	if err := e.srv.setSetting(ctx, "prompt_check_rules", ptr(string(rules.JSON())), "boss"); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().UTC().Truncate(time.Hour).Add(30 * time.Hour)
	now := t0
	e.srv.SetClock(func() time.Time { return now })
	d, _ := e.enroll("pat")
	key := "github.com/pat/zorblax"
	texts := []string{"a long plan that another program wrote", "a long plan the person typed"}
	pasted, salts := chained(0, promptcheck.ChainGenesis, key, t0.Add(10*time.Minute), texts[0])
	typed, salts2 := chained(1, pasted[0].Link, key, t0.Add(40*time.Minute), texts[1])
	es, salts := append(pasted, typed...), append(salts, salts2...)
	c := newRecChain(t, d, key)
	no := false
	ms := func(s int64) *int64 { v := s * 1000; return &v }
	for _, ev := range []event.Event{
		{TS: es[0].TS, Kind: event.Prompt, Harness: "claude-code", SessionID: "s", Text: chain.Commit(texts[0]), Words: 900, New: &no, CheckHash: es[0].Commit,
			InputBeforeMS: ms(1), InputMS: ms(10), InputOverMS: 600000},
		{TS: t0.Add(30 * time.Minute), Kind: event.AgentStop, Harness: "claude-code", SessionID: "s"},
		{TS: es[1].TS, Kind: event.Prompt, Harness: "claude-code", SessionID: "s", Text: chain.Commit(texts[1]), Words: 900, New: &no, CheckHash: es[1].Commit,
			InputBeforeMS: ms(1), InputMS: ms(600), InputOverMS: 1800000},
		{TS: t0.Add(60 * time.Minute), Kind: event.AgentStop, Harness: "claude-code", SessionID: "s"},
	} {
		c.add(ev)
		now = ev.TS.Add(time.Minute) // the daemon syncs as it goes
		if ev.Kind == event.Prompt {
			if code, _ := d.pushHashes(es[len(c.evs)/2 : len(c.evs)/2+1]); code != 200 {
				t.Fatal(code)
			}
		}
		c.push()
	}
	for i := range es {
		if code, out := e.apiDo("POST", "/api/v1/prompt-check", d.token, chainedReq(d, es[i], salts[i], texts[i])); code != 200 {
			t.Fatalf("check %d: %d %s", i, code, out)
		}
	}
	u, _ := e.st.UserByName(ctx, "pat")
	counted := func() float64 {
		t.Helper()
		e.count()
		proj, err := e.st.ProjectByKey(ctx, u.ID, key)
		if err != nil {
			t.Fatal(err)
		}
		sgs, err := e.st.ListSegments(ctx, u.ID, proj.ID)
		if err != nil || len(sgs) != 1 {
			t.Fatalf("segments: %+v %v", sgs, err)
		}
		return sgs[0].Scored.AISeconds
	}
	prompts := func() (out []api.ReviewRecord) {
		t.Helper()
		proj, err := e.st.ProjectByKey(ctx, u.ID, key)
		if err != nil {
			t.Fatal(err)
		}
		ev, err := e.srv.reviewEvidence(ctx, u, proj, t0.Add(-time.Hour), t0.Add(24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		for _, sg := range ev.Segments {
			for _, r := range sg.Records {
				if r.Kind == event.Prompt {
					out = append(out, r)
				}
			}
		}
		return out
	}
	// as shipped, a prompt that was not typed is only marked
	now = t0.Add(90 * time.Minute)
	if ai := counted(); ai != (15+15)*60 {
		t.Fatalf("with the cut off: %v s of AI time, want 15 + 15 minutes", ai)
	}
	if rs := prompts(); len(rs) != 2 || !rs[0].NotTyped || rs[0].Check == nil || rs[0].Check.Minutes != 15 || rs[1].NotTyped {
		t.Fatalf("with the cut off, a reviewer reads: %+v", rs)
	}
	if err := e.srv.setSetting(ctx, "prompt_typed_cut", ptr("on"), "boss"); err != nil {
		t.Fatal(err)
	}
	now = t0.Add(2 * time.Hour)
	if ai := counted(); ai != (5+15)*60 {
		t.Fatalf("counted %v s of AI time, want 5 + 15 minutes", ai)
	}
	rs := prompts()
	if len(rs) != 2 || !rs[0].NotTyped || rs[0].Check == nil || rs[0].Check.Minutes != 5 || rs[0].InputMS == nil || *rs[0].InputMS != 10000 || rs[0].InputOverMS != 600000 {
		t.Fatalf("the prompt that was not typed, as a reviewer reads it: %+v", rs)
	}
	if rs[1].NotTyped || rs[1].Check == nil || rs[1].Check.Minutes != 15 || *rs[1].InputMS != 600000 {
		t.Fatalf("the typed prompt, as a reviewer reads it: %+v", rs[1])
	}
	// the stored verdict keeps the minutes the check gave
	if v, err := e.st.PromptVerdict(ctx, d.id, es[0].Commit); err != nil || v.Minutes != 15 {
		t.Fatalf("stored verdict: %+v %v", v, err)
	}
	if err := e.srv.setSetting(ctx, "prompt_typed_wpm", ptr("0"), "boss"); err != nil {
		t.Fatal(err)
	}
	now = t0.Add(3 * time.Hour)
	if ai := counted(); ai != (15+15)*60 {
		t.Fatalf("with the setting at 0: %v s of AI time, want 15 + 15 minutes", ai)
	}
	if rs := prompts(); rs[0].NotTyped || rs[0].Check.Minutes != 15 {
		t.Fatalf("with the setting at 0, a reviewer reads: %+v", rs[0])
	}
	if err := e.srv.setSetting(ctx, "prompt_typed_wpm", ptr("-3"), "boss"); err == nil {
		t.Fatal("a negative typing speed was taken")
	}
}

// Two prompts of 900 words pass as the 15-minute kind. The computer saw
// 10 minutes of input before each, so neither is "not typed" by that
// number. The device sent typing records as it wrote them. Before the
// first prompt the tool itself saw input in 2 steps of 8 s (16 s: 53 words
// at 200 a minute), in the one record written at the prompt. While the
// second was written a record went up every 30 s for 8 minutes, 64 steps
// in all, and one more at the prompt.
//
// A reviewer reads the typing records among the stretch's other records
// by time, each prompt's input joined from them, and a mark on the first
// prompt. None of it changes a count: with the cut switched on both
// prompts count their 15 minutes, the stretch's own records hold no
// typing record, and the stretch begins, ends and is over as it would
// without them. A typing record shows as soon as the device has sent it,
// with no count in between. One written after the fact is left out. One
// that a later client measured another way, with numbers this server has
// no name for, is kept and shown as it came. The sync answer says the
// server knows the records.
func TestTypingRecordsAreEvidenceOnly(t *testing.T) {
	p := passing()
	p["choice"] = 0.9
	e, _, _ := newCheckEnv(t, true, &fakeJudge{p: p})
	ctx := context.Background()
	rules := testRules()
	rules.Version = "test-typing"
	rules.Kinds = []promptcheck.KindRule{{Name: "choice", Label: "choice", Minutes: 15}, {Name: "small", Minutes: 5}}
	if err := e.srv.setSetting(ctx, "prompt_check_rules", ptr(string(rules.JSON())), "boss"); err != nil {
		t.Fatal(err)
	}
	if err := e.srv.setSetting(ctx, "prompt_typed_cut", ptr("on"), "boss"); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().UTC().Truncate(time.Hour).Add(30 * time.Hour)
	now := t0
	e.srv.SetClock(func() time.Time { return now })
	d, _ := e.enroll("pat")
	key := "github.com/pat/zorblax"
	texts := []string{"a long plan pasted into the tool", "a long plan typed in the tool"}
	first, salts := chained(0, promptcheck.ChainGenesis, key, t0.Add(10*time.Minute), texts[0])
	second, salts2 := chained(1, first[0].Link, key, t0.Add(40*time.Minute), texts[1])
	es, salts := append(first, second...), append(salts, salts2...)
	c := newRecChain(t, d, key)
	no := false
	ms := func(s int64) *int64 { v := s * 1000; return &v }
	typing := func(at time.Duration, overS int64, beats ...int) event.Event {
		return event.Event{TS: t0.Add(at), Kind: event.Typing, Harness: "claude-code", SessionID: "s",
			ToolInput: &event.ToolInput{Src: event.ToolTerminal, StepS: 8, OverMS: overS * 1000, WatchedMS: overS * 1000, Beats: beats}}
	}
	prompt := func(i int) event.Event {
		return event.Event{TS: es[i].TS, Kind: event.Prompt, Harness: "claude-code", SessionID: "s", Text: chain.Commit(texts[i]), Words: 900, New: &no,
			CheckHash: es[i].Commit, InputBeforeMS: ms(1), InputMS: ms(600), InputOverMS: 600000}
	}
	evs := []event.Event{
		typing(10*time.Minute, 600, 8, 0),
		prompt(0),
		{TS: t0.Add(30 * time.Minute), Kind: event.AgentStop, Harness: "claude-code", SessionID: "s"},
		typing(32*time.Minute, 22*60, 24, 16, 8, 0),
	}
	for i := 1; i < 16; i++ {
		evs = append(evs, typing(32*time.Minute+time.Duration(i)*30*time.Second, 30, 24, 16, 8, 0))
	}
	evs = append(evs,
		typing(40*time.Minute, 30),
		prompt(1),
		event.Event{TS: t0.Add(60 * time.Minute), Kind: event.AgentStop, Harness: "claude-code", SessionID: "s"},
		typing(62*time.Minute, 22*60, 0), // typed, and never sent
	)
	// what a client that sits in front of the terminal counts: the first
	// prompt came as one paste, the second was typed. The counts below are
	// the ones this test had before these numbers existed: they change
	// nothing.
	evs[0].ToolInput.Numbers = map[string]int64{"keys": 0, "deletes": 0, "other_keys": 1, "pastes": 1, "pasted_chars": 5400, "burst_chars": 0}
	for i := 3; i <= 19; i++ {
		evs[i].ToolInput.Numbers = map[string]int64{"keys": 150, "deletes": 4, "other_keys": 0, "pastes": 0, "pasted_chars": 0, "burst_chars": 0}
	}
	// that last one as a later client may write it: measured another way,
	// with numbers this server has no name for
	later := evs[len(evs)-1].ToolInput
	later.Src, later.Numbers = "a later way", map[string]int64{"some count": 12, "another": 0}
	send := func(ev event.Event) {
		t.Helper()
		c.add(ev)
		now = maxTime(now, ev.TS.Add(time.Minute)) // the daemon syncs as it goes
		if ev.Kind == event.Prompt {
			i := 0
			if ev.TS.Equal(es[1].TS) {
				i = 1
			}
			if code, _ := d.pushHashes(es[i : i+1]); code != 200 {
				t.Fatal(code)
			}
		}
		c.push()
	}
	for _, ev := range evs {
		send(ev)
	}
	for i := range es {
		if code, out := e.apiDo("POST", "/api/v1/prompt-check", d.token, chainedReq(d, es[i], salts[i], texts[i])); code != 200 {
			t.Fatalf("check %d: %d %s", i, code, out)
		}
	}
	u, _ := e.st.UserByName(ctx, "pat")
	segment := func() store.Segment {
		t.Helper()
		proj, err := e.st.ProjectByKey(ctx, u.ID, key)
		if err != nil {
			t.Fatal(err)
		}
		sgs, err := e.st.ListSegments(ctx, u.ID, proj.ID)
		if err != nil || len(sgs) != 1 {
			t.Fatalf("segments: %+v %v", sgs, err)
		}
		return sgs[0]
	}
	review := func() (all, prompts, typed []api.ReviewRecord) {
		t.Helper()
		proj, err := e.st.ProjectByKey(ctx, u.ID, key)
		if err != nil {
			t.Fatal(err)
		}
		ev, err := e.srv.reviewEvidence(ctx, u, proj, t0.Add(-time.Hour), t0.Add(24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		for _, sg := range ev.Segments {
			for _, r := range sg.Records {
				all = append(all, r)
				switch r.Kind {
				case event.Prompt:
					prompts = append(prompts, r)
				case event.Typing:
					typed = append(typed, r)
				default:
					if r.ToolInput != nil || r.NotTypedInTool {
						t.Fatalf("a record that is neither a prompt nor a typing record carries tool input: %+v", r)
					}
				}
			}
		}
		return all, prompts, typed
	}

	now = t0.Add(90 * time.Minute)
	e.count()
	sg := segment()
	if sg.Scored.AISeconds != (15+15)*60 || !sg.Open || !sg.FirstTS.Equal(t0.Add(10*time.Minute)) || !sg.LastTS.Equal(t0.Add(60*time.Minute)) {
		t.Fatalf("the stretch: %+v, want 15 + 15 minutes of AI time from the first prompt to the last stop", sg)
	}
	b, err := e.srv.segmentBundle(ctx, sg.ID)
	if err != nil {
		t.Fatal(err)
	}
	revealed := 0
	for _, en := range b.Entries {
		if en.Event != nil {
			revealed++
			if en.Event.Kind == event.Typing {
				t.Fatalf("the stretch's records hold a typing record: %+v", en.Event)
			}
		}
	}
	if revealed != 4 || len(b.Entries) != len(evs)-2 { // from the first prompt to the last stop
		t.Fatalf("the stretch reveals %d of %d records, want the 2 prompts and 2 stops of %d", revealed, len(b.Entries), len(evs)-2)
	}

	all, prompts, typed := review()
	if len(all) != len(evs) || len(typed) != 19 || len(prompts) != 2 {
		t.Fatalf("a reviewer reads %d records, %d typing, %d prompts; want %d, 19, 2", len(all), len(typed), len(prompts), len(evs))
	}
	for i, r := range all {
		if r.Kind != evs[i].Kind || !r.TS.Equal(evs[i].TS) {
			t.Fatalf("record %d is a %s at %s, want the %s at %s: typing records are not in their place", i, r.Kind, r.TS, evs[i].Kind, evs[i].TS)
		}
	}
	if in := typed[18].ToolInput; in == nil || in.Src != "a later way" || len(in.Numbers) != 2 || in.Numbers["some count"] != 12 {
		t.Fatalf("a typing record from a later client, as a reviewer reads it: %+v", in)
	}
	for i, r := range typed[:18] {
		if r.ToolInput == nil || r.ToolInput.Src != event.ToolTerminal || r.ToolInput.StepS != 8 || len(r.ToolInput.Numbers) != 6 || r.Session != prompts[0].Session || r.Harness != "claude-code" || r.Words != 0 || r.Check != nil {
			t.Fatalf("a typing record, as a reviewer reads it: %+v", r)
		}
		if n := r.ToolInput.Numbers; i == 0 && (n["pastes"] != 1 || n["pasted_chars"] != 5400 || n["keys"] != 0) || i > 0 && (n["keys"] != 150 || n["deletes"] != 4 || n["pastes"] != 0) {
			t.Fatalf("typing record %d's numbers, as a reviewer reads them: %v", i, n)
		}
	}
	if prompts[0].ToolInput.Numbers != nil || prompts[1].ToolInput.Numbers != nil {
		t.Fatal("a prompt carries numbers: they stay on the typing records")
	}
	if in := prompts[0].ToolInput; in == nil || len(in.Beats) != 2 || in.StepS != 8 || in.OverMS != 600000 || in.WatchedMS != 600000 ||
		!prompts[0].NotTypedInTool || prompts[0].NotTyped || prompts[0].Check == nil || prompts[0].Check.Minutes != 15 {
		t.Fatalf("the pasted prompt, as a reviewer reads it: %+v %+v", prompts[0], in)
	}
	if in := prompts[1].ToolInput; in == nil || len(in.Beats) != 64 || in.OverMS != 1800000 || in.WatchedMS != 1800000 || in.Beats[0] != 504 ||
		prompts[1].NotTypedInTool || prompts[1].Check.Minutes != 15 {
		t.Fatalf("the typed prompt, as a reviewer reads it: %+v %+v", prompts[1], in)
	}

	// typing that the device sends now shows at once, with no count
	send(typing(91*time.Minute, 29*60, 16, 0))
	if _, _, typed := review(); len(typed) != 20 || len(typed[19].ToolInput.Beats) != 2 {
		t.Fatalf("after one more typing record and no count: %d typing records", len(typed))
	}
	// a record written now that says keys reached the tool for 8 minutes
	// before the pasted prompt: after the fact, and left out
	late := typing(9*time.Minute+59*time.Second, 480)
	for i := 59; i >= 0; i-- {
		late.ToolInput.Beats = append(late.ToolInput.Beats, i*8)
	}
	send(late)
	if _, prompts, typed := review(); len(typed) != 20 || !prompts[0].NotTypedInTool || len(prompts[0].ToolInput.Beats) != 2 {
		t.Fatalf("after a typing record written after the fact: %d typing records, the pasted prompt %+v", len(typed), prompts[0])
	}

	// typing goes on for two more hours with no prompt: the stretch is over
	// when it would be without it, 90 minutes after the last stop, and
	// counts the same
	for m := 100; m <= 220; m += 20 {
		send(typing(time.Duration(m)*time.Minute, 20*60, 8, 0))
	}
	now = t0.Add(230 * time.Minute)
	e.count()
	sg = segment()
	if sg.Open || !sg.Until.Equal(t0.Add(151*time.Minute)) || sg.Scored.AISeconds != (15+15)*60 || !sg.LastTS.Equal(t0.Add(60*time.Minute)) || sg.Status != store.SegVerified {
		t.Fatalf("the stretch after two hours of typing records: %+v", sg)
	}
	_, prompts, typed = review()
	if len(typed) != 23 || !typed[22].TS.Equal(t0.Add(140*time.Minute)) || !prompts[0].NotTypedInTool || prompts[1].NotTypedInTool {
		t.Fatalf("the closed stretch, as a reviewer reads it: %d typing records", len(typed))
	}
	code, out := d.sync(chain.Checkpoint{Seq: int64(len(c.evs)), Hash: c.head}, nil, nil)
	var resp api.SyncResp
	if json.Unmarshal([]byte(out), &resp); code != 200 || resp.RecordFields < event.FieldsTyping {
		t.Fatalf("sync answer: %d %s", code, out)
	}
}
