package evalruntime

// ActiveKernelCount counts live workers, not restartable slots or grants.
// As in liveKernelsLocked, take the manager lock before the session lock.
// Never acquire the execution semaphore or send a probe to a busy worker.
func (m *Manager) ActiveKernelCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for _, s := range m.sessions {
		s.mu.Lock()
		if s.worker.alive() {
			n++
		}
		s.mu.Unlock()
	}
	return n
}
