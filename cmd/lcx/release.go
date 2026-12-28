package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	githubAPI     = "https://api.github.com"
	releasePath   = "/repos/edynasty/LumenCortex/releases"
	maxArchive    = 128 << 20
	maxExecutable = 256 << 20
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
	api, token string
	http       *http.Client
}

func githubReleases() (releaseClient, error) {
	base := strings.TrimRight(os.Getenv("LCX_GITHUB_API_URL"), "/")
	if base == "" {
		base = githubAPI
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")) {
		return releaseClient{}, errors.New("invalid GitHub API URL: use HTTPS or a loopback fixture")
	}
	c := releaseClient{api: base, http: &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 8 || req.URL.Scheme != "https" && req.URL.Host != u.Host {
			return errors.New("unsafe release redirect")
		}
		// GitHub returns signed, cross-origin asset redirects. No bearer
		// token is required at the storage origin, including subdomains.
		req.Header.Del("Authorization")
		return nil
	}}}
	if base == githubAPI {
		c.token = os.Getenv("GITHUB_TOKEN")
		if c.token == "" {
			c.token = os.Getenv("GH_TOKEN")
		}
	}
	return c, nil
}

var errNoRelease = errors.New("GitHub release not found")

// Only request asset IDs from the same repository. No metadata-supplied URL
// receives credentials. Keep error bodies and signed URLs out of diagnostics.
func (c releaseClient) get(ctx context.Context, path string, dst io.Writer, limit int64) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api+releasePath+path, nil)
	if err != nil {
		return 0, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if strings.HasPrefix(path, "/assets/") {
		req.Header.Set("Accept", "application/octet-stream")
	} else {
		req.Header.Set("Accept", "application/vnd.github+json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return 0, fmt.Errorf("GitHub release request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return 0, errNoRelease
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("GitHub release request: HTTP %d", resp.StatusCode)
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, limit+1))
	if n > limit {
		return n, errors.New("GitHub release response exceeds size limit")
	}
	return n, err
}

type githubRelease struct {
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name string `json:"name"`
		ID   int64  `json:"id"`
	} `json:"assets"`
}

type releaseFiles struct {
	tag, name     string
	archive, sums int64
}

func (c releaseClient) find(ctx context.Context, tag string) (*releaseFiles, error) {
	path := "/latest"
	if tag != "" {
		path = "/tags/" + tag
	}
	var body strings.Builder
	if _, err := c.get(ctx, path, &body, 4<<20); err != nil {
		if errors.Is(err, errNoRelease) {
			return nil, nil
		}
		return nil, err
	}
	var rel githubRelease
	if err := json.Unmarshal([]byte(body.String()), &rel); err != nil {
		return nil, fmt.Errorf("read release: %w", err)
	}
	if tag == "" && strings.HasPrefix(rel.Tag, "desktop/") {
		// Core and Desktop publish independently in the same repository.
		body.Reset()
		if _, err := c.get(ctx, "?per_page=100", &body, 8<<20); err != nil {
			return nil, err
		}
		var releases []githubRelease
		if err := json.Unmarshal([]byte(body.String()), &releases); err != nil {
			return nil, err
		}
		rel = githubRelease{}
		for _, r := range releases {
			if !r.Draft && !r.Prerelease && stableTag.MatchString(r.Tag) {
				rel = r
				break
			}
		}
		if rel.Tag == "" {
			return nil, nil
		}
	}
	if !stableTag.MatchString(rel.Tag) || tag != "" && rel.Tag != tag || rel.Draft || rel.Prerelease {
		return nil, errors.New("unexpected GitHub release tag or publication state")
	}
	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	r := &releaseFiles{tag: rel.Tag, name: fmt.Sprintf("lcx_%s_%s_%s%s", rel.Tag[1:], runtime.GOOS, runtime.GOARCH, ext)}
	for _, a := range rel.Assets {
		var id *int64
		switch a.Name {
		case r.name:
			id = &r.archive
		case "SHA256SUMS":
			id = &r.sums
		default:
			continue
		}
		if *id != 0 || a.ID <= 0 {
			return nil, fmt.Errorf("ambiguous or invalid release asset %q", a.Name)
		}
		*id = a.ID
	}
	if r.archive == 0 {
		return nil, nil
	}
	if r.sums == 0 {
		return nil, errors.New("release is missing SHA256SUMS")
	}
	return r, nil
}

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
		return "", fmt.Errorf("SHA256SUMS has no exact entry for %s", name)
	}
	return digest, nil
}

func (c releaseClient) stage(ctx context.Context, r *releaseFiles, path string) error {
	var sums strings.Builder
	if _, err := c.get(ctx, fmt.Sprintf("/assets/%d", r.sums), &sums, 1<<20); err != nil {
		return err
	}
	want, err := expectedDigest(sums.String(), r.name)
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
	size, err := c.get(ctx, fmt.Sprintf("/assets/%d", r.archive), io.MultiWriter(archive, digest), maxArchive)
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
