//go:build darwin || linux

package daemon

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
)

func TestGlobalPatchCannotStrandUnopenedWorkspaceDenylist(t *testing.T) {
	e := p2oNewEnv(t, nil)
	_, token := e.register(t, "storage-editor", nil)
	ns := e.handshake(t, token)
	root := t.TempDir()
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, config.FileName)
	initial, err := json.Marshal(config.File{Storage: &config.Storage{Dir: root}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, initial, 0600); err != nil {
		t.Fatal(err)
	}
	// Even an incomplete old record must not be mistaken for an empty policy.
	legacy := filepath.Join(root, "workspaces", "proj-0123456789abcdef")
	if err := os.MkdirAll(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "tool-policy.json"), []byte(`{"disabledToolIds":["bash"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	patch := func(id string, doc []byte) *hostapi.Error {
		t.Helper()
		_, problem, _ := callDaemonRPC[hostapi.ConfigPatchResult](t, e.cli, token, hostapi.MethodConfigPatch,
			hostapi.ConfigPatchRequest{ScopeKind: hostapi.ConfigScopeGlobal, ExpectedDigest: config.Digest(initial), Document: doc},
			&hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id})
		return problem
	}
	gen := e.d.ConfigGeneration()
	problem := patch("move", []byte(`{}`))
	after, err := os.ReadFile(file)
	if err != nil || problem == nil || problem.Code != hostapi.CodePreconditionFailed || !strings.Contains(problem.Message, "storage.dir") ||
		strings.Contains(problem.Message, root) || !bytes.Equal(after, initial) || gen != e.d.ConfigGeneration() {
		t.Fatalf("stranded policy: %v, config read: %v", problem, err)
	}
	if problem := patch("retain", initial); problem != nil {
		t.Fatal(problem)
	}
}
