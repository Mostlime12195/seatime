package daemon

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"seatime/internal/adapters/codex"
	"seatime/internal/client/canary"
	"seatime/internal/client/config"
	"seatime/internal/client/procs"
	"seatime/internal/client/tray"
)

// An AI tool can need one step from the person before SeaTime hears it.
// SeaTime tells them once, in a pop-up the icon shows, and keeps the step
// as the menu's line while it is not done.
//
// Only Codex is known to need one: it runs a hook only after the person has
// approved it with /hooks (https://learn.chatgpt.com/docs/hooks). The other
// tools read the hooks SeaTime writes without asking.

const metaNoticeShown = "notice_shown:" // + the tool: the pop-up was shown for this stretch

// stepTools are the tools that need a step, as the daemon names them.
var stepTools = []tray.Notice{{Key: "codex", Tool: "Codex"}}

// stepNeeded reports that tool is set up by SeaTime, is not heard, and
// waits for the person: Codex has been seen in use without a word, or has
// never been approved and is open now. A tool the person removed on purpose
// or that SeaTime did not set up never needs one.
func (d *Daemon) stepNeeded(key string, cfg config.Config, silent []canary.Silent, now time.Time) bool {
	if key != "codex" || cfg.OptedOut(key) {
		return false
	}
	set := false
	for _, a := range d.Adapters {
		if a.Name() == key {
			ok, _ := a.Installed()
			set = ok
		}
	}
	if !set {
		return false
	}
	for _, s := range silent {
		if s.Harness == key {
			return true // in use, nothing heard
		}
	}
	if last, err := canary.LastHook(d.Store, key, now.Add(-30*24*time.Hour)); err != nil || !last.IsZero() {
		return false // heard from it lately, so it was approved
	}
	if !codex.TrustMissing() {
		return false
	}
	running := d.running
	if running == nil {
		running = procs.Running
	}
	return running("codex")
}

// noticeFor works out which tools wait for a step now: the first one not
// yet announced, and the first of all (for the menu line). A tool that no
// longer waits is forgotten, so a later wait is announced again.
func (d *Daemon) noticeFor(cfg config.Config, now time.Time) (announce *tray.Notice, waiting *tray.Notice) {
	var silent []canary.Silent
	if v, _ := d.Store.GetMeta(MetaSilent); v != "" {
		_ = json.Unmarshal([]byte(v), &silent)
	}
	for _, n := range stepTools {
		n := n
		if !d.stepNeeded(n.Key, cfg, silent, now) {
			if d.metaSet(metaNoticeShown + n.Key) {
				_ = d.Store.SetMeta(metaNoticeShown+n.Key, "")
			}
			continue
		}
		if waiting == nil {
			waiting = &n
		}
		if announce == nil && !d.metaSet(metaNoticeShown+n.Key) {
			announce = &n
		}
	}
	return announce, waiting
}

// handleTrayNoticed is the icon saying it showed a tool's pop-up.
func (d *Daemon) handleTrayNoticed(w http.ResponseWriter, r *http.Request) {
	if !trayRequest(w, r, http.MethodPost) {
		return
	}
	key := strings.TrimPrefix(r.URL.Path, "/seatime/tray/noticed/")
	for _, n := range stepTools {
		if n.Key == key {
			_ = d.Store.SetMeta(metaNoticeShown+key, time.Now().UTC().Format(time.RFC3339))
			trayAnswer(w, tray.Reply{Result: tray.Sent})
			return
		}
	}
	http.NotFound(w, r)
}
