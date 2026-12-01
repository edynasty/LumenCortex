package host_test

import (
	"context"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
	"time"
)

// HP-G01: the frozen v1 client fixture compiles (it is part of this package) and completes its flow
// against real Core through the Embedded adapter.
func TestFrozenV1ClientRunsAgainstCore(t *testing.T) {
	h := newHarness(t, answer("fixture answer"), harnessOptions{})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	last, err := v1ClientFlow(ctx, h.server)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(last, "fixture answer") {
		t.Fatalf("last transcript row %s", last)
	}
}

// The fixture is a client: it may reach Core only through the contract packages.
func TestFrozenV1ClientImportsOnlyTheContract(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "v1client_fixture_test.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, imp := range f.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		first, _, _ := strings.Cut(path, "/")
		if strings.Contains(first, ".") && path != "github.com/edynasty/LumenCortex/hostapi" && path != "github.com/edynasty/LumenCortex/hostclient" {
			t.Fatalf("the v1 client fixture imports %s", path)
		}
	}
}
