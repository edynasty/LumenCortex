package hostapi

type PluginsRuntimeStatusRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type PluginsDeclarativeCatalogRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type PluginsDeclarativeDataRequest struct {
	Scope                    Scope  `json:"scope"`
	AttachmentID             string `json:"attachmentId"`
	PluginID                 string `json:"pluginId"`
	PluginInstanceGeneration string `json:"pluginInstanceGeneration"`
	ContributionID           string `json:"contributionId"`
	ActionID                 string `json:"actionId"`
	Cursor                   string `json:"cursor,omitempty"`
	Limit                    int    `json:"limit,omitempty"`
}

type PluginsDeclarativeActionRequest struct {
	Scope                    Scope             `json:"scope"`
	AttachmentID             string            `json:"attachmentId"`
	PluginID                 string            `json:"pluginId"`
	PluginInstanceGeneration string            `json:"pluginInstanceGeneration"`
	ContributionID           string            `json:"contributionId"`
	ActionID                 string            `json:"actionId"`
	Params                   map[string]string `json:"params,omitempty"`
}

type PluginRuntimeView struct {
	PluginID           string `json:"pluginId"`
	Enabled            bool   `json:"enabled"`
	State              string `json:"state"`
	InstanceGeneration string `json:"instanceGeneration"`
	LeasedHandles      int    `json:"leasedHandles"`
	Failures           int    `json:"failures"`
	Pending            bool   `json:"pending"`
}

type PluginsRuntimeStatusView struct {
	ObservedGeneration string              `json:"observedGeneration"`
	Plugins            []PluginRuntimeView `json:"plugins"`
}

type PluginActionView struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

type PluginContributionView struct {
	PluginID                    string             `json:"pluginId"`
	PluginInstanceGeneration    string             `json:"pluginInstanceGeneration"`
	ContributionID              string             `json:"contributionId"`
	ContributionAPIVersion      int                `json:"contributionApiVersion"`
	RequiredContributionVersion int                `json:"requiredContributionVersion"`
	Renderer                    string             `json:"renderer"`
	Available                   bool               `json:"available"`
	Reason                      string             `json:"reason,omitempty"`
	Actions                     []PluginActionView `json:"actions"`
}

type PluginsDeclarativeCatalogView struct {
	Contributions []PluginContributionView `json:"contributions"`
}

type PluginsDeclarativeDataView struct {
	PluginInstanceGeneration string              `json:"pluginInstanceGeneration"`
	Rows                     []map[string]string `json:"rows"`
	Complete                 bool                `json:"complete"`
	Omitted                  bool                `json:"omitted"`
	NextCursor               string              `json:"nextCursor,omitempty"`
}

type PluginsDeclarativeActionResult struct {
	PluginInstanceGeneration string `json:"pluginInstanceGeneration"`
	Applied                  bool   `json:"applied"`
}
