package lsp

// InventoryCounts observes installed servers and the host close barrier in
// one pass. It neither resolves commands nor initializes a host adapter.
func (m *Manager) InventoryCounts() (servers, hostActive int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, srv := range m.byLanguage {
		if srv.client != nil || srv.pid > 0 {
			servers++
		}
		if srv.hostStopping || srv.hostAdmitting > 0 || (srv.hostManaged && srv.client != nil) {
			hostActive++
		}
	}
	return servers, hostActive
}
