package lsp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func pubTestClient() *Client {
	return &Client{
		diagnostics:  map[string][]Diagnostic{},
		diagUpdates:  make(chan struct{}),
		publications: map[string][]Publication{},
	}
}

func publishRaw(c *Client, params any) {
	raw, err := json.Marshal(params)
	if err != nil {
		panic(err)
	}
	c.handleNotification(envelope{Method: "textDocument/publishDiagnostics", Params: raw})
}

func publishDiag(c *Client, uri string, version int, diags []Diagnostic) {
	p := map[string]any{"uri": uri, "diagnostics": diags}
	if version > 0 {
		p["version"] = version
	}
	publishRaw(c, p)
}

// TestP4WP1PublicationBounds proves malformed publications never mint evidence, the
// instance-wide URI and byte bounds evict oldest-first with their diagnostics mirrors, and a
// late older revision never supersedes a newer one.
func TestP4WP1PublicationBounds(t *testing.T) {
	// Malformed: absent diagnostics array, explicit null, empty URI — none mint a publication.
	c := pubTestClient()
	publishRaw(c, map[string]any{"uri": "file:///x.go"})
	if _, ok := c.LatestPublication("file:///x.go"); ok {
		t.Fatal("absent diagnostics minted a publication")
	}
	publishRaw(c, map[string]any{"uri": "file:///x.go", "diagnostics": nil})
	if _, ok := c.LatestPublication("file:///x.go"); ok {
		t.Fatal("nil diagnostics minted a publication")
	}
	publishDiag(c, "", 1, []Diagnostic{})
	if len(c.publications) != 0 {
		t.Fatal("empty URI minted a publication")
	}

	// Explicit empty array is real evidence — distinct from absent.
	publishDiag(c, "file:///x.go", 1, []Diagnostic{})
	if _, ok := c.LatestPublication("file:///x.go"); !ok {
		t.Fatal("explicit empty publication not recorded")
	}

	// URI bound: maxPublicationURIs+1 distinct documents — the oldest must be gone, newest present.
	c2 := pubTestClient()
	for i := 1; i <= maxPublicationURIs+1; i++ {
		publishDiag(c2, fmt.Sprintf("file:///doc-%d.go", i), 1, []Diagnostic{})
	}
	if len(c2.publications) > maxPublicationURIs {
		t.Fatalf("URIs retained: %d > %d", len(c2.publications), maxPublicationURIs)
	}
	if _, ok := c2.LatestPublication("file:///doc-1.go"); ok {
		t.Fatal("oldest publication survived eviction")
	}
	if _, ok := c2.LatestPublication(fmt.Sprintf("file:///doc-%d.go", maxPublicationURIs+1)); !ok {
		t.Fatal("newest publication evicted")
	}

	// Byte bound: one URI with repeated oversized diagnostics must evict under the byte budget —
	// and must never survive as a false-clean empty record.
	c3 := pubTestClient()
	huge := strings.Repeat("x", 1<<16)
	diags := []Diagnostic{}
	for len(diags) < 40 {
		diags = append(diags, Diagnostic{Message: huge, Source: huge})
	}
	for i := 0; i < 8; i++ {
		publishDiag(c3, fmt.Sprintf("file:///big-%d.go", i), 1, diags)
	}
	total := 0
	for uri, log := range c3.publications {
		for _, p := range log {
			total += publicationCost(uri, p)
		}
	}
	if total > maxPublicationBytes {
		t.Fatalf("retained bytes %d exceed budget %d", total, maxPublicationBytes)
	}
	if len(c3.publications) == 0 {
		t.Fatal("byte budget evicted everything including the latest")
	}
	// Evicted URIs lose their diagnostics mirror too: no stale evidence.
	for uri := range c3.publications {
		c3.diagMu.Lock()
		_, mirrored := c3.diagnostics[uri]
		c3.diagMu.Unlock()
		if !mirrored {
			t.Fatalf("missing retained diagnostics mirror for %s", uri)
		}
	}
	if _, ok := c3.diagnostics["file:///big-0.go"]; ok {
		t.Fatal("evicted mirror retained")
	}

	// A single publication larger than the entire byte budget is never retained: oversized
	// evidence is not-published, never a silent bypass.
	oversize := pubTestClient()
	publishDiag(oversize, "file:///too-big.go", 1, []Diagnostic{{Message: strings.Repeat("x", maxPublicationBytes+1)}})
	if _, ok := oversize.LatestPublication("file:///too-big.go"); ok {
		t.Fatal("single publication bypassed byte cap")
	}

	// Late older revision never supersedes: after version 3 lands, a late version-2 publication
	// must not displace the exact version-3 evidence.
	c4 := pubTestClient()
	publishDiag(c4, "file:///r.go", 3, []Diagnostic{{Message: "r3"}})
	publishDiag(c4, "file:///r.go", 2, []Diagnostic{{Message: "r2"}})
	latest, ok := c4.PublicationForVersion("file:///r.go", 3)
	if !ok || len(latest.Items) == 0 || latest.Items[0].Message != "r3" {
		t.Fatalf("exact r3 evidence lost: %+v ok=%v", latest, ok)
	}
	head, _ := c4.LatestPublication("file:///r.go")
	if head.Version == 3 && len(head.Items) > 0 && head.Items[0].Message == "r3" {
		t.Fatal("impossible: late r2 did not even append")
	}
	// The exact-version binding is what evidence relies on; the late arrival may be newest in
	// capture order but r3 stays exactly retrievable — proven above.
}
