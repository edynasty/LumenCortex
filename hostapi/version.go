package hostapi

import (
	"fmt"
	"strconv"
	"strings"
)

// The Host API version this package defines. APIMinor grows with additive, negotiated changes only.
const (
	APIMajor = 1
	APIMinor = 25
)

// APIVersion is "<major>.<minor>" of this package.
var APIVersion = fmt.Sprintf("%d.%d", APIMajor, APIMinor)

// WireProtocolVersion is the local daemon IPC wire version reported on TransportDaemon handshakes.
// Embedded handshakes continue to report "".
const WireProtocolVersion = "1.0"

// IPCHostAPIVersionHeader carries the negotiated Host API version on daemon IPC requests.
const IPCHostAPIVersionHeader = "LumenCortex-Host-API"

// SchemaID names the machine-readable schema generated from this package (schema/host-api-v1.json).
const SchemaID = "lc.hostapi.v1"

// SchemaV11ID names the additive v1.1 schema. SchemaID remains the v1.0 artifact ID.
const SchemaV11ID = "lc.hostapi.v1.1"

// SchemaV12ID names the additive consumer contract; 1.0 and 1.1 stay frozen.
const SchemaV12ID = "lc.hostapi.v1.2"

// SchemaV13ID names the additive HP-P2 and CR-19 Host API contract; 1.0, 1.1 and 1.2 stay frozen.
const SchemaV13ID = "lc.hostapi.v1.3"

// SchemaV14ID names the additive HP-P3 foundation contract; 1.0, 1.1, 1.2 and 1.3 stay frozen.
const SchemaV14ID = "lc.hostapi.v1.4"

// SchemaV15ID identifies the additive Host contract; wire protocol remains 1.0.
const SchemaV15ID = "lc.hostapi.v1.5"

// SchemaV16ID identifies the additive Host 1.6 contract (CORE-P4-SubWP1); wire protocol remains 1.0.
const SchemaV16ID = "lc.hostapi.v1.6"

// SchemaV17ID identifies the additive daemon contract; wire protocol remains 1.0.
const SchemaV17ID = "lc.hostapi.v1.7"

// SchemaV18ID identifies the additive provider probe contract; wire protocol remains 1.0.
const SchemaV18ID = "lc.hostapi.v1.8"

// SchemaV19ID adds a display-only text field to typed message views.
const SchemaV19ID = "lc.hostapi.v1.9"

// SchemaV110ID adds external ACP harnesses without changing the IPC framing.
const SchemaV110ID = "lc.hostapi.v1.10"

// SchemaV111ID identifies the additive live reply contract; wire protocol remains 1.0.
const SchemaV111ID = "lc.hostapi.v1.11"

// SchemaV112ID identifies the registry and session settings contract; wire protocol remains 1.0.
const SchemaV112ID = "lc.hostapi.v1.12"

// SchemaV113ID adds per-turn native service tiers; IPC framing remains 1.0.
const SchemaV113ID = "lc.hostapi.v1.13"

// SchemaV114ID adds scoped Git history and commit details; IPC framing remains 1.0.
const SchemaV114ID = "lc.hostapi.v1.14"

// SchemaV115ID adds daemon-managed Bot Homes and manual turns; IPC framing remains 1.0.
const SchemaV115ID = "lc.hostapi.v1.15"

// SchemaV116ID adds daemon-managed Goals; IPC framing remains 1.0.
const SchemaV116ID = "lc.hostapi.v1.16"

// SchemaV117ID adds Sentinel decisions, Routines and notifications; IPC framing remains 1.0.
const SchemaV117ID = "lc.hostapi.v1.17"

// SchemaV118ID adds authorized workspace dispatch. IPC framing remains 1.0.
const SchemaV118ID = "lc.hostapi.v1.18"

// SchemaV119ID adds a workspace-scoped external harness catalog; IPC framing remains 1.0.
const SchemaV119ID = "lc.hostapi.v1.19"

// SchemaV120ID adds private Bot identity, skills and chats; IPC framing remains 1.0.
const SchemaV120ID = "lc.hostapi.v1.20"

// SchemaV121ID adds native candidate approvals; IPC framing remains 1.0.
const SchemaV121ID = "lc.hostapi.v1.21"

// SchemaV122ID adds manual delivery and checkout application; IPC framing remains 1.0.
const SchemaV122ID = "lc.hostapi.v1.22"

// SchemaV123ID adds delegation, budget amendments and Target reconciliation.
const SchemaV123ID = "lc.hostapi.v1.23"

// SchemaV125ID adds roster seats and scoped cognition.
const SchemaV125ID = "lc.hostapi.v1.25"

// SchemaV124ID adds atomic dispatch batches.
const SchemaV124ID = "lc.hostapi.v1.24"

// Transport kinds a handshake reports.
const (
	TransportEmbedded = "embedded"
	TransportDaemon   = "daemon"
)

// Limits every v1 server enforces and every v1 client may rely on. They bound one request, one
// response and one stream item; larger content is paged or omitted with its size, never sent whole.
const (
	// MaxRequestBytes bounds one encoded request.
	MaxRequestBytes = 1 << 20
	// MaxMessageContentBytes bounds the content of one transcript message in a message page; a larger
	// message is returned with ContentOmitted and its size.
	MaxMessageContentBytes = 1 << 20
	// MaxPageBytes bounds the encoded messages of one message page; the page ends early with HasMore.
	MaxPageBytes = 4 << 20
	// MaxPageItems bounds the items of any page.
	MaxPageItems = 200
	// MaxEventDataBytes bounds the data of one event envelope; larger data is omitted with its size.
	MaxEventDataBytes = 64 << 10
)

// ParseVersion reads "<major>.<minor>".
func ParseVersion(v string) (major, minor int, err error) {
	a, b, ok := strings.Cut(strings.TrimSpace(v), ".")
	if !ok {
		return 0, 0, fmt.Errorf("version %q is not <major>.<minor>", v)
	}
	if major, err = strconv.Atoi(a); err != nil || major < 0 {
		return 0, 0, fmt.Errorf("version %q has an invalid major", v)
	}
	if minor, err = strconv.Atoi(b); err != nil || minor < 0 {
		return 0, 0, fmt.Errorf("version %q has an invalid minor", v)
	}
	return major, minor, nil
}
