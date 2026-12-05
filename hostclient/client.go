// Package hostclient is the client side of the Stable Host Contract v1: a typed client over any
// hostapi.Transport, and the event tracker every client needs to apply durable history safely.
//
// It imports only hostapi and the standard library, never Core's runtime or internal packages, so a
// host built on it keeps compiling unchanged when Core moves behind a daemon (HP-G01).
package hostclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/edynasty/LumenCortex/hostapi"
)

// Client is a typed v1 client. It is safe for concurrent use after Handshake.
type Client struct {
	t         hostapi.Transport
	handshake hostapi.HandshakeResponse
}

// Dial performs the handshake on t. Required names capabilities the client cannot work without: when
// any is not usable the server refuses the handshake, and the client must not fall back to a weaker
// operation.
func Dial(ctx context.Context, t hostapi.Transport, clientName, clientVersion string, required ...string) (*Client, error) {
	c := &Client{t: t}
	req := hostapi.HandshakeRequest{ClientName: clientName, ClientVersion: clientVersion, HostAPI: hostapi.APIVersion, RequiredCapabilities: required}
	if err := c.call(ctx, hostapi.MethodHandshake, req, &c.handshake); err != nil {
		return nil, err
	}
	major, _, err := hostapi.ParseVersion(c.handshake.HostAPI)
	if err != nil || major != hostapi.APIMajor {
		return nil, hostapi.NewError(hostapi.CodeVersionIncompatible, fmt.Sprintf("server speaks Host API %q, client %s", c.handshake.HostAPI, hostapi.APIVersion))
	}
	for _, capability := range required {
		if err := c.require(capability); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// Handshake is the server's handshake answer.
func (c *Client) Handshake() hostapi.HandshakeResponse { return c.handshake }

// Workspace is the scope of this server's workspace, for building requests.
func (c *Client) Workspace() hostapi.Scope {
	return hostapi.Scope{WorkspaceID: c.handshake.Workspace.WorkspaceID}
}

// Session is the scope of one session of this server's workspace.
func (c *Client) Session(id string) hostapi.Scope {
	return hostapi.Scope{WorkspaceID: c.handshake.Workspace.WorkspaceID, SessionID: id}
}

// Capability reports what the handshake said about one capability. A name the server did not report
// is neither supported nor usable.
func (c *Client) Capability(name string) hostapi.CapabilityStatus {
	for _, cs := range c.handshake.Capabilities {
		if cs.Name == name {
			return cs
		}
	}
	return hostapi.CapabilityStatus{Name: name, Reason: "not reported by the server"}
}

func (c *Client) require(name string) error {
	status := c.Capability(name)
	if !status.Supported || !status.Available {
		return hostapi.NewError(hostapi.CodeNotSupported, "a required capability is not available")
	}
	if !status.Permitted {
		return hostapi.NewError(hostapi.CodePermissionDenied, "a required capability is not granted")
	}
	return nil
}

func (c *Client) requireCapability(name string) error {
	if _, minor, err := hostapi.ParseVersion(c.handshake.HostAPI); err != nil || minor < 1 {
		return hostapi.NewError(hostapi.CodeNotSupported, "this method requires Host API 1.1")
	}
	return c.require(name)
}

// call encodes req, sends it and decodes the response. Responses decode leniently: a newer server may
// add fields this client does not know, and they are ignored (requests, in contrast, are decoded
// strictly by the server).
func (c *Client) call(ctx context.Context, method string, req, resp any) error {
	raw, err := json.Marshal(req)
	if err != nil {
		return hostapi.NewError(hostapi.CodeInvalidArgument, "the request cannot be encoded")
	}
	out, err := c.t.Call(ctx, method, raw)
	if err != nil {
		return asHostError(err)
	}
	if resp == nil {
		return nil
	}
	if err := json.Unmarshal(out, resp); err != nil {
		return hostapi.NewError(hostapi.CodeInternal, "the response cannot be decoded")
	}
	return nil
}

func asHostError(err error) error {
	if e, ok := hostapi.AsError(err); ok {
		return e
	}
	if errors.Is(err, context.Canceled) {
		return hostapi.NewError(hostapi.CodeCancelled, "")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return hostapi.NewError(hostapi.CodeDeadlineExceeded, "")
	}
	return hostapi.NewError(hostapi.CodeUnavailable, "")
}

func callAs[Resp any](ctx context.Context, c *Client, method string, req any) (Resp, error) {
	var out Resp
	err := c.call(ctx, method, req, &out)
	return out, err
}

func (c *Client) DescribeWorkspace(ctx context.Context) (hostapi.WorkspaceView, error) {
	return callAs[hostapi.WorkspaceView](ctx, c, hostapi.MethodDescribeWorkspace, hostapi.DescribeWorkspaceRequest{Scope: c.Workspace()})
}

func (c *Client) CreateSession(ctx context.Context, req hostapi.CreateSessionRequest) (hostapi.SessionView, error) {
	return callAs[hostapi.SessionView](ctx, c, hostapi.MethodCreateSession, req)
}

func (c *Client) ListSessions(ctx context.Context, req hostapi.ListSessionsRequest) (hostapi.SessionPage, error) {
	return callAs[hostapi.SessionPage](ctx, c, hostapi.MethodListSessions, req)
}

func (c *Client) GetSession(ctx context.Context, sessionID string) (hostapi.SessionView, error) {
	return callAs[hostapi.SessionView](ctx, c, hostapi.MethodGetSession, hostapi.GetSessionRequest{Scope: c.Session(sessionID)})
}

func (c *Client) Messages(ctx context.Context, req hostapi.MessagesRequest) (hostapi.MessagePage, error) {
	return callAs[hostapi.MessagePage](ctx, c, hostapi.MethodSessionMessages, req)
}

func (c *Client) UpdateSessionUI(ctx context.Context, req hostapi.UpdateSessionUIRequest) (hostapi.SessionView, error) {
	return callAs[hostapi.SessionView](ctx, c, hostapi.MethodUpdateSessionUI, req)
}

func (c *Client) DeleteSession(ctx context.Context, req hostapi.DeleteSessionRequest) (hostapi.DeleteSessionResult, error) {
	if req.Expect != nil || len(req.RequiredCapabilities) > 0 {
		if _, minor, err := hostapi.ParseVersion(c.handshake.HostAPI); err != nil || minor < 3 {
			return hostapi.DeleteSessionResult{}, hostapi.NewError(hostapi.CodeNotSupported, "delete confirmation requires Host API 1.3")
		}
		if req.Expect != nil {
			if err := c.require(hostapi.CapSessionDeleteConfirm); err != nil {
				return hostapi.DeleteSessionResult{}, err
			}
		}
		for _, capability := range req.RequiredCapabilities {
			if err := c.require(capability); err != nil {
				return hostapi.DeleteSessionResult{}, err
			}
		}
	}
	return callAs[hostapi.DeleteSessionResult](ctx, c, hostapi.MethodDeleteSession, req)
}

// StartExecution starts a run. CommandNamespace defaults to the handshake's. A failure whose Retry is
// RetryAfterReconcile means the run may exist: read CommandReceipt with the same id, never start again
// under a new id to find out.
func (c *Client) StartExecution(ctx context.Context, req hostapi.StartExecutionRequest) (hostapi.CommandReceipt, error) {
	if req.CommandNamespace == "" {
		req.CommandNamespace = c.handshake.CommandNamespace
	}
	for _, capability := range req.RequiredCapabilities {
		if err := c.require(capability); err != nil {
			return hostapi.CommandReceipt{}, err
		}
	}
	return callAs[hostapi.CommandReceipt](ctx, c, hostapi.MethodStartExecution, req)
}

func (c *Client) CommandReceipt(ctx context.Context, req hostapi.ReceiptRequest) (hostapi.CommandReceipt, error) {
	if req.CommandNamespace == "" {
		req.CommandNamespace = c.handshake.CommandNamespace
	}
	return callAs[hostapi.CommandReceipt](ctx, c, hostapi.MethodCommandReceipt, req)
}

func (c *Client) CancelExecution(ctx context.Context, req hostapi.CancelExecutionRequest) (hostapi.CancelExecutionResult, error) {
	return callAs[hostapi.CancelExecutionResult](ctx, c, hostapi.MethodCancelExecution, req)
}

func (c *Client) GetExecution(ctx context.Context, sessionID string) (hostapi.RunView, error) {
	return callAs[hostapi.RunView](ctx, c, hostapi.MethodGetExecution, hostapi.GetExecutionRequest{Scope: c.Session(sessionID)})
}

func (c *Client) ListJobs(ctx context.Context, req hostapi.ListJobsRequest) (hostapi.JobPage, error) {
	return callAs[hostapi.JobPage](ctx, c, hostapi.MethodListJobs, req)
}

func (c *Client) GetJob(ctx context.Context, req hostapi.JobRequest) (hostapi.JobView, error) {
	return callAs[hostapi.JobView](ctx, c, hostapi.MethodGetJob, req)
}

func (c *Client) JobOutput(ctx context.Context, req hostapi.JobRequest) (hostapi.JobOutputView, error) {
	return callAs[hostapi.JobOutputView](ctx, c, hostapi.MethodJobOutput, req)
}

func (c *Client) CancelJob(ctx context.Context, req hostapi.JobRequest) (hostapi.JobView, error) {
	return callAs[hostapi.JobView](ctx, c, hostapi.MethodCancelJob, req)
}

func (c *Client) TaskState(ctx context.Context, sessionID string) (hostapi.TaskStateView, error) {
	return callAs[hostapi.TaskStateView](ctx, c, hostapi.MethodTaskState, hostapi.TaskStateRequest{Scope: c.Session(sessionID)})
}

func (c *Client) QueryEvents(ctx context.Context, req hostapi.QueryEventsRequest) (hostapi.EventPage, error) {
	return callAs[hostapi.EventPage](ctx, c, hostapi.MethodQueryEvents, req)
}

func (c *Client) ToolCapabilities(ctx context.Context, req hostapi.ToolCapabilitiesRequest) (hostapi.ToolCapabilityList, error) {
	return callAs[hostapi.ToolCapabilityList](ctx, c, hostapi.MethodToolCapabilities, req)
}

func (c *Client) ReadFile(ctx context.Context, req hostapi.ReadFileRequest) (hostapi.FileView, error) {
	return callAs[hostapi.FileView](ctx, c, hostapi.MethodReadFile, req)
}

func (c *Client) CheckApproval(ctx context.Context) (hostapi.CheckApprovalView, error) {
	return callAs[hostapi.CheckApprovalView](ctx, c, hostapi.MethodCheckApproval, hostapi.CheckApprovalRequest{Scope: c.Workspace()})
}

func (c *Client) ApproveChecks(ctx context.Context, req hostapi.ApproveChecksRequest) (hostapi.CheckApprovalView, error) {
	return callAs[hostapi.CheckApprovalView](ctx, c, hostapi.MethodApproveChecks, req)
}

func (c *Client) Plugins(ctx context.Context) (hostapi.PluginCatalogView, error) {
	return callAs[hostapi.PluginCatalogView](ctx, c, hostapi.MethodPlugins, hostapi.PluginsRequest{Scope: c.Workspace()})
}

func (c *Client) SubagentTree(ctx context.Context, sessionID string) (hostapi.SubagentTree, error) {
	return callAs[hostapi.SubagentTree](ctx, c, hostapi.MethodSubagentTree, hostapi.SubagentTreeRequest{Scope: c.Session(sessionID)})
}

// Subscription is an open live event stream.
type Subscription struct {
	s hostapi.Stream
}

// SubscribeEvents opens Scope.SessionID's live stream. Subscribe before querying history, then feed
// both into one Tracker: the stream alone is never complete.
func (c *Client) SubscribeEvents(ctx context.Context, req hostapi.SubscribeEventsRequest) (*Subscription, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "the request cannot be encoded")
	}
	s, err := c.t.Stream(ctx, hostapi.MethodSubscribeEvents, raw)
	if err != nil {
		return nil, asHostError(err)
	}
	return &Subscription{s: s}, nil
}

// Next returns the next stream item.
func (s *Subscription) Next(ctx context.Context) (hostapi.StreamItem, error) {
	raw, err := s.s.Recv(ctx)
	if err != nil {
		return hostapi.StreamItem{}, asHostError(err)
	}
	var item hostapi.StreamItem
	if err := json.Unmarshal(raw, &item); err != nil {
		return hostapi.StreamItem{}, hostapi.NewError(hostapi.CodeInternal, "the stream item cannot be decoded")
	}
	return item, nil
}

// Close ends the subscription.
func (s *Subscription) Close() error { return s.s.Close() }
