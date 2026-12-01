package textbox

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"slices"
	"sync"
	"time"
)

// Feed is the daemon's side: it keeps the reading process running while
// there is a window to read, tells it which, and hands on what it reads.
type Feed struct {
	Exe  string        // the SeaTime binary
	Want func() Ask    // what to read now (no PIDs: nothing)
	Got  func(Reading) // one reading
	Logf func(format string, a ...any)

	// start replaces starting the process (tests).
	start func(ctx context.Context) (io.WriteCloser, io.Reader, func() error, error)
	// the waits, shortened in tests
	look, idle, again time.Duration

	mu    sync.Mutex
	state string
	kick  chan struct{}
}

// What State says.
const (
	StateOn     = "on"     // readings come
	StateAsk    = "ask"    // the system does not let SeaTime read other apps: the person has to allow it
	StateFailed = "failed" // the reading process keeps failing; it is not started again
)

// State is "" until there has been something to read.
func (f *Feed) State() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func (f *Feed) set(s string) {
	f.mu.Lock()
	f.state = s
	f.mu.Unlock()
}

// Kick makes the feed look again now: the person may just have allowed it.
func (f *Feed) Kick() {
	f.mu.Lock()
	k := f.kick
	f.mu.Unlock()
	if k != nil {
		select {
		case k <- struct{}{}:
		default:
		}
	}
}

// Run blocks until ctx is done.
func (f *Feed) Run(ctx context.Context) {
	look, idle, again := f.look, f.idle, f.again
	if look <= 0 {
		look, idle, again = 3*time.Second, time.Minute, 2*time.Minute
	}
	f.mu.Lock()
	f.kick = make(chan struct{}, 1)
	f.mu.Unlock()
	fails := 0
	var notBefore time.Time
	for ctx.Err() == nil {
		if len(f.Want().PIDs) == 0 || time.Now().Before(notBefore) || fails >= 3 {
			select {
			case <-ctx.Done():
				return
			case <-f.kick:
				notBefore = time.Time{}
			case <-time.After(look):
			}
			continue
		}
		start := time.Now()
		denied, read, err := f.session(ctx, look, idle)
		switch {
		case ctx.Err() != nil:
			return
		case denied:
			f.set(StateAsk)
			notBefore = time.Now().Add(again)
		case err != nil && !read:
			if fails++; fails >= 3 {
				f.set(StateFailed)
				f.logf("text boxes: the reading process failed %d times (%v); it is not started again", fails, err)
			}
			notBefore = time.Now().Add(again)
		default:
			if time.Since(start) > idle {
				fails = 0
			}
		}
	}
}

func (f *Feed) logf(format string, a ...any) {
	if f.Logf != nil {
		f.Logf(format, a...)
	}
}

func (f *Feed) run(ctx context.Context) (io.WriteCloser, io.Reader, func() error, error) {
	if f.start != nil {
		return f.start(ctx)
	}
	cmd := exec.CommandContext(ctx, f.Exe, "textbox")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, nil, err
	}
	return in, out, cmd.Wait, nil
}

// session runs the reading process once: until it ends, or until there
// has been nothing to read for idle.
func (f *Feed) session(ctx context.Context, look, idle time.Duration) (denied, read bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	in, out, wait, err := f.run(ctx)
	if err != nil {
		return false, false, err
	}
	lines := make(chan Reading)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			var r Reading
			if json.Unmarshal(sc.Bytes(), &r) == nil {
				lines <- r
			}
		}
	}()
	var told Ask
	tell := func() bool {
		a := f.Want()
		if slices.Equal(a.PIDs, told.PIDs) && slices.Equal(a.Wake, told.Wake) {
			return len(a.PIDs) > 0
		}
		b, _ := json.Marshal(a)
		if _, err := in.Write(append(b, '\n')); err == nil {
			told = a
		}
		return len(a.PIDs) > 0
	}
	tell()
	t := time.NewTicker(look)
	defer t.Stop()
	wanted := time.Now()
	for {
		select {
		case r, ok := <-lines:
			if !ok {
				in.Close()
				return denied, read, wait()
			}
			if r.Denied {
				denied = true
				continue
			}
			if !read {
				read = true
				f.set(StateOn)
			}
			if f.Got != nil {
				f.Got(r)
			}
		case <-t.C:
			if tell() {
				wanted = time.Now()
			} else if time.Since(wanted) > idle {
				in.Close() // the process ends when its input does
				for range lines {
				}
				_ = wait()
				return denied, read, nil
			}
		case <-ctx.Done():
			in.Close()
			return denied, read, nil
		}
	}
}
