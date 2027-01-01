package runtime

import (
	"bytes"
	"context"
	"crypto/sha1" // Git SHA-1 blob names, not signatures.
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/repository"
)

// ApplyTarget is the exact authorization, not a branch to resolve later.
type ApplyTarget struct {
	GoalID       string `json:"goalId"`
	TargetBranch string `json:"targetBranch"`
	ExpectedHead string `json:"expectedHead"`
	DeliveryOID  string `json:"deliveryOid"`
}

type applyProof struct {
	ApplyTarget
	Checkout       string `json:"checkout"`
	GitDir         string `json:"gitDir"`
	PreIndexTree   string `json:"preIndexTree"`
	PostIndexTree  string `json:"postIndexTree"`
	PreDiskDigest  string `json:"preDiskDigest"`
	PostDiskDigest string `json:"postDiskDigest"`
}

var errApplyPrecondition = errors.New("cannot prove a clean fast-forward of this checkout")

// Never let the repository choose an unbounded in-memory listing, a hook,
// a replacement object or an inherited alternate checkout/index.
func applyRead(ctx context.Context, root string, args ...string) ([]byte, error) {
	cmd := repository.DispatchGit(ctx, root, args...)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	const limit = 32 << 20
	data, err := io.ReadAll(io.LimitReader(pipe, limit+1))
	_ = pipe.Close()
	if wait := cmd.Wait(); err != nil || wait != nil || len(data) > limit {
		return nil, errApplyPrecondition
	}
	return data, nil
}

func applyLine(ctx context.Context, root string, args ...string) string {
	data, err := applyRead(ctx, root, args...)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(string(data), "\n")
}

func applyGitDir(ctx context.Context, root string) string {
	git := filepath.Join(root, ".git")
	if info, err := os.Lstat(git); err != nil || !info.IsDir() || repository.CheckDispatchGit(ctx, root) != nil ||
		!sameDirectory(git, applyLine(ctx, root, "rev-parse", "--absolute-git-dir")) || !sameDirectory(root, applyLine(ctx, root, "rev-parse", "--show-toplevel")) {
		return ""
	}
	return repository.CheckoutRootIdentity(git)
}

func prepareApply(ctx context.Context, root string, q ApplyTarget) (applyProof, error) {
	p := applyProof{ApplyTarget: q, Checkout: repository.CheckoutRootIdentity(root), GitDir: applyGitDir(ctx, root)}
	if p.Checkout == "" || p.GitDir == "" || !dispatch.ValidOID(q.DeliveryOID) || !dispatch.ValidOID(q.ExpectedHead) ||
		len(q.ExpectedHead) != len(q.DeliveryOID) || q.ExpectedHead == q.DeliveryOID || !strings.HasPrefix(q.TargetBranch, "refs/heads/") ||
		repository.DispatchGit(ctx, root, "check-ref-format", q.TargetBranch).Run() != nil ||
		repository.DispatchGit(ctx, root, "merge-base", "--is-ancestor", q.ExpectedHead, q.DeliveryOID).Run() != nil {
		return p, errApplyPrecondition
	}
	p.PreIndexTree = applyLine(ctx, root, "rev-parse", "--verify", q.ExpectedHead+"^{tree}")
	p.PostIndexTree = applyLine(ctx, root, "rev-parse", "--verify", q.DeliveryOID+"^{tree}")
	if !dispatch.ValidOID(p.PreIndexTree) || !dispatch.ValidOID(p.PostIndexTree) || p.PreIndexTree == p.PostIndexTree {
		return p, errApplyPrecondition
	}
	pre, post, actual, err := p.disk(ctx, root)
	if err != nil || pre != actual || !p.clean(ctx, root) || !p.index(ctx, root, p.PreIndexTree) || p.head(ctx, root) != p.ExpectedHead {
		return p, errApplyPrecondition
	}
	p.PreDiskDigest, p.PostDiskDigest = pre, post
	return p, nil
}

// HEAD must name the authorized direct branch. Resolving HEAD alone loses
// a same-OID switch, and following another symbolic ref would write its target.
func (p applyProof) head(ctx context.Context, root string) string {
	branch := applyLine(ctx, root, "symbolic-ref", "--no-recurse", "HEAD")
	if branch != p.TargetBranch || !strings.HasPrefix(branch, "refs/heads/") || applyLine(ctx, root, "symbolic-ref", "HEAD") != branch {
		return ""
	}
	original := applyLine(ctx, root, "show-ref", "--verify", "--hash", branch)
	if original != applyLine(ctx, root, "rev-parse", "--verify", "HEAD") {
		return ""
	}
	return original
}

func (p applyProof) clean(ctx context.Context, root string) bool {
	status, err := applyRead(ctx, root, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil || len(status) != 0 {
		return false
	}
	// Git status alone deliberately skips assume-unchanged and sparse paths.
	entries, err := applyRead(ctx, root, "ls-files", "-v", "-z")
	if err != nil {
		return false
	}
	for entry := range bytes.SplitSeq(entries, []byte{0}) {
		if len(entry) != 0 && !bytes.HasPrefix(entry, []byte("H ")) {
			return false
		}
	}
	return true
}

func (p applyProof) index(ctx context.Context, root, tree string) bool {
	return repository.DispatchGit(ctx, root, "diff-index", "--quiet", "--cached", "--no-ext-diff", "--ignore-submodules=none", tree, "--").Run() == nil
}

// Reconstruct the affected set from immutable trees. Hash actual file bytes
// independently of Git stat-cache hints and ignored-file policy. In particular,
// an added name must be absent even when its contents already match delivery.
func (p applyProof) disk(ctx context.Context, root string) (string, string, string, error) {
	raw, err := applyRead(ctx, root, "diff-tree", "--raw", "-r", "-z", "--no-abbrev", "--no-renames", "--no-commit-id", p.PreIndexTree, p.PostIndexTree, "--")
	if err != nil || len(raw) == 0 {
		return "", "", "", errApplyPrecondition
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return "", "", "", err
	}
	defer dir.Close()
	pre, post, disk := sha256.New(), sha256.New(), sha256.New()
	var total int64
	buf := make([]byte, 64<<10)
	for len(raw) != 0 {
		metadata, rest, ok := bytes.Cut(raw, []byte{0})
		name, rest, ends := bytes.Cut(rest, []byte{0})
		fields := strings.Fields(strings.TrimPrefix(string(metadata), ":"))
		path := string(name)
		if !ok || !ends || len(fields) != 5 || !fs.ValidPath(path) || !filepath.IsLocal(path) || strings.ContainsAny(path, "\\:") ||
			!dispatch.ValidOID(fields[2]) || !dispatch.ValidOID(fields[3]) || ctx.Err() != nil {
			return "", "", "", errApplyPrecondition
		}
		raw = rest
		mode, oid, err := applyDiskBlob(dir, path, len(fields[2]), &total, buf)
		if err != nil {
			return "", "", "", err
		}
		fmt.Fprintf(pre, "%s\x00%s %s\x00", path, fields[0], fields[2])
		fmt.Fprintf(post, "%s\x00%s %s\x00", path, fields[1], fields[3])
		fmt.Fprintf(disk, "%s\x00%s %s\x00", path, mode, oid)
	}
	return fmt.Sprintf("sha256:%x", pre.Sum(nil)), fmt.Sprintf("sha256:%x", post.Sum(nil)), fmt.Sprintf("sha256:%x", disk.Sum(nil)), nil
}

func applyDiskBlob(dir *os.Root, path string, oidLen int, total *int64, buf []byte) (string, string, error) {
	for i := range path {
		if path[i] == '/' {
			parent, err := dir.Lstat(path[:i])
			if errors.Is(err, fs.ErrNotExist) {
				return "000000", strings.Repeat("0", oidLen), nil
			}
			if err != nil || !parent.IsDir() {
				return "", "", errApplyPrecondition
			}
		}
	}
	info, err := dir.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "000000", strings.Repeat("0", oidLen), nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > (1<<30)-*total {
		return "", "", errApplyPrecondition
	}
	*total += info.Size()
	f, err := dir.Open(path)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return "", "", errApplyPrecondition
	}
	var h hash.Hash
	if oidLen == 40 {
		h = sha1.New()
	} else {
		h = sha256.New()
	}
	fmt.Fprintf(h, "blob %d\x00", info.Size())
	n, err := io.CopyBuffer(h, io.LimitReader(f, info.Size()+1), buf)
	after, statErr := dir.Lstat(path)
	if err != nil || n != info.Size() || statErr != nil || !os.SameFile(info, after) || info.Size() != after.Size() || info.Mode() != after.Mode() || !info.ModTime().Equal(after.ModTime()) {
		return "", "", errApplyPrecondition
	}
	mode := "100644"
	if info.Mode()&0100 != 0 {
		mode = "100755"
	}
	return mode, fmt.Sprintf("%x", h.Sum(nil)), nil
}

// A preimage observed at startup is not proof that no Git process ran. Only
// the issuer can establish that the child never started. No observation writes.
func (p applyProof) observe(ctx context.Context, root string, notStarted bool) string {
	const unknown = "outcome_unknown"
	if p.Checkout == "" || p.Checkout != repository.CheckoutRootIdentity(root) || p.GitDir == "" || p.GitDir != applyGitDir(ctx, root) ||
		!dispatch.ValidOID(p.ExpectedHead) || !dispatch.ValidOID(p.DeliveryOID) || !dispatch.ValidOID(p.PreIndexTree) || !dispatch.ValidOID(p.PostIndexTree) {
		return unknown
	}
	pre, post, actual, err := p.disk(ctx, root)
	if err != nil || pre != p.PreDiskDigest || post != p.PostDiskDigest {
		return unknown
	}
	preIndex := p.index(ctx, root, p.PreIndexTree)
	postIndex := !preIndex && p.index(ctx, root, p.PostIndexTree)
	clean := p.clean(ctx, root)
	head := p.head(ctx, root)
	if (head != p.ExpectedHead && head != p.DeliveryOID) || (!preIndex && !postIndex) || ctx.Err() != nil {
		return unknown
	}
	if head == p.DeliveryOID && postIndex && actual == post && clean {
		return "applied"
	}
	if head == p.ExpectedHead && preIndex && actual == pre {
		if notStarted && clean {
			return "unchanged"
		}
		return unknown
	}
	if head == p.DeliveryOID || postIndex || actual == post {
		return "partial"
	}
	return unknown
}
