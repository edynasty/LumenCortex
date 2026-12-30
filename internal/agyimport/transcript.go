package agyimport

import (
	"bufio"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/chatimport"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/pluginapi"
)

// Antigravity wraps the human prompt in a request and appends model-facing
// workspace, settings and clock details. Inline review comments precede it.
func prompt(text string) string {
	prefix, request, wrapped := strings.Cut(text, "<USER_REQUEST>")
	if !wrapped {
		text, _, _ = strings.Cut(text, "<ADDITIONAL_METADATA>")
		text, _, _ = strings.Cut(text, "<USER_SETTINGS_CHANGE>")
		return text
	}
	if end := strings.LastIndex(request, "</USER_REQUEST>"); end >= 0 {
		request = request[:end]
	} else {
		request, _, _ = strings.Cut(request, "<ADDITIONAL_METADATA>")
		request, _, _ = strings.Cut(request, "<USER_SETTINGS_CHANGE>")
	}
	if strings.HasPrefix(strings.TrimSpace(prefix), "Comments on artifact URI:") {
		return prefix + strings.TrimSpace(request)
	}
	return request
}

func readLog(ctx context.Context, root *safefs.Root, s *conversation) (pluginapi.ImportTranscript, error) {
	t := pluginapi.ImportTranscript{
		SourceID: s.ID, Path: s.Path, Cwd: s.Cwd, Title: s.Title, Goal: s.Title,
		Agent: s.agent, ParentSession: s.parent, Aborted: s.killed, ModTime: s.UpdatedAt, Size: s.Size,
	}
	f, stat, err := root.OpenRegular(s.rel, maxLog)
	if err != nil {
		return t, err
	}
	defer f.Close()
	if stat.Size() != s.Size || !stat.ModTime().Equal(s.UpdatedAt) {
		return t, errors.New("Antigravity log changed during selection")
	}
	h := sha256.New()
	limited := &io.LimitedReader{R: f, N: s.Size + 1}
	scanner := bufio.NewScanner(io.TeeReader(limited, h))
	scanner.Buffer(nil, 8<<20)
	for n := 0; scanner.Scan(); n++ {
		if err := ctx.Err(); err != nil {
			return t, err
		}
		if n >= 100000 {
			return t, safefs.ErrLimit
		}
		var step struct {
			Type, Source, Status, Content, Model string
			Created                             time.Time `json:"created_at"`
			Truncated                           []string  `json:"truncated_fields"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &step); err != nil {
			t.Malformed++
			continue
		}
		if step.Status != "DONE" {
			t.Stats.HiddenMessages++
			continue
		}
		switch {
		case step.Type == "USER_INPUT" && step.Source == "USER_EXPLICIT":
			chatimport.AddMessage(&t, "user", prompt(step.Content), step.Created)
		case step.Type == "PLANNER_RESPONSE" && step.Source == "MODEL":
			if strings.TrimSpace(step.Content) == "" {
				continue
			}
			chatimport.AddMessage(&t, "assistant", step.Content, step.Created)
			t.Model = cmp.Or(chatimport.Clip(step.Model, 256), t.Model)
		default:
			t.Stats.HiddenMessages++
			continue
		}
		if slices.Contains(step.Truncated, "content") {
			t.Stats.TruncatedRows++
		}
	}
	if err := scanner.Err(); err != nil {
		return t, err
	}
	if limited.N != 1 {
		return t, errors.New("Antigravity log changed during import")
	}
	t.SHA256 = hex.EncodeToString(h.Sum(nil))
	if t.CreatedAt.IsZero() {
		t.CreatedAt, t.UpdatedAt = s.UpdatedAt, s.UpdatedAt
	}
	t.Stats.Rows = len(t.Messages)
	return t, ctx.Err()
}

func loadTree(ctx context.Context, root *safefs.Root, s *conversation) (*pluginapi.ImportBundle, error) {
	t, err := readLog(ctx, root, s)
	if err != nil {
		return nil, err
	}
	if len(t.Messages) == 0 {
		return nil, errors.New("Antigravity transcript has no visible messages")
	}
	bundle := &pluginapi.ImportBundle{Root: t, MaybeRunning: s.running}
	remaining := int64(2*maxLog) - s.Size
	var walk func(*conversation, string, int) error
	walk = func(parent *conversation, key string, depth int) error {
		slices.SortFunc(parent.children, func(a, b *conversation) int { return strings.Compare(a.ID, b.ID) })
		for _, child := range parent.children {
			if depth >= 4 || len(bundle.Children) >= 100 || child.Size > remaining {
				bundle.ChildrenSkipped++
				continue
			}
			remaining -= child.Size
			c, err := readLog(ctx, root, child)
			if err != nil {
				return err
			}
			c.Key, c.ParentKey = child.ID, key
			bundle.Children = append(bundle.Children, c)
			if err := walk(child, child.ID, depth+1); err != nil {
				return err
			}
		}
		return ctx.Err()
	}
	if err := walk(s, "", 0); err != nil {
		return nil, err
	}
	return bundle, nil
}
