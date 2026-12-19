package hostapi

import (
	"encoding/base64"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Host API 1.6 (CORE-P4-SubWP1): daemon-hosted PTY terminals and disk-synchronized language
// servers. T (terminal.attach.v1) and L (lsp.v1) are promoted placeholders; S, K and M are new.
// Every method is daemon-only: embedded transports report them unsupported and never serve them.
const (
	CapTerminalStart   = "terminal.start.v1"
	CapTerminalControl = "terminal.control.v1"
	CapLSPManage       = "lsp.manage.v1"
)

const (
	MethodTerminalList    = "terminal.list"
	MethodTerminalStart   = "terminal.start"
	MethodTerminalControl = "terminal.control"
	MethodTerminalWrite   = "terminal.write"
	MethodTerminalResize  = "terminal.resize"
	MethodTerminalClose   = "terminal.close"
	MethodTerminalOutput  = "terminal.output"
	MethodLSPStatus       = "lsp.status"
	MethodLSPStart        = "lsp.start"
	MethodLSPStop         = "lsp.stop"
	MethodLSPSyncDisk     = "lsp.syncDisk"
	MethodLSPDiagnostics  = "lsp.diagnostics"
	MethodLSPWatch        = "lsp.watch"
)

var v16Catalog = append(append([]Method{
	{MethodTerminalList, KindQuery, CapTerminalAttach, "TerminalListRequest", "TerminalListView", true, "1.6"},
	{MethodTerminalStart, KindCommand, CapTerminalStart, "TerminalStartRequest", "TerminalView", true, "1.6"},
	{MethodTerminalControl, KindCommand, CapTerminalControl, "TerminalControlRequest", "TerminalControlResult", true, "1.6"},
	{MethodTerminalWrite, KindCommand, CapTerminalControl, "TerminalWriteRequest", "TerminalWriteResult", true, "1.6"},
	{MethodTerminalResize, KindCommand, CapTerminalControl, "TerminalResizeRequest", "TerminalSizeResult", true, "1.6"},
	{MethodTerminalClose, KindCommand, CapTerminalControl, "TerminalCloseRequest", "TerminalCloseResult", true, "1.6"},
	{MethodTerminalOutput, KindStream, CapTerminalAttach, "TerminalOutputRequest", "TerminalOutputItem", true, "1.6"},
	{MethodLSPStatus, KindQuery, CapLSP, "LSPStatusRequest", "LSPStatusView", true, "1.6"},
	{MethodLSPStart, KindCommand, CapLSPManage, "LSPStartRequest", "LSPServerView", true, "1.6"},
	{MethodLSPStop, KindCommand, CapLSPManage, "LSPStopRequest", "LSPStopResult", true, "1.6"},
	{MethodLSPSyncDisk, KindCommand, CapLSPManage, "LSPSyncDiskRequest", "LSPSyncDiskResult", true, "1.6"},
	{MethodLSPDiagnostics, KindQuery, CapLSP, "LSPDiagnosticsRequest", "LSPDiagnosticsView", true, "1.6"},
	{MethodLSPWatch, KindStream, CapLSP, "LSPWatchRequest", "LSPWatchItem", true, "1.6"},
}, v16WP2Catalog...), v16WP3Catalog...)

// IsV16AddedCapability reports whether Host API 1.6 introduced name as a brand-new capability
// (the five promoted placeholders are not additions).
func IsV16AddedCapability(c string) bool {
	switch c {
	case CapTerminalStart, CapTerminalControl, CapLSPManage,
		CapDebugDAPControl, CapDebugDAPEvaluate, CapDebugDAPAdmin,
		CapAgentDebugRead, CapAgentDebugControl, CapAgentDebugStart,
		CapMCPLiveRead, CapMCPLiveManage, CapSessionImportRead, CapSessionImportWrite,
		CapNotebooksRead, CapNotebooksWrite, CapNotebooksExecute,
		CapEvalRead, CapEvalManage, CapEvalExecute, CapProcessesCensusRead:
		return true
	}
	return false
}

// IsV16ExplicitCapability reports whether name is any capability a 1.6 method conjunction requires
// beyond the pre-existing shared ones. Neither implicit grant policy opts clients in.
func IsV16ExplicitCapability(c string) bool {
	return IsV16AddedCapability(c) || LegacyV16Reason(c) != ""
}

// IsV16Method reports whether method belongs to the Host API 1.6 surface.
func IsV16Method(method string) bool {
	_, ok := v16Methods[method]
	return ok
}

var v16Methods = func() map[string]Method {
	out := make(map[string]Method, len(v16Catalog))
	for _, m := range v16Catalog {
		out[m.Name] = m
	}
	return out
}()

// V16RequiredCapabilities is the sole shared conjunction builder for the 1.6 surface: the catalog
// primary first, then the fixed row. Workspace scope defaults to required for existing
// callers; only methods which support a global form may omit workspace.describe.
func V16RequiredCapabilities(method string, session bool, workspace ...bool) []string {
	m, ok := v16Methods[method]
	if !ok {
		return nil
	}
	var caps []string
	switch method {
	case MethodTerminalList, MethodTerminalOutput:
		caps = []string{CapTerminalAttach}
	case MethodTerminalStart:
		caps = []string{CapTerminalStart, CapTerminalAttach, CapTerminalControl}
	case MethodTerminalControl, MethodTerminalWrite, MethodTerminalResize, MethodTerminalClose:
		caps = []string{CapTerminalControl, CapTerminalAttach}
	case MethodLSPStatus, MethodLSPWatch:
		caps = []string{CapLSP}
	case MethodLSPStart, MethodLSPStop:
		caps = []string{CapLSPManage, CapLSP}
	case MethodLSPSyncDisk:
		caps = []string{CapLSPManage, CapLSP, CapFilesRead}
	case MethodLSPDiagnostics:
		caps = []string{CapLSP, CapFilesRead}
	case MethodNotebooksRuntimes, MethodNotebooksKernels, MethodNotebooksResources, MethodNotebooksArtifactLive:
		caps = []string{CapNotebooksRead, CapEvalRead}
	case MethodNotebooksCreate, MethodNotebooksDelete, MethodNotebooksImport, MethodNotebooksCellAdd, MethodNotebooksCellUpdate, MethodNotebooksCellDelete, MethodNotebooksCellMove:
		caps = []string{CapNotebooksWrite, CapNotebooksRead}
	case MethodNotebooksCellRun, MethodNotebooksRun:
		caps = []string{CapNotebooksExecute, CapNotebooksRead, CapEvalExecute}
	case MethodNotebooksInterrupt:
		caps = []string{CapNotebooksExecute, CapNotebooksRead}
	case MethodNotebooksKernelControl:
		caps = []string{CapNotebooksExecute, CapNotebooksRead, CapEvalManage}
	case MethodEvalKernelCreate, MethodEvalKernelExecute, MethodEvalKernelInterrupt, MethodEvalKernelRestart, MethodEvalKernelLifecycle:
		caps = []string{m.Capability, CapEvalRead}
	case MethodNotebooksList, MethodNotebooksGet, MethodNotebooksExport, MethodNotebooksRuns, MethodNotebooksArtifactStored, MethodEvalConfig, MethodEvalKernelsList, MethodEvalKernelInspect, MethodProcessesCensus:
		caps = []string{m.Capability}
	default:
		caps = wp2Capabilities(m)
	}
	scoped := true
	switch method {
	case MethodDebugDAPDiscoverySet:
		scoped = false
	case MethodDebugDAPHost, MethodMCPConfigScopeGet, MethodMCPConfigRecordUpsert, MethodMCPConfigRecordDelete, MethodEvalConfig:
		scoped = len(workspace) == 0 || workspace[0] || session
	}
	if scoped {
		caps = append(caps, CapWorkspace)
	}
	caps = append(caps, CapDaemonDetach)
	if session {
		caps = append(caps, CapSessionsRead)
	}
	if m.Kind == KindCommand {
		caps = append(caps, CapReceiptsDurable, CapExecutionRead)
	}
	return caps
}

// ---- wire types ----

// TerminalRef identifies one terminal instance of one server instance at an exact generation.
type TerminalRef struct {
	ServerInstanceID string `json:"serverInstanceId"`
	TerminalID       string `json:"terminalId"`
	Generation       string `json:"generation"`
}

// LSPRef identifies one language server instance at an exact generation.
type LSPRef struct {
	ServerInstanceID string `json:"serverInstanceId"`
	Language         string `json:"language"`
	Generation       string `json:"generation"`
}

type TerminalListRequest struct {
	Scope        Scope        `json:"scope"`
	AttachmentID string       `json:"attachmentId"`
	Target       *TerminalRef `json:"target,omitempty"`
}

type TerminalStartRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Cols         int    `json:"cols"`
	Rows         int    `json:"rows"`
}

type TerminalControlRequest struct {
	Scope                        Scope       `json:"scope"`
	AttachmentID                 string      `json:"attachmentId"`
	Target                       TerminalRef `json:"target"`
	ObserverID                   string      `json:"observerId"`
	Action                       string      `json:"action"`
	ExpectedControllerGeneration string      `json:"expectedControllerGeneration"`
}

type TerminalWriteRequest struct {
	Scope                Scope       `json:"scope"`
	AttachmentID         string      `json:"attachmentId"`
	Target               TerminalRef `json:"target"`
	ObserverID           string      `json:"observerId"`
	ControllerGeneration string      `json:"controllerGeneration"`
	InputSequence        string      `json:"inputSequence"`
	DataBase64           string      `json:"dataBase64"`
}

type TerminalResizeRequest struct {
	Scope                Scope       `json:"scope"`
	AttachmentID         string      `json:"attachmentId"`
	Target               TerminalRef `json:"target"`
	ObserverID           string      `json:"observerId"`
	ControllerGeneration string      `json:"controllerGeneration"`
	Cols                 int         `json:"cols"`
	Rows                 int         `json:"rows"`
}

type TerminalCloseRequest struct {
	Scope                Scope       `json:"scope"`
	AttachmentID         string      `json:"attachmentId"`
	Target               TerminalRef `json:"target"`
	ObserverID           string      `json:"observerId"`
	ControllerGeneration string      `json:"controllerGeneration"`
}

type TerminalOutputRequest struct {
	Scope        Scope       `json:"scope"`
	AttachmentID string      `json:"attachmentId"`
	Target       TerminalRef `json:"target"`
	Offset       string      `json:"offset"`
}

type TerminalView struct {
	Target               TerminalRef `json:"target"`
	State                string      `json:"state"`
	CwdKind              string      `json:"cwdKind"`
	Cols                 int         `json:"cols"`
	Rows                 int         `json:"rows"`
	ControllerGeneration string      `json:"controllerGeneration"`
	Controlled           bool        `json:"controlled"`
	FirstOffset          string      `json:"firstOffset"`
	NextOffset           string      `json:"nextOffset"`
	ExitKnown            bool        `json:"exitKnown"`
	ExitCode             *int32      `json:"exitCode,omitempty"`
}

type TerminalListView struct {
	Items []TerminalView `json:"items"`
}

type TerminalControlResult struct {
	Target               TerminalRef `json:"target"`
	ControllerGeneration string      `json:"controllerGeneration"`
	Held                 bool        `json:"held"`
	NextInputSequence    string      `json:"nextInputSequence"`
}

type TerminalWriteResult struct {
	Target               TerminalRef `json:"target"`
	ControllerGeneration string      `json:"controllerGeneration"`
	InputSequence        string      `json:"inputSequence"`
	AcceptedBytes        int         `json:"acceptedBytes"`
}

type TerminalSizeResult struct {
	Target TerminalRef `json:"target"`
	Cols   int         `json:"cols"`
	Rows   int         `json:"rows"`
}

type TerminalCloseResult struct {
	Target    TerminalRef `json:"target"`
	State     string      `json:"state"`
	Reaped    bool        `json:"reaped"`
	ExitKnown bool        `json:"exitKnown"`
	ExitCode  *int32      `json:"exitCode,omitempty"`
}

type TerminalOutputItem struct {
	Kind       string      `json:"kind"`
	Target     TerminalRef `json:"target"`
	Offset     string      `json:"offset"`
	NextOffset string      `json:"nextOffset"`
	ObserverID string      `json:"observerId,omitempty"`
	DataBase64 string      `json:"dataBase64,omitempty"`
	State      string      `json:"state,omitempty"`
	ExitKnown  *bool       `json:"exitKnown,omitempty"`
	ExitCode   *int32      `json:"exitCode,omitempty"`
}

type LSPStatusRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type LSPStartRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Language     string `json:"language"`
}

type LSPStopRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Target       LSPRef `json:"target"`
}

type LSPSyncDiskRequest struct {
	Scope            Scope  `json:"scope"`
	AttachmentID     string `json:"attachmentId"`
	Target           LSPRef `json:"target"`
	Path             string `json:"path"`
	ExpectedRevision string `json:"expectedRevision"`
}

type LSPDiagnosticsRequest struct {
	Scope            Scope  `json:"scope"`
	AttachmentID     string `json:"attachmentId"`
	Language         string `json:"language"`
	Path             string `json:"path"`
	ExpectedRevision string `json:"expectedRevision,omitempty"`
	Cursor           string `json:"cursor,omitempty"`
	Limit            int    `json:"limit,omitempty"`
}

type LSPWatchRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Target       LSPRef `json:"target"`
}

type LSPServerView struct {
	Language   string     `json:"language"`
	Name       string     `json:"name"`
	State      string     `json:"state"`
	Ready      bool       `json:"ready"`
	Target     *LSPRef    `json:"target,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	Reason     string     `json:"reason,omitempty"`
}

type LSPStatusView struct {
	Items    []LSPServerView `json:"items"`
	Complete bool            `json:"complete"`
}

type LSPStopResult struct {
	Target  LSPRef `json:"target"`
	Stopped bool   `json:"stopped"`
}

type LSPSyncDiskResult struct {
	Target          LSPRef `json:"target"`
	Revision        string `json:"revision"`
	DocumentVersion string `json:"documentVersion"`
}

type LSPDiagnosticView struct {
	StartLine      int    `json:"startLine"`
	StartCharacter int    `json:"startCharacter"`
	EndLine        int    `json:"endLine"`
	EndCharacter   int    `json:"endCharacter"`
	Severity       int    `json:"severity,omitempty"`
	Code           string `json:"code,omitempty"`
	Source         string `json:"source,omitempty"`
	Message        string `json:"message"`
	Omitted        bool   `json:"omitted"`
}

type LSPDiagnosticsView struct {
	State             string              `json:"state"`
	Target            *LSPRef             `json:"target,omitempty"`
	Revision          string              `json:"revision"`
	PublishedRevision string              `json:"publishedRevision,omitempty"`
	Stale             bool                `json:"stale"`
	Diagnostics       []LSPDiagnosticView `json:"diagnostics"`
	Omitted           bool                `json:"omitted"`
	Complete          bool                `json:"complete"`
	NextCursor        string              `json:"nextCursor,omitempty"`
}

type LSPWatchItem struct {
	Kind     string         `json:"kind"`
	Target   LSPRef         `json:"target"`
	Sequence string         `json:"sequence"`
	Server   *LSPServerView `json:"server,omitempty"`
}

// ---- wire validation helpers (server-enforced; shared by host admission and tests) ----

// ValidP4ID reports whether value is a server identifier or pre-registered language key:
// non-empty UTF-8 of at most 128 bytes without control characters, whitespace or path separators.
func ValidP4ID(value string) bool {
	if value == "" || len(value) > 128 || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '/' || r == '\\' {
			return false
		}
		if r == 0x2028 || r == 0x2029 {
			return false
		}
	}
	return true
}

// ValidP4Dec reports whether value is a canonical unsigned decimal string: "0" or a non-zero-led
// sequence of ASCII digits within uint64.
func ValidP4Dec(value string) bool {
	if value == "" || len(value) > 20 {
		return false
	}
	if value[0] == '0' {
		return value == "0"
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	_, err := strconv.ParseUint(value, 10, 64)
	return err == nil
}

// ValidP4Pos is ValidP4Dec excluding zero.
func ValidP4Pos(value string) bool {
	return ValidP4Dec(value) && value != "0"
}

// ValidP4Digest reports whether value is a sha256 hex digest in canonical form.
func ValidP4Digest(value string) bool {
	if len(value) != len("sha256:")+64 || !strings.HasPrefix(value, "sha256:") {
		return false
	}
	for i := len("sha256:"); i < len(value); i++ {
		c := value[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// ValidP4RelativePath reports whether value is a canonical forward-slash relative path within
// 4096 bytes: no absolute, drive, UNC, backslash, NUL, "." or ".." segments.
func ValidP4RelativePath(value string) bool {
	if value == "" || len(value) > 4096 || !utf8.ValidString(value) {
		return false
	}
	if strings.HasPrefix(value, "/") || strings.ContainsRune(value, 0) || strings.ContainsRune(value, '\\') {
		return false
	}
	if len(value) >= 2 && value[1] == ':' {
		return false
	}
	for _, seg := range strings.Split(value, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// ValidP4Base64 reports strict RFC 4648 standard encoding with padding.
func ValidP4Base64(value string) bool {
	if value == "" {
		return false
	}
	if _, err := base64.StdEncoding.DecodeString(value); err != nil {
		return false
	}
	return base64.StdEncoding.EncodeToString(mustDecodeB64(value)) == value
}

func mustDecodeB64(value string) []byte {
	b, _ := base64.StdEncoding.DecodeString(value)
	return b
}

// ValidP4Cursor bounds the opaque paging cursor token.
func ValidP4Cursor(value string) bool {
	return len(value) <= 512 && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}
