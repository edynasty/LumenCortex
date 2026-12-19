package mcp

// RunningCount counts installed clients across every checkout of this registry.
// A status query for just the default checkout would miss worktree clients
// and consult project trust and on-disk configuration during inventory.
func (r *Registry) RunningCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, s := range r.servers {
		s.mu.Lock()
		if s.current != nil {
			n++
		}
		s.mu.Unlock()
	}
	return n
}
