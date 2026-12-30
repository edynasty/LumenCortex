//go:build darwin || linux

package appswap

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func makeBundle(t *testing.T, path, version string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(path, "Contents/MacOS"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, bin := range []string{mainBinary, companion} {
		if err := os.WriteFile(filepath.Join(path, bin), []byte(version), 0755); err != nil {
			t.Fatal(err)
		}
	}
}

func bundles(t *testing.T) (string, string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stage, err := os.MkdirTemp(dir, ".lcx-update-")
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, bundle)
	makeBundle(t, target, "old")
	makeBundle(t, filepath.Join(stage, bundle), "new")
	return target, stage
}

func prepared(t *testing.T) *plan {
	t.Helper()
	target, stage := bundles(t)
	p, err := prepare(target, stage, filepath.Join(target, mainBinary))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	return p
}

func requireVersion(t *testing.T, path, want string) {
	t.Helper()
	for _, bin := range []string{mainBinary, companion} {
		data, err := os.ReadFile(filepath.Join(path, bin))
		if err != nil || string(data) != want {
			t.Fatalf("%s/%s = %q, %v; want %s", path, bin, data, err, want)
		}
	}
}

func TestBundleSwap(t *testing.T) {
	for _, failure := range []string{"success", "exchange", "launch", "timeout", "rollback"} {
		t.Run(failure, func(t *testing.T) {
			p := prepared(t)
			old, err := os.Stat(filepath.Join(p.target, mainBinary))
			if err != nil {
				t.Fatal(err)
			}
			backup := filepath.Join(p.stage, bundle)
			launched, reopened := false, false
			err = p.swap(func() error {
				if failure == "exchange" || (launched && failure == "rollback") {
					return os.ErrPermission
				}
				return p.exchange()
			}, func() error {
				launched = true
				requireVersion(t, p.target, "new")
				requireVersion(t, backup, "old")
				if failure == "launch" || failure == "rollback" {
					return errors.New("LaunchServices refused the update")
				}
				if failure == "timeout" {
					// open succeeded but no app reached DOM ready.
					return awaitStartup(func(string) error { return nil }, nil, time.Unix(0, 1))
				}
				return nil
			}, func() error {
				reopened = true
				requireVersion(t, p.target, "old")
				return nil
			})
			if failure == "rollback" {
				if !errors.Is(err, os.ErrPermission) || reopened || !launched {
					t.Fatalf("launched=%v reopened=%v err=%v", launched, reopened, err)
				}
				requireVersion(t, p.target, "new")
				requireVersion(t, backup, "old")
				return
			}
			success := failure == "success"
			if (err == nil) != success || reopened == success || launched != (failure != "exchange") {
				t.Fatalf("launched=%v reopened=%v err=%v", launched, reopened, err)
			}
			if failure == "timeout" && !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("wanted a startup timeout, got %v", err)
			}
			current, err := os.Stat(filepath.Join(p.target, mainBinary))
			if err != nil || os.SameFile(old, current) == success {
				t.Fatalf("wrong installed executable identity: %v", err)
			}
			if _, err := os.Lstat(p.stage); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("staging not cleaned: %v", err)
			}
		})
	}
}

func TestPreserveBackupAndUnrelatedReplacement(t *testing.T) {
	for _, when := range []string{"during exchange", "launch failed", "launch acknowledged"} {
		t.Run(when, func(t *testing.T) {
			p := prepared(t)
			replace := func() {
				if err := os.Rename(p.target, p.target+"-moved"); err != nil {
					t.Fatal(err)
				}
				makeBundle(t, p.target, "unrelated")
			}
			err := p.swap(func() error {
				if err := p.exchange(); err != nil {
					t.Fatal(err)
				}
				if when == "during exchange" {
					replace()
				}
				return nil
			}, func() error {
				if when == "during exchange" {
					t.Fatal("launched an unrelated replacement")
				}
				replace()
				if when == "launch failed" {
					return errors.New("startup failed")
				}
				return nil
			}, func() error {
				t.Fatal("must not relaunch an unrelated replacement")
				return nil
			})
			if err == nil {
				t.Fatal("update reported success after replacement")
			}
			requireVersion(t, p.target, "unrelated")
			requireVersion(t, filepath.Join(p.stage, bundle), "old")
		})
	}
}

func TestSwapRejectsStageSubstitution(t *testing.T) {
	p := prepared(t)
	if err := os.Rename(p.stage, p.stage+"-moved"); err != nil {
		t.Fatal(err)
	}
	makeBundle(t, filepath.Join(p.stage, bundle), "unrelated")
	restarted := false
	err := p.swap(p.exchange, func() error {
		t.Fatal("must not start an unverified replacement")
		return nil
	}, func() error { restarted = true; return nil })
	if err == nil || !restarted {
		t.Fatalf("restart=%v err=%v", restarted, err)
	}
	requireVersion(t, p.target, "old")
	requireVersion(t, filepath.Join(p.stage, bundle), "unrelated")
}

func TestSwapRefusesChangedBackup(t *testing.T) {
	p := prepared(t)
	backup := filepath.Join(p.stage, bundle)
	err := p.swap(p.exchange, func() error {
		if err := os.Rename(backup, backup+"-moved"); err != nil {
			t.Fatal(err)
		}
		makeBundle(t, backup, "unrelated")
		return errors.New("startup failed")
	}, func() error {
		t.Fatal("reopened a substitute backup")
		return nil
	})
	if err == nil {
		t.Fatal("reported success despite a changed backup")
	}
	requireVersion(t, p.target, "new")
	requireVersion(t, backup, "unrelated")
	requireVersion(t, backup+"-moved", "old")
}

func TestRejectUntrustedUpdatePaths(t *testing.T) {
	for _, kind := range []string{"wrong executable", "non-sibling", "relative", "traversal", "public stage", "extra entry", "stage symlink", "bundle symlink", "binary symlink", "installed symlink"} {
		t.Run(kind, func(t *testing.T) {
			target, stage := bundles(t)
			exe := filepath.Join(target, mainBinary)
			link := func(path string) {
				t.Helper()
				if err := os.Rename(path, path+"-real"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path+"-real", path); err != nil {
					t.Fatal(err)
				}
			}
			switch kind {
			case "wrong executable":
				exe = filepath.Join(stage, bundle, mainBinary)
			case "non-sibling":
				_, stage = bundles(t)
			case "relative":
				target = bundle
			case "traversal":
				stage += "/../" + filepath.Base(stage)
			case "public stage":
				if err := os.Chmod(stage, 0755); err != nil {
					t.Fatal(err)
				}
			case "extra entry":
				if err := os.Mkdir(filepath.Join(stage, "unrelated"), 0700); err != nil {
					t.Fatal(err)
				}
			case "stage symlink":
				link(stage)
			case "bundle symlink":
				link(filepath.Join(stage, bundle))
			case "binary symlink":
				link(filepath.Join(stage, bundle, companion))
			case "installed symlink":
				link(target)
			}
			if p, err := prepare(target, stage, exe); err == nil {
				p.close()
				t.Fatal("unsafe handoff accepted")
			}
		})
	}
	for _, args := range [][]string{{helperArg, "/Applications"}, {startupArg, "../outside"}, {startupArg, "lcx-ready-1/../../x"}} {
		if handled, code := Handle(args); !handled || code == 0 {
			t.Fatalf("unsafe arguments %v: handled=%v, code=%d", args, handled, code)
		}
	}
}

func TestDOMReadyHandshake(t *testing.T) {
	for _, valid := range []bool{true, false} {
		var endpoint string
		var client net.Conn
		err := awaitStartup(func(name string) error {
			endpoint = socketPath(name)
			var err error
			client, err = net.DialTimeout("unix", endpoint, time.Second)
			if err != nil {
				return err
			}
			defer func() { startup = nil }()
			startup = client
			if valid {
				Acknowledge()
			} else {
				_, err = client.Write([]byte{'?'})
			}
			return err
		}, func(*net.UnixConn) error { return nil }, time.Now().Add(3*time.Second))
		if client == nil {
			t.Fatal(err)
		}
		reply := receive(client, time.Now().Add(time.Second))
		client.Close()
		if (err == nil) != valid || (reply == nil) != valid {
			t.Fatalf("valid=%v helper error=%v client error=%v", valid, err, reply)
		}
		if _, err := os.Stat(filepath.Dir(endpoint)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("left startup socket directory behind: %v", err)
		}
	}
}
