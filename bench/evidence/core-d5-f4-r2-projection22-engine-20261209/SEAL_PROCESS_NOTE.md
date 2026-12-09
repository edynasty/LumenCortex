# Deterministic evidence sealing

The first seal attempt stopped before writing the manifest because it assumed the governed target directory did not yet exist. The precreated target was checked independently: regular directory, empty, not a link. The seal accepts only an absent or positively verified empty target; it will not overwrite an existing evidence file. Verification covers every SHA256SUMS entry, each regular-file Git blob in both directories, and the evidence child parent. The Git commit itself is reported separately to avoid a self-referential hash.
