package corpus

import "crypto/sha256"

// Split assigns a key to "dev" or "test" by the low bit of SHA-256(salt + key). The experiments'
// first splits used FNV-1a's low bit, which is only the parity of the input's odd bytes: a salt could
// flip every assignment but never draw a new split (EXP-008 §9 P5). EXP-003 and EXP-005 keep their
// frozen split; experiments pre-registered after it use this one.
func Split(salt, key string) string {
	if sha256.Sum256([]byte(salt + key))[0]&1 == 0 {
		return "dev"
	}
	return "test"
}
