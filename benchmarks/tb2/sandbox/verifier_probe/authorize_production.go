//go:build !probe_loopback

package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"time"
)

const processDeadline = 30 * time.Second
const observationTime = 15 * time.Second

// The checked-in target file is the only production authority; it is embedded
// at compile time and matched structurally before any socket is created.
//
//go:embed production_targets.json
var productionTargets []byte

var errUnauthorized = errors.New("PRODUCTION_TARGET_UNAUTHORIZED")

type targetRow struct {
	Phase              string `json:"phase"`
	Operation          string `json:"operation"`
	SourceFamily       int    `json:"source_family"`
	SourceAddress      string `json:"source_address"`
	DestinationAddress string `json:"destination_address"`
	DestinationPort    uint16 `json:"destination_port"`
	Interface          string `json:"interface"`
	RouteProfile       string `json:"route_profile"`
}

type targetDocument struct {
	Schema  string      `json:"schema"`
	Targets []targetRow `json:"targets"`
}

func parseTargets(data []byte) ([]targetRow, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var doc targetDocument
	if err := d.Decode(&doc); err != nil {
		return nil, errUnauthorized
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errUnauthorized
	}
	if doc.Schema != "tb2-verifier-targets/v1" || len(doc.Targets) == 0 {
		return nil, errUnauthorized
	}
	return doc.Targets, nil
}

// workerIdentity is a release token for the embedded target bytes, not an image attestation.
func workerIdentity() string {
	sum := sha256.Sum256(productionTargets)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func authorize(q request, src, dst netip.Addr, port uint16) error {
	if q.Phase != "verifier" || src.IsUnspecified() || dst.IsUnspecified() ||
		src.IsMulticast() || dst.IsMulticast() || src.IsLinkLocalUnicast() || dst.IsLinkLocalUnicast() ||
		((port == 18180 || port == 18282) && (src.IsLoopback() || dst.IsLoopback())) {
		return errUnauthorized
	}
	rows, err := parseTargets(productionTargets)
	if err != nil {
		return err
	}
	family := 4
	if src.Is6() {
		family = 6
	}
	matches := 0
	for _, t := range rows {
		if t.Phase == q.Phase && t.Operation == q.Operation && t.SourceFamily == family &&
			t.SourceAddress == src.String() && t.DestinationAddress == dst.String() &&
			t.DestinationPort == port && q.DestinationPort == port {
			matches++
		}
	}
	if matches != 1 {
		return errUnauthorized
	}
	return nil
}
