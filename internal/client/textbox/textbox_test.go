package textbox

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// fake is a screen with one app in front and one text box.
type fake struct {
	mu      sync.Mutex
	trusted bool
	front   int
	box     *Box // nil: no text box has the keyboard
	asked   []int
	woke    []int
}

func (f *fake) Trusted(bool) bool { f.mu.Lock(); defer f.mu.Unlock(); return f.trusted }
func (f *fake) Front() (int, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.front, f.front != 0
}
func (f *fake) Box(pid int, wake bool) (Box, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, pid)
	if f.box == nil {
		if wake {
			f.woke = append(f.woke, pid)
			f.box = &Box{}
			return Box{Woken: true}, false
		}
		return Box{}, false
	}
	return *f.box, true
}
func (f *fake) Name(pid int) string { return map[int]string{70: "Chat", 80: "Editor"}[pid] }
func (f *fake) set(front int, b *Box) {
	f.mu.Lock()
	f.front, f.box = front, b
	f.mu.Unlock()
}

func readings(t *testing.T, r io.Reader, n int) []Reading {
	t.Helper()
	dec := json.NewDecoder(r)
	var out []Reading
	for len(out) < n {
		var x Reading
		if err := dec.Decode(&x); err != nil {
			t.Fatalf("after %d readings: %v", len(out), err)
		}
		out = append(out, x)
	}
	return out
}

// The reading process reads only the windows it was told are a tool's,
// writes a line only when something changed, and says when the tool's
// window is no longer in front.
func TestServeReadsOnlyTheToolsWindows(t *testing.T) {
	f := &fake{trusted: true, front: 99, box: &Box{Chars: 7, Same: true}}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- serve(f, inR, outW, 2*time.Millisecond) }()
	inW.Write([]byte(`{"pids":[70,71]}` + "\n"))
	time.Sleep(20 * time.Millisecond) // another program is in front: its box is not read
	f.mu.Lock()
	if len(f.asked) != 0 {
		t.Fatalf("a window that is no tool's was read: %v", f.asked)
	}
	f.mu.Unlock()
	f.set(70, &Box{Chars: 3, Cursor: 3, Same: true})
	got := readings(t, outR, 1)
	if got[0] != (Reading{PID: 70, OK: true, Chars: 3, Cursor: 3}) {
		t.Fatalf("got %+v", got[0])
	}
	f.set(70, &Box{Chars: 40, Cursor: 40, Same: true})
	f2 := readings(t, outR, 1)
	f.set(99, &Box{Chars: 1000})
	f3 := readings(t, outR, 1)
	if f2[0].Chars != 40 || f3[0] != (Reading{PID: 70}) {
		t.Fatalf("got %+v then %+v", f2[0], f3[0])
	}
	inW.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestServeSaysWhenItMayNotRead(t *testing.T) {
	var out bytes.Buffer
	if err := serve(&fake{}, strings.NewReader(""), &out, time.Millisecond); err != nil || strings.TrimSpace(out.String()) != `{"denied":true}` {
		t.Fatalf("%q %v", out.String(), err)
	}
	out.Reset()
	if err := serve(nil, strings.NewReader(""), &out, time.Millisecond); err != nil || strings.TrimSpace(out.String()) != `{"denied":true}` {
		t.Fatalf("%q %v", out.String(), err)
	}
}

// An app is asked to turn its screen-reader support on only when the
// daemon said it may be.
func TestServeWakesOnlyWhereAllowed(t *testing.T) {
	f := &fake{trusted: true, front: 80}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go serve(f, inR, outW, 2*time.Millisecond)
	inW.Write([]byte(`{"pids":[70,80],"wake":[70]}` + "\n"))
	time.Sleep(20 * time.Millisecond)
	f.mu.Lock()
	if len(f.woke) != 0 {
		t.Fatal("an editor was asked to turn its screen-reader support on")
	}
	f.front = 70
	f.mu.Unlock()
	// the editor shows no box; the other app shows none either, is asked, and then does
	got := readings(t, outR, 3)
	if got[0] != (Reading{PID: 80}) || got[1] != (Reading{PID: 70}) || !got[2].OK || got[2].PID != 70 {
		t.Fatalf("got %+v", got)
	}
	f.mu.Lock()
	if len(f.woke) != 1 || f.woke[0] != 70 {
		t.Fatalf("asked to wake: %v", f.woke)
	}
	f.mu.Unlock()
	inW.Close()
}

type discard struct{}

func (discard) Write(b []byte) (int, error) { return len(b), nil }
func (discard) Close() error                { return nil }

// The daemon's side with a stand-in process: readings are handed on,
// "not allowed" is remembered and tried again later, and a process that
// keeps failing is given up on.
func TestFeed(t *testing.T) {
	var mu sync.Mutex
	script := []string{`{"denied":true}`, `{"pid":70,"ok":true,"chars":5,"cursor":5}` + "\n" + `{"pid":70}`}
	starts := 0
	var got []Reading
	want := Ask{PIDs: []int{70}}
	f := &Feed{look: 2 * time.Millisecond, idle: 20 * time.Millisecond, again: 5 * time.Millisecond,
		Want: func() Ask { mu.Lock(); defer mu.Unlock(); return want },
		Got:  func(r Reading) { mu.Lock(); got = append(got, r); mu.Unlock() }}
	f.start = func(ctx context.Context) (io.WriteCloser, io.Reader, func() error, error) {
		mu.Lock()
		defer mu.Unlock()
		starts++
		if len(script) == 0 {
			return nil, nil, nil, io.ErrUnexpectedEOF
		}
		s := script[0]
		script = script[1:]
		return discard{}, strings.NewReader(s + "\n"), func() error { return nil }, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go f.Run(ctx)
	wait := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 500; i++ {
			mu.Lock()
			done := ok()
			mu.Unlock()
			if done {
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
		t.Fatalf("never: %s (state %q, starts %d)", what, f.State(), starts)
	}
	wait("readings handed on", func() bool { return len(got) == 2 && got[0].Chars == 5 })
	if f.State() != StateOn {
		t.Fatalf("state %q", f.State())
	}
	wait("given up after failures", func() bool { return f.State() == StateFailed })
	mu.Lock()
	n := starts
	mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	if starts != n {
		t.Fatalf("started again after giving up: %d then %d", n, starts)
	}
	mu.Unlock()
}

func TestFeedStartsNothingWithNothingToRead(t *testing.T) {
	started := false
	f := &Feed{look: time.Millisecond, idle: time.Millisecond, again: time.Millisecond, Want: func() Ask { return Ask{} }}
	f.start = func(context.Context) (io.WriteCloser, io.Reader, func() error, error) {
		started = true
		return nil, nil, nil, io.EOF
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	f.Run(ctx)
	if started || f.State() != "" {
		t.Fatal("the reading process was started with no window to read")
	}
}

// The one-run test says in plain words what was read and what was not.
func TestTheTestSaysWhatWasRead(t *testing.T) {
	var out bytes.Buffer
	test(&fake{}, &out, time.Second, false, true, time.Millisecond, time.Now)
	if s := out.String(); !strings.Contains(s, "Permission: NOT given") || !strings.Contains(s, "Accessibility") {
		t.Fatalf("not allowed:\n%s", s)
	}
	f := &fake{trusted: true, front: 70, box: &Box{Chars: 4, Cursor: 4, Same: true}}
	go func() {
		time.Sleep(15 * time.Millisecond)
		f.set(70, &Box{Chars: 904, Cursor: 904, Same: true})
		time.Sleep(15 * time.Millisecond)
		f.set(80, nil)
	}()
	out.Reset()
	test(f, &out, 60*time.Millisecond, false, false, 2*time.Millisecond, time.Now)
	s := out.String()
	for _, want := range []string{"Permission: given", "Chat: text box with 4 characters, cursor after 4", "Chat             read: 4 to 904 characters, biggest step in one second +900",
		"Editor: no text box to read here", "Editor           NOT read: it showed no text box. Run again with --wake"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in:\n%s", want, s)
		}
	}
}
