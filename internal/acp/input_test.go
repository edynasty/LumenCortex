package acp

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPromptTextPreservesBlockOrderAndContent(t *testing.T) {
	got, err := parsePrompt([]json.RawMessage{
		json.RawMessage(`{"type":"text","text":"  Review:\n"}`),
		json.RawMessage(`{"type":"resource_link","name":"a\nb","uri":"file:///nonexistent/file"}`),
		json.RawMessage(`{"type":"resource","resource":{"uri":"custom:snippet","mimeType":"text/plain","text":"\tline 1\n  line 2\n"}}`),
		json.RawMessage(`{"type":"text","text":"总结  "}`),
	})
	want := "  Review:\n\n\n" + `[Resource link: "a\nb" at "file:///nonexistent/file"]` + "\n\n" +
		`[Resource: "custom:snippet"]` + "\n\tline 1\n  line 2\n\n[/Resource]\n\n总结  "
	if err != nil || got.text != want || len(got.images) != 0 {
		t.Fatalf("parsePrompt = %q, %v; want %q", got, err, want)
	}
}

func TestPromptTextRejectsIncompleteOrUnsupportedContent(t *testing.T) {
	if _, err := parsePrompt(nil); err == nil {
		t.Fatal("accepted an empty prompt")
	}
	for _, bad := range []string{
		`null`, `{"type":`, `{}`, `{"type":"secret"}`, `{"type":"text"}`,
		`{"type":"text","text":" \n"}`, `{"type":"text","text":{"secret":true}}`,
		`{"type":"resource_link","uri":"secret"}`, `{"type":"resource_link","name":"secret"}`,
		`{"type":"resource","resource":{"uri":"secret"}}`, `{"type":"resource","resource":{"text":"secret"}}`,
		`{"type":"resource","resource":{"uri":"secret","blob":"secret"}}`,
		`{"type":"resource","resource":{"uri":"secret","text":"secret","blob":""}}`,
		`{"type":"image","mimeType":"image/png","data":"secret"}`,
	} {
		got, err := parsePrompt([]json.RawMessage{json.RawMessage(`{"type":"text","text":"secret"}`), json.RawMessage(bad)})
		if err == nil || got.text != "" || len(got.images) > 0 || strings.Contains(err.Error(), "secret") {
			t.Errorf("bad block %s: partial prompt or unsafe error: %q, %v", bad, got, err)
		}
	}
}
