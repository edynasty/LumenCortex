//go:build !linux && !darwin

package safefs

type PinnedCatalogDocument struct{}

func PinCatalogDocument(string) (*PinnedCatalogDocument, error) { return nil, errUnsupported }
func (*PinnedCatalogDocument) Close() error                     { return nil }
func (*PinnedCatalogDocument) ParentID() string                 { return "" }
func (*PinnedCatalogDocument) Read(int) ([]byte, bool, error)   { return nil, false, errUnsupported }
func (*PinnedCatalogDocument) Publish(p Publication, _ []byte) (Publication, error) {
	return p, p.Rejected("unsupported-pinned-publication", errUnsupported)
}
func (*PinnedCatalogDocument) Resync([]byte) error { return errUnsupported }
