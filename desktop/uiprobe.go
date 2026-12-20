//go:build uiprobe

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// probeBuild marks a UI probe build. --version reports it, and the bundle verifier refuses it
// unless LCX_ALLOW_PROBE_BUNDLE=1 is set (scripts/verify-macos-bundle.sh).
const probeBuild = true

// probeDir is LCX_UI_PROBE_DIR, the directory an external runner drives the app through: scripts
// are dropped into inbox/, run inside the WKWebView, and their results appear in outbox/.
var probeDir string

var probeIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// startUIProbe starts polling the inbox. Without LCX_UI_PROBE_DIR it does nothing.
func (a *App) startUIProbe(ctx context.Context) {
	dir := os.Getenv("LCX_UI_PROBE_DIR")
	if dir == "" {
		return
	}
	for _, sub := range []string{"inbox", "outbox", "done"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return
		}
	}
	probeDir = dir
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = drainProbeInbox(dir, func(id, js string) { wailsruntime.WindowExecJS(ctx, js) })
			}
		}
	}()
}

// drainProbeInbox runs every inbox/*.js once, in lexical order. A file is moved to done/ before it
// runs, so it can never run twice; a file whose name is not a valid id is moved and not run.
func drainProbeInbox(dir string, exec func(id, js string)) error {
	inbox := filepath.Join(dir, "inbox")
	entries, err := os.ReadDir(inbox)
	if err != nil {
		return err
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".js") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		id := strings.TrimSuffix(name, ".js")
		path := filepath.Join(inbox, name)
		body, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if err := os.Rename(path, filepath.Join(dir, "done", name)); err != nil {
			continue
		}
		if !probeIDPattern.MatchString(id) {
			continue
		}
		exec(id, probeWrap(id, string(body)))
	}
	return nil
}

// probeWrap runs a script body as the body of an async function and reports its value, or its error,
// through ProbeReport. The body is inserted verbatim; the newline keeps a trailing line comment from
// swallowing the closing brackets. JavaScriptCore's Error.stack holds only the frames, not the message,
// so an error is reported as its message followed by its stack.
func probeWrap(id, body string) string {
	idJSON, _ := json.Marshal(id)
	return fmt.Sprintf(`(async () => {
  const report = (o) => window.go.main.App.ProbeReport(%s, JSON.stringify(o));
  try { const value = await (async () => { %s
})(); await report({ ok: true, value: value === undefined ? null : value }); }
  catch (e) { await report({ ok: false, error: e instanceof Error ? (e.stack ? e.message + "\n" + e.stack : e.message) : String(e) }); }
})();`, idJSON, body)
}

// ProbeReport writes one script's result to outbox/<id>.json, atomically (temp file, then rename).
func (a *App) ProbeReport(id string, payload string) error {
	if !probeIDPattern.MatchString(id) {
		return fmt.Errorf("invalid probe id %q", id)
	}
	if probeDir == "" {
		return fmt.Errorf("the UI probe is not running")
	}
	return writeProbeOutbox(filepath.Join(probeDir, "outbox"), id, payload)
}

func writeProbeOutbox(outbox, id, payload string) error {
	tmp, err := os.CreateTemp(outbox, "."+id+"-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.WriteString(payload); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, filepath.Join(outbox, id+".json"))
}

// ProbeMenuCommand runs the path a native menu item takes after AppKit, without posting key events.
func (a *App) ProbeMenuCommand(name string) {
	a.emitMenuCommand(name)
}

// ProbeStartWithWorkflow starts a run of a session seeded with a workflow (JSON), so a probe can make
// Core stop at a real human gate. See backend.Runtime.ProbeStartWithWorkflow.
func (a *App) ProbeStartWithWorkflow(sessionID, workflow string) (any, error) {
	return a.backend.ProbeStartWithWorkflow(context.Background(), sessionID, []byte(workflow))
}

// ProbeSessionToolOutputs reads the tool rows among a session's newest limit transcript rows, for a
// probe that asserts on a tool's result (m4-d2/18: the stale-epoch debug refusal). Probe builds only:
// no product surface reads tool results apart from the conversation. The daemon session asks Core's
// bounded session.toolOutputs projection; see backend.Runtime.SessionToolOutputs.
func (a *App) ProbeSessionToolOutputs(sessionID string, limit int) (any, error) {
	return a.backend.SessionToolOutputs(context.Background(), sessionID, limit)
}

// ProbeWindow sizes the window, then parks it again where the runner parked it (repark): the runner
// places it with ProbePlace.
func (a *App) ProbeWindow(width, height int) {
	if a.ctx == nil {
		return
	}
	wailsruntime.WindowSetSize(a.ctx, width, height)
	repark()
}

// ProbeFloat keeps the window above the owner's windows. A window behind them is occluded and WebKit
// stops rendering it, so the probe needs it visible; the app is still never activated.
func (a *App) ProbeFloat(on bool) {
	if a.ctx == nil {
		return
	}
	wailsruntime.WindowSetAlwaysOnTop(a.ctx, on)
}

// ProbeInfo identifies a probe process to the runner. titlebarStyle is compactTitlebarState: 1 means
// the compact title bar was in place before the window first appeared.
func (a *App) ProbeInfo() map[string]any {
	return map[string]any{"probe": true, "pid": os.Getpid(), "dir": probeDir, "titlebarStyle": compactTitlebarState()}
}
