package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Legacy SSE uses one server-to-client stream for the entire connection.
// Each request registers before the POST and unregisters on every exit path.
type sseStream struct {
	done    chan struct{}
	mu      sync.Mutex
	pending map[int64]chan envelope
}

func (s *sseStream) register(id int64) (<-chan envelope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pending) >= MaxPendingRequests {
		return nil, ErrTooManyPending
	}
	ch := make(chan envelope, 1)
	s.pending[id] = ch
	return ch, nil
}

func (s *sseStream) take(id int64) chan envelope {
	s.mu.Lock()
	ch := s.pending[id]
	delete(s.pending, id)
	s.mu.Unlock()
	return ch
}

func (s *sseStream) pendingCount() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pending)
}

func (c *HTTPClient) openStream(ctx context.Context) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The caller owns the GET only until the endpoint arrives. Its startup
	// deadline must not kill the established stream when start returns.
	stop := context.AfterFunc(ctx, func() { c.stop(ctx.Err()) })
	defer func() {
		stop()
		if ctx.Err() != nil {
			err = ctx.Err()
		}
	}()
	resp, err := c.send(c.lifetime, http.MethodGet, nil)
	if err != nil {
		return err
	}
	if !isEventStream(resp) {
		resp.Body.Close()
		return errors.New("mcp sse expected text/event-stream")
	}
	reader := newEventReader(resp.Body)
	kind, data, err := reader.next()
	if err != nil {
		resp.Body.Close()
		return err
	}
	endpoint, err := url.Parse(strings.TrimSpace(string(data)))
	if kind != "endpoint" || err != nil || endpoint.String() == "" || endpoint.User != nil || endpoint.Opaque != "" {
		resp.Body.Close()
		return errors.New("invalid mcp sse endpoint event")
	}
	endpoint = c.endpoint.ResolveReference(endpoint)
	if endpoint.Scheme != c.endpoint.Scheme || !strings.EqualFold(endpoint.Host, c.endpoint.Host) {
		resp.Body.Close()
		return errors.New("mcp sse endpoint must have the same origin as the event stream")
	}
	if err := c.secrets.addEndpointQuery(endpoint); err != nil {
		resp.Body.Close()
		return err
	}
	c.endpoint = endpoint
	c.stream = &sseStream{done: make(chan struct{}), pending: make(map[int64]chan envelope)}
	go c.readStream(reader, resp.Body)
	return nil
}

func (c *HTTPClient) readStream(reader *eventReader, body io.Closer) {
	defer close(c.stream.done)
	defer body.Close()
	for {
		id, reply, err := c.nextReply(reader)
		if err != nil {
			if c.lifetime.Err() == nil {
				c.setLastError(err.Error())
				c.stop(fmt.Errorf("%w: %w", ErrClosed, err))
			}
			return
		}
		if ch := c.stream.take(id); ch != nil {
			ch <- reply
		}
	}
}

// Streamable HTTP and legacy SSE share the same bounded event decoder and
// notification path. A server-initiated request is not a reply to our id.
func (c *HTTPClient) nextReply(reader *eventReader) (int64, envelope, error) {
	reader.limit = maxReplyBytes
	for {
		kind, data, err := reader.next()
		if err != nil {
			return 0, envelope{}, err
		}
		if kind != "" && kind != "message" {
			continue
		}
		var msg envelope
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		if !msg.withinLimit(len(data)) {
			return 0, envelope{}, ErrMessageTooLarge
		}
		if msg.Method != "" {
			if len(msg.ID) == 0 || bytes.Equal(msg.ID, []byte("null")) {
				c.handleServerNotification(msg)
			} else if c.stream != nil {
				if err := c.replyToStreamRequest(msg); err != nil {
					return 0, envelope{}, err
				}
			}
			continue
		}
		if id, err := parseID(msg.ID); err == nil && id > 0 && (msg.Result != nil || msg.Error != nil) {
			return id, msg, nil
		}
	}
}

func (c *HTTPClient) replyToStreamRequest(msg envelope) error {
	// Do not round-trip through float64 or reinterpret an inbound id as a
	// pending outbound request, even if the two peers picked the same id.
	payload := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
	switch msg.Method {
	case "ping":
		payload["result"] = map[string]any{}
	case "roots/list":
		payload["result"] = map[string]any{"roots": []map[string]any{{
			"uri": fileURI(c.cfg.Workspace), "name": filepath.Base(c.cfg.Workspace),
		}}}
	default:
		payload["error"] = &rpcError{Code: -32601, Message: "client request not supported by LumenCortex"}
	}
	return c.sendStreamControl(payload)
}

// The GET reader or an already admitted POST owns this one-way send. Close
// joins both, so never re-enter post and recursively take requests.RLock.
func (c *HTTPClient) sendStreamControl(payload map[string]any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if len(raw) > MaxMessageBytes {
		return ErrMessageTooLarge
	}
	ctx, cancel := context.WithTimeout(c.lifetime, time.Second)
	defer cancel()
	resp, err := c.send(ctx, http.MethodPost, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func isEventStream(resp *http.Response) bool {
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return mediaType == "text/event-stream"
}

type eventReader struct {
	lines *bufio.Reader
	limit int
}

func newEventReader(body io.Reader) *eventReader {
	return &eventReader{lines: bufio.NewReaderSize(body, 64<<10), limit: MaxMessageBytes}
}

// A line without a newline and an event split across many data lines must
// both be bounded. The returned bytes are valid until the next event.
func (r *eventReader) next() (string, []byte, error) {
	var kind string
	var data []byte
	for {
		line, err := readJSONLine(r.lines, r.limit+len("data: "))
		if errors.Is(err, ErrMessageTooLarge) {
			return "", nil, err
		}
		if err != nil {
			return "", nil, errors.New("mcp event stream ended without a response")
		}
		if len(line) == 0 {
			if len(data) > 0 {
				return kind, data, nil
			}
			kind = ""
			continue
		}
		field, value, _ := bytes.Cut(line, []byte(":"))
		value = bytes.TrimPrefix(value, []byte(" "))
		switch string(field) {
		case "event":
			kind = string(value)
		case "data":
			if len(value) > r.limit || (len(data) != 0 && len(data)+1+len(value) > r.limit) {
				return "", nil, ErrMessageTooLarge
			}
			if len(data) == 0 {
				data = value
			} else {
				data = append(append(data, '\n'), value...)
			}
		}
	}
}
