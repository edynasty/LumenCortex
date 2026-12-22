//go:build probe_loopback

package main

import (
	"errors"
	"net/netip"
	"time"
)

const processDeadline = 4 * time.Second
const observationTime = 250 * time.Millisecond

func workerIdentity() string { return image }

func authorize(q request, src, dst netip.Addr, _ uint16) error {
	if q.Phase != "loopback" || src != dst || (src.String() != "127.0.0.1" && src.String() != "::1") || q.DestinationPort < 32768 {
		return errors.New("loopback build accepts only 127.0.0.1 or ::1 and high ports")
	}
	return nil
}
