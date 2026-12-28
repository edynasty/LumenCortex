package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestP4WP3ExplicitDaemonGrants(t *testing.T) {
	want := []string{
		hostapi.CapNotebooksRead, hostapi.CapNotebooksWrite, hostapi.CapNotebooksExecute,
		hostapi.CapEvalRead, hostapi.CapEvalManage, hostapi.CapEvalExecute, hostapi.CapProcessesCensusRead,
	}
	all := parseGrantsFlag("all")
	for _, name := range want {
		if slices.Contains(all, name) {
			t.Errorf("--grants all implicitly granted %s", name)
		}
	}
	if got := parseGrantsFlag(strings.Join(want, ", ")); !slices.Equal(got, want) {
		t.Fatalf("explicit grants = %v, want %v", got, want)
	}
}
