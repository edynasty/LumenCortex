package exp002r

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	haikuApprovalSchema = "exp002r-haiku-preflight-approval-v1"
	haikuRiskAcceptance = "LOCAL_RESERVE_NOT_SUPPLIER_CAP"
	haikuStateDir       = ".lumen-exp002r-haiku-preflight"
	haikuKeyEnv         = "SUB2API_API_KEY"
	haikuResponseLimit  = 2 << 20
)

// The private control directory belongs to the trusted local Owner account,
// not an Agent workspace. This contract does not defend against its owner
// rewriting both the approval and all of the consumption records.
type haikuApproval struct {
	Schema                  string    `json:"schema"`
	AuthorizationID         string    `json:"authorization_id"`
	RiskAcceptance          string    `json:"risk_acceptance"`
	ExecutableSHA256        string    `json:"executable_sha256"`
	Endpoint                string    `json:"endpoint"`
	ExpectedResponseModel   string    `json:"expected_response_model"`
	IssuedAt                time.Time `json:"issued_at"`
	ExpiresAt               time.Time `json:"expires_at"`
	ReserveUSDCents         [2]int64  `json:"reserve_usd_cents"`
	BudgetUSDCents          int64     `json:"budget_usd_cents"`
	ObservedInputStopTokens [2]int64  `json:"observed_input_stop_tokens"`
}

type haikuPreflight struct {
	root   string
	now    func() time.Time
	key    func() string
	roots  *tls.Config // only loopback fixtures supply their own certificate roots
	record func(string, []byte) error
}

type haikuReceipt struct {
	RequestID        string               `json:"request_id"`
	ObservedAtUTC    time.Time            `json:"observed_at_utc"`
	HTTPStatus       int                  `json:"http_status,omitempty"`
	ReportedModel    string               `json:"reported_model,omitempty"`
	ResponseMetadata map[string]string    `json:"response_metadata,omitempty"`
	Usage            *HaikuPreflightUsage `json:"usage,omitempty"`
	UsageFaults      []string             `json:"usage_faults,omitempty"`
	ContentFaults    []string             `json:"content_faults,omitempty"`
	ActualCostStatus string               `json:"actual_cost_status"`
	Check            string               `json:"check"`
}

// DescribeHaikuPreflight reports the binary identity and fixed request profile
// without reading the approval, inspecting credentials or opening a socket.
func DescribeHaikuPreflight(w io.Writer) error {
	executable, err := preflightExecutableSHA256()
	if err != nil {
		return err
	}
	const example = "toolu_preflight_template"
	first, err := haikuRequest("")
	if err != nil {
		return err
	}
	second, err := haikuRequest(example)
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(struct {
		Model               string `json:"model"`
		ExecutableSHA256    string `json:"executable_sha256"`
		FirstSHA256         string `json:"first_sha256"`
		SecondExampleSHA256 string `json:"second_example_sha256"`
		SecondExampleToolID string `json:"second_example_tool_id"`
		FirstBytes          int    `json:"first_bytes"`
		SecondExampleBytes  int    `json:"second_example_bytes"`
	}{haikuPreflightModel, executable, sha256Hex(first), sha256Hex(second), example, len(first), len(second)})
}

// RunHaikuPreflight loads only the Owner's approval file at the OS account's
// home. The CLI provides no endpoint, credential-source, or state overrides.
func RunHaikuPreflight(ctx context.Context) (string, error) {
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) {
		return "", errors.New("PREFLIGHT_OS_HOME_UNAVAILABLE")
	}
	p := haikuPreflight{
		root: filepath.Join(account.HomeDir, haikuStateDir), now: time.Now,
		key: func() string { return os.Getenv(haikuKeyEnv) }, record: writeExclusiveRecord,
	}
	return p.run(ctx)
}

func (p haikuPreflight) loadApproval() (haikuApproval, []byte, error) {
	var a haikuApproval
	info, err := os.Lstat(p.root)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return a, nil, errors.New("PREFLIGHT_LOCKED_PRIVATE_STATE_REQUIRED")
	}
	path := filepath.Join(p.root, "approval.json")
	info, err = os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() > 4096 {
		return a, nil, errors.New("PREFLIGHT_LOCKED_OWNER_APPROVAL_REQUIRED")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return a, nil, errors.New("PREFLIGHT_APPROVAL_UNREADABLE")
	}
	obj, err := parseObject(b)
	if err != nil {
		return a, nil, errors.New("PREFLIGHT_APPROVAL_INVALID")
	}
	for _, name := range []string{"reserve_usd_cents", "observed_input_stop_tokens"} {
		var pair []json.RawMessage
		if json.Unmarshal(obj[name], &pair) != nil || len(pair) != 2 {
			return a, nil, errors.New("PREFLIGHT_APPROVAL_INVALID")
		}
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil {
		return a, nil, errors.New("PREFLIGHT_APPROVAL_INVALID")
	}
	bin, binErr := preflightExecutableSHA256()
	u, urlErr := url.Parse(a.Endpoint)
	total, ok := checkedAdd(a.ReserveUSDCents[0], a.ReserveUSDCents[1])
	now := p.now()
	if a.Schema != haikuApprovalSchema || a.RiskAcceptance != haikuRiskAcceptance ||
		!preflightAuthIDPattern.MatchString(a.AuthorizationID) || binErr != nil || a.ExecutableSHA256 != bin ||
		urlErr != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawPath != "" || u.Path != haikuPreflightRoute ||
		u.RawQuery != "" || u.ForceQuery || strings.Contains(a.Endpoint, "#") ||
		!haikuModelApproved(a.ExpectedResponseModel) ||
		a.IssuedAt.IsZero() || a.ExpiresAt.IsZero() || now.Before(a.IssuedAt) || !now.Before(a.ExpiresAt) || a.ExpiresAt.Sub(a.IssuedAt) > 24*time.Hour ||
		a.ReserveUSDCents[0] <= 0 || a.ReserveUSDCents[1] <= 0 || !ok || total > a.BudgetUSDCents ||
		a.ObservedInputStopTokens[0] <= 0 || a.ObservedInputStopTokens[1] <= 0 {
		return a, nil, errors.New("PREFLIGHT_APPROVAL_MISMATCH")
	}
	return a, b, nil
}

func (p haikuPreflight) save(dir, name string, v any) error {
	data, err := canonicalRecord(v)
	if err != nil {
		return err
	}
	return p.record(filepath.Join(dir, name+".json"), data)
}

func (p haikuPreflight) run(ctx context.Context) (dir string, err error) {
	a, raw, err := p.loadApproval()
	if err != nil {
		return "", err
	}
	claimDir := filepath.Join(p.root, sha256Hex([]byte(a.AuthorizationID)))
	if err := os.Mkdir(claimDir, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", ErrPreflightAuthorizationConsumed
		}
		return "", errors.New("PREFLIGHT_CLAIM_FAILED")
	}
	dir = claimDir
	if syncDir(p.root) != nil || p.save(dir, "claim", struct {
		Approval       haikuApproval `json:"approval"`
		ApprovalSHA256 string        `json:"approval_sha256"`
	}{a, sha256Hex(raw)}) != nil {
		return dir, errors.New("PREFLIGHT_CLAIM_NOT_DURABLE")
	}
	ctx, cancel := context.WithDeadline(ctx, a.ExpiresAt)
	defer cancel()
	// Once claimed, never resume this authorization. A reserve lacking a
	// result remains locked; every reserve awaits request-level reconciliation.
	defer func() {
		verdict, reason := "PROTOCOL_PASS", ""
		if err != nil {
			verdict, reason = "STOPPED", err.Error()
		}
		if p.save(dir, "terminal", struct {
			Verdict string `json:"verdict"`
			Reason  string `json:"reason,omitempty"`
		}{verdict, reason}) != nil {
			err = errors.New("PREFLIGHT_TERMINAL_NOT_DURABLE_INSPECT_JOURNAL")
		}
	}()
	key := p.key()
	if !haikuCredential.MatchString(key) {
		return dir, ErrPreflightCredentialUnavailable
	}
	var reserved int64
	var toolID string
	for slot, cents := range a.ReserveUSDCents {
		if ctx.Err() != nil {
			return dir, errors.New("PREFLIGHT_CANCELLED")
		}
		if !p.now().Before(a.ExpiresAt) {
			return dir, errors.New("PREFLIGHT_APPROVAL_EXPIRED")
		}
		if cents > a.BudgetUSDCents-reserved {
			return dir, errors.New("PREFLIGHT_LOCAL_BUDGET_EXHAUSTED")
		}
		body, err := haikuRequest(toolID)
		if err != nil {
			return dir, ErrPreflightRequestBytesRefused
		}
		id := fmt.Sprintf("exp002r-haiku-%s-%d", filepath.Base(dir)[:32], slot+1)
		prefix := fmt.Sprint(slot + 1)
		if p.save(dir, prefix+"-reserved", struct {
			RequestID       string    `json:"request_id"`
			BodySHA256      string    `json:"body_sha256"`
			InputBytes      int       `json:"input_bytes"`
			MaxOutputTokens int       `json:"max_output_tokens"`
			ReservedAtUTC   time.Time `json:"reserved_at_utc"`
			ReserveUSDCents int64     `json:"reserve_usd_cents"`
		}{id, sha256Hex(body), len(body), haikuPreflightMaxOutput, p.now().UTC(), cents}) != nil {
			return dir, errors.New("PREFLIGHT_RESERVATION_NOT_DURABLE")
		}
		reserved += cents
		// Journal fsync may outlast the approved window. Start no request after expiry.
		if !p.now().Before(a.ExpiresAt) {
			return dir, errors.New("PREFLIGHT_APPROVAL_EXPIRED")
		}
		result, next := p.request(ctx, a, key, id, slot, body)
		result.ObservedAtUTC = p.now().UTC()
		if p.save(dir, prefix+"-result", result) != nil {
			return dir, errors.New("PREFLIGHT_RESULT_NOT_DURABLE")
		}
		if result.Check != "OK" {
			return dir, errors.New(result.Check)
		}
		toolID = next
	}
	return dir, nil
}

var (
	haikuSafeMetadata = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	haikuCredential   = regexp.MustCompile(`^[!-~]+$`)
)

func (p haikuPreflight) request(ctx context.Context, a haikuApproval, key, id string, slot int, body []byte) (haikuReceipt, string) {
	r := haikuReceipt{RequestID: id, ActualCostStatus: "UNKNOWN_PENDING_RECONCILIATION", Check: "TRANSPORT_UNCONFIRMED"}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.Endpoint, bytes.NewReader(body))
	if err != nil {
		return r, ""
	}
	// One new HTTP/1.1 connection per logical request, no proxy, no redirects,
	// no pooled connection replay, and no request-body rewind hook.
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Anthropic-Version", "2023-06-01")
	req.Header.Set("X-Api-Key", key)
	req.Header.Set("X-Request-ID", id)
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if p.roots != nil {
		tlsConfig.RootCAs = p.roots.RootCAs
	}
	transport := &http.Transport{DisableKeepAlives: true, DisableCompression: true, TLSClientConfig: tlsConfig,
		TLSNextProto: make(map[string]func(string, *tls.Conn) http.RoundTripper)}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 120 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return r, ""
	}
	defer resp.Body.Close()
	r.HTTPStatus = resp.StatusCode
	for _, header := range []string{"Request-Id", "X-Request-Id", "X-Client-Request-Id", "X-Channel-Id", "X-Upstream-Model"} {
		values := resp.Header.Values(header)
		for _, value := range values {
			if strings.Contains(value, key) {
				r.Check = "RESPONSE_CREDENTIAL_REFLECTION"
				return r, ""
			}
		}
		if len(values) == 1 && haikuSafeMetadata.MatchString(values[0]) {
			if r.ResponseMetadata == nil {
				r.ResponseMetadata = make(map[string]string)
			}
			r.ResponseMetadata[header] = values[0]
		}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, haikuResponseLimit+1))
	if err != nil || len(raw) > haikuResponseLimit {
		return r, ""
	}
	if bytes.Contains(raw, []byte(key)) {
		r.Check = "RESPONSE_CREDENTIAL_REFLECTION"
		return r, ""
	}
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if media != "application/json" {
		r.Check = "RESPONSE_NOT_JSON"
		return r, ""
	}
	if resp.StatusCode != http.StatusOK {
		r.Usage = haikuUsage(raw)
		r.Check = "PROVIDER_HTTP_STOPPED"
		return r, ""
	}
	model, next, usage, check := haikuResponse(raw, slot+1, a.ExpectedResponseModel)
	if model == "" {
		// Keep safe reported IDs for diagnostics even when strict validation fails.
		if obj, err := parseObject(raw); err == nil {
			var reported string
			if json.Unmarshal(obj["model"], &reported) == nil && haikuSafeMetadata.MatchString(reported) {
				model = reported
			}
			if check == haikuCheckUsage {
				r.UsageFaults = haikuUsageStopDetails(obj)
			}
			if check == haikuCheckContent {
				r.ContentFaults = haikuContentStopDetails(obj)
			}
		}
	}
	if strings.Contains(model, key) || strings.Contains(next, key) {
		r.Check = "RESPONSE_CREDENTIAL_REFLECTION"
		return r, ""
	}
	r.ReportedModel, r.Usage, r.Check = model, usage, check
	if usage != nil && haikuUsageExceeds(usage, a.ObservedInputStopTokens[slot]) {
		r.Check = "USAGE_EXCEEDS_LOCAL_STOP"
	}
	if r.Check != "" {
		return r, ""
	}
	r.Check = "OK"
	return r, next
}

// Optional buckets missing on the wire remain nil. The sum is the known
// input lower bound; it is not a proof about unknown billing dimensions.
func haikuUsageExceeds(u *HaikuPreflightUsage, stop int64) bool {
	if u.Output != nil && *u.Output > haikuPreflightMaxOutput {
		return true
	}
	for _, n := range []*int64{u.Input, u.CacheRead, u.CacheWrite} {
		if n == nil {
			continue
		}
		if *n > stop {
			return true
		}
		stop -= *n
	}
	return false
}
