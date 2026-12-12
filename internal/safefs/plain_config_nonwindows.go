//go:build !windows

package safefs

// PublishPlainConfig is for config.Save after its lock, CAS and enrollment checks.
func PublishPlainConfig(p Publication, data []byte) (Publication, error) {
	return PublishDocument(p, data)
}
