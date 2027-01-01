package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestVisionAttachmentClosure(t *testing.T) {
	for _, mode := range []string{"manual", "chat", "chatShort", "target", "short", "direct", "subset"} {
		t.Run(mode, func(t *testing.T) {
			s := provStore(t)
			ctx := t.Context()
			var owner RunOwner
			if mode == "chat" || mode == "chatShort" {
				intent := botIntent(t, s)
				chat, err := s.CreateBotChat(ctx, BotChat{ID: "chat", BotID: intent.BotID, AuthorityRevision: intent.AuthorityRevision, Title: "vision"})
				if err != nil {
					t.Fatal(err)
				}
				intent.ChatID = chat.ID
				claim := claimBot(t, s, intent)
				limit := 5
				if mode == "chatShort" {
					limit = 1
				}
				row, _, err := s.BeginRun(ctx, chat.SessionID, RunStart{RunID: "run", BotTurn: &claim, BotChat: &chat, BotRequestLimit: limit, BotToolLimit: 1, Input: &protocol.Message{Role: "user", Content: "describe"}})
				if err != nil {
					t.Fatal(err)
				}
				owner = RunOwner{SessionID: row.ID, RunID: row.CurrentRunID, Epoch: row.RunEpoch}
				ctx = WithBotTurn(ctx, claim, owner)
			} else if mode == "manual" {
				claim := claimBot(t, s, botIntent(t, s))
				owner = startBot(t, s, claim)
				ctx = WithBotTurn(ctx, claim, owner)
			} else {
				j := targetFenceJob(s, "target:images", dispatch.Native)
				if mode == "target" {
					j.Order.Limits.Requests = 5
					j.Order.Digest = dispatch.OrderDigest(j.Order)
				}
				ticket := targetFenceRunning(t, s, j)
				ctx = WithDispatchTarget(ctx, ticket)
				owner = RunOwner{SessionID: j.Home, RunID: "run", Epoch: 1}
			}
			id := owner.SessionID
			img := protocol.Image{MIMEType: "image/png", Data: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}
			d, _ := ImageDigest(img)
			seq, err := s.AppendMessage(ctx, id, "user", protocol.Message{Role: "user", Images: []protocol.Image{img, img, img, img}})
			if err != nil {
				t.Fatal(err)
			}
			var proofs []AttachmentProof
			for i := range 4 {
				proofs = append(proofs, AttachmentProof{Ref: AttachmentRef(id, seq, i, d)})
			}
			main := mainAdmission(id, "answer")
			main.RunID = owner.RunID
			main.FirstSeq, main.LastSeq = &seq, &seq
			overflow := main
			overflow.Refs = make([]string, MaxEnvelopeRefs)
			for i := range overflow.Refs {
				overflow.Refs[i] = "text"
			}
			overflow.Attachments = proofs
			if _, err = s.AdmitRequest(ctx, overflow); !errors.Is(err, ErrRunAdmission) {
				t.Fatal("truncated proof set", err)
			}
			if mode != "direct" && mode != "subset" {
				for i, p := range proofs {
					a := main
					a.RequestID = fmt.Sprint("vis", i)
					a.Purpose = PurposeVision
					a.VisionRemaining = 4 - i
					a.VisionOwner = owner
					a.Attachments = []AttachmentProof{p}
					_, err = s.AdmitRequest(ctx, a)
					if mode == "short" || mode == "chatShort" {
						if !errors.Is(err, ErrGoalBudget) || count(t, s, `SELECT count(*) FROM request_envelopes`) != 0 {
							t.Fatal("partial admission", err)
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					h, err := s.SettleVisionCaption(ctx, owner, a.RequestID, p, "same body", protocol.Usage{})
					if err != nil {
						t.Fatal(err)
					}
					proofs[i].Caption = h
					if _, err = s.Artifact(ctx, id, h); !errors.Is(err, ErrArtifactNotFound) {
						t.Fatal("log bypass", err)
					}
				}
				if count(t, s, `SELECT count(DISTINCT hash) FROM artifacts WHERE kind='vision_caption'`) != 4 {
					t.Fatal("caption collision")
				}
			}
			main.Attachments = proofs
			if mode == "subset" {
				main.Attachments = proofs[:1]
			}
			if _, err = s.AdmitRequest(ctx, main); err != nil {
				t.Fatal(err)
			}
			if _, err = s.AppendAnsweredForRun(ctx, owner, main.RequestID, assistant("joint answer"), "thought", nil); err != nil {
				t.Fatal(err)
			}
			if mode == "target" && count(t, s, `SELECT count(*) FROM dispatch_tickets WHERE requests=5`) != 1 {
				t.Fatal("4+1 accounting")
			}
			rev, err := s.RevokeAttachment(ctx, proofs[2].Ref, "withdraw")
			if err != nil {
				t.Fatal(err)
			}
			if rev2, err := s.RevokeAttachment(ctx, proofs[2].Ref, "again"); err != nil || rev2.Epoch != rev.Epoch {
				t.Fatal("replay", err)
			}
			visible := count(t, s, `SELECT count(*) FROM session_messages WHERE reasoning_text='thought' AND json LIKE '%joint answer%'`)
			if (visible == 1) != (mode == "subset") {
				t.Fatal("wrong descendants", mode, visible)
			}
			if mode == "manual" || mode == "target" {
				for i, p := range proofs {
					h, text, err := s.VisionCaption(ctx, p)
					if i == 2 {
						if !errors.Is(err, ErrFenced) {
							t.Fatal("read revoked caption")
						}
					} else if err != nil || h != p.Caption || !strings.Contains(text, "same body") {
						t.Fatal("unrelated caption", i, err)
					}
				}
			}
		})
	}
}

func TestVisionFoldAndRestart(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	owner := contextRun(t, s, "images")
	id := owner.SessionID
	markCommit(t, s, prepareMark(t, s, owner, "open", "task"))
	img := protocol.Image{MIMEType: "image/png", Data: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}
	d, _ := ImageDigest(img)
	if _, err := answer(t, s, id, "tool-request", 0, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "read", Name: "read_file", Arguments: json.RawMessage(`{}`)}}}); err != nil {
		t.Fatal(err)
	}
	ok := true
	seq, _, err := s.CommitToolResult(ctx, ToolCommit{SessionID: id, RunID: owner.RunID, Message: protocol.Message{Role: "tool", ToolCallID: "read", Name: "read_file", Content: "metadata"}, OK: &ok, ToolImageDigests: []string{d}})
	if err != nil {
		t.Fatal(err)
	}
	p := AttachmentProof{Ref: AttachmentRef(id, seq, 0, d), ToolCallID: "read"}
	a := mainAdmission(id, "describe")
	a.FirstSeq, a.LastSeq = &seq, &seq
	a.Purpose = PurposeVision
	a.VisionRemaining = 1
	a.VisionOwner = owner
	a.Attachments = []AttachmentProof{p}
	admit(t, s, a)
	h, err := s.SettleVisionCaption(ctx, owner, a.RequestID, p, "private description", protocol.Usage{})
	if err != nil {
		t.Fatal(err)
	}
	p.Caption = h
	a = mainAdmission(id, "seen")
	a.Attachments = []AttachmentProof{p}
	a.LastSeq = &seq
	admit(t, s, a)
	if _, err := s.AppendAnsweredForRun(ctx, owner, a.RequestID, protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{ID: "examine", Name: "read_file", Arguments: json.RawMessage(`{}`)}}}, "hidden", nil); err != nil {
		t.Fatal(err)
	}
	markCommit(t, s, ToolCommit{SessionID: id, RunID: owner.RunID, Message: protocol.Message{Role: "tool", Name: "read_file", ToolCallID: "examine", Content: "result"}})
	close := prepareMark(t, s, owner, "close", "refuted")
	close.Context.Marks = append(close.Context.Marks, certificate(close, "private anchor"))
	state := markCommit(t, s, close)
	if len(state.Folds) != 1 {
		t.Fatal("missing fold")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	proofs, err := s.VisionTools(ctx, id, seq)
	if err != nil || len(proofs[seq]) != 1 {
		t.Fatal(err)
	}
	if actual, text, err := s.VisionCaption(ctx, proofs[seq][0]); err != nil || actual != h || text != "private description" {
		t.Fatal("no closed proof", err)
	}
	if _, err = s.RevokeAttachment(ctx, p.Ref, "withdraw"); err != nil {
		t.Fatal(err)
	}
	after := markState(t, s, id)
	if len(after.Folds) != 1 || after.Folds[0].Anchor != "" || after.Folds[0].Kind != "withdrawn" {
		t.Fatal("stale fold")
	}
	retry := mainAdmission(id, "retry")
	retry.LastSeq = i64(newest(t, s, id))
	retry.FoldRevisions = []int64{state.Folds[0].Revision}
	if _, err = s.AdmitRequest(ctx, retry); !errors.Is(err, ErrFenced) {
		t.Fatal("stale retry", err)
	}
}
