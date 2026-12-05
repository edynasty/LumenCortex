package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// receiptTable is the process-scoped admission record of execution.start (HP-12, HP-G23 at HP-P1).
//
// It holds the original command's committed identity and the outcome observed while that Run
// still owns its session, never a view of the session's latest Run.
//
// At-most-once per command: a command id is reserved before Start is called and stays reserved for the
// life of its namespace, so a duplicate (concurrent or later) never starts a second run. The table is
// bounded by rotating the namespace instead of evicting entries: every command of a retired namespace,
// and of another server instance, is answered RECONCILIATION_REQUIRED and never executed again.
type receiptTable struct {
	mu         sync.Mutex
	instanceID string
	generation int
	namespace  string
	entries    map[string]*receiptEntry
}

type receiptEntry struct {
	intent    string
	done      chan struct{} // closed when the Start returned
	admitted  runtime.HostRunAdmission
	settledMu sync.Mutex
	settled   *runtime.HostRunSettlement
	sessID    string
	err       *hostapi.Error             // the rejection, when the Start refused
	refusal   hostapi.StartRefusalReason // opt-in detail, never included in the legacy receipt lookup
}

func (t *receiptTable) init(instanceID string) {
	t.instanceID = instanceID
	t.rotateLocked()
}

func (t *receiptTable) rotateLocked() {
	t.generation++
	t.namespace = fmt.Sprintf("cmd_%s_%d", t.instanceID, t.generation)
	t.entries = map[string]*receiptEntry{}
}

func (t *receiptTable) current() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.namespace
}

// intentOf is the digest of a start request's intent: the request without its command identity.
func intentOf(req hostapi.StartExecutionRequest) string {
	req.CommandNamespace, req.CommandID = "", ""
	return digestIntent(hostapi.MethodStartExecution, req)
}

func digestIntent(method string, req any) string {
	raw, _ := json.Marshal(req)
	sum := sha256.Sum256(append(append([]byte(method), '\n'), raw...))
	return hex.EncodeToString(sum[:])
}

func (e *receiptEntry) settle(s runtime.HostRunSettlement) {
	e.settledMu.Lock()
	defer e.settledMu.Unlock()
	if e.settled == nil {
		e.settled = &s
	}
}

func (e *receiptEntry) terminal() (runtime.HostRunSettlement, bool) {
	e.settledMu.Lock()
	defer e.settledMu.Unlock()
	if e.settled == nil {
		return runtime.HostRunSettlement{}, false
	}
	return *e.settled, true
}

func reconcile(namespace string) *hostapi.Error {
	return hostapi.NewError(hostapi.CodeReconciliationRequired,
		"the command namespace is not held by this server; reconcile from the session and run state, then use the namespace of a new handshake").
		WithDetails(map[string]string{"commandNamespace": namespace})
}

// reserve claims (namespace, commandID) for a request with intent. It returns the existing entry for a
// duplicate (owner false) or a fresh one the caller must finish (owner true).
func (t *receiptTable) reserve(namespace, commandID, intent string) (entry *receiptEntry, owner bool, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if namespace != t.namespace {
		return nil, false, reconcile(t.namespace)
	}
	if e, ok := t.entries[commandID]; ok {
		if e.intent != intent {
			return nil, false, hostapi.NewError(hostapi.CodeIdempotencyConflict, "")
		}
		return e, false, nil
	}
	if len(t.entries) >= maxReceipts {
		// The new command is not admitted under the full namespace: it fails like any other command of a
		// retired namespace, and the client continues under the namespace of a new handshake.
		t.rotateLocked()
		return nil, false, reconcile(t.namespace)
	}
	e := &receiptEntry{intent: intent, done: make(chan struct{})}
	t.entries[commandID] = e
	return e, true, nil
}

// lookup finds a command of the current namespace. A foreign namespace is RECONCILIATION_REQUIRED; an
// unknown id of the current namespace was never admitted here and is NOT_FOUND.
func (t *receiptTable) lookup(namespace, commandID string) (*receiptEntry, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if namespace != t.namespace {
		return nil, reconcile(t.namespace)
	}
	e, ok := t.entries[commandID]
	if !ok {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "no command with this id was received in this namespace")
	}
	return e, nil
}

// wait blocks until e's Start returned or ctx ends.
func (e *receiptEntry) wait(ctx context.Context) error {
	select {
	case <-e.done:
		return nil
	case <-ctx.Done():
		// The command may still be admitted; the client reconciles by reading the receipt again.
		return hostapi.NewError(hostapi.CodeOutcomeUnknown, "the command is still being admitted; read its receipt again")
	}
}
