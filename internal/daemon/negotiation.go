package daemon

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/edynasty/LumenCortex/hostapi"
)

// A fresh headerless socket uses the oldest historically negotiated IPC view.
// Pooled and stream sockets may carry the explicitly negotiated version.
const legacyIPCMinor = 1

type ipcMinorKey struct{}

func effectiveIPCMinor(ctx context.Context) int {
	if minor, ok := ctx.Value(ipcMinorKey{}).(int); ok {
		return minor
	}
	return hostapi.APIMinor // internal calls do not have a wire version
}

func ipcVersion(minor int) string { return "1." + strconv.Itoa(minor) }

func handshakeIPCMinor(offer string) (int, error) {
	major, minor, err := hostapi.ParseVersion(offer)
	if err != nil {
		return 0, hostapi.NewError(hostapi.CodeInvalidArgument, "hostApi must be <major>.<minor>")
	}
	if major != hostapi.APIMajor {
		return 0, hostapi.NewError(hostapi.CodeVersionIncompatible, fmt.Sprintf("this server speaks Host API %s", hostapi.APIVersion))
	}
	return min(max(minor, legacyIPCMinor), hostapi.APIMinor), nil
}

func negotiatedIPCMinor(r *http.Request, tc *TrackedConn, offer *string) (int, error) {
	var prior int
	if tc != nil {
		prior = int(tc.hostAPIMinor.Load())
	}
	minor := prior
	if minor == 0 {
		minor = legacyIPCMinor
	}
	values := r.Header.Values(hostapi.IPCHostAPIVersionHeader)
	if len(values) > 0 {
		if len(values) != 1 {
			return 0, hostapi.NewError(hostapi.CodeInvalidArgument, "expected one Host API version header")
		}
		_, requested, err := hostapi.ParseVersion(values[0])
		if err != nil || requested < legacyIPCMinor || requested > hostapi.APIMinor || values[0] != ipcVersion(requested) {
			return 0, hostapi.NewError(hostapi.CodeVersionIncompatible, "unsupported Host API version header")
		}
		minor = requested
	}
	if offer != nil {
		selected, err := handshakeIPCMinor(*offer)
		if err != nil {
			return 0, err
		}
		if len(values) > 0 && selected != minor {
			return 0, hostapi.NewError(hostapi.CodeVersionIncompatible, "handshake conflicts with the Host API version header")
		}
		minor = selected
	}
	if prior != 0 && prior != minor {
		return 0, ipcVersionConflict()
	}
	return minor, nil
}

func bindIPCMinor(tc *TrackedConn, minor int) error {
	if tc != nil && !tc.hostAPIMinor.CompareAndSwap(0, int32(minor)) && int(tc.hostAPIMinor.Load()) != minor {
		return ipcVersionConflict()
	}
	return nil
}

func ipcVersionConflict() error {
	return hostapi.NewError(hostapi.CodeVersionIncompatible, "the Host API version of this connection is already fixed")
}

func admitIPCMethod(r *http.Request, tc *TrackedConn, m hostapi.Method, offer *string) (*http.Request, int, error) {
	minor, err := negotiatedIPCMinor(r, tc, offer)
	if err != nil {
		return r, 0, err
	}
	if !hostapi.MethodAvailableAt(m, minor) {
		return r, 0, hostapi.NewError(hostapi.CodeNotSupported, fmt.Sprintf("method %q is unavailable in Host API %s", m.Name, ipcVersion(minor)))
	}
	if offer == nil {
		if err := bindIPCMinor(tc, minor); err != nil {
			return r, 0, err
		}
	}
	return r.WithContext(context.WithValue(r.Context(), ipcMinorKey{}, minor)), minor, nil
}
