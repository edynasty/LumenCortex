package update

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func signed(t *testing.T, d descriptor, k ed25519.PrivateKey) signedUpdate {
	t.Helper()
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return signedUpdate{string(b), base64.StdEncoding.EncodeToString(ed25519.Sign(k, b))}
}

func TestSignedManifestPolicy(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := productionFeed(base64.StdEncoding.EncodeToString(pub))
	f.arch = "arm64"
	d := descriptor{Version: "1.3.0", Platform: "darwin-arm64", URL: "https://releases.example.org/application.zip", SHA256: strings.Repeat("0a", 32), Size: 500}
	s := signed(t, d, priv)
	if _, err := f.parse(s, d.Version); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []signedUpdate{{Payload: s.Payload}, {Payload: s.Payload + " ", Signature: s.Signature}, {s.Payload, "invalid"}} {
		if _, err := f.parse(bad, d.Version); !errors.Is(err, errSignature) {
			t.Fatalf("signature failure: %v", err)
		}
	}
	if _, err := (feed{}).parse(s, d.Version); !errors.Is(err, errSignature) {
		t.Fatal("accepted missing pin")
	}
	if _, err := f.parse(s, "1.3.1"); !errors.Is(err, errManifest) {
		t.Fatal("release tag mismatch")
	}
	for _, bad := range []string{"file:///tmp/app", "http://127.0.0.1/archive", "http://host/a", "https://a:b@host/a", "https:///archive", ""} {
		x := d
		x.URL = bad
		if _, err := f.parse(signed(t, x, priv), d.Version); !errors.Is(err, errManifest) {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, platform := range []string{"darwin-amd64", "linux-arm64", ""} {
		x := d
		x.Platform = platform
		if _, err := f.parse(signed(t, x, priv), d.Version); !errors.Is(err, errUnsupported) {
			t.Errorf("accepted %q", platform)
		}
	}
	f.arch = "amd64"
	if _, err := f.parse(s, d.Version); !errors.Is(err, errUnsupported) {
		t.Fatal("Intel accepted arm64")
	}
	d.Platform = "darwin-universal"
	d.SHA256 = strings.Repeat("x", 64)
	if _, err := f.parse(signed(t, d, priv), d.Version); !errors.Is(err, errManifest) {
		t.Fatal("malformed checksum accepted")
	}
}

func archiveData(t *testing.T, extra string, mode os.FileMode) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	add := func(name string, mode os.FileMode) {
		header := zip.FileHeader{Name: name}
		header.SetMode(mode)
		out, err := z.CreateHeader(&header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := out.Write([]byte("binary")); err != nil {
			t.Fatal(err)
		}
	}
	add(bundleName+"/Contents/MacOS/LumenCortex", 0755)
	add(bundleName+"/Contents/MacOS/lcx", 0755)
	add(bundleName+"/Contents/Info.plist", 0644)
	if extra != "" {
		add(extra, mode)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestArchiveConfinedToFreshBundle(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode os.FileMode
	}{
		{"../outside", 0644}, {"/tmp/bad", 0644}, {"Other.app/file", 0644}, {bundleName + "/../escape", 0644},
		{bundleName + "/link", os.ModeSymlink | 0777}, {bundleName + "/Contents/MacOS/lcx", 0755},
	} {
		data := archiveData(t, tc.name, tc.mode)
		if err := make(bundleFiles).extract(t.Context(), bytes.NewReader(data), int64(len(data)), t.TempDir()); err == nil {
			t.Errorf("accepted %q", tc.name)
		}
	}
}

type daemonFixture struct {
	active, drains, resumes int
	err                     error
}

func (d *daemonFixture) UpdateActivity(context.Context) (int, error) { return d.active, nil }
func (d *daemonFixture) DrainForUpdate(_ context.Context, progress func(int)) error {
	d.drains++
	progress(0)
	return d.err
}
func (d *daemonFixture) ResumeAfterUpdateFailure() { d.resumes++ }

type fixture struct {
	*Manager
	server *httptest.Server
	key    ed25519.PrivateKey
	doc    descriptor
	daemon *daemonFixture
	events chan State
	quit   chan struct{}
	checks atomic.Int32
}

func newFixture(t *testing.T, fault string) *fixture {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	archive := archiveData(t, "", 0)
	x := &fixture{key: key, daemon: &daemonFixture{}, events: make(chan State, 150), quit: make(chan struct{})}
	x.Manager = New("1.9.0", base64.StdEncoding.EncodeToString(pub), x.daemon, func(s State) { x.events <- s }, func() { close(x.quit) })
	x.target = filepath.Join(t.TempDir(), bundleName)
	if err := os.Mkdir(x.target, 0755); err != nil {
		t.Fatal(err)
	}
	x.stamp = filepath.Join(t.TempDir(), "stamp")
	x.cmd = func(_ context.Context, path string, args ...string) ([]byte, error) {
		switch path {
		case "/usr/bin/codesign":
			if fault == "codesign" || len(args) != 4 || strings.Join(args[:3], " ") != "--verify --deep --strict" || args[3] == x.target {
				return nil, errors.New("signing failure")
			}
		case "/usr/bin/plutil":
			switch args[1] {
			case "CFBundleIdentifier":
				if fault == "identifier" && !strings.HasPrefix(args[5], x.target) {
					return []byte("other.app"), nil
				}
				return []byte(bundleID + "\n"), nil
			case "CFBundleVersion", "CFBundleShortVersionString":
				return []byte("1.10.0"), nil
			case "CFBundleExecutable":
				return []byte("LumenCortex"), nil
			}
		case "/usr/bin/lipo":
			if strings.Join(args[1:], " ") != "-verify_arch arm64 x86_64" || fault == "arch" {
				return nil, errors.New("arch mismatch")
			}
		default:
			return nil, errors.New("unexpected command")
		}
		return nil, nil
	}
	x.launch = func(target, stage string) error {
		if fault == "launch" || target != x.target || x.daemon.drains != 1 || filepath.Dir(target) != filepath.Dir(stage) {
			return errors.New("bad handoff")
		}
		return os.RemoveAll(stage)
	}
	mux := http.NewServeMux()
	x.server = httptest.NewServer(mux)
	t.Cleanup(x.server.Close)
	t.Cleanup(x.Close)
	u, _ := url.Parse(x.server.URL)
	x.feed.index, x.feed.loopback, x.feed.arch = x.server.URL+"/releases", u.Host, "arm64"
	x.doc = descriptor{Version: "1.10.0", Platform: "darwin-universal", URL: x.server.URL + "/asset", SHA256: fmt.Sprintf("%x", sha256.Sum256(archive)), Size: int64(len(archive)), Notes: "Test change"}
	if fault == "checksum" {
		x.doc.SHA256 = strings.Repeat("0", 64)
	}
	s := signed(t, x.doc, key)
	if fault == "signature" {
		s.Signature = ""
	}
	mux.HandleFunc("/releases", func(w http.ResponseWriter, r *http.Request) {
		x.checks.Add(1)
		fmt.Fprintf(w, `[{"tag_name":"v99.0.0"},{"tag_name":"desktop/v2.0.0-beta.1"},{"tag_name":"desktop/v1.9.0"},{"tag_name":"desktop/v1.10.0","assets":[{"name":"manifest.json","browser_download_url":%q}]},{"tag_name":"desktop/v3.0.0","draft":true}]`, x.server.URL+"/manifest")
	})
	mux.HandleFunc("/manifest", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(s) })
	mux.HandleFunc("/asset", func(w http.ResponseWriter, r *http.Request) {
		if fault == "redirect" {
			http.Redirect(w, r, "http://example.invalid/file", http.StatusFound)
			return
		}
		if fault == "cancel" {
			w.Write(archive[:len(archive)/2])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		w.Write(archive)
	})
	return x
}

func (x *fixture) send(t *testing.T, action string) State {
	t.Helper()
	s, err := x.Action(action)
	if err != nil {
		t.Fatalf("%s in %s: %v", action, s.Phase, err)
	}
	return s
}
func (x *fixture) next(t *testing.T, phase string) State {
	t.Helper()
	select {
	case s := <-x.events:
		if s.Phase != phase {
			t.Fatalf("want %s got %+v", phase, s)
		}
		return s
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s: %+v", phase, x.State())
	}
	return State{}
}
func (x *fixture) ready(t *testing.T) {
	t.Helper()
	x.send(t, "check")
	x.next(t, "checking")
	x.next(t, "available")
	x.send(t, "download")
	x.next(t, "downloading")
	if s := x.next(t, "downloading"); s.Downloaded != s.Total || s.Total == 0 {
		t.Fatalf("lost progress: %+v", s)
	}
	x.next(t, "verifying")
	x.next(t, "ready")
}
func (x *fixture) clean(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(x.target))
	if err != nil || len(entries) != 1 || entries[0].Name() != bundleName {
		t.Fatalf("staging not clean: %v %v", entries, err)
	}
}

func TestReleaseSemVerAndThrottling(t *testing.T) {
	x := newFixture(t, "")
	for _, v := range []string{"1", "1.2", "01.2.3", "1.2.3-01", "v1.2.3", "1.2.3+"} {
		if _, err := x.feed.latest(t.Context(), v); err != errManifest {
			t.Errorf("invalid version %s: %v", v, err)
		}
	}
	for _, v := range []string{"1.10.0+other", "1.11.0", "2.0.0"} {
		if r, err := x.feed.latest(t.Context(), v); err != nil || r != nil {
			t.Fatalf("downgrade of %s: %v %v", v, r, err)
		}
	}
	if r, err := x.feed.latest(t.Context(), "1.10.0-rc.1"); err != nil || r == nil || r.Version != "1.10.0" {
		t.Fatal("release must supersede RC")
	}
	if err := os.WriteFile(x.stamp, nil, 0600); err != nil {
		t.Fatal(err)
	}
	before := x.checks.Load()
	x.automatic()
	if x.State().Phase != "idle" || x.checks.Load() != before {
		t.Fatal("ignored recent check")
	}
	x.send(t, "check")
	x.next(t, "checking")
	if s := x.next(t, "available"); s.Version != "1.10.0" || s.Notes != "Test change" || x.checks.Load() != before+1 {
		t.Fatalf("manual check: %+v", s)
	}
}

func TestStagingFailuresLeaveCurrentAppAlone(t *testing.T) {
	for fault, code := range map[string]string{"signature": "signature", "checksum": "checksum", "codesign": "bundle", "identifier": "bundle", "arch": "bundle", "redirect": "network", "permission": "permission"} {
		t.Run(fault, func(t *testing.T) {
			x := newFixture(t, fault)
			x.send(t, "check")
			x.next(t, "checking")
			if fault != "signature" {
				x.next(t, "available")
				if fault == "permission" {
					parent := filepath.Dir(x.target)
					if err := os.Chmod(parent, 0555); err != nil {
						t.Fatal(err)
					}
					defer os.Chmod(parent, 0755)
				}
				x.send(t, "download")
				x.next(t, "downloading")
				if fault != "permission" && fault != "redirect" {
					x.next(t, "downloading")
					x.next(t, "verifying")
				}
			}
			if s := x.next(t, "error"); s.Error != code || x.daemon.drains != 0 {
				t.Fatalf("unexpected failure %+v", s)
			}
			x.clean(t)
		})
	}
}

func TestDownloadCancellationAndSingleFlight(t *testing.T) {
	x := newFixture(t, "cancel")
	x.send(t, "check")
	x.next(t, "checking")
	x.next(t, "available")
	x.send(t, "download")
	x.next(t, "downloading")
	if p := x.next(t, "downloading"); p.Downloaded <= 0 || p.Downloaded >= p.Total {
		t.Fatal("no streaming progress")
	}
	for _, action := range []string{"check", "download", "install", "confirm"} {
		if _, err := x.Action(action); err == nil {
			t.Fatalf("allowed %s while downloading", action)
		}
	}
	x.send(t, "cancel")
	if s := x.next(t, "available"); s.Downloaded != 0 {
		t.Fatal("stale progress")
	}
	x.clean(t)
}

func TestChangedReadyBundleCannotBeInstalled(t *testing.T) {
	for _, fault := range []string{"replace", "remove", "add"} {
		t.Run(fault, func(t *testing.T) {
			x := newFixture(t, "")
			x.ready(t)
			path := filepath.Join(x.stage, bundleName, "Contents", "MacOS", "lcx")
			var err error
			switch fault {
			case "replace":
				err = os.WriteFile(path, []byte("edited"), 0755)
			case "remove":
				err = os.Remove(path)
			case "add":
				err = os.WriteFile(path+"-extra", []byte("extra"), 0755)
			}
			if err != nil {
				t.Fatal(err)
			}
			x.send(t, "install")
			x.next(t, "draining")
			if s := x.next(t, "error"); s.Error != "bundle" || !s.RefreshWorkspace || x.daemon.resumes != 1 {
				t.Fatalf("unexpected recovery state: %+v", s)
			}
			x.clean(t)
		})
	}
}

func TestInstallDrainAndLaunch(t *testing.T) {
	for _, fault := range []string{"success", "launch", "daemon", "quit"} {
		t.Run(fault, func(t *testing.T) {
			x := newFixture(t, fault)
			x.daemon.active = 2
			if fault == "daemon" {
				x.daemon.err = errors.New("busy")
			}
			x.ready(t)
			if fault == "quit" {
				x.Close()
				x.clean(t)
				return
			}
			x.send(t, "install")
			if s := x.next(t, "ready"); !s.NeedsConfirmation || s.Active != 2 || x.daemon.drains != 0 {
				t.Fatal("did not wait for confirmation")
			}
			if s := x.send(t, "cancel"); s.NeedsConfirmation || s.Phase != "ready" {
				t.Fatal("dismissed confirmation lost update")
			}
			x.send(t, "install")
			x.next(t, "ready")
			x.send(t, "confirm")
			if x.next(t, "draining").Active != 2 || x.next(t, "draining").Active != 0 {
				t.Fatal("missing drain progress")
			}
			if fault == "success" {
				x.next(t, "applying")
				select {
				case <-x.quit:
				case <-time.After(2 * time.Second):
					t.Fatal("failed to quit after handoff")
				}
			} else {
				s := x.next(t, "error")
				if fault == "launch" && (s.Error != "apply" || x.daemon.resumes != 1 || !s.RefreshWorkspace) || fault == "daemon" && (s.Error != "daemon" || s.RefreshWorkspace) {
					t.Fatalf("incorrect recovery: %+v", s)
				}
				select {
				case <-x.quit:
					t.Fatal("quit despite failed handoff")
				default:
				}
			}
			x.clean(t)
		})
	}
}
