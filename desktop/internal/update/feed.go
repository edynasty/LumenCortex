// Package update checks signed Desktop releases. It owns no workspace or Core state.
package update

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"

	"golang.org/x/mod/semver"
)

const (
	releasesURL = "https://api.github.com/repos/edynasty/LumenCortex/releases?per_page=50"
	maxArchive  = 1 << 30
)

// Only these codes cross the WebView boundary, never paths, server text or URLs.
var (
	errNetwork     = errors.New("network")
	errManifest    = errors.New("manifest")
	errSignature   = errors.New("signature")
	errUnsupported = errors.New("unsupported")
)

type feed struct {
	index string
	key   ed25519.PublicKey
	arch  string
	// Only tests set this to the exact httptest listener; redirects use the same policy.
	loopback string
}

// The public key is pinned at build time. Nothing from a release, the UI or a
// workspace can supply a new key. No key is safer than trusting the first download.
func productionFeed(publicKey string) feed {
	key, err := base64.StdEncoding.Strict().DecodeString(publicKey)
	if err != nil {
		key = nil
	}
	return feed{index: releasesURL, key: key, arch: runtime.GOARCH}
}

func (f feed) allowed(u *url.URL) bool {
	if u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && u.Host == f.loopback && net.ParseIP(u.Hostname()).IsLoopback())
}

func (f feed) get(ctx context.Context, src string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil || !f.allowed(req.URL) {
		return nil, errManifest
	}
	req.Header.Set("User-Agent", "LumenCortex-Desktop-Update")
	client := http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 || !f.allowed(req.URL) {
			return errManifest
		}
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		return nil, errNetwork
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, errNetwork
	}
	return res, nil
}

func (f feed) readJSON(ctx context.Context, src string, limit int64, dest any) error {
	res, err := f.get(ctx, src)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return errNetwork
	}
	if int64(len(body)) > limit || len(body) == 0 || json.Unmarshal(body, dest) != nil {
		return errManifest
	}
	return nil
}

// x/mod accepts abbreviated v1 and v1.2; releases must spell all three components.
func validVersion(v string) bool {
	core, _, _ := strings.Cut(v, "+")
	core, _, _ = strings.Cut(core, "-")
	return len(v) <= 128 && strings.Count(core, ".") == 2 && semver.IsValid("v"+v)
}

type githubRelease struct {
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

// A release manifest also describes the DMG, source revision and toolchain. Only
// the signed update descriptor is authoritative here, including the notes and URL.
type signedUpdate struct {
	Payload   string `json:"update"`
	Signature string `json:"updateSignature"`
}

type descriptor struct {
	Version  string `json:"version"`
	Platform string `json:"platform"`
	URL      string `json:"url"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	Notes    string `json:"notes"`
}

type release struct {
	descriptor
	signedUpdate
	digest [32]byte
}

func (f feed) verify(s signedUpdate) error {
	sig, err := base64.StdEncoding.Strict().DecodeString(s.Signature)
	if err != nil || len(f.key) != ed25519.PublicKeySize || s.Payload == "" || !ed25519.Verify(f.key, []byte(s.Payload), sig) {
		return errSignature
	}
	return nil
}

func (f feed) parse(s signedUpdate, version string) (*release, error) {
	if err := f.verify(s); err != nil {
		return nil, err
	}
	r := &release{signedUpdate: s}
	if json.Unmarshal([]byte(s.Payload), &r.descriptor) != nil || !validVersion(r.Version) || r.Version != version || len(r.Notes) > 8192 || r.Size <= 0 || r.Size > maxArchive {
		return nil, errManifest
	}
	if r.Platform != "darwin-universal" && (f.arch != "arm64" || r.Platform != "darwin-arm64") {
		return nil, errUnsupported
	}
	u, err := url.Parse(r.URL)
	if err != nil || !f.allowed(u) || len(r.SHA256) != 64 {
		return nil, errManifest
	}
	if _, err := hex.Decode(r.digest[:], []byte(r.SHA256)); err != nil {
		return nil, errManifest
	}
	return r, nil
}

func (f feed) latest(ctx context.Context, current string) (*release, error) {
	if !validVersion(current) {
		return nil, errManifest
	}
	var releases []githubRelease
	if err := f.readJSON(ctx, f.index, 4<<20, &releases); err != nil {
		return nil, err
	}
	if releases == nil {
		return nil, errManifest
	}
	best, src := current, ""
	for _, gh := range releases {
		v, ok := strings.CutPrefix(gh.Tag, "desktop/v")
		if !ok || gh.Draft || gh.Prerelease || !validVersion(v) || semver.Prerelease("v"+v) != "" || semver.Compare("v"+v, "v"+best) <= 0 {
			continue
		}
		best, src = v, ""
		for _, asset := range gh.Assets {
			if asset.Name == "manifest.json" {
				src = asset.URL
				break
			}
		}
	}
	if best == current {
		return nil, nil
	}
	if src == "" {
		return nil, errManifest
	}
	var s signedUpdate
	if err := f.readJSON(ctx, src, 256<<10, &s); err != nil {
		return nil, err
	}
	return f.parse(s, best)
}
