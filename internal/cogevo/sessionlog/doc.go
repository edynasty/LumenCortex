// Package sessionlog is a research prototype for retrieving evidence from raw session logs
// (docs/cognitive-evolution/05-memory-architecture.md, experiment EXP-001).
//
// Status: PROTOTYPED. It is not wired into any Engine, Agent Loop, tool or Host API path, and no
// production code imports it. It reads protocol messages that the session store already keeps and
// derives everything at read time; it stores nothing.
//
// Invariants the prototype keeps, because a production version would have to:
//   - Only the visible protocol fields (content, tool call name/arguments, tool result content) are
//     indexed. A stored row is decoded into protocol.Message, so any other JSON field, including a
//     provider-private reasoning field, is dropped before tokenization (AGENTS.md reasoning boundary).
//   - Every result carries an exact locator (session id and message seq range) back to the stored
//     rows, so a reader can open the original evidence; a snippet is never the evidence itself.
//   - Ranking is lexical and deterministic for a given corpus and query; ties break by locator.
package sessionlog
