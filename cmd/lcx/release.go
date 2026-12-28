package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	defaultReleaseURL = "https://github.com/edynasty/LumenCortex"
	maxArchive        = 128 << 20
	maxExecutable     = 256 << 20
)

var stableTag = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// Compare numeric components, not lexicographic tags (0.10 > 0.9). The
// project's preview builds precede the stable release of the same version.
func newerRelease(next, current string) bool {
	base, _, preview := strings.Cut(strings.TrimPrefix(current, "v"), "-")
	if !stableTag.MatchString("v" + base) {
		return false
	}
	parts := strings.Split(base, ".")
	for i, n := range strings.Split(next, ".") {
		if len(n) != len(parts[i]) {
			return len(n) > len(parts[i])
		}
		if n != parts[i] {
			return n > parts[i]
		}
	}
	return preview
}

type releaseClient struct {
	base *url.URL
	http *http.Client
}

func githubReleases(base string) (releaseClient, error) {
	if base == "" {
		base = os.Getenv("LCX_RELEASE_URL")
	}
	if base == "" {
		base = defaultReleaseURL
	}
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(base, "?#") || u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")) {
		return releaseClient{}, errors.New("invalid release URL: use HTTPS or a loopback fixture without credentials, query or fragment")
	}
	return releaseClient{base: u, http: &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 8 || req.URL.User != nil || req.URL.Scheme != "https" && !(u.Scheme == "http" && req.URL.Scheme == "http" && req.URL.Host == u.Host) {
			return errors.New("unsafe release redirect")
		}
		req.Header.Del("Authorization")
		req.Header.Del("Referer") // previous hop may contain a signed URL
		return nil
	}}}, nil
}

var errNoAsset = errors.New("lcx release asset not found (HTTP 404)")

// Never include signed redirect URLs, response bodies or untrusted headers in errors.
func (c releaseClient) request(ctx context.Context, method, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base.String()+path, nil)
	if err != nil {
		return nil, errors.New("invalid release request")
	}
	client := c.http
	if path == "/releases/latest" {
		client = &http.Client{Timeout: client.Timeout, Transport: client.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("release request failed; check network, TLS and mirror settings")
	}
	code := resp.StatusCode
	if path == "/releases/latest" && (code == 302 || code == 303 || code == 307 || code == 308) || path != "/releases/latest" && code == 200 {
		return resp, nil
	}
	resp.Body.Close()
	// A 404 from a signed CDN hop is a delivery failure, not permission
	// to build local source. Response is set on redirected requests.
	if code == 404 && resp.Request.Response == nil && strings.HasPrefix(path, "/releases/download/") {
		return nil, errNoAsset
	}
	if code == 429 || code == 403 && (resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "") {
		return nil, fmt.Errorf("release request: HTTP %d (rate-limited by upstream proxy/host)", code)
	}
	return nil, fmt.Errorf("unexpected release response: HTTP %d", code)
}

func (c releaseClient) get(ctx context.Context, path string, dst io.Writer, limit int64) (int64, error) {
	resp, err := c.request(ctx, http.MethodGet, path)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	n, err := io.Copy(dst, io.LimitReader(resp.Body, limit+1))
	if n > limit {
		return n, errors.New("release response exceeds size limit")
	}
	return n, err
}

func (c releaseClient) latest(ctx context.Context) (string, error) {
	resp, err := c.request(ctx, http.MethodGet, "/releases/latest")
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	loc, err := resp.Location()
	if err != nil || loc.User != nil || loc.Host != c.base.Host || loc.Scheme != c.base.Scheme {
		return "", errors.New("unexpected latest release redirect")
	}
	prefix := c.base.Path + "/releases"
	if strings.TrimSuffix(loc.Path, "/") == prefix {
		return "", nil
	}
	// URL.Path already decoded %2F in Desktop tags.
	tag, ok := strings.CutPrefix(loc.Path, prefix+"/tag/")
	if ok && stableTag.MatchString(tag) {
		return tag, nil
	}
	if !ok || !strings.HasPrefix(tag, "desktop/") {
		return "", errors.New("unexpected latest release tag")
	}
	var feed strings.Builder
	if _, err := c.get(ctx, "/releases.atom", &feed, 4<<20); err != nil {
		return "", err
	}
	var atom struct {
		XMLName xml.Name `xml:"feed"`
		Entries []struct {
			Draft      bool `xml:"draft"`
			Prerelease bool `xml:"prerelease"`
			Links      []struct {
				Href string `xml:"href,attr"`
			} `xml:"link"`
		} `xml:"entry"`
	}
	if xml.Unmarshal([]byte(feed.String()), &atom) != nil {
		return "", errors.New("invalid release Atom feed")
	}
	for _, entry := range atom.Entries {
		if entry.Draft || entry.Prerelease {
			continue
		}
		for _, link := range entry.Links {
			// Mirrors can preserve canonical links. Only use the tag, never the URL.
			u, err := url.Parse(link.Href)
			if err == nil {
				_, tag, ok := strings.Cut(u.Path, "/releases/tag/")
				if ok && stableTag.MatchString(tag) {
					return tag, nil
				}
			}
		}
	}
	return "", nil
}

type releaseFiles struct{ tag, name, dir string }

func (c releaseClient) find(ctx context.Context, tag string) (*releaseFiles, error) {
	if tag == "" {
		var err error
		tag, err = c.latest(ctx)
		if err != nil || tag == "" {
			return nil, err
		}
	}
	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	name := fmt.Sprintf("lcx_%s_%s_%s%s", tag[1:], runtime.GOOS, runtime.GOARCH, ext)
	return &releaseFiles{tag: tag, name: name, dir: "/releases/download/" + tag + "/"}, nil
}

var errUnpublished = errors.New("no public lcx release published yet")

func updateRelease(ctx context.Context, b buildInfo, o updateOptions, target string, original os.FileInfo) (updateResult, error) {
	var r updateResult
	client, err := githubReleases(o.releaseURL)
	if err != nil {
		return r, err
	}
	rel, err := client.find(ctx, o.tag)
	if err != nil {
		return r, err
	}
	if rel == nil {
		return r, errUnpublished
	}
	version := rel.tag[1:]
	r = updateResult{Channel: "github-release", Current: b.Version, Target: rel.tag,
		Available: newerRelease(version, b.Version) || o.tag != "" && version != b.Version}
	// For installs the real GETs double as existence checks. Otherwise only
	// request headers: not every tag ships a binary for every platform.
	if !o.check && r.Available {
		return r, installCLI(ctx, target, original, version, func(file string) error {
			return client.stage(ctx, rel, file)
		})
	}
	for _, name := range []string{"SHA256SUMS", rel.name} {
		resp, err := client.request(ctx, http.MethodHead, rel.dir+name)
		if err != nil {
			return updateResult{}, err
		}
		resp.Body.Close()
	}
	return r, nil
}

var errMissingDigest = errors.New("SHA256SUMS has no exact entry")

func expectedDigest(sums, name string) (string, error) {
	var digest string
	for line := range strings.SplitSeq(sums, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != name {
			continue
		}
		if _, err := hex.DecodeString(fields[0]); err != nil || len(fields[0]) != sha256.Size*2 || digest != "" {
			return "", fmt.Errorf("invalid or duplicate SHA256SUMS entry for %s", name)
		}
		digest = strings.ToLower(fields[0])
	}
	if digest == "" {
		return "", fmt.Errorf("%w for %s", errMissingDigest, name)
	}
	return digest, nil
}

func (c releaseClient) stage(ctx context.Context, r *releaseFiles, path string) error {
	var sums strings.Builder
	if _, err := c.get(ctx, r.dir+"SHA256SUMS", &sums, 1<<20); err != nil {
		return err
	}
	want, err := expectedDigest(sums.String(), r.name)
	if errors.Is(err, errMissingDigest) {
		// Unsupported platforms are omitted from the manifest. Confirm a
		// direct 404 before falling back; never install an unsigned asset.
		resp, probeErr := c.request(ctx, http.MethodHead, r.dir+r.name)
		if probeErr != nil {
			return probeErr
		}
		resp.Body.Close()
	}
	if err != nil {
		return err
	}
	archive, err := os.CreateTemp(filepath.Dir(path), ".lcx-archive-*")
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	digest := sha256.New()
	size, err := c.get(ctx, r.dir+r.name, io.MultiWriter(archive, digest), maxArchive)
	if err != nil {
		return err
	}
	if hex.EncodeToString(digest.Sum(nil)) != want {
		return fmt.Errorf("SHA-256 mismatch for %s", r.name)
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	return errors.Join(unpackCLI(archive, size, strings.HasSuffix(r.name, ".zip"), out), out.Close())
}

// The release format has exactly one regular file. Never construct a path
// from an archive member or honor its permissions, symlinks or hard links.
func unpackCLI(src io.ReaderAt, size int64, isZip bool, dst io.Writer) error {
	invalid := errors.New("expected one bounded regular lcx executable in the archive")
	if isZip {
		z, err := zip.NewReader(src, size)
		if err != nil {
			return err
		}
		if len(z.File) != 1 {
			return invalid
		}
		f := z.File[0]
		if f.Name != "lcx.exe" || !f.Mode().IsRegular() || f.UncompressedSize64 == 0 || f.UncompressedSize64 > maxExecutable {
			return invalid
		}
		data, err := f.Open()
		if err != nil {
			return err
		}
		defer data.Close()
		n, err := io.Copy(dst, io.LimitReader(data, maxExecutable+1))
		if err != nil {
			return err
		}
		if n != int64(f.UncompressedSize64) {
			return invalid
		}
		return nil
	}
	gz, err := gzip.NewReader(io.NewSectionReader(src, 0, size))
	if err != nil {
		return err
	}
	defer gz.Close()
	tarball := tar.NewReader(io.LimitReader(gz, maxExecutable+(1<<20)))
	h, err := tarball.Next()
	if err != nil {
		return err
	}
	if h.Name != "lcx" || h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > maxExecutable {
		return invalid
	}
	if _, err := io.CopyN(dst, tarball, h.Size); err != nil {
		return err
	}
	if _, err := tarball.Next(); err != io.EOF {
		return invalid
	}
	// Consume tar padding and check the gzip trailer, with a hard bound.
	if n, err := io.Copy(io.Discard, io.LimitReader(gz, 1<<20)); err != nil || n >= 1<<20 {
		return invalid
	}
	return nil
}
