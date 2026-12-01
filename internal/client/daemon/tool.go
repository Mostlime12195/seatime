package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"seatime/internal/client/config"
	"seatime/internal/client/keys"
	"seatime/internal/client/localauth"
	"seatime/internal/client/logx"
	"seatime/internal/client/presence"
	"seatime/internal/client/toolinput"
	"seatime/pkg/event"
)

// A hook lasts a moment. It can say which terminal its AI tool runs in
// (or, with no terminal, which processes own the tool's window), and the
// daemon then reads that terminal's own last-input clock every few seconds
// (package toolinput). What it reads goes into the log as typing records
// (event.Typing), which reach the server with the next sync like any
// other record: one when input came, at most every toolinput.Flush for a
// session, and one at each prompt, when the prompt's hook says so. The
// hook's call goes through here, with the install's local secret.

// ToolAsk is POST /seatime/tool.
type ToolAsk struct {
	Harness string `json:"harness,omitempty"`
	Session string `json:"session"`
	TTY     string `json:"tty,omitempty"`
	Rdev    uint64 `json:"rdev,omitempty"`
	PID     int    `json:"pid,omitempty"`
	Chain   []int  `json:"chain,omitempty"`
	// At is the prompt's time (unix ms) when the hook is a prompt's: the
	// session's typing record up to it is written before the answer.
	// At 0: the hook only tells where the tool is.
	At int64 `json:"at,omitempty"`
}

type toolAnswer struct {
	OK bool `json:"ok"`
}

// tools is the daemon's watcher, made on first use.
func (d *Daemon) tools() *toolinput.Watcher {
	d.toolOnce.Do(func() {
		if d.Tool == nil {
			dir := config.KeysDir()
			d.Tool = &toolinput.Watcher{Stat: presence.TerminalClock, Alive: presence.Alive, StepS: presence.TerminalStepS(),
				Keys: func(tty string, rdev uint64) (keys.Head, keys.Counts, bool) {
					return keys.Read(dir, tty, rdev, presence.Alive)
				}}
		}
	})
	return d.Tool
}

func (d *Daemon) handleTool(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	if !authorize(w, r) {
		return
	}
	var q ToolAsk
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&q) != nil || q.Session == "" || len(q.Session) > 256 || len(q.Harness) > 64 ||
		len(q.Chain) > 128 || q.TTY != "" && (!strings.HasPrefix(q.TTY, "/dev/") || strings.Contains(q.TTY, "..") || q.PID <= 1) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	t := d.tools()
	t.Tell(toolinput.Reg{Harness: q.Harness, Session: q.Session, TTY: q.TTY, Rdev: q.Rdev, PID: q.PID, Chain: q.Chain})
	if q.At > 0 {
		if rec, ok := t.Prompt(q.Harness, q.Session, time.UnixMilli(q.At)); ok {
			d.typing(rec)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(toolAnswer{OK: true})
}

// typing writes one typing record. A device writes the kind only once the
// server has said it knows it (store.RecordFields): a record the server
// does not know would not replay there. Until then what was read is
// dropped.
func (d *Daemon) typing(r toolinput.Rec) {
	if d.Store.RecordFields() < event.FieldsTyping {
		return
	}
	if err := d.Pipeline.Typing(r.Harness, r.Session, r.At, r.In); err != nil {
		logx.Printf("typing record: %v", err)
	}
}

// TellTool tells the daemon on cfg's port where a session's tool takes its
// input and, when q.At is set, that a prompt was sent then. It waits for
// the answer, so the typing record before a prompt is in the log before
// the prompt. false when no daemon answers in time.
func TellTool(cfg config.Config, q ToolAsk) bool {
	secret, err := localauth.Secret()
	if err != nil {
		return false
	}
	b, _ := json.Marshal(q)
	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/seatime/tool", cfg.WakaPortOrDefault()), bytes.NewReader(b))
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	c := http.Client{Timeout: 400 * time.Millisecond}
	resp, err := c.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var a toolAnswer
	return resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&a) == nil && a.OK
}

// toolLoop reads the watched terminals' clocks every toolinput.Every and
// writes the typing records that are due.
func (d *Daemon) toolLoop(ctx context.Context) {
	t := time.NewTicker(toolinput.Every)
	defer t.Stop()
	for n := 0; ; n++ {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			d.ToolOnce()
			if n%120 == 119 { // every ten minutes: counts files whose tool is gone
				keys.Sweep(config.KeysDir(), presence.Alive)
			}
		}
	}
}

// ToolOnce is one turn of toolLoop.
func (d *Daemon) ToolOnce() {
	for _, r := range d.tools().Tick() {
		d.typing(r)
	}
}
