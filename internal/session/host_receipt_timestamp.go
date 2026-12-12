package session

import "strings"

// HostReceiptTimestampOrderSQL returns a binary sort key for the UTC
// RFC3339Nano TEXT written by both receipt stores. A nine-digit fractional
// key orders whole seconds and mixed precisions without rewriting old rows
// or losing sub-millisecond precision. NULL and noncanonical legacy text
// retain their raw fallback; this does not reinterpret foreign time zones.
// expr must be fixed internal SQL, never an input value. Callers own the
// direction and tie-breaker (namespace, workspace, or rowid).
func HostReceiptTimestampOrderSQL(expr string) string {
	return strings.ReplaceAll(`(CASE WHEN substr($, -1) = 'Z'
		AND (length($) = 20 OR
			(length($) BETWEEN 22 AND 30 AND substr($, 20, 1) = '.'
			 AND rtrim(substr($, 21), 'Z') NOT GLOB '*[^0-9]*'))
		THEN substr($, 1, 19) || '.' || substr(rtrim(substr($, 21), 'Z') || '000000000', 1, 9) || 'Z'
		ELSE $ END) COLLATE BINARY`, "$", expr)
}
