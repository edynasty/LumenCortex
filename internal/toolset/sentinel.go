package toolset

import "github.com/edynasty/LumenCortex/protocol"

const (
	ToolShowCard       = "show_card"
	ToolProposeRoutine = "propose_routine"
)

// SentinelSpecs describes the private Home operations handled by the loop's
// result transaction. These are deliberately not registered on a general Set.
func SentinelSpecs(card, proposal bool) []protocol.ToolSpec {
	var specs []protocol.ToolSpec
	if card {
		action := map[string]any{"type": "string", "enum": []string{"", "action:continue", "action:pause", "action:reject"}}
		label := map[string]any{"type": "string", "minLength": 1, "maxLength": 120}
		option := obj(map[string]any{
			"id":    map[string]any{"type": "string", "pattern": `^[A-Za-z0-9._:-]{1,64}$`},
			"label": label, "actionRef": action,
		}, "id", "label")
		specs = append(specs, protocol.ToolSpec{
			Name: ToolShowCard, Permission: PermissionState,
			Description: "Ask the owner for one decision. Call alone, with plain text only. For confirm use optional actionRef and button labels; for choice use 2–8 options with distinct ids (not cancel). Staging pauses this run; it is not approval or a grant of authority.",
			Parameters: obj(map[string]any{
				"kind":  map[string]any{"type": "string", "enum": []string{"confirm", "choice"}},
				"title": label, "message": map[string]any{"type": "string", "maxLength": 4096},
				"actionRef": action, "confirmLabel": label, "cancelLabel": label,
				"options":          map[string]any{"type": "array", "minItems": 2, "maxItems": 8, "items": option},
				"expiresInSeconds": map[string]any{"type": "integer", "minimum": 60, "maximum": 604800},
			}, "kind", "title"),
		})
	}
	if proposal {
		integer := func(minimum, maximum int64) map[string]any {
			return map[string]any{"type": "integer", "minimum": minimum, "maximum": maximum}
		}
		trigger := obj(map[string]any{
			"kind":   map[string]any{"type": "string", "enum": []string{"once", "runtime_event", "interval"}},
			"source": str(), "eventType": str(), "at": str(), "timezone": str(), "intervalSeconds": integer(60, 31536000),
		}, "kind")
		acceptance := obj(map[string]any{
			"finalSha256": str(), "requiredKeys": map[string]any{"type": "array", "maxItems": 32, "uniqueItems": true, "items": str()},
			"verification": map[string]any{"type": "boolean"}, "delivery": map[string]any{"type": "boolean"},
		})
		quota := obj(map[string]any{
			"maxAttempts": integer(1, 10000), "maxRequests": integer(1, 1000000), "maxTools": integer(0, 1000000), "maxActiveMs": integer(1, 31536000000),
		}, "maxAttempts", "maxRequests", "maxTools", "maxActiveMs")
		window := obj(map[string]any{
			"period":      map[string]any{"type": "string", "enum": []string{"daily", "weekly", "monthly"}, "description": "UTC calendar window; weeks start Monday. Requires explicit owner approval and never resets lifetime limits."},
			"maxEpisodes": integer(1, 10000), "limits": quota,
		}, "period", "maxEpisodes", "limits")
		limits := obj(map[string]any{
			"maxAttempts": integer(1, 10000), "maxRequests": integer(1, 1000000), "maxTools": integer(0, 1000000),
			"maxActiveMs": integer(1, 31536000000), "deadlineMs": map[string]any{"type": "integer", "description": "Absolute future Unix time in milliseconds, within one year."},
		}, "maxAttempts", "maxRequests", "maxTools", "maxActiveMs", "deadlineMs")
		specs = append(specs, protocol.ToolSpec{
			Name: ToolProposeRoutine, Permission: PermissionState,
			Description: "Propose an explicitly requested routine for separate owner review. Call alone. Does not approve, enable, schedule, or run it. Continuous uses once (optional RFC3339 at); watch uses intervalSeconds or a specific runtime_event source and eventType. Include objective acceptance criteria and finite limits. No extra authority; omit requestedTools for none.",
			Parameters: obj(map[string]any{
				"title":     map[string]any{"type": "string", "minLength": 1, "maxLength": 120, "description": "At most 200 UTF-8 bytes."},
				"objective": map[string]any{"type": "string", "minLength": 1, "maxLength": 8192},
				"mode":      map[string]any{"type": "string", "enum": []string{"continuous", "watch"}},
				"bindingId": str(), "trigger": trigger, "acceptance": acceptance, "limits": limits,
				"requestedTools":  map[string]any{"type": "array", "maxItems": 1, "items": map[string]any{"type": "string", "enum": []string{ToolShowCard}}},
				"discovery":       map[string]any{"type": "boolean", "description": "Only for an exact watch runtime_event source and eventType. Optionally set trigger.intervalSeconds and at to scan one bounded page per slot."},
				"maxItemsPerScan": integer(1, 32), "window": window, "episodeLimits": quota,
			}, "title", "objective", "mode", "trigger", "acceptance", "limits"),
		})
	}
	return specs
}
