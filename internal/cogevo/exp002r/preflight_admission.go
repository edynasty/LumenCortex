package exp002r

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"
)

// PreflightBinding binds the authorization to independently reviewed operating
// limits. Currency is USD pico-dollars. These are reservations, not charges.
type PreflightBinding struct {
	ExecutableSHA256     string   `json:"executable_sha256"`
	CandidateCommit      string   `json:"candidate_commit"`
	CandidateTree        string   `json:"candidate_tree"`
	ChannelID            string   `json:"channel_id"`
	TLSSPKISHA256        string   `json:"tls_spki_sha256"`
	CostEvidenceSHA256   string   `json:"cost_evidence_sha256"`
	PromptTokenCaps      [2]int64 `json:"prompt_token_caps"`
	RequestCostCapsPicos [2]int64 `json:"request_cost_caps_picos"`
	TotalCostCapPicos    int64    `json:"total_cost_cap_picos"`
}

var preflightBindingKeys = []string{"executable_sha256", "candidate_commit", "candidate_tree", "channel_id", "tls_spki_sha256",
	"cost_evidence_sha256", "prompt_token_caps", "request_cost_caps_picos", "total_cost_cap_picos"}

// preflightAdmission comes from the trusted control plane, never an operator
// CLI flag or the authorization itself. The shipped CLI has no real admission
// source; a separately reviewed integration is required to provide one.
type preflightAdmission struct {
	binding             PreflightBinding
	authorizationSHA256 string
	root                string
	write               func(string, []byte) error // nil uses the durable exclusive writer
}

var (
	ErrPreflightExternalGate          = errors.New("PREFLIGHT_LOCKED_NO_TRUSTED_ROUTE_OR_COST_ADMISSION")
	ErrPreflightAuthorizationConsumed = errors.New("PREFLIGHT_AUTHORIZATION_ALREADY_CLAIMED")
	preflightGitOID                   = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

var preflightExecutableSHA256 = sync.OnceValues(func() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
})

func validPreflightBinding(b PreflightBinding) bool {
	for _, s := range []string{b.ExecutableSHA256, b.TLSSPKISHA256, b.CostEvidenceSHA256} {
		if !preflightSHAPattern.MatchString(s) {
			return false
		}
	}
	for _, s := range []string{b.CandidateCommit, b.CandidateTree} {
		if !preflightGitOID.MatchString(s) {
			return false
		}
	}
	total, ok := checkedAdd(b.RequestCostCapsPicos[0], b.RequestCostCapsPicos[1])
	return preflightAuthIDPattern.MatchString(b.ChannelID) && b.PromptTokenCaps[0] > 0 && b.PromptTokenCaps[1] > 0 &&
		b.RequestCostCapsPicos[0] > 0 && b.RequestCostCapsPicos[1] > 0 && ok && total <= b.TotalCostCapPicos
}

func (d *preflightAdmission) check(cfg ProviderPreflightConfig, a *ProviderPreflightAuthorization) error {
	if d == nil {
		return ErrPreflightExternalGate
	}
	u, err := url.Parse(cfg.Endpoint)
	if err != nil {
		return ErrPreflightExternalGate
	}
	port, err := strconv.Atoi(u.Port())
	// The only execution path in this candidate is a hermetic test listener.
	// No CLI override can enable this path, including via the local gateway.
	if err != nil || u.Scheme != "https" || port < 1 || port > 65535 || strconv.Itoa(port) != u.Port() || port == LocalGatewayPort || !isPreflightLoopback(u.Hostname()) {
		return ErrPreflightExternalGate
	}
	raw, err := canonicalRecord(a)
	executable, executableErr := preflightExecutableSHA256()
	if err != nil || executableErr != nil || !validPreflightBinding(a.Binding) || a.Binding != d.binding || a.Binding.ExecutableSHA256 != executable ||
		sha256Hex(raw) != d.authorizationSHA256 || cfg.RouteIdentity.Mode != RouteIdentityHeaderEquals || cfg.RouteIdentity.Expected != a.Binding.ChannelID {
		return ErrPreflightAuthorizationMismatch
	}
	if !filepath.IsAbs(d.root) {
		return ErrPreflightExternalGate
	}
	info, err := os.Lstat(d.root)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return ErrPreflightExternalGate
	}
	return nil
}

func isPreflightLoopback(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (d *preflightAdmission) pin(cs tls.ConnectionState) error {
	if len(cs.PeerCertificates) == 0 || sha256Hex(cs.PeerCertificates[0].RawSubjectPublicKeyInfo) != d.binding.TLSSPKISHA256 {
		return errors.New("preflight TLS identity mismatch")
	}
	return nil
}

// The directory is the permanent consumption marker even if its claim or
// journal is later lost. Failure after mkdir is never rolled back.
func (d *preflightAdmission) claim(a *ProviderPreflightAuthorization) (string, error) {
	dir := filepath.Join(d.root, sha256Hex([]byte(a.AuthorizationID)))
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", ErrPreflightAuthorizationConsumed
		}
		return "", err
	}
	if err := syncDir(d.root); err != nil {
		return "", err
	}
	err := d.record(dir, "claim", struct{ AuthorizationID, AuthorizationSHA256 string }{a.AuthorizationID, d.authorizationSHA256})
	return dir, err
}

func (d *preflightAdmission) record(dir, name string, value any) error {
	raw, err := canonicalRecord(value)
	if err != nil {
		return err
	}
	if d.write != nil {
		return d.write(filepath.Join(dir, name), raw)
	}
	return writeExclusiveRecord(filepath.Join(dir, name), raw)
}

type preflightReservation struct {
	RequestSHA256      string `json:"request_sha256"`
	PromptTokenCap     int64  `json:"prompt_token_cap"`
	CompletionTokenCap int64  `json:"completion_token_cap"`
	ReservedCostPicos  int64  `json:"reserved_cost_picos"`
}

type preflightSettlement struct {
	Status          string         `json:"status"`
	Check           string         `json:"check"`
	HTTPStatus      int            `json:"http_status"`
	ObservedUsage   *ProviderUsage `json:"observed_usage"`
	LockedCostPicos int64          `json:"locked_cost_picos"`
}

// A reservation without a durable result remains locked after process death.
func (r *PreflightRequestEvidence) account(b PreflightBinding, routeVerified bool) {
	r.ReservedCostPicos = b.RequestCostCapsPicos[r.Index-1]
	r.LockedCostPicos = r.ReservedCostPicos
	switch {
	case r.Check == "USAGE_EXCEEDS_RESERVATION" || r.Check == "REASONING_TOKENS_NONZERO":
		r.AccountingStatus = "contract_violation"
	case r.Usage == nil || !routeVerified || r.CredentialRedacted || r.TransportError != "" || r.Check == "MODEL_MISMATCH" || r.Check == "CONTENT_TYPE_NOT_JSON":
		r.AccountingStatus = "unconfirmed"
	default:
		r.AccountingStatus, r.LockedCostPicos = "usage_observed", 0
	}
}

func (d *preflightAdmission) reserve(dir string, a *ProviderPreflightAuthorization, now time.Time, index int, body []byte) error {
	expires, _ := time.Parse(time.RFC3339, a.ExpiresAt) // verified before claim
	if !now.Before(expires) {
		return ErrPreflightAuthorizationMismatch
	}
	return d.record(dir, fmt.Sprintf("%d-reserved", index), preflightReservation{sha256Hex(body), a.Binding.PromptTokenCaps[index-1], int64(a.MaxTokens), a.Binding.RequestCostCapsPicos[index-1]})
}

func (d *preflightAdmission) settle(dir string, r PreflightRequestEvidence) error {
	s := preflightSettlement{Status: r.AccountingStatus, Check: r.Check, HTTPStatus: r.HTTPStatus, ObservedUsage: r.Usage, LockedCostPicos: r.LockedCostPicos}
	return d.record(dir, fmt.Sprintf("%d-result", r.Index), s)
}
