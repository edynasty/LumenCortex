// Package hostapi is the Stable Host Contract v1 of LumenCortex Core (ADR-0026): the DTOs, stable error
// codes, method catalog, capability names and transport interface a host such as Desktop programs
// against, independently of how Core is hosted.
//
// The package depends on the standard library only. It never exposes runtime.Engine, internal types,
// SQLite objects, provider factories or any value a client could construct to claim authority: actor
// identity, approval authorship, workspace paths of other workspaces, leases and parent grants are
// derived by the server from its own state on every call.
//
// Version rules (HP-04, HP-06): the Host API is versioned separately from the product. Within major 1,
// additions are optional fields, new methods and new capabilities negotiated through the handshake; a
// client ignores response fields it does not know, while the server refuses request fields it does not
// know. Removing or changing the meaning of a field, code, method or capability requires a new major.
//
// Transports: v1 ships the Embedded transport (package host). The local daemon transport (HTTP/1.1 over
// a Unix domain socket or a protected named pipe, HP-07) reuses the same catalog and DTOs and is not
// part of v1; its capability is reported as unsupported until it exists.
package hostapi
