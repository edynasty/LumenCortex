package runtime

// StorageHealth is a symbolic inventory of the already-applied runtime resource
// budget. It makes no claim about database integrity or filesystem occupancy.
type StorageHealth struct {
	DatabaseKind string
	Budget       Budget
	UsedBytes    int64
	ActiveAgents int
	Pressure     bool
}

func (e *Engine) StorageHealthSnapshot() StorageHealth {
	kind := "unavailable"
	if e.store != nil {
		kind = "workspace_store"
	}
	b := e.resources.Budget()
	return StorageHealth{
		DatabaseKind: kind,
		Budget:       Budget{SoftBytes: b.SoftBytes, HardBytes: b.HardBytes, MaxAgents: b.MaxAgents},
		UsedBytes:    e.resources.UsedBytes(), ActiveAgents: e.resources.ActiveAgents(), Pressure: e.resources.UnderPressure(),
	}
}
