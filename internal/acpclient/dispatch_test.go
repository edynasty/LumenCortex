package acpclient

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDispatchACPOneShot(t *testing.T) {
	for _, tc := range []struct {
		name, scenario string
		delivered      bool
	}{
		{"clean", "dispatch", true}, {"probe", "dispatch", false}, {"launch_veto", "dispatch", false}, {"session_veto", "dispatch", false}, {"prompt_veto", "dispatch", false}, {"issued_write_lost", "dispatch", true},
		{"response_lost", "dispatch-lost", true}, {"nonzero_after_end", "dispatch-exit", true}, {"forced_after_end", "dispatch-forced", true}, {"settings_drift", "dispatch-drift", true}, {"permanent_option", "dispatch-rejected", true}, {"unconfirmed_setter", "dispatch-legacy", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			launch := fakeLaunch(t, tc.scenario)
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			var events []string
			veto := errors.New("veto")
			observer := DispatchObserver{
				Issue: func(ctx context.Context, effect string, write func() error) error {
					events = append(events, effect+":issuing")
					if tc.name == strings.TrimPrefix(effect, "acp_")+"_veto" {
						return veto
					}
					if err := write(); err != nil {
						return err
					}
					events = append(events, effect+":issued")
					if tc.name == "issued_write_lost" && effect == EffectPrompt {
						return veto
					}
					return nil
				},
				Opened: func(info Info) error { events = append(events, "bound:"+info.SessionID); return nil },
			}
			var text string
			model, prompt := "a", "question"
			if tc.name == "probe" {
				prompt = ""
			}
			if tc.name == "unconfirmed_setter" {
				model = "b"
			}
			out, err := RunDispatch(ctx, launch, model, "edit", prompt, &observer, Callbacks{
				Ready:      func(Info) error { events = append(events, "ready"); return nil },
				Text:       func(s string) { text += s },
				Permission: func(context.Context, Permission) string { return "forever" },
			})
			if ctx.Err() != nil {
				t.Fatal(ctx.Err())
			}
			if (err == nil) != (tc.name == "clean" || tc.name == "probe") {
				t.Fatalf("result=%+v err=%v events=%v", out, err, events)
			}
			if tc.name != "launch_veto" && (!out.Exit.Reaped || !out.Exit.CleanupConfirmed) {
				t.Fatalf("lost process ownership: %+v", out)
			}
			if tc.name == "clean" {
				want := []string{"acp_launch:issuing", "acp_launch:issued", "acp_session:issuing", "acp_session:issued", "bound:bound", "ready", "acp_prompt:issuing", "acp_prompt:issued"}
				if !slices.Equal(events, want) || text != "done" || !out.Confirmed || out.Model != "a" || out.Mode != "edit" || out.StopReason != "end_turn" || out.Exit.ExitCode == nil || *out.Exit.ExitCode != 0 || out.Forced {
					t.Fatalf("events=%v text=%q out=%+v", events, text, out)
				}
			}
			if tc.name == "probe" && (len(events) != 0 || !out.Probed || !out.Confirmed || out.StopReason != "") {
				t.Fatalf("probe effects: %+v %v", out, events)
			}
			if tc.name == "nonzero_after_end" && (out.Exit.ExitCode == nil || *out.Exit.ExitCode != 17 || out.StopReason != "end_turn") {
				t.Fatalf("wrong exit: %+v", out)
			}
			if tc.name == "forced_after_end" && (!out.Forced || out.StopReason != "end_turn") {
				t.Fatalf("forced exit not recorded: %+v", out)
			}
			if tc.name == "settings_drift" && out.Confirmed {
				t.Fatal("settings drift was ignored")
			}
			for _, file := range []string{"delivered", "duplicate", "selected"} {
				_, statErr := os.Stat(filepath.Join(launch.Dir, file))
				if (statErr == nil) != (file == "delivered" && tc.delivered) {
					t.Fatalf("%s: %v events=%v out=%+v", file, statErr, events, out)
				}
			}
		})
	}
}

func TestDispatchACPWriteBoundary(t *testing.T) {
	for _, tc := range []string{"revoked", "drift", "partial"} {
		t.Run(tc, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			tr := &transport{peer: context.Background(), writes: make(chan writeRequest), writerDone: make(chan struct{}), stopWriter: make(chan struct{})}
			go tr.write(w)
			read := make(chan int, 1)
			go func() {
				var b [1]byte
				n, _ := io.ReadFull(r, b[:])
				_ = r.Close()
				read <- n
			}()
			var issued bool
			obs := DispatchObserver{Issue: func(_ context.Context, effect string, write func() error) error {
				// Simulate durable issuing, then an intervening revocation or
				// catalog push. The callback must not run beneath stateMu.
				switch tc {
				case "revoked":
					cancel()
				case "drift":
					if !tr.queueState([]byte(`{"sessionId":"bound","update":{"sessionUpdate":"current_mode_update","currentModeId":"edit"}}`)) {
						return ErrProtocol
					}
				}
				if err := write(); err != nil {
					return err
				}
				issued = true
				return nil
			}}
			msg := map[string]any{"id": 1, "method": "session/prompt", "params": strings.Repeat("a", 2<<20)}
			err = tr.sendObserved(ctx, msg, &obs, EffectPrompt)
			close(tr.stopWriter)
			<-tr.writerDone
			if n := <-read; err == nil || issued || (n != 0) != (tc == "partial") || tc == "drift" && !errors.Is(err, ErrSetup) {
				t.Fatalf("err=%v wrote=%d issued=%v", err, n, issued)
			}
		})
	}
}
