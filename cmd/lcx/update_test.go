package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func TestUpdateOptions(t *testing.T) {
	for _, args := range []string{"--source --release", "--version v1.2.3 --source .", "--release --pull", "--restart-daemon --check", "--check --pull", "--version", "--version ../other", "--version 1.2.3", "--version v1.2.0-rc", "--not-a-flag", "--source a b"} {
		if _, err := parseUpdate(strings.Fields(args)); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
	for _, args := range []string{"--source --json --check", "--check --source dir --json", "--json --source dir --check"} {
		o, err := parseUpdate(strings.Fields(args))
		if err != nil || !o.check || !o.source || !o.json || o.release || strings.Contains(args, "dir") != (o.dir == "dir") {
			t.Errorf("%s: %+v, %v", args, o, err)
		}
	}
	if !newerRelease("0.10.0", "0.9.0-preview") || newerRelease("0.9.9", "0.10.0") || !newerRelease("1.0.0", "1.0.0-preview") || newerRelease("1.0.0", "1.0.0") {
		t.Fatal("incorrect release ordering")
	}
}

func testArchive(t *testing.T, isZip bool, member string, payload []byte, extra bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	if isZip {
		z := zip.NewWriter(&buf)
		f, err := z.Create(member)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(payload); err != nil {
			t.Fatal(err)
		}
		if extra {
			if _, err := z.Create("more"); err != nil {
				t.Fatal(err)
			}
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
	} else {
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		if err := tw.WriteHeader(&tar.Header{Name: member, Size: int64(len(payload)), Mode: 0755}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(payload); err != nil {
			t.Fatal(err)
		}
		if extra {
			if err := tw.WriteHeader(&tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/outside"}); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return buf.Bytes()
}

func TestUpdateArchiveIsolation(t *testing.T) {
	for _, isZip := range []bool{false, true} {
		name := "lcx"
		if isZip {
			name += ".exe"
		}
		for _, tc := range []struct {
			member       string
			extra, valid bool
		}{{name, false, true}, {"../" + name, false, false}, {"/" + name, false, false}, {name, true, false}, {"another", false, false}} {
			data := testArchive(t, isZip, tc.member, []byte("executable"), tc.extra)
			var out bytes.Buffer
			err := unpackCLI(bytes.NewReader(data), int64(len(data)), isZip, &out)
			if (err == nil) != tc.valid || tc.valid && out.String() != "executable" {
				t.Fatalf("zip=%v %+v: %v", isZip, tc, err)
			}
		}
	}
	line := strings.Repeat("4", 64) + "  lcx.tar.gz"
	for _, manifest := range []string{line + ".asc", line + "\n" + line, "bogus  lcx.tar.gz", strings.Repeat("4", 64) + "  path/lcx.tar.gz"} {
		if _, err := expectedDigest(manifest, "lcx.tar.gz"); err == nil {
			t.Errorf("accepted %q", manifest)
		}
	}
}

func testInstalledCLI(t *testing.T) buildInfo {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", root)
	t.Setenv("XDG_STATE_HOME", root)
	path := filepath.Join(root, "lcx")
	if err := os.WriteFile(path, []byte("previous"), 0755); err != nil {
		t.Fatal(err)
	}
	return buildInfo{Executable: path, Version: "0.9.0", Commit: strings.Repeat("a", 40)}
}

func assertUnchanged(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "previous" {
		t.Fatalf("old binary lost: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected staging artifacts: %v %v", entries, err)
	}
}

func TestUpdateReleaseAndAtomicFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("smoke executables are POSIX scripts; Windows ZIP is covered separately")
	}
	for _, mode := range []string{"latest", "pin", "read-only", "missing sums", "missing digest", "corrupt", "wrong product", "wrong version", "smoke error", "unavailable", "forbidden", "wrong tag", "desktop latest"} {
		t.Run(mode, func(t *testing.T) {
			b := testInstalledCLI(t)
			before, err := os.Open(b.Executable)
			if err != nil {
				t.Fatal(err)
			}
			defer before.Close()
			b.Version = "0.3.0"
			version := "0.4.0"
			if mode == "desktop latest" {
				version = "0.3.1"
			}
			name := fmt.Sprintf("lcx_%s_%s_%s.tar.gz", version, runtime.GOOS, runtime.GOARCH)
			dir := "/releases/download/v" + version + "/"
			payload := "#!/bin/sh\n[ \"$1\" = --version ] || exit 1\necho 'lcx " + version + " (0123456789, 2026-01-01T00:00:00Z)'\n"
			switch mode {
			case "wrong product":
				payload = "#!/bin/sh\necho another 0.10.0\n"
			case "wrong version":
				payload = "#!/bin/sh\necho lcx 0.9.1\n"
			case "smoke error":
				payload = "#!/bin/sh\nexit 9\n"
			}
			blob := testArchive(t, false, "lcx", []byte(payload), false)
			sums := fmt.Sprintf("%x  %s\n", sha256.Sum256(blob), name)
			if mode == "missing digest" {
				sums = ""
			}
			if mode == "corrupt" {
				blob = []byte("not an archive")
			}
			var downloads atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "" {
					t.Error("GitHub token escaped to a custom endpoint")
				}
				switch r.URL.Path {
				case "/releases/latest":
					if mode == "pin" {
						t.Error("ignored pinned tag")
					}
					tag := "v0.4.0"
					switch mode {
					case "forbidden":
						w.WriteHeader(403)
						return
					case "desktop latest":
						tag = "desktop%2Fv0.4.0"
					case "wrong tag":
						tag = "v0.4.0-rc"
					}
					http.Redirect(w, r, "/releases/tag/"+tag, 302)
				case "/releases.atom":
					io.WriteString(w, `<feed xmlns="http://www.w3.org/2005/Atom">
<entry><link href="/releases/tag/v0.4.0-rc"/></entry>
<entry><draft>true</draft><link href="/releases/tag/v9.0.0"/></entry>
<entry><link href="https://github.com/edynasty/LumenCortex/releases/tag/v0.3.1"/></entry>
<entry><link href="/releases/tag/v0.3.0"/></entry></feed>`)
				case dir + "SHA256SUMS", dir + name:
					if mode == "missing sums" || mode == "unavailable" && r.URL.Path == dir+name {
						http.NotFound(w, r)
						return
					}
					if r.Method == "HEAD" {
						return
					}
					downloads.Add(1)
					if r.URL.Path == dir+name {
						http.Redirect(w, r, "/cdn?signature=hidden", 302)
					} else {
						io.WriteString(w, sums)
					}
				case "/cdn":
					w.Write(blob)
				default:
					t.Errorf("unexpected path %q", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			t.Setenv("LCX_RELEASE_URL", server.URL)
			t.Setenv("GH_TOKEN", "fixture-only")
			o := updateOptions{check: mode == "read-only", release: mode == "unavailable" || mode == "missing sums"}
			if mode == "pin" {
				o.release, o.tag = true, "v0.4.0"
			}
			r, err := updateCLI(t.Context(), b, o)
			switch mode {
			case "latest", "pin", "desktop latest":
				if err != nil || r.Channel != "github-release" || !r.Updated || !r.Available || downloads.Load() != 2 {
					t.Fatalf("install: %+v %v", r, err)
				}
				old, err := io.ReadAll(before)
				if err != nil || string(old) != "previous" {
					t.Fatal("overwrote live inode")
				}
				now, err := os.Stat(b.Executable)
				if err != nil || now.Mode().Perm() != 0755 {
					t.Fatal("installed file is not executable")
				}
				got, err := os.ReadFile(b.Executable)
				if err != nil || string(got) != payload {
					t.Fatal("unexpected installed contents")
				}
			case "missing digest":
				if !errors.Is(err, errMissingDigest) || downloads.Load() != 1 {
					t.Fatalf("unverified asset: %v", err)
				}
				assertUnchanged(t, b.Executable)
			case "read-only":
				if err != nil || !r.Available || r.Updated || downloads.Load() != 0 {
					t.Fatalf("check: %+v %v", r, err)
				}
				assertUnchanged(t, b.Executable)
			default:
				if err == nil || r.Updated || mode == "corrupt" && !strings.Contains(err.Error(), "SHA-256 mismatch") {
					t.Fatalf("bad release: %+v %v", r, err)
				}
				assertUnchanged(t, b.Executable)
			}
		})
	}
}

func TestUpdateTokenAndRedirectBoundary(t *testing.T) {
	t.Setenv("LCX_RELEASE_URL", "")
	t.Setenv("GITHUB_TOKEN", "primary")
	t.Setenv("GH_TOKEN", "secondary")
	for _, base := range []string{"http://example.com", "https://user:pass@example.com", "https://example.com?key=secret", "http://127.0.0.1.evil.org"} {
		if _, err := githubReleases(base); err == nil {
			t.Errorf("accepted %s", base)
		}
	}
	c, err := githubReleases("")
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []int{403, 429} {
		c.http.Transport = releaseRoundTrip(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("Authorization") != "" || req.Header.Get("Referer") != "" {
				t.Error("credentials leaked")
			}
			resp := &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("secret body")), Request: req}
			switch req.URL.Host {
			case "github.com":
				resp.StatusCode = 302
				resp.Header.Set("Location", "https://objects.githubusercontent.com/asset?token=secret")
			case "objects.githubusercontent.com":
				resp.Header.Set("X-RateLimit-Remaining", "0")
			default:
				t.Fatalf("unexpected request to %s", req.URL.Host)
			}
			return resp, nil
		})
		_, err := c.get(t.Context(), "/releases/download/v0.4.0/SHA256SUMS", io.Discard, 100)
		if err == nil || !strings.Contains(err.Error(), "rate-limited by upstream proxy/host") || strings.Contains(err.Error(), "secret") {
			t.Fatalf("unsafe diagnostic: %v", err)
		}
	}
}

func TestUpdateNoPublicReleaseOrPlatform(t *testing.T) {
	b := testInstalledCLI(t)
	t.Chdir(t.TempDir())
	t.Setenv("LCX_RELEASE_URL", "http://invalid.invalid")
	dir := sourceFixture(t)
	for _, missing := range []string{"release", "SHA256SUMS", "archive"} {
		t.Run(missing, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/mirror/releases/latest" {
					loc := "/mirror/releases"
					if missing != "release" {
						loc += "/tag/v1.0.0"
					}
					http.Redirect(w, r, loc, 307)
				} else if missing != "archive" || !strings.HasSuffix(r.URL.Path, "/SHA256SUMS") {
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			o, err := parseUpdate([]string{"--check", "--release-url", server.URL + "/mirror/"})
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("LCX_SOURCE_DIR", dir)
			r, err := updateCLI(t.Context(), b, o)
			if err != nil || !strings.HasPrefix(r.Channel, "source:") {
				t.Fatalf("fallback: %+v %v", r, err)
			}
			installed := b
			installed.Commit = r.Target
			install := o
			install.check = false
			if got, err := updateCLI(t.Context(), installed, install); err != nil || got.Channel != r.Channel || got.Updated {
				t.Fatalf("install disagrees with check: %+v %v", got, err)
			}
			t.Setenv("LCX_SOURCE_DIR", "")
			if _, err := updateCLI(t.Context(), b, o); err == nil || missing == "release" && err.Error() != "no public lcx release published yet" {
				t.Fatalf("unexpected standalone result: %v", err)
			}
			assertUnchanged(t, b.Executable)
		})
	}
}

func TestUpdateCDNFailureIsNotMissingAsset(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cdn" {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/cdn?key=secret", 302)
	}))
	defer server.Close()
	client, err := githubReleases(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.get(t.Context(), "/releases/download/v0.4.0/SHA256SUMS", io.Discard, 100)
	if err == nil || errors.Is(err, errNoAsset) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("CDN failure: %v", err)
	}
}

type releaseRoundTrip func(*http.Request) (*http.Response, error)

func (f releaseRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestUpdateBundleAndInterruptedSwap(t *testing.T) {
	b := testInstalledCLI(t)
	bundle := filepath.Join(t.TempDir(), "Desktop.app", "Contents", "MacOS", "lcx")
	writeConfig(t, bundle, "intact")
	if runtime.GOOS != "windows" {
		link := filepath.Join(t.TempDir(), "lcx")
		if err := os.Symlink(bundle, link); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{bundle, link} {
			if _, err := updateCLI(t.Context(), buildInfo{Executable: path}, updateOptions{source: true}); err == nil || !strings.Contains(err.Error(), "Desktop app") {
				t.Fatalf("bundle guard: %v", err)
			}
		}
	}
	orig, err := os.Stat(b.Executable)
	if err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("interrupted build")
	err = installCLI(t.Context(), b.Executable, orig, "", func(path string) error {
		if filepath.Dir(path) != filepath.Dir(b.Executable) {
			t.Fatal("not staged beside target")
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("interruption: %v", err)
	}
	assertUnchanged(t, b.Executable)
}

func sourceFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	initCLIGitRepo(t, dir)
	writeConfig(t, filepath.Join(dir, "go.mod"), "module github.com/edynasty/LumenCortex\n\ngo 1.25.0\n")
	writeConfig(t, filepath.Join(dir, "cmd", "lcx", "main.go"), `package main
import ("fmt"; "os")
func main(){ if len(os.Args)!=2 || os.Args[1]!="--version" {os.Exit(2)}; fmt.Println("lcx 1.2.3") }
`)
	gitRun(t, dir, "add", "go.mod", "cmd/lcx/main.go")
	gitRun(t, dir, "commit", "-m", "source")
	return dir
}

func TestUpdateSourceFallbackCheckAndPull(t *testing.T) {
	b := testInstalledCLI(t)
	origin := sourceFixture(t)
	dir := filepath.Join(t.TempDir(), "local checkout")
	gitRun(t, origin, "clone", "--quiet", origin, dir)
	t.Setenv("LCX_SOURCE_DIR", dir)
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOSUMDB", "off")
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Redirect(w, r, "/releases", 302)
	}))
	defer api.Close()
	t.Setenv("LCX_RELEASE_URL", api.URL)
	first, err := updateCLI(t.Context(), b, updateOptions{check: true})
	if err != nil || !first.Available || first.Updated || !strings.HasPrefix(first.Channel, "source:") || calls.Load() != 1 {
		t.Fatalf("auto: %+v %v", first, err)
	}
	assertUnchanged(t, b.Executable)
	b.Commit = first.Target
	gitRun(t, origin, "commit", "--allow-empty", "-m", "next")
	t.Chdir(filepath.Join(dir, "cmd", "lcx"))
	t.Setenv("LCX_SOURCE_DIR", "")
	r, err := updateCLI(t.Context(), b, updateOptions{source: true, check: true})
	if err != nil || r.Available || r.Target != first.Target || calls.Load() != 1 {
		t.Fatalf("read-only in subdir: %+v %v", r, err)
	}
	assertUnchanged(t, b.Executable)
	var out bytes.Buffer
	if err := runUpdate(t.Context(), []string{"--source", dir, "--check", "--json"}, &out); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || r.Target != first.Target || r.Updated {
		t.Fatalf("bad check JSON: %v %s", err, out.String())
	}
	r, err = updateCLI(t.Context(), b, updateOptions{source: true, dir: dir, pull: true})
	if err != nil || !r.Updated || r.Target == first.Target || calls.Load() != 1 {
		t.Fatalf("source update: %+v %v", r, err)
	}
	info, err := buildinfo.ReadFile(b.Executable)
	if err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{}
	for _, p := range info.Settings {
		settings[p.Key] = p.Value
	}
	if info.Path != "github.com/edynasty/LumenCortex/cmd/lcx" || settings["vcs.revision"] != r.Target || settings["CGO_ENABLED"] != "1" {
		t.Fatalf("wrong build %s: %+v", info.Path, settings)
	}
}

func TestUpdateIgnoresInheritedCheckout(t *testing.T) {
	b := testInstalledCLI(t)
	origin, other := sourceFixture(t), sourceFixture(t)
	dir := filepath.Join(t.TempDir(), "selected")
	gitRun(t, origin, "clone", "--quiet", origin, dir)
	gitRun(t, origin, "commit", "--allow-empty", "-m", "new revision")
	want, err := exec.Command("git", "-C", origin, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(other, ".git")
	for key, value := range map[string]string{"GIT_DIR": foreign, "GIT_WORK_TREE": other, "GIT_COMMON_DIR": foreign, "GIT_INDEX_FILE": filepath.Join(foreign, "index"), "LCX_SOURCE_DIR": dir} {
		t.Setenv(key, value)
	}
	t.Setenv("GOPROXY", "off")
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	check, err := updateCLI(t.Context(), b, updateOptions{source: true, check: true})
	if err != nil || check.Channel != "source:"+canonical {
		t.Errorf("wrong checkout: %+v %v", check, err)
	}
	r, err := updateCLI(t.Context(), b, updateOptions{source: true, pull: true, dir: dir})
	if err != nil || !r.Updated || r.Target != strings.TrimSpace(string(want)) {
		t.Fatalf("pull and build: %+v %v", r, err)
	}
	info, err := buildinfo.ReadFile(b.Executable)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" && s.Value == r.Target {
			return
		}
	}
	t.Fatal("stamped another checkout's revision")
}

func TestUpdateCheckCannotRunGitFilters(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX filter")
	}
	b := testInstalledCLI(t)
	dir := sourceFixture(t)
	marker := filepath.Join(t.TempDir(), "filter-ran")
	t.Setenv("LCX_TEST_MARKER", marker)
	writeConfig(t, filepath.Join(dir, ".gitattributes"), "README.md filter=check\n")
	gitRun(t, dir, "config", "filter.check.clean", `printf bad > "$LCX_TEST_MARKER"; cat`)
	// Keep the indexed size ("base\n"): a size change lets Git return
	// dirty without reading the file or consulting the clean filter.
	writeConfig(t, filepath.Join(dir, "README.md"), "edit\n")
	r, err := updateCLI(t.Context(), b, updateOptions{source: true, dir: dir, check: true})
	if err != nil || !strings.HasSuffix(r.Target, "+dirty") {
		t.Fatalf("failed to observe dirty source: %+v %v", r, err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("--check ran a Git clean filter: %v", err)
	}
	assertUnchanged(t, b.Executable)
}

func TestReleaseGateChecksTriggerTag(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX release gate")
	}
	dir := sourceFixture(t)
	raw, err := os.ReadFile("../../scripts/release-check.sh")
	if err != nil {
		t.Fatal(err)
	}
	writeConfig(t, filepath.Join(dir, "scripts", "release-check.sh"), string(raw))
	writeConfig(t, filepath.Join(dir, "runtime", "engine.go"), "package runtime\nconst GoRuntimePreviewVersion = \"1.2.3-preview\"\n")
	gitRun(t, dir, "add", "runtime", "scripts")
	gitRun(t, dir, "commit", "-m", "preview")
	gitRun(t, dir, "tag", "-a", "v1.2.3", "-m", "expected")
	gitRun(t, dir, "tag", "v1.2.4")
	for _, tag := range []string{"v1.2.3", "v1.2.4"} {
		cmd := exec.Command("bash", "scripts/release-check.sh", "--mode", "release", "--skip-tests")
		cmd.Dir = dir
		cmd.Env = append(cmd.Environ(), "GITHUB_REF_TYPE=tag", "GITHUB_REF_NAME="+tag)
		out, err := cmd.CombinedOutput()
		if (err == nil) != (tag == "v1.2.3") || !bytes.Contains(out, []byte(tag)) {
			t.Errorf("release gate for %s: %v %s", tag, err, out)
		}
	}
}

func TestUpdateRejectedSources(t *testing.T) {
	b := testInstalledCLI(t)
	dir := sourceFixture(t)
	for _, mod := range []string{"module github.com/edynasty/LumenCortex/desktop\n", "// module github.com/edynasty/LumenCortex\nmodule example.com/not-core\n"} {
		writeConfig(t, filepath.Join(dir, "go.mod"), mod)
		if _, err := updateCLI(t.Context(), b, updateOptions{source: true, dir: dir, check: true}); err == nil {
			t.Fatalf("accepted unrelated module %q", mod)
		}
	}
	gitRun(t, dir, "restore", "go.mod")
	writeConfig(t, filepath.Join(dir, "cmd", "lcx", "main.go"), "invalid Go")
	b.Commit = ""
	if r, err := updateCLI(t.Context(), b, updateOptions{source: true, dir: dir}); err == nil || r.Updated {
		t.Fatal("failed build installed")
	}
	assertUnchanged(t, b.Executable)
}
