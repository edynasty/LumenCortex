//go:build uiprobe

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestProbeInboxRunsEachFileOnceInOrder(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"inbox", "outbox", "done"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{"b.js": "return 2", "a.js": "return 1", "bad id.js": "return 3"} {
		if err := os.WriteFile(filepath.Join(dir, "inbox", name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var ran []string
	exec := func(id, js string) { ran = append(ran, id+":"+strings.TrimSpace(js)[:1]) }
	if err := drainProbeInbox(dir, exec); err != nil {
		t.Fatal(err)
	}
	if want := []string{"a:(", "b:("}; !reflect.DeepEqual(ran, want) {
		t.Fatalf("ran %v, want %v (lexical order, invalid ids skipped)", ran, want)
	}
	ran = nil
	if err := drainProbeInbox(dir, exec); err != nil {
		t.Fatal(err)
	}
	if len(ran) != 0 {
		t.Fatalf("second drain ran %v; each file must run once", ran)
	}
	done, _ := os.ReadDir(filepath.Join(dir, "done"))
	if len(done) != 3 {
		t.Fatalf("done/ holds %d files, want all 3 moved", len(done))
	}
}

func TestProbeWrapReportsThroughTheBoundMethod(t *testing.T) {
	js := probeWrap("step-1", "return 1 + 1;")
	for _, want := range []string{`ProbeReport("step-1"`, "return 1 + 1;", "ok: true", "ok: false"} {
		if !strings.Contains(js, want) {
			t.Fatalf("wrapped script lacks %q:\n%s", want, js)
		}
	}
}

func TestProbeReportWritesOutboxAndRejectsBadIDs(t *testing.T) {
	probeDir = t.TempDir()
	defer func() { probeDir = "" }()
	if err := os.MkdirAll(filepath.Join(probeDir, "outbox"), 0o700); err != nil {
		t.Fatal(err)
	}
	app := &App{}
	if err := app.ProbeReport("r1", `{"ok":true}`); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(probeDir, "outbox", "r1.json"))
	if err != nil || string(got) != `{"ok":true}` {
		t.Fatalf("outbox = %q, %v", got, err)
	}
	if err := app.ProbeReport("../escape", "{}"); err == nil {
		t.Fatal("an id outside [A-Za-z0-9._-]+ must be rejected")
	}
}
