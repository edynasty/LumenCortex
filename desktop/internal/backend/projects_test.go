package backend

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

type revisionCountingTransport struct {
	calls    map[string]int
	revision string
	failOnce string
}

func (t *revisionCountingTransport) Call(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
	t.calls[method]++
	if method == t.failOnce {
		t.failOnce = ""
		return nil, hostapi.NewError(hostapi.CodeUnavailable, "transient read failure")
	}
	switch method {
	case hostapi.MethodHandshake:
		return json.Marshal(hostapi.HandshakeResponse{
			HostAPI:   hostapi.APIVersion,
			Transport: hostapi.TransportDaemon,
			Workspace: hostapi.WorkspaceView{WorkspaceID: "ws", Path: "/tmp/project"},
			Capabilities: []hostapi.CapabilityStatus{
				{Name: hostapi.CapWorkspace, Supported: true, Available: true, Permitted: true},
				{Name: hostapi.CapSessionsRead, Supported: true, Available: true, Permitted: true},
				{Name: hostapi.CapActiveRuns, Supported: true, Available: true, Permitted: true},
				{Name: hostapi.CapWorkflowRead, Supported: true, Available: true, Permitted: true},
				{Name: hostapi.CapMessageViews, Supported: true, Available: true, Permitted: true},
			},
		})
	case hostapi.MethodDescribeWorkspace:
		return json.Marshal(hostapi.WorkspaceView{WorkspaceID: "ws", Path: "/tmp/project", ResourceRevision: "r1:stable", StateRevision: t.revision})
	case hostapi.MethodListSessionRows:
		return json.Marshal(hostapi.SessionRowPage{Sessions: []hostapi.SessionRow{{Session: hostapi.SessionView{SessionID: "waiting", Status: hostapi.SessionWaitingGate}}}})
	case hostapi.MethodWorkflowSummary:
		return json.Marshal(hostapi.WorkflowView{Present: true, SessionID: "waiting", PendingGates: []hostapi.WorkflowGateView{{ID: "gate", Type: "human"}}})
	case hostapi.MethodActiveRuns:
		return json.Marshal(hostapi.ActiveRunsView{Runs: []hostapi.ObservedRun{{SessionID: "active"}}})
	case hostapi.MethodMessageViews:
		return json.Marshal(hostapi.MessageViewsPage{Messages: []hostapi.MessageViewEntry{{ToolCalls: []hostapi.MessageToolCallView{{ID: "call", Name: "read_file"}}}}})
	default:
		return []byte(`{}`), nil
	}
}

func (*revisionCountingTransport) Stream(context.Context, string, json.RawMessage) (hostapi.Stream, error) {
	return nil, nil
}

func revisionProject(t *testing.T) (*Project, *revisionCountingTransport) {
	t.Helper()
	tr := &revisionCountingTransport{calls: make(map[string]int), revision: "s1"}
	client, err := hostclient.Dial(t.Context(), tr, "revision-test", "test")
	if err != nil {
		t.Fatal(err)
	}
	h := &hostAdapter{client: client, apiVersion: hostapi.APIVersion, apiMinor: 20}
	return &Project{host: h}, tr
}

func TestProjectStateRevisionSkipsUnchangedFullReads(t *testing.T) {
	p, tr := revisionProject(t)
	if _, err := p.readState(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	fullReads := tr.calls[hostapi.MethodListSessionRows] + tr.calls[hostapi.MethodActiveRuns]
	if fullReads != 2 {
		t.Fatalf("baseline full reads=%d, want 2", fullReads)
	}
	tr.calls = make(map[string]int)
	if _, err := p.readState(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if got := tr.calls[hostapi.MethodDescribeWorkspace]; got != 1 {
		t.Fatalf("change gate calls=%d, want 1", got)
	}
	if got := tr.calls[hostapi.MethodListSessionRows] + tr.calls[hostapi.MethodActiveRuns]; got != 0 {
		t.Fatalf("unchanged revision issued %d full reads", got)
	}
	for i, rev := range []string{"s2", "", ""} {
		tr.revision = rev
		if _, err := p.readState(t.Context(), false); err != nil || tr.calls[hostapi.MethodActiveRuns] != i+1 {
			t.Fatalf("changed or unavailable revision %q skipped a read: %v %v", rev, tr.calls, err)
		}
	}
}

func TestProjectStateRevisionRetriesIncompleteReads(t *testing.T) {
	for _, method := range []string{hostapi.MethodWorkflowSummary, hostapi.MethodMessageViews, hostapi.MethodListSessionRows, hostapi.MethodActiveRuns} {
		t.Run(method, func(t *testing.T) {
			p, tr := revisionProject(t)
			if _, err := p.readState(t.Context(), false); err != nil {
				t.Fatal(err)
			}
			tr.failOnce = method
			partial, err := p.readState(t.Context(), true)
			if method == hostapi.MethodWorkflowSummary && (err != nil || partial.Gates["waiting"].ID != "" || p.waiting["waiting"] != nil) {
				t.Fatalf("failed gate still actionable: %+v %v", partial, err)
			}
			if tr.failOnce != "" {
				t.Fatal("asked read did not reach failure")
			}
			tr.calls = make(map[string]int)
			for range 2 {
				got, err := p.readState(t.Context(), false)
				if err != nil || got.Gates["waiting"].ID != "gate" || got.Doing["active"].Tool != "read_file" || p.waiting["waiting"] == nil {
					t.Fatalf("approval or step not recovered: %+v %v", got, err)
				}
			}
			if tr.calls[method] != 1 {
				t.Fatalf("want one retry then reuse: %v", tr.calls)
			}
		})
	}
}

func (f *daemonFixture) folder(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(f.root, name)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// attachments is how many attachments the daemon holds for the folder at path.
func (f *daemonFixture) attachments(t *testing.T, path string) int {
	t.Helper()
	for _, w := range f.workspaces(t) {
		if sameDirectory(w.Workspace.Path, path) {
			return w.Attachments
		}
	}
	return 0
}

func readProject(t *testing.T, p *Project, want string) {
	t.Helper()
	state, err := p.Read(t.Context(), false)
	if err != nil || !sameDirectory(state.State.Workspace, want) || state.State.Sessions == nil {
		t.Fatalf("read %+v %v, want %s", state, err, want)
	}
}

// A listed project is attached once however often it is read, and let go by Release. The open project
// keeps its attachment and generation throughout.
func TestProjectHoldsOneAttachmentUntilReleased(t *testing.T) {
	f := newDaemonFixture(t)
	open := f.open(t)
	other := f.folder(t, "other")
	p := f.r.Project(other)
	for range 2 {
		readProject(t, p, other)
	}
	if n := f.attachments(t, other); n != 1 {
		t.Fatalf("%d attachments after two reads", n)
	}
	p.Release()
	if n := f.attachments(t, other); n != 0 {
		t.Fatalf("a project let go has %d attachments", n)
	}
	if f.r.Generation() != open.WorkspaceGeneration || f.attachments(t, f.ws) != 1 {
		t.Fatal("listing changed the open project")
	}
	if _, err := f.r.Project(filepath.Join(f.root, "gone")).Read(t.Context(), true); !os.IsNotExist(err) {
		t.Fatalf("a missing folder: %v", err)
	}
}

// losesAnswers loses the answer of the next workspace.open: the daemon did what it was asked.
type losesAnswers struct {
	hostapi.Transport
	armed bool
}

func (l *losesAnswers) Call(ctx context.Context, method string, request json.RawMessage) (json.RawMessage, error) {
	out, err := l.Transport.Call(ctx, method, request)
	if method == hostapi.MethodWorkspaceOpen && l.armed {
		l.armed = false
		lost := hostapi.NewError(hostapi.CodeUnavailable, "the answer was lost")
		lost.Retry = hostapi.RetryAfterReconcile
		return nil, lost
	}
	return out, err
}

// The attachment of an open whose answer was lost is taken over by the next read, or let go with the
// project: it is never left behind.
func TestProjectSettlesAnOpenWhoseAnswerWasLost(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	d := f.r.daemon
	lossy := &losesAnswers{Transport: d.transport}
	control, err := hostclient.Dial(t.Context(), lossy, hostClientName, HostClientVersion)
	if err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.control = control
	d.mu.Unlock()
	other := f.folder(t, "other")
	for _, readAgain := range []bool{true, false} {
		p := f.r.Project(other)
		lossy.armed = true
		if _, err := p.Read(t.Context(), false); !isHostCode(err, hostapi.CodeUnavailable) {
			t.Fatalf("the lost answer: %v", err)
		}
		if n := f.attachments(t, other); n != 1 {
			t.Fatalf("the open whose answer was lost made %d attachments", n)
		}
		if readAgain {
			readProject(t, p, other)
			if n := f.attachments(t, other); n != 1 {
				t.Fatalf("%d attachments after reading again", n)
			}
		}
		p.Release()
		if n := f.attachments(t, other); n != 0 {
			t.Fatalf("read again %v: %d attachments are left behind", readAgain, n)
		}
	}
}

// What is read is the folder the path leads to now, in a workspace that is still open.
func TestProjectFollowsItsFolder(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	first, second, link := f.folder(t, "first"), f.folder(t, "second"), filepath.Join(f.root, "link")
	if err := os.Symlink(first, link); err != nil {
		t.Fatal(err)
	}
	p := f.r.Project(link)
	defer p.Release()
	readProject(t, p, first)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(second, link); err != nil {
		t.Fatal(err)
	}
	readProject(t, p, second)
	if a, b := f.attachments(t, first), f.attachments(t, second); a != 0 || b != 1 {
		t.Fatalf("%d and %d attachments after the link moved", a, b)
	}

	c := f.control(t)
	if _, err := c.WorkspaceClose(hostclient.WithCommand(t.Context(), newCommandMeta(c, "close")), hostapi.WorkspaceCloseRequest{
		Scope: hostclient.WorkspaceScope(p.attachment.WorkspaceID), Confirm: true,
	}); err != nil {
		t.Fatal(err)
	}
	readProject(t, p, second)
	if n := f.attachments(t, second); n != 1 {
		t.Fatalf("%d attachments after another client closed the workspace", n)
	}
}

// A daemon the user stopped is not started by the window looking after its projects, only when the user
// asks for them again.
func TestProjectLeavesAStoppedDaemonAlone(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	other := f.folder(t, "other")
	p := f.r.Project(other)
	defer p.Release()
	readProject(t, p, other)
	if _, err := f.r.DrainDaemon(t.Context(), hostapi.DrainActionStop, true, "stop-under-a-project"); err != nil {
		t.Fatal(err)
	}
	waitUnavailable := time.Now().Add(10 * time.Second)
	for {
		_, err := p.Read(t.Context(), false)
		if isHostCode(err, hostapi.CodeUnavailable) {
			break
		}
		if time.Now().After(waitUnavailable) {
			t.Fatalf("the daemon still answers: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := p.Read(t.Context(), false); !isHostCode(err, hostapi.CodeUnavailable) {
		t.Fatalf("looking after a project started the daemon: %v", err)
	}
	if state, err := p.Read(t.Context(), true); err != nil || !sameDirectory(state.State.Workspace, other) {
		t.Fatalf("asked for again: %+v %v", state, err)
	}
	if n := f.attachments(t, other); n != 1 {
		t.Fatalf("%d attachments in the new daemon", n)
	}
}

// neverAnswers is a daemon that hangs after the handshake.
type neverAnswers struct{ hostapi.Transport }

func (n neverAnswers) Call(ctx context.Context, method string, request json.RawMessage) (json.RawMessage, error) {
	if method != hostapi.MethodWorkspaceRelease {
		return n.Transport.Call(ctx, method, request)
	}
	<-ctx.Done()
	return nil, hostapi.NewError(hostapi.CodeDeadlineExceeded, "")
}

// Letting an attachment go ends with its context, so closing the app never waits for a hung daemon.
func TestReleaseAttachmentEndsWithItsContext(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	d := f.r.daemon
	control, err := hostclient.Dial(t.Context(), neverAnswers{d.transport}, hostClientName, HostClientVersion)
	if err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.control = control
	d.mu.Unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	began := time.Now()
	f.r.releaseAttachment(ctx, daemonAttachment{ServerInstanceID: "srv", WorkspaceID: "ws", AttachmentID: "att"}, "srv")
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("the release outlived its context by %v", took)
	}
	f.r.daemonStatusMu.Lock()
	defer f.r.daemonStatusMu.Unlock()
	if f.r.lastReleaseError == "" {
		t.Fatal("the failed release is not kept for the status")
	}
}

func TestNoProjectDirIsDesktopsOwnFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	first, err := NoProjectDir()
	if err != nil {
		t.Fatal(err)
	}
	again, err := NoProjectDir()
	info, statErr := os.Stat(first)
	if err != nil || statErr != nil || first != again || !info.IsDir() || info.Mode().Perm() != 0o700 || !strings.HasSuffix(first, filepath.Join("LumenCortex", "conversations")) {
		t.Fatalf("%q %q %v %v", first, again, err, statErr)
	}
}
