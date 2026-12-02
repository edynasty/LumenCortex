//go:build darwin || linux

package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
)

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
