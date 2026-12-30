package acp

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/protocol"
)

type promptInput struct {
	text   string
	images []protocol.Image
}

// Client URIs are labels, never permission to fetch or open a resource.
func parsePrompt(blocks []json.RawMessage) (promptInput, error) {
	if len(blocks) == 0 {
		return promptInput{}, errors.New("prompt must contain at least one block")
	}
	var out strings.Builder
	var images []protocol.Image
	for _, raw := range blocks {
		var block struct {
			Type, Text, Name, URI string
			Data, MIMEType        string
			Resource              struct {
				URI, Text, MIMEType string
				Blob                *string
			}
		}
		if json.Unmarshal(raw, &block) != nil || block.Type == "" {
			return promptInput{}, errors.New("invalid prompt block")
		}
		if block.Type == "image" {
			images = append(images, protocol.Image{MIMEType: block.MIMEType, Data: block.Data})
			continue
		}
		if r := block.Resource; block.Type == "resource" && r.Blob != nil {
			if strings.TrimSpace(r.URI) == "" || r.Text != "" {
				return promptInput{}, errors.New("image resource requires a URI and blob only")
			}
			images = append(images, protocol.Image{MIMEType: r.MIMEType, Data: *r.Blob})
			continue
		}
		if out.Len() > 0 {
			out.WriteString("\n\n")
		}
		switch block.Type {
		case "text":
			if strings.TrimSpace(block.Text) == "" {
				return promptInput{}, errors.New("text block requires non-empty text")
			}
			if len(blocks) == 1 {
				return promptInput{text: block.Text}, nil
			}
			out.WriteString(block.Text)
		case "resource_link":
			if strings.TrimSpace(block.Name) == "" || strings.TrimSpace(block.URI) == "" {
				return promptInput{}, errors.New("resource_link requires name and uri")
			}
			out.WriteString("[Resource link: ")
			out.WriteString(strconv.Quote(block.Name))
			out.WriteString(" at ")
			out.WriteString(strconv.Quote(block.URI))
			out.WriteByte(']')
		case "resource":
			r := block.Resource
			if strings.TrimSpace(r.URI) == "" || strings.TrimSpace(r.Text) == "" || strings.HasPrefix(r.MIMEType, "image/") {
				return promptInput{}, errors.New("resource requires uri and text, or an embedded image blob")
			}
			out.WriteString("[Resource: ")
			out.WriteString(strconv.Quote(r.URI))
			out.WriteString("]\n")
			out.WriteString(r.Text)
			out.WriteString("\n[/Resource]")
		default:
			return promptInput{}, errors.New("unsupported prompt block: expected text, image, resource_link or resource")
		}
	}
	if err := protocol.NormalizeImages(images); err != nil {
		return promptInput{}, err
	}
	return promptInput{text: out.String(), images: images}, nil
}
