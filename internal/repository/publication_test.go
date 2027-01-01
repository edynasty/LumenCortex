//go:build darwin || linux

package repository

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

const publicationRef = "refs/lcx/delivery/goal_one"

func publicationFixture(t *testing.T) (*candidateRepo, *DeliveryLease) {
	t.Helper()
	r := candidateFixture(t)
	r.spec.GoalID = "goal_one"
	r.spec.Candidate.TargetBranch = r.git("symbolic-ref", "HEAD")
	l := r.delivery()
	if err := l.Initialize(t.Context(), r.spec.Candidate.TargetBranch, r.base.head); err != nil {
		t.Fatal(err)
	}
	return r, l
}

func (r *candidateRepo) delivery() *DeliveryLease {
	r.t.Helper()
	l, err := AcquireDelivery(r.t.Context(), r.dir, r.spec.GoalID, "incarnation")
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(l.Close)
	return l
}

func (r *candidateRepo) pinned(id, name, body string) CandidateTree {
	r.t.Helper()
	r.put(name, body)
	v, err := SealCandidateTree(r.t.Context(), r.witness(), id, 1700000000123)
	if err != nil {
		r.t.Fatal(err)
	}
	if err = PinCandidate(r.t.Context(), r.dir, id, v.CommitOID); err != nil {
		r.t.Fatal(err)
	}
	r.put(name, name)
	return v
}

func TestPublicationDirtyIsolationAndManagedHistory(t *testing.T) {
	ctx := t.Context()
	r, l := publicationFixture(t)
	a := r.pinned("one", "src/i.ts", "first")
	b := r.pinned("two", "src/[id].ts", "second")
	c := r.pinned("three", "src/d.ts", "third")
	for i := range 101 {
		r.put(fmt.Sprintf("dirty/%d", i), "owner data")
	}
	r.git("add", "dirty/0")
	r.put("src/i.ts", "unrelated")
	r.put(".gitattributes", "* merge=untrusted\n")
	index := filepath.Join(r.dir, ".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	base := r.base.head
	fast, err := l.Synthesize(ctx, base, a.CommitOID, r.spec, 1700000000000)
	if err != nil || fast != a {
		t.Fatalf("fast path = %+v %v", fast, err)
	}
	if got, err := l.Observe(ctx, base, a.CommitOID); err != nil || got != "unchanged" {
		t.Fatalf("not issued = %s %v", got, err)
	}
	if err = l.Publish(ctx, base, fast.CommitOID, func(start func() error) error { return start() }); err != nil {
		t.Fatal(err)
	}
	if err = l.Publish(ctx, base, b.CommitOID, func(start func() error) error { return start() }); err == nil {
		t.Fatal("obsolete expected-old accepted")
	}
	merged, err := l.Synthesize(ctx, a.CommitOID, b.CommitOID, r.spec, 1700000000000)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := l.Synthesize(ctx, a.CommitOID, b.CommitOID, r.spec, 1700000000000); err != nil || again != merged {
		t.Fatalf("unstable integration: %+v %v", again, err)
	}
	if r.git("show", "-s", "--format=%P", merged.CommitOID) != a.CommitOID+" "+b.CommitOID || r.git("show", merged.CommitOID+":src/i.ts") != "first" || r.git("show", merged.CommitOID+":src/[id].ts") != "second" {
		t.Fatal("wrong ordered parents or integration contents")
	}
	if err = l.Publish(ctx, a.CommitOID, merged.CommitOID, func(start func() error) error { return start() }); err != nil {
		t.Fatal(err)
	}
	l.Close()
	l = r.delivery()
	for _, q := range []struct{ old, next, want string }{
		{base, a.CommitOID, "applied"}, {a.CommitOID, merged.CommitOID, "applied"}, {base, c.CommitOID, "superseded_base"},
		{base, b.CommitOID, "applied"}, // contained via the integration's second parent
	} {
		if got, err := l.Observe(ctx, q.old, q.next); err != nil || got != q.want {
			t.Fatalf("want %s, got %s %v", q.want, got, err)
		}
	}
	if _, err := l.Synthesize(ctx, merged.CommitOID, b.CommitOID, r.spec, 1700000000000); !errors.Is(err, ErrNoChange) {
		t.Fatalf("repeated work advanced delivery: %v", err)
	}
	after, err := os.ReadFile(index)
	if err != nil || !bytes.Equal(before, after) || r.git("rev-parse", "HEAD") != base {
		t.Fatal("publication touched HEAD or index")
	}
	if raw, err := os.ReadFile(filepath.Join(r.dir, "src/i.ts")); err != nil || string(raw) != "unrelated" {
		t.Fatal("publication overwrote owner edits")
	}
	if got := r.git("status", "--porcelain", "--untracked-files=all"); strings.Count(got, "dirty/") != 101 {
		t.Fatal("lost dirty files")
	}
	publicationGitShim(t, "*' merge-base --is-ancestor '*) exit 128;;")
	if got, _ := l.Observe(ctx, base, c.CommitOID); got != "outcome_unknown" {
		t.Fatalf("ancestry probe failure became %s", got)
	}
}

func TestPublicationRefOwnershipAndFencing(t *testing.T) {
	ctx := t.Context()
	r, l := publicationFixture(t)
	v := r.pinned("one", "src/i.ts", "changed")
	if _, err := l.Synthesize(ctx, r.base.head, v.CommitOID, r.spec, 1700000000123); err != nil {
		t.Fatal(err)
	}
	if other, err := AcquireDelivery(ctx, r.dir, r.spec.GoalID, "replacement"); !errors.Is(err, ErrDeliveryBusy) {
		if other != nil {
			other.Close()
		}
		t.Fatalf("did not fence previous publisher: %v", err)
	}
	l.Close()
	fresh := r.delivery()
	if err := l.Publish(ctx, r.base.head, v.CommitOID, func(start func() error) error { return start() }); err == nil || r.git("rev-parse", publicationRef) != r.base.head {
		t.Fatal("stale publisher")
	}
	if got, err := fresh.Observe(ctx, r.base.head, v.CommitOID); err != nil || got != "unchanged" {
		t.Fatal(got, err)
	}
	// A user update replaying the previous reflog message is not managed.
	prior := r.git("reflog", "show", "-1", "--format=%gs", publicationRef)
	r.git("update-ref", "-m", prior, publicationRef, v.CommitOID)
	if got, _ := fresh.Observe(ctx, r.base.head, v.CommitOID); got != "outcome_unknown" {
		t.Fatalf("foreign ref arrival became %s", got)
	}
	r.git("update-ref", publicationRef, r.base.head)
	if got, _ := fresh.Observe(ctx, r.base.head, v.CommitOID); got != "outcome_unknown" {
		t.Fatalf("external ABA was classified as %s", got)
	}
	r.git("update-ref", "-d", publicationRef)
	if err := fresh.Initialize(ctx, r.spec.Candidate.TargetBranch, r.base.head); err == nil {
		t.Fatal("recreated lost ref")
	}
	if got, _ := fresh.Observe(ctx, r.base.head, v.CommitOID); got != "outcome_unknown" {
		t.Fatalf("lost ref became %s", got)
	}
}

func TestPublicationInheritedLockFencesOrphanGit(t *testing.T) {
	ctx := t.Context()
	r, l := publicationFixture(t)
	// Keep a real update-ref process alive on its transaction input after
	// releasing the daemon's file description, as on a process crash.
	cmd := l.refCommand(ctx, "update-ref", "--stdin")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	l.Close()
	other, acquireErr := AcquireDelivery(ctx, r.dir, r.spec.GoalID, "incarnation")
	if other != nil {
		other.Close()
	}
	input.Close()
	if err := cmd.Wait(); err != nil || !errors.Is(acquireErr, ErrDeliveryBusy) {
		t.Fatalf("Git exit = %v, takeover while alive = %v", err, acquireErr)
	}
	fresh := r.delivery()
	if oid, err := fresh.Current(ctx); err != nil || oid != r.base.head {
		t.Fatalf("takeover after exit: %s %v", oid, err)
	}
}

func TestPublicationRejectsImpostorsAndMissingObjects(t *testing.T) {
	ctx := t.Context()
	r, l := publicationFixture(t)
	v := r.pinned("one", "src/i.ts", "changed")
	if err := os.Remove(filepath.Join(r.dir, ".git", "objects", v.CommitOID[:2], v.CommitOID[2:])); err != nil {
		t.Fatal(err)
	}
	if got, _ := l.Observe(ctx, r.base.head, v.CommitOID); got != "outcome_unknown" {
		t.Fatalf("missing candidate treated as %s", got)
	}
	if other, err := AcquireDelivery(ctx, filepath.Join(r.dir, "src"), "other", "incarnation"); err == nil {
		other.Close()
		t.Fatal("accepted nested directory as repository root")
	}
	original := r.dir + "-moved"
	if err := os.Rename(r.dir, original); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(original) })
	r.put(".git", "gitdir: "+filepath.Join(original, ".git")+"\n")
	if _, err := l.Current(ctx); err == nil {
		t.Fatal("accepted replacement checkout")
	}
	l.Close()
	if fake, err := AcquireDelivery(ctx, r.dir, "other", "incarnation"); err == nil {
		fake.Close()
		t.Fatal("accepted forged gitdir backlink")
	}
}

func TestPublicationChecksDeltaAndContracts(t *testing.T) {
	ctx := t.Context()
	r, l := publicationFixture(t)
	a := r.pinned("one", "src/i.ts", "first")
	b := r.pinned("two", "src/d.ts", "second")
	conflict := r.pinned("three", "src/i.ts", "third")
	pinned := dispatch.PathPin{Path: "src/i.ts", BlobOID: r.git("rev-parse", "HEAD:src/i.ts")}
	s := r.spec
	s.Paths = []string{"src/d.ts"}
	if _, err := l.Synthesize(ctx, r.base.head, a.CommitOID, s, 1700000000000); err == nil {
		t.Fatal("out-of-scope fast path")
	}
	r.spec.Candidate.ProtectedPaths = []string{"src/i.ts"}
	if _, err := l.Synthesize(ctx, r.base.head, a.CommitOID, r.spec, 1700000000000); err == nil {
		t.Fatal("protected fast path")
	}
	r.spec.Candidate.ProtectedPaths = nil
	if _, err := l.Synthesize(ctx, r.base.head, a.CommitOID, r.spec, 1700000000000); err != nil {
		t.Fatal(err)
	}
	if err := l.Publish(ctx, r.base.head, a.CommitOID, func(start func() error) error { return start() }); err != nil {
		t.Fatal(err)
	}
	r.spec.Candidate.PinnedContracts = []dispatch.PathPin{pinned}
	if _, err := l.Synthesize(ctx, a.CommitOID, b.CommitOID, r.spec, 1700000000000); err == nil {
		t.Fatal("accepted drift outside the source delta")
	}
	r.spec.Candidate.PinnedContracts = nil
	if _, err := l.Synthesize(ctx, a.CommitOID, conflict.CommitOID, r.spec, 1700000000000); !errors.Is(err, ErrMergeConflict) {
		t.Fatalf("conflict = %v", err)
	}
	r.git("update-ref", "refs/lcx/dispatch/two", a.CommitOID)
	if _, err := l.Synthesize(ctx, a.CommitOID, b.CommitOID, r.spec, 1700000000000); err == nil {
		t.Fatal("accepted replaced source pin")
	}
}

func TestPublicationDeniesDriversAndOldGit(t *testing.T) {
	ctx := t.Context()
	r, l := publicationFixture(t)
	a := r.pinned("one", "src/i.ts", "first")
	b := r.pinned("two", "src/d.ts", "second")
	r.spec.Paths = []string{"."}
	r.spec.Candidate.AllowProtectedEditPaths = []string{".gitattributes"}
	r.put(".gitattributes", "*.ts merge=external\n")
	driver := r.seal()
	if err := PinCandidate(ctx, r.dir, "dispatch_one", driver.CommitOID); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(r.dir, ".gitattributes")); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Synthesize(ctx, r.base.head, a.CommitOID, r.spec, 1700000000000); err != nil {
		t.Fatal(err)
	}
	if err := l.Publish(ctx, r.base.head, a.CommitOID, func(start func() error) error { return start() }); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Synthesize(ctx, a.CommitOID, driver.CommitOID, r.spec, 1700000000000); err == nil {
		t.Fatal("accepted driver attributes")
	}
	marker := filepath.Join(t.TempDir(), "invoked")
	for _, key := range []string{"merge.external.driver", "filter.external.process"} {
		r.git("config", key, "touch '"+marker+"'")
		if _, err := l.Synthesize(ctx, a.CommitOID, b.CommitOID, r.spec, 1700000000000); err == nil {
			t.Fatal("accepted configured driver", key)
		}
		r.git("config", "--unset", key)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("executed driver")
	}
	publicationGitShim(t, "*' --version '*) echo 'git version 2.37.7'; exit 0;;")
	if _, err := l.Synthesize(ctx, a.CommitOID, b.CommitOID, r.spec, 1700000000000); err == nil {
		t.Fatal("merged with old Git")
	}
}

func publicationGitShim(t *testing.T, clause string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \" $* \" in " + clause + " esac\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestPublicationRetentionAndExplicitPush(t *testing.T) {
	ctx := t.Context()
	r, l := publicationFixture(t)
	v := r.pinned("one", "src/i.ts", "only in candidate")
	const candidate = "refs/lcx/dispatch/one"
	for _, p := range []struct {
		ref, oid string
		eligible bool
	}{{publicationRef, r.base.head, false}, {candidate, v.CommitOID, false}, {candidate, r.base.head, true}, {r.spec.Candidate.TargetBranch, r.base.head, true}} {
		if err := l.Collect(ctx, p.ref, p.oid, p.eligible); err == nil {
			t.Fatal("unsafe deletion", p)
		}
	}
	remote := t.TempDir()
	r.git("init", "-q", "--bare", remote)
	r.git("remote", "add", "origin", remote)
	r.git("config", "remote.origin.push", "+refs/*:refs/*")
	r.git("branch", "another")
	s, err := New(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.GitPush(ctx); err != nil {
		t.Fatal(err)
	}
	r.git("config", "remote.origin.mirror", "true")
	_, _ = s.GitPush(ctx)
	if refs := r.git("--git-dir="+remote, "for-each-ref", "--format=%(refname)"); refs != r.spec.Candidate.TargetBranch {
		t.Fatal("unexpected remote refs", refs)
	}
	if err := l.Collect(ctx, candidate, v.CommitOID, true); err != nil {
		t.Fatal(err)
	}
	if err := l.Collect(ctx, publicationRef, r.base.head, true); err != nil {
		t.Fatal(err)
	}
	if got := r.git("for-each-ref", "refs/lcx/"); got != "" {
		t.Fatal("collectible refs retained", got)
	}
}

func TestPublicationRetryNeverCreatedRef(t *testing.T) {
	r := candidateFixture(t)
	r.spec.GoalID = "goal_one"
	ctx := t.Context()
	l := r.delivery()
	branch := r.git("symbolic-ref", "HEAD")
	path := filepath.Join(r.dir, ".git", publicationRef+".lock")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("held"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := l.Initialize(ctx, branch, r.base.head); err == nil {
		t.Fatal("overwrote lock")
	}
	l.Close()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	next := r.delivery()
	if err := next.Initialize(ctx, branch, r.base.head); err != nil {
		t.Fatal("never-created delivery stranded", err)
	}
	next.Close()
	r.git("update-ref", "-d", publicationRef, r.base.head)
	if err := r.delivery().Initialize(ctx, branch, r.base.head); err == nil {
		t.Fatal("recreated lost initialized ref")
	}
}
