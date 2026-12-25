package acp

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// promptText renders client-supplied context only. A URI is a label, not
// permission to read a file or contact a remote service.
func promptText(blocks []json.RawMessage) (string, error) {
	if len(blocks) == 0 {
		return "", errors.New("prompt must contain at least one block")
	}
	var out strings.Builder
	for i, raw := range blocks {
		var block struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Name     string `json:"name"`
			URI      string `json:"uri"`
			Resource struct {
				URI  string          `json:"uri"`
				Text string          `json:"text"`
				Blob json.RawMessage `json:"blob"`
			} `json:"resource"`
		}
		if json.Unmarshal(raw, &block) != nil || block.Type == "" {
			return "", errors.New("invalid prompt block")
		}
		if i > 0 {
			out.WriteString("\n\n")
		}
		switch block.Type {
		case "text":
			if strings.TrimSpace(block.Text) == "" {
				return "", errors.New("text block requires non-empty text")
			}
			if len(blocks) == 1 {
				return block.Text, nil
			}
			out.WriteString(block.Text)
		case "resource_link":
			if strings.TrimSpace(block.Name) == "" || strings.TrimSpace(block.URI) == "" {
				return "", errors.New("resource_link requires name and uri")
			}
			out.WriteString("[Resource link: ")
			out.WriteString(strconv.Quote(block.Name))
			out.WriteString(" at ")
			out.WriteString(strconv.Quote(block.URI))
			out.WriteByte(']')
		case "resource":
			r := block.Resource
			if r.Blob != nil {
				return "", errors.New("binary resources are not supported")
			}
			if strings.TrimSpace(r.URI) == "" || strings.TrimSpace(r.Text) == "" {
				return "", errors.New("resource requires uri and non-empty text")
			}
			out.WriteString("[Resource: ")
			out.WriteString(strconv.Quote(r.URI))
			out.WriteString("]\n")
			out.WriteString(r.Text)
			out.WriteString("\n[/Resource]")
		default:
			return "", errors.New("unsupported prompt block: expected text, resource_link or text resource")
		}
	}
	return out.String(), nil
}
