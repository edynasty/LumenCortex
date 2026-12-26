//go:build darwin || linux

package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
)

func TestReceiptStoreUsesLiteralStateDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "daemon#1%20?mode=ro")
	store, err := OpenGlobalReceiptStore(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var name string
	if err := store.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&name); err != nil {
		t.Fatal(err)
	}
	a, err := os.Stat(store.path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.Stat(name)
	if err != nil || !os.SameFile(a, b) {
		t.Fatalf("receipt db opened outside designated path: %q, %v", name, err)
	}
}

func TestGlobalReceiptStoreHMACProtectionPermissionsAndCrashReconcile(t *testing.T) {
	ctx := context.Background()
	stateDir := filepath.Join(t.TempDir(), "daemon-state")

	store, err := OpenGlobalReceiptStore(ctx, stateDir)
	if err != nil {
		t.Fatal(err)
	}

	// Verify 0600 permissions on both global_receipts.db and receipt_hmac.key.
	for _, f := range []string{globalReceiptsDBFile, globalReceiptHMACFile} {
		fi, err := os.Stat(filepath.Join(stateDir, f))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode = %o, want 0600 (err=%v)", f, fi.Mode().Perm(), err)
		}
	}

	ns, err := store.EnsureActiveNamespace(ctx, "cli-admin")
	if err != nil {
		t.Fatal(err)
	}

	const secretVal = "sk-super-secret-value-never-persist-999"
	digest := store.SensitiveIntentDigest("credentials.set", "cli-admin", "openai_key", secretVal)
	if !strings.HasPrefix(digest, "hmac-sha256:") {
		t.Fatalf("unexpected sensitive digest format: %q", digest)
	}
	plainHash := sha256.Sum256([]byte(secretVal))
	if strings.Contains(digest, hex.EncodeToString(plainHash[:])) {
		t.Fatal("sensitive intent digest matched unsalted SHA-256 of secret")
	}

	// Reserve + commit credentials.set receipt and verify zero plaintext secret in global_receipts.db!
	rec := session.HostCommandReceipt{
		Namespace:    ns.Namespace,
		CommandID:    "cred-set-1",
		PrincipalID:  "cli-admin",
		WorkspaceID:  GlobalControlWorkspace,
		Method:       "credentials.set",
		IntentDigest: digest,
		Phase:        session.HostReceiptSettled,
		ResultJSON:   `{"name":"openai_key","stored":true}`,
	}
	if _, created, err := store.Reserve(ctx, rec); err != nil || !created {
		t.Fatalf("Reserve cred-set-1: created=%v err=%v", created, err)
	}
	if err := store.Commit(ctx, rec); err != nil {
		t.Fatal(err)
	}

	// Also reserve an unfinished global command to simulate crash mid-write.
	crashedRec := session.HostCommandReceipt{
		Namespace:    ns.Namespace,
		CommandID:    "cfg-patch-crash",
		PrincipalID:  "cli-admin",
		WorkspaceID:  GlobalControlWorkspace,
		Method:       "config.patch",
		IntentDigest: PlainIntentDigest("config.patch", "cli-admin", []byte(`{"scope":"global"}`)),
	}
	if _, created, err := store.Reserve(ctx, crashedRec); err != nil || !created {
		t.Fatalf("Reserve cfg-patch-crash: created=%v err=%v", created, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Inspect raw DB file bytes for zero secret leakage.
	dbRaw, err := os.ReadFile(filepath.Join(stateDir, globalReceiptsDBFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(dbRaw), secretVal) {
		t.Fatal("plaintext secret value leaked into global_receipts.db")
	}

	// Reopen: same HMAC key produces identical digest, and orphaned 'reserved' receipt reconciles to outcome_unknown!
	reopened, err := OpenGlobalReceiptStore(ctx, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	digest2 := reopened.SensitiveIntentDigest("credentials.set", "cli-admin", "openai_key", secretVal)
	if digest2 != digest {
		t.Fatalf("HMAC key did not persist across reopen: %q != %q", digest2, digest)
	}
	reconciled, err := reopened.Get(ctx, ns.Namespace, "cfg-patch-crash", "cli-admin")
	if err != nil || reconciled.Phase != session.HostReceiptSettled || reconciled.Disposition != session.HostDispositionOutcomeUnknown {
		t.Fatalf("crashed global receipt after reopen = %+v err=%v", reconciled, err)
	}
}

// TestWPB1GlobalReceiptsBoundedRetentionRotationAndReplayFence verifies WP-B1 on GlobalReceiptStore:
// runtime saturation auto-rotation, true row/namespace deletion GC (no unbounded tombstones),
// preservation of outcome_unknown receipts, replay fence on deleted retired receipts/namespaces
// (ErrHostNamespaceUnknown), concurrent rotation/commit linearization under -race, and restart safety.
func TestWPB1GlobalReceiptsBoundedRetentionRotationAndReplayFence(t *testing.T) {
	ctx := context.Background()
	stateDir := filepath.Join(t.TempDir(), "daemon-b1")
	store, err := OpenGlobalReceiptStore(ctx, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	policy := session.HostReceiptRetentionPolicy{
		MaxActiveReceiptsPerNamespace: 3,
		MaxRetiredReceipts:            2,
		MaxRetiredNamespaces:          2,
	}
	store.SetRetentionPolicy(policy)

	firstNS, err := store.EnsureActiveNamespace(ctx, "cli-g1")
	if err != nil {
		t.Fatal(err)
	}
	// Seed one outcome_unknown global receipt: GC must never prune it.
	unk := session.HostCommandReceipt{
		Namespace:    firstNS.Namespace,
		CommandID:    "keep-global-unknown",
		PrincipalID:  "cli-g1",
		WorkspaceID:  GlobalControlWorkspace,
		Method:       "config.patch",
		IntentDigest: "sha256:keep-global-unknown",
		Phase:        session.HostReceiptSettled,
		Outcome:      "outcome_unknown",
		Disposition:  session.HostDispositionOutcomeUnknown,
	}
	if _, created, err := store.Reserve(ctx, unk); err != nil || !created {
		t.Fatalf("Reserve keep-global-unknown: created=%v err=%v", created, err)
	}
	if err := store.Commit(ctx, unk); err != nil {
		t.Fatal(err)
	}

	var oldestNS, oldestCID string
	rotations := 0
	curNS := firstNS.Namespace
	for i := 0; i < 15; i++ {
		active, err := store.EnsureActiveNamespace(ctx, "cli-g1")
		if err != nil {
			t.Fatal(err)
		}
		if active.Namespace != curNS {
			rotations++
			curNS = active.Namespace
		}
		cid := fmt.Sprintf("gcmd-%02d", i)
		rec := session.HostCommandReceipt{
			Namespace:    curNS,
			CommandID:    cid,
			PrincipalID:  "cli-g1",
			WorkspaceID:  GlobalControlWorkspace,
			Method:       "config.patch",
			IntentDigest: fmt.Sprintf("sha256:g-%02d", i),
			Phase:        session.HostReceiptSettled,
			Outcome:      "succeeded",
			ResultJSON:   `{"ok":true}`,
		}
		if _, created, err := store.Reserve(ctx, rec); err != nil || !created {
			t.Fatalf("Reserve %s: created=%v err=%v", cid, created, err)
		}
		if err := store.Commit(ctx, rec); err != nil {
			t.Fatalf("Commit %s: %v", cid, err)
		}
		if i == 0 {
			oldestNS, oldestCID = curNS, cid
		}
	}
	if rotations < 3 {
		t.Fatalf("expected >= 3 global auto-rotations across 15 commits (cap=3), got %d", rotations)
	}

	stats, err := store.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	nonProtectedRetired := stats.RetiredReceipts - stats.ProtectedReceipts
	if nonProtectedRetired > policy.MaxRetiredReceipts {
		t.Fatalf("global retired non-protected receipts = %d > MaxRetiredReceipts %d (stats=%+v)", nonProtectedRetired, policy.MaxRetiredReceipts, stats)
	}
	if got, err := store.Get(ctx, firstNS.Namespace, "keep-global-unknown", "cli-g1"); err != nil || got.Disposition != session.HostDispositionOutcomeUnknown {
		t.Fatalf("protected global outcome_unknown receipt lost: %+v err=%v", got, err)
	}
	// Pruned retired command fails closed with ErrHostNamespaceUnknown (never re-executes or returns NOT_FOUND).
	if _, _, err := store.Reserve(ctx, session.HostCommandReceipt{
		Namespace:    oldestNS,
		CommandID:    oldestCID,
		PrincipalID:  "cli-g1",
		WorkspaceID:  GlobalControlWorkspace,
		Method:       "config.patch",
		IntentDigest: "sha256:g-00",
	}); !errors.Is(err, session.ErrHostNamespaceUnknown) {
		t.Fatalf("replaying pruned global command: got %v, want ErrHostNamespaceUnknown", err)
	}
	if _, err := store.Get(ctx, oldestNS, oldestCID, "cli-g1"); !errors.Is(err, session.ErrHostNamespaceUnknown) {
		t.Fatalf("Get pruned global command: got %v, want ErrHostNamespaceUnknown", err)
	}

	// Concurrent RotateNamespace + Reserve/Commit under -race.
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				if id%2 == 0 {
					_, _ = store.RotateNamespace(ctx, "cli-g1")
				} else {
					ns, err := store.EnsureActiveNamespace(ctx, "cli-g1")
					if err != nil {
						return
					}
					r := session.HostCommandReceipt{
						Namespace:    ns.Namespace,
						CommandID:    fmt.Sprintf("gconc-%d-%d", id, j),
						PrincipalID:  "cli-g1",
						WorkspaceID:  GlobalControlWorkspace,
						Method:       "config.patch",
						IntentDigest: fmt.Sprintf("sha256:gc-%d-%d", id, j),
						Phase:        session.HostReceiptSettled,
						Outcome:      "succeeded",
					}
					if _, created, err := store.Reserve(ctx, r); err == nil && created {
						_ = store.Commit(ctx, r)
					}
				}
			}
		}(g)
	}
	wg.Wait()

	// RetireActiveForPrincipal (revocation path) retires current active namespace immediately.
	activeBeforeRevoke, err := store.EnsureActiveNamespace(ctx, "cli-g1")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RetireActiveForPrincipal(ctx, "cli-g1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Reserve(ctx, session.HostCommandReceipt{
		Namespace:    activeBeforeRevoke.Namespace,
		CommandID:    "after-revoke",
		PrincipalID:  "cli-g1",
		WorkspaceID:  GlobalControlWorkspace,
		Method:       "config.patch",
		IntentDigest: "sha256:after-revoke",
	}); !errors.Is(err, session.ErrHostNamespaceUnknown) {
		t.Fatalf("retired principal namespace accepted new command: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenGlobalReceiptStore(ctx, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, _, err := reopened.Reserve(ctx, session.HostCommandReceipt{
		Namespace:    firstNS.Namespace,
		CommandID:    "after-reopen",
		PrincipalID:  "cli-g1",
		WorkspaceID:  GlobalControlWorkspace,
		Method:       "config.patch",
		IntentDigest: "sha256:after-reopen",
	}); !errors.Is(err, session.ErrHostNamespaceUnknown) {
		t.Fatalf("retired global namespace after reopen: got %v, want ErrHostNamespaceUnknown", err)
	}
}
