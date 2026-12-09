# Process staging and finite recovery

Candidate `3ff6cc881249d32097a5b91af4a3216881539df5`; tree `281975a82689d56e4f30358c18847358b51bb946`; parent `f1650ad7b8b4f39c421d7a01144d41c615fb4894`.

The live instance captures authority before discovery. Root reservations and historical receipt identities are not recycled through a digest collision. Staging uses an existing bounded lane with a nonblocking OS flock lease and checked physical entry. Commit verifies both grant and live ownership; stale staging cannot publish. The final checked publication preserves the existing Root tag and two retirement lanes; a held stage consumes fixed resources.

`TestD5OwnedStagingKillBoundaries22` uses two real processes and owned bytes on Darwin. The parent kills its own child at five announced boundaries: before reservation; after durable record before temporary bytes; partial bytes; fully staged; after finished publication. Reconstruction checks actual temp/ledger/positive paths. `TestD5Projection22ProcessPublicationBoundaries` separately tests config publication phases, not media power failure. `TestD5Scope22CapacityPendingClaim`: 256 concurrent held leases, the next request refused, a preexisting eligible claim can settle in place, then all released fixture reservations are scavenged without growing the bank. `TestD5Catalog22NativeResources` supplies the distinct 64-writer FD, heap, RSS, wall-clock and contention measurements.

This packet does not claim media crash recovery or a production deployment lease. See 049/050 for precise reached boundaries and metrics; 053 only makes an otherwise legal request fail earlier in a temporary source overlay.
