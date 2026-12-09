//go:build linux || darwin

package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestD5OwnedStagingKillBoundaries22(t *testing.T) {
	const tag = "LC_TEST_STAGE22_WINDOW"
	const path = "LC_TEST_STAGE22_PATH"
	ctx := context.Background()
	c := rootTestCap()
	if phase := os.Getenv(tag); phase != "" {
		j := rootTestOpen(t, os.Getenv(path))
		switch phase {
		case "before-reservation":
		case "after-record-before-temp":
			x, e := j.open(ctx)
			if e != nil {
				t.Fatal(e)
			}
			_, a, e := x.r.slot(c.Workspace, c.ID, true)
			if e != nil {
				t.Fatal(e)
			}
			_, e = x.r.prepareWrite(a, c.Kind, c.owner(x.r.inc, a[2].(string)), c.TrustInc, c.TrustEpoch, chash([]byte("owned-stage")), 11)
			if e != nil {
				t.Fatal(e)
			}
			if e = x.save(); e != nil {
				t.Fatal(e)
			}
		case "partial-temp", "fully-staged", "settled":
			s, e := j.begin(ctx, c, json.RawMessage(`[{"name":"owned-read"}]`))
			if e != nil {
				t.Fatal(e)
			}
			if phase == "partial-temp" {
				if e = s.stage.StageBytes(s.image[:len(s.image)/2], MaxCatalogBytes); e != nil {
					t.Fatal(e)
				}
			} else {
				if e = s.stagePayload(ctx); e != nil {
					t.Fatal(e)
				}
			}
			if phase == "settled" {
				if e = s.finish(ctx, c); e != nil {
					t.Fatal(e)
				}
			}
		default:
			t.Fatal(phase)
		}
		fmt.Fprintln(os.Stdout, "owned-boundary")
		bufio.NewReader(os.Stdin).ReadByte()
		return
	}
	for _, phase := range []string{"before-reservation", "after-record-before-temp", "partial-temp", "fully-staged", "settled"} {
		t.Run(phase, func(t *testing.T) {
			base, j := rootFixtureV2(t)
			cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(cctx, os.Args[0], "-test.run=^TestD5OwnedStagingKillBoundaries22$")
			cmd.Env = append(os.Environ(), tag+"="+phase, path+"="+base)
			in, e := cmd.StdinPipe()
			if e != nil {
				t.Fatal(e)
			}
			defer in.Close()
			out, e := cmd.StdoutPipe()
			if e != nil {
				t.Fatal(e)
			}
			cmd.Stderr = os.Stderr
			if e = cmd.Start(); e != nil {
				t.Fatal(e)
			}
			defer func() {
				if cmd.ProcessState == nil {
					cmd.Process.Kill()
					cmd.Wait()
				}
			}()
			line, e := bufio.NewReader(out).ReadString('\n')
			if e != nil || line != "owned-boundary\n" {
				t.Fatal(line, e)
			}
			if e = cmd.Process.Kill(); e != nil {
				t.Fatal(e)
			}
			var ee *exec.ExitError
			if e = cmd.Wait(); !errors.As(e, &ee) || ee.ExitCode() != -1 {
				t.Fatal(e)
			}
			for range 8 {
				if _, e := j.recoverOne(ctx, time.Now().Add(2*time.Second)); e != nil {
					t.Fatal(e)
				}
			}
			x, e := j.open(ctx)
			if e != nil {
				t.Fatal(e)
			}
			defer x.lock.Close()
			for _, v := range x.r.slots {
				if v == nil {
					continue
				}
				s := v.([]any)
				if s[5] != nil || s[8] != nil {
					t.Fatal("process-held reservation survived stationary full pass")
				}
			}
			files, e := filepath.Glob(filepath.Join(base, "v2", c.Workspace[:16], ".stage-*"))
			if e != nil || len(files) != 0 {
				t.Fatal(files, e)
			}
			_, er := os.Stat(filepath.Join(base, positiveRel(c.Workspace, c.ID)))
			if phase == "settled" && er != nil || phase != "settled" && !os.IsNotExist(er) {
				t.Fatal("unexpected positive", phase, er)
			}
		})
	}
}
