//go:build !darwin && !linux

package safefs

func PhysicalCatalogDirectory(string) (string, error) { return "", errUnsupported }
func ResyncDocument(string, []byte) error             { return errUnsupported }

func (*Root) ConfirmCatalogAbsent(string) error            { return errUnsupported }
func (*Root) SettleCatalogImage(string, string, int) error { return errUnsupported }
func (*Root) InstallCatalogImage(string, *CatalogLease, string, int, string, int) (Publication, error) {
	p := Publication{}
	return p, p.Rejected("unsupported-platform", errUnsupported)
}
func (*Root) SyncAbsentStage(string) error { return errUnsupported }

func (*Root) ReadAndSyncCatalog(string, string, int) ([]byte, error) { return nil, errUnsupported }

func (*Root) ReadCatalogManifestForInspection() ([]byte, error) { return nil, errUnsupported }

type CatalogLease struct{}

func (*Root) TryCatalogLease(string, bool, bool) (*CatalogLease, error) { return nil, errUnsupported }
func (*Root) BootstrapCatalogBank(string, int) error                    { return errUnsupported }
func (*CatalogLease) Revalidate() error                                 { return errUnsupported }
func (*CatalogLease) Close() error                                      { return nil }
func (*CatalogLease) StageBytes([]byte, int) error                      { return errUnsupported }
func (*CatalogLease) DiscardOwnedStage() error                          { return errUnsupported }
func (*CatalogLease) ReadAuthority(string) ([]byte, error)              { return nil, errUnsupported }
func (*CatalogLease) WriteAuthority(string, []byte) (Publication, error) {
	p := Publication{}
	return p, p.Rejected("unsupported-platform", errUnsupported)
}
