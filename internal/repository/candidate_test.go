//go:build darwin || linux

package repository

import (
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type candidateRepo struct {
	t    *testing.T
	dir  string
	base DispatchBaseline
	spec dispatch.Spec
}

func (r *candidateRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.CommandContext(r.t.Context(), "git", append([]string{"-C", r.dir, "-c", "core.hooksPath=/dev/null"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatal(args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}
func (r *candidateRepo) put(name, body string) {
	r.t.Helper()
	p := filepath.Join(r.dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0644); err != nil {
		r.t.Fatal(err)
	}
}
func candidateFixture(t *testing.T) *candidateRepo {
	t.Helper()
	r := &candidateRepo{t: t, dir: t.TempDir()}
	r.git("init", "-q")
	r.put(".gitignore", "old.bin\n*.tmp\n")
	for _, p := range []string{"src/[id].ts", "src/[user]/edit.ts", "src/i.ts", "src/d.ts", "src/u/edit.ts", "src/tracked.tmp", "other"} {
		r.put(p, p)
	}
	r.git("add", "-f", ".")
	r.git("-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgSign=false", "commit", "-qm", "base")
	var err error
	r.base, err = CaptureDispatchBaseline(t.Context(), r.dir)
	if err != nil {
		t.Fatal(err)
	}
	r.spec = dispatch.Spec{SpecVersion: 2, Paths: []string{"src", "optional"}, Candidate: &dispatch.Candidate{BaseOID: r.base.head}, Limits: dispatch.Limits{Files: 20, Bytes: 4096, PatchBytes: 8192}}
	return r
}
func (r *candidateRepo) witness() DispatchWitness {
	r.t.Helper()
	w, err := MeasureDispatchWitness(r.t.Context(), r.base, r.spec)
	if err != nil {
		r.t.Fatal(err)
	}
	return w
}
func (r *candidateRepo) seal() CandidateTree {
	r.t.Helper()
	v, err := SealCandidateTree(r.t.Context(), r.witness(), "dispatch_one", 1700000000123)
	if err != nil {
		r.t.Fatal(err)
	}
	return v
}
func TestSealCandidateLiteralBracketDeletion(t *testing.T) {
	r := candidateFixture(t)
	before := r.git("write-tree")
	for _, p := range []string{"src/[id].ts", "src/[user]/edit.ts"} {
		if err := os.Remove(filepath.Join(r.dir, p)); err != nil {
			t.Fatal(err)
		}
	}
	v := r.seal()
	if got := r.git("diff-tree", "-r", "--no-commit-id", "--name-only", r.base.head, v.CommitOID); got != "src/[id].ts\nsrc/[user]/edit.ts" {
		t.Fatal(got)
	}
	if r.git("write-tree") != before || r.git("rev-parse", "HEAD") != r.base.head {
		t.Fatal("mutated worker")
	}
}
func TestSealCandidateIgnoredArtifactFiltering(t *testing.T) {
	r := candidateFixture(t)
	r.put("src/cache.tmp", "ignored")
	r.put("src/tracked.tmp", "tracked")
	v := r.seal()
	if r.git("show", v.CommitOID+":src/tracked.tmp") != "tracked" || r.git("ls-tree", v.CommitOID, "src/cache.tmp") != "" {
		t.Fatal("ignored filtering")
	}
	r.put("other", "staged")
	r.git("add", "other")
	r.put("other", "other")
	if _, err := MeasureDispatchWitness(t.Context(), r.base, r.spec); err == nil {
		t.Fatal("out of scope staged entry")
	}
}
func TestSealCandidateExactDelta(t *testing.T) {
	r := candidateFixture(t)
	r.put("src/i.ts", "one")
	w := r.witness()
	for _, change := range []string{"content", "mode", "extra"} {
		switch change {
		case "content":
			r.put("src/i.ts", "two")
		case "mode":
			r.put("src/i.ts", "one")
			if err := os.Chmod(filepath.Join(r.dir, "src/i.ts"), 0755); err != nil {
				t.Fatal(err)
			}
		case "extra":
			if err := os.Chmod(filepath.Join(r.dir, "src/i.ts"), 0644); err != nil {
				t.Fatal(err)
			}
			r.put("src/added", "in scope")
		}
		if _, err := SealCandidateTree(t.Context(), w, "dispatch_one", 1700000000123); err == nil {
			t.Fatal("accepted drift", change)
		}
	}
}
func TestSealCandidateIgnoreRuleChange(t *testing.T) {
	r := candidateFixture(t)
	r.spec.Paths = []string{"."}
	r.put(".gitignore", "new.bin\n*.tmp\n")
	r.put("new.bin", "include")
	r.put("old.bin", "approve")
	t.Setenv("GIT_LITERAL_PATHSPECS", "1")
	if _, err := MeasureDispatchWitness(t.Context(), r.base, r.spec); err == nil {
		t.Fatal("missing prior ignore decision")
	}
	for _, yes := range []bool{false, true} {
		r.spec.Candidate.IgnoredDecisions = []dispatch.IgnoreDecision{{Path: "old.bin", Include: yes}}
		v := r.seal()
		if r.git("show", v.CommitOID+":new.bin") != "include" || (r.git("ls-tree", v.CommitOID, "old.bin") != "") != yes {
			t.Fatal("ignore change", yes)
		}
	}
}
func TestProtectNestedCheckInputs(t *testing.T) {
	r := candidateFixture(t)
	r.spec.Paths = []string{"."}
	for _, p := range []string{"desktop/frontend/package.json", "desktop/go.mod", "frontend/vitest.config.ts", "nested/.gitattributes", "foo/scripts/test.sh"} {
		r.put(p, "changed")
		if _, err := MeasureDispatchWitness(t.Context(), r.base, r.spec); err == nil {
			t.Fatal(p)
		}
		if err := os.Remove(filepath.Join(r.dir, p)); err != nil {
			t.Fatal(err)
		}
	}
}
func TestSealCandidateCrashAfterRefBeforeTicket(t *testing.T) {
	r := candidateFixture(t)
	r.put("src/i.ts", "one")
	v := r.seal()
	ref := "refs/lcx/dispatch/dispatch_one"
	r.git("update-ref", ref, v.CommitOID, "")
	if retry := r.seal(); retry != v {
		t.Fatal("nondeterministic commit")
	}
	if err := PinCandidate(t.Context(), r.dir, "dispatch_one", v.CommitOID); err != nil {
		t.Fatal(err)
	}
	r.git("update-ref", ref, r.base.head)
	if err := PinCandidate(t.Context(), r.dir, "dispatch_one", v.CommitOID); err == nil || r.git("rev-parse", ref) != r.base.head {
		t.Fatal("replaced foreign ref")
	}
}
