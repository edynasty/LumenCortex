package debugger

// InventoryCounts returns the same active population as ActiveCount and its
// paused subset. A DAP stopped event means paused, not disconnected.
func (m *Manager) InventoryCounts() (active, paused int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if s.snapshot.State == "stopped" {
			paused++
		}
	}
	return len(m.sessions), paused
}
