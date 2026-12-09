# Exact frozen production write-set

Code 3ff6cc881249d32097a5b91af4a3216881539df5; tree 281975a82689d56e4f30358c18847358b51bb946; parent f1650ad7b8b4f39c421d7a01144d41c615fb4894. Isolated branch feat/core-d5-f4-r2-authority-v2-implementation-20261209. 29 Go files (22 implementation, 7 tests). No workflow/Host API/SQLite schema/HP2/other product/planner evidence edits.

- A	config/catalog_participant.go
- M	config/catalog_trust_transaction.go
- A	config/catalog_workspace.go
- M	config/save.go
- M	internal/daemon/config_coord.go
- M	internal/mcp/catalog.go
- M	internal/mcp/catalog_authority.go
- M	internal/mcp/catalog_authority_v2_test.go
- A	internal/mcp/catalog_combined22_test.go
- M	internal/mcp/catalog_gate.go
- A	internal/mcp/catalog_owned_crash22_test.go
- A	internal/mcp/catalog_project_writer.go
- A	internal/mcp/catalog_projection22_test.go
- A	internal/mcp/catalog_runtime.go
- A	internal/mcp/catalog_runtime_persist.go
- M	internal/mcp/catalog_scope.go
- M	internal/mcp/catalog_scope_transaction.go
- A	internal/mcp/catalog_scope_writer.go
- M	internal/mcp/registry.go
- M	internal/mcp/session.go
- A	internal/safefs/catalog_document.go
- A	internal/safefs/catalog_document_other.go
- A	internal/safefs/catalog_document_unix.go
- M	internal/safefs/catalog_lock_other.go
- M	internal/safefs/catalog_lock_unix.go
- A	internal/safefs/catalog_native_darwin_test.go
- A	runtime/catalog_combined22_test.go
- A	runtime/catalog_engine22_test.go
- M	runtime/engine.go

The pre-existing component-specific catalog_authority_v2_test.go fixture was updated to test the new versioned shape; do not call that unchanged. The historic D5/F4, original published evidence and prior checkpoint Git blobs were not modified. Read git diff between this commit and its exact parent for the complete production/test patch. No file is moved from a separate worktree.
