// Package toolinput reads, for each AI session, the moments input reached
// the AI tool itself, and hands them out as typing records
// (event.Typing): a trail of prompt writing, sent as it happens, as an
// editor's heartbeats are a trail of hand edits.
//
// Two clocks can say so. A tool in a terminal: the terminal's own
// last-input clock (package presence), read with one stat call. A tool
// with no terminal of its own: the computer's keyboard and mouse input
// while the tool's own window is in front, only while the front-window
// check is on. With neither, nothing is read and no record is written:
// the computer's input as a whole is never used in their place.
//
// A session's record goes out when input came and its last record is
// Flush old (Tick), and at each prompt, with or without input (Prompt).
// Each covers the time since the one before, so together they say when
// the tool was watched and when input came. Times are held in memory
// only, for the last Keep. Nothing here changes hours.
package toolinput

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"seatime/pkg/event"
)

// Keep is how far back one typing record goes.
const Keep = event.ToolInputBack

// Flush is the least time between two typing records of a session that no
// prompt asked for: steady typing writes one record per Flush, not one
// per reading.
const Flush = 30 * time.Second

// Every is how often the daemon reads the clocks.
const Every = 5 * time.Second

// hole: two readings further apart than this leave the time between them
// not watched (the daemon was stopped, or the computer slept).
const hole = 2*Every + Every/2

// forget is how long a session with no hook call is kept.
const forget = 24 * time.Hour

// maxSessions bounds what is held.
const maxSessions = 256

// Reg is what a hook tells the daemon about its session: the tool's
// terminal, or else the process ids whose window is the tool's.
type Reg struct {
	Harness string
	Session string
	TTY     string // the terminal's device ("": none)
	Rdev    uint64 // its device number
	PID     int    // the tool's process
	Chain   []int  // with no terminal: the tool's window, by process ids
}

// Watcher reads the clocks. The zero value needs Stat and Alive for
// terminals.
type Watcher struct {
	Now func() time.Time
	// Stat reads a terminal's clock (presence.TerminalClock).
	Stat func(path string) (sec int64, rdev uint64, err error)
	// Alive reports whether a process exists (presence.Alive).
	Alive func(pid int) bool
	// StepS is what one reading of a terminal's clock stands for
	// (presence.TerminalStepS).
	StepS int

	mu sync.Mutex
	ss map[string]*session
	// the front window's process at the reading in hand (0: not known)
	front int
	// the last reading of the computer's idle timer
	osAt time.Time
}

// Rec is one typing record to write: what was read of a session's clock
// up to At, since the record before it.
type Rec struct {
	Harness string
	Session string
	At      time.Time
	In      event.ToolInput
}

func key(harness, session string) string { return harness + "\x00" + session }

type session struct {
	harness, id string

	src   string
	tty   string
	rdev  uint64
	pid   int
	clock int64 // the terminal's clock at the last reading (unix s)
	chain []int

	first time.Time      // when the daemon first heard of the session
	heard time.Time      // its last hook call
	sent  time.Time      // the time its last record went up to (zero: none yet)
	beats []int64        // unix seconds, oldest first: those no record holds yet
	spans [][2]time.Time // when its clock was being read, since sent
}

func (w *Watcher) now() time.Time {
	if w.Now != nil {
		return w.Now().Round(0)
	}
	return time.Now().Round(0)
}

// Tell records where a session's tool takes its input, and reads its
// terminal's clock once. Input from before the first Tell is never a beat.
func (w *Watcher) Tell(r Reg) {
	if r.Session == "" {
		return
	}
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ss == nil {
		w.ss = map[string]*session{}
	}
	s := w.ss[key(r.Harness, r.Session)]
	if s == nil {
		if len(w.ss) >= maxSessions {
			w.dropOldest()
		}
		s = &session{harness: r.Harness, id: r.Session, first: now}
		w.ss[key(r.Harness, r.Session)] = s
	}
	s.heard = now
	switch {
	case r.TTY != "" && w.Stat != nil:
		if s.src != event.ToolTerminal {
			s.beats, s.spans = nil, nil // another clock: its beats do not mix
		}
		if s.tty != r.TTY || s.rdev != r.Rdev || s.pid != r.PID {
			sec, rdev, err := w.Stat(r.TTY)
			if err != nil || rdev != r.Rdev {
				s.src, s.tty = "", ""
				return
			}
			s.tty, s.rdev, s.pid, s.clock = r.TTY, r.Rdev, r.PID, sec
		}
		s.src, s.chain = event.ToolTerminal, nil
		w.read(s, now)
	case len(r.Chain) > 0:
		if s.src != event.ToolFront {
			s.beats, s.spans = nil, nil
		}
		s.src, s.tty, s.chain = event.ToolFront, "", slices.Clone(r.Chain)
	}
}

func (w *Watcher) dropOldest() {
	var old string
	for k, s := range w.ss {
		if old == "" || s.heard.Before(w.ss[old].heard) {
			old = k
		}
	}
	delete(w.ss, old)
}

// read reads a session's terminal clock. A terminal that is gone, or whose
// tool is gone, is no longer read: what is typed there next is not the
// tool's.
func (w *Watcher) read(s *session, now time.Time) {
	if s.src != event.ToolTerminal || s.tty == "" {
		return
	}
	sec, rdev, err := w.Stat(s.tty)
	if err != nil || rdev != s.rdev || w.Alive != nil && !w.Alive(s.pid) {
		s.tty = ""
		return
	}
	s.watch(now)
	if sec > s.clock && sec <= now.Unix()+1 {
		s.clock = sec
		s.beat(sec)
	}
}

func (s *session) beat(sec int64) {
	if n := len(s.beats); n == 0 || sec > s.beats[n-1] {
		s.beats = append(s.beats, sec)
	}
}

// watch notes a reading at now.
func (s *session) watch(now time.Time) {
	n := len(s.spans)
	switch {
	case n > 0 && now.Before(s.spans[n-1][1]):
		s.spans = [][2]time.Time{{now, now}} // the clock went back
	case n > 0 && now.Sub(s.spans[n-1][1]) <= hole:
		s.spans[n-1][1] = now
	default:
		s.spans = append(s.spans, [2]time.Time{now, now})
	}
}

func (s *session) trim(now time.Time) {
	lo := now.Add(-Keep)
	i := 0
	for i < len(s.beats) && s.beats[i] < lo.Unix() {
		i++
	}
	s.beats = s.beats[i:]
	i = 0
	for i < len(s.spans) && s.spans[i][1].Before(lo) {
		i++
	}
	s.spans = s.spans[i:]
}

// Tick reads every watched terminal's clock, one stat call and one process
// check each, and takes the record of every session that has input no
// record holds yet and whose last record is Flush old or more. With no
// session it does nothing.
func (w *Watcher) Tick() []Rec {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.ss) == 0 {
		return nil
	}
	now := w.now()
	var out []Rec
	for k, s := range w.ss {
		if age := now.Sub(s.heard); age > forget || age > Keep && s.tty == "" {
			delete(w.ss, k)
			continue
		}
		w.read(s, now)
		s.trim(now)
		// (half a reading early: a ticker's readings are not Every apart to the millisecond)
		if s.src != "" && len(s.beats) > 0 && (s.sent.IsZero() || now.Sub(s.sent) >= Flush-Every/2) {
			out = append(out, Rec{Harness: s.harness, Session: s.id, At: now, In: w.take(s, now)})
		}
	}
	slices.SortFunc(out, func(a, b Rec) int { return cmp.Compare(key(a.Harness, a.Session), key(b.Harness, b.Session)) })
	return out
}

// WantsFront reports whether a session heard from in the last Keep is
// watched through the front window.
func (w *Watcher) WantsFront() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.now()
	for _, s := range w.ss {
		if s.src == event.ToolFront && now.Sub(s.heard) <= Keep {
			return true
		}
	}
	return false
}

// Front gives the process that owns the front window, read a moment
// before the idle timer reading that OSInput is told next (0: not known).
func (w *Watcher) Front(pid int) {
	w.mu.Lock()
	w.front = pid
	w.mu.Unlock()
}

// OSInput is told each reading of the computer's idle timer: when it was
// read and how long ago the last input was. For a session watched through
// the front window, input since the reading before is a beat when the
// tool's window is in front now. A reading with no front window known
// counts for nothing: that time is not watched.
func (w *Watcher) OSInput(at time.Time, idle time.Duration) {
	at = at.Round(0)
	w.mu.Lock()
	defer w.mu.Unlock()
	front, prev := w.front, w.osAt
	w.front, w.osAt = 0, at
	if front <= 0 {
		return
	}
	input := at.Add(-max(idle, 0))
	had := !prev.IsZero() && at.Sub(prev) <= hole && input.After(prev)
	for _, s := range w.ss {
		if s.src != event.ToolFront {
			continue
		}
		s.watch(at)
		if had && slices.Contains(s.chain, front) {
			s.beat(input.Unix())
		}
		s.trim(at)
	}
}

// Prompt takes a session's record up to a prompt sent at at, whether or
// not input came: a record with no beats says the tool was watched and
// nothing reached it. ok is false for a session with no clock.
func (w *Watcher) Prompt(harness, session string, at time.Time) (Rec, bool) {
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.ss[key(harness, session)]
	if s == nil || s.src == "" {
		return Rec{}, false
	}
	w.read(s, now) // the keys that sent the prompt count
	if at.After(now) {
		at = now
	}
	if !s.sent.IsZero() && !at.After(s.sent) {
		return Rec{}, false // a record already goes up to this prompt
	}
	return Rec{Harness: s.harness, Session: s.id, At: at, In: w.take(s, at)}, true
}

// take is a session's input from its last record (or from when the daemon
// first heard of it; Keep back at most) to at, which the session then
// counts as sent.
func (w *Watcher) take(s *session, at time.Time) event.ToolInput {
	from := s.sent
	if from.IsZero() {
		from = s.first
	}
	if lo := at.Add(-Keep); from.Before(lo) {
		from = lo
	}
	out := event.ToolInput{Src: s.src, StepS: int(Every / time.Second), OverMS: max(at.Sub(from), 0).Milliseconds()}
	if s.src == event.ToolTerminal && w.StepS > 0 {
		out.StepS = w.StepS
	}
	var watched time.Duration
	var spans [][2]time.Time
	for i, sp := range s.spans {
		a, b := sp[0], sp[1]
		if a.Before(from) {
			a = from
		}
		if i == len(s.spans)-1 && b.Before(at) && at.Sub(b) <= hole {
			b = at // the last reading was a moment ago: watched up to now, as between two readings
			sp[1] = at
		}
		if !b.Before(at) { // it goes on: the next record's
			spans = append(spans, [2]time.Time{maxTime(sp[0], at), sp[1]})
			b = at
		}
		if b.After(a) {
			watched += b.Sub(a)
		}
	}
	out.WatchedMS = watched.Milliseconds()
	var later []int64
	for _, b := range s.beats {
		switch {
		case b > at.Unix():
			later = append(later, b)
		case b >= at.Add(-Keep).Unix():
			out.Beats = append(out.Beats, int(at.Unix()-b))
		}
	}
	s.sent, s.beats, s.spans = at, later, spans
	return out
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
