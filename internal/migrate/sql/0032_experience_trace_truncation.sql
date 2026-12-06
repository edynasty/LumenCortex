-- Format only: no table or column changes. Experience traces from format 32 separate step overflow
-- from check-history overflow via optional JSON fields stepsTruncated and checksTruncated under
-- cognition_nodes.json ($.experience.origin.trace). Because knowledge.DecodeNode uses strict JSON
-- decoding (DisallowUnknownFields), format-31 binaries would reject nodes carrying those fields as
-- ErrCognitiveCorrupt; bumping the schema format to 32 lets older binaries refuse cleanly with
-- ErrSchemaTooNew while preserving legacy format-31 rows (read conservatively when truncated=true).
SELECT 1;
