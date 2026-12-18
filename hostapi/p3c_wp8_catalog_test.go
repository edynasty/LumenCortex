package hostapi_test

import (
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestWP8ExactCapabilityMembership(t *testing.T) {
	cases := map[string]string{
		"subagents.tree.detail":   "agents.subagents.detail.v1",
		"plugins.catalog.inspect": "plugins.catalog.detail.v1",
		"files.readScoped":        "files.read.scoped.v1",
		"checks.sessionDetail":    "checks.session.detail.v1",
		"task.contextView":        "tasks.context.read.v1",
		"events.history.search":   "events.session.search.v1",
		"workspace.storageHealth": "workspace.storage.health.v1",
		"hub.view":                "hub.view.read.v1",
		"hub.messages":            "hub.messages.read.v1",
		"files.inventory":         "files.inventory.read.v1",
		"files.revision":          "files.revision.read.v1",
		"files.editDiff":          "files.edit-diff.read.v1",
		"git.status":              "git.status.read.v1",
		"git.patch":               "git.patch.read.v1",
		"worktrees.inspect":       "worktrees.inspect.v1",
		"skills.list":             "skills.catalog.read.v1",
		"skills.content":          "skills.content.read.v1",
	}
	seen := make(map[string]bool)
	all := hostapi.SupportedCapabilities()
	for name, cap := range cases {
		method, known := hostapi.LookupMethod(name)
		lane, listed := hostapi.LookupIPCMethod(name)
		if !known || !listed || method.Capability != cap || method.Since != "1.5" || method.Kind != hostapi.KindQuery || lane.Exposure != hostapi.ExposureIPC || lane.Mutation != hostapi.MutationNone || lane.RequiresCommandID {
			t.Errorf("%s: method=%+v lane=%+v", name, method, lane)
		}
		if seen[cap] || !slices.Contains(all, cap) || !hostapi.IsV15AddedCapability(cap) || hostapi.IsEmbeddedOnlyCapability(cap) {
			t.Errorf("%s: wrong grant classification", cap)
		}
		seen[cap] = true
	}
}
