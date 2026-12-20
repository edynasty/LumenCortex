package backend

func (r *Runtime) SaveSkill(scope, id, content string) error {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return r.noEngine()
	}
	return engine.SaveSkill(scope, id, content)
}

func (r *Runtime) DeleteSkill(scope, id string) error {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return r.noEngine()
	}
	return engine.DeleteSkill(scope, id)
}

func (r *Runtime) SetSkillEnabled(scope, id string, enabled bool) error {
	r.mu.RLock()
	engine := r.engine
	r.mu.RUnlock()
	if engine == nil {
		return r.noEngine()
	}
	return engine.SetSkillEnabled(scope, id, enabled)
}
