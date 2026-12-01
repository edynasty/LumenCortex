package hostapi

import (
	"context"
	"encoding/json"
)

// Transport carries encoded requests of the v1 catalog to one server. The Embedded adapter
// (package host) implements it in process; a future daemon client implements the same interface over a
// local socket. Both exchange the same JSON documents, so a client written against Transport does not
// change when the host changes.
//
// Every error a Transport returns is an *Error. A transport failure after a command was sent is
// UNAVAILABLE or DEADLINE_EXCEEDED with RetryAfterReconcile: the client reads the receipt or the
// authoritative state, and never resends a mutation under a new command id to find out.
type Transport interface {
	// Call sends one query or command and returns its encoded response.
	Call(ctx context.Context, method string, request json.RawMessage) (json.RawMessage, error)
	// Stream opens one stream method (KindStream). The stream ends when ctx ends or Close is called.
	Stream(ctx context.Context, method string, request json.RawMessage) (Stream, error)
}

// Stream is one open stream of encoded items.
type Stream interface {
	// Recv returns the next encoded item. It returns an *Error with CodeCancelled when the stream's
	// context ended or Close was called, and CodeUnavailable when the server ended the stream (for
	// example on shutdown). A client then re-reads history from its last applied cursor.
	Recv(ctx context.Context) (json.RawMessage, error)
	// Close releases the stream. It is safe to call more than once.
	Close() error
}
