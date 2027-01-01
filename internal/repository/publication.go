package repository

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

var (
	ErrDeliveryBusy = errors.New("delivery ref is held by another publisher")
	errDeliveryRef  = errors.New("unproven delivery ref identity or history")
)

const deliveryPrefix = "refs/lcx/delivery/"
const dispatchPrefix = "refs/lcx/dispatch/"

// The lock inode is also a durable create-once ownership record. Never unlink
// it, including after collection: absence of the Git ref is not permission to
// initialize another generation of the same Goal.
type deliveryOwner struct {
	Goal, Incarnation, Root, Common string
	Branch, Base, Token             string
}

type DeliveryLease struct {
	mu           sync.Mutex
	lock         *os.File
	root, common string
	owner        deliveryOwner
	prepared     struct{ old, source, id, next string }
}

func AcquireDelivery(ctx context.Context, root, goalID, incarnation string) (*DeliveryLease, error) {
	if !refID.MatchString(goalID) || incarnation == "" || len(incarnation) > 512 || !filepath.IsAbs(root) {
		return nil, errDeliveryRef
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	common, err := deliveryRepository(ctx, root)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(common, "lcx-delivery-"+goalID+".lease"), os.O_RDWR|os.O_CREATE|searchOpenFlags, 0600)
	if err != nil {
		return nil, err
	}
	if err := lockDelivery(f); err != nil {
		f.Close()
		return nil, err
	}
	l := &DeliveryLease{lock: f, root: root, common: common}
	l.owner = deliveryOwner{Goal: goalID, Incarnation: incarnation, Root: CheckoutRootIdentity(root), Common: CheckoutRootIdentity(common)}
	if !l.held() || ctx.Err() != nil {
		l.Close()
		return nil, errDeliveryRef
	}
	data, err := io.ReadAll(io.LimitReader(f, 8193))
	if err != nil || len(data) > 8192 {
		l.Close()
		return nil, errDeliveryRef
	}
	if len(data) != 0 {
		var saved deliveryOwner
		if json.Unmarshal(data, &saved) != nil || saved.Goal != goalID || saved.Incarnation != incarnation || saved.Root != l.owner.Root || saved.Common != l.owner.Common || !dispatch.ValidOID(saved.Base) || saved.Token == "" || !strings.HasPrefix(saved.Branch, "refs/heads/") {
			l.Close()
			return nil, errDeliveryRef
		}
		l.owner = saved
	}
	return l, nil
}

// A Git process can outlive a crashed daemon. update-ref receives the same open
// file description, so takeover cannot race it. Never explicitly LOCK_UN: that
// would release the child's lock too. mu also fences same-process Close calls.
func (l *DeliveryLease) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lock != nil {
		l.lock.Close()
		l.lock = nil
	}
}

func (l *DeliveryLease) held() bool {
	if l.lock == nil || l.owner.Root == "" || l.owner.Common == "" || CheckoutRootIdentity(l.root) != l.owner.Root || CheckoutRootIdentity(l.common) != l.owner.Common {
		return false
	}
	opened, err := l.lock.Stat()
	if err != nil || !opened.Mode().IsRegular() || searchHardLink(opened) {
		return false
	}
	current, err := os.Lstat(l.lock.Name())
	return err == nil && os.SameFile(opened, current)
}

// A nested directory or a .git file pointing at somebody else's checkout is
// not a repository binding. For linked worktrees verify the reverse link too.
func deliveryRepository(ctx context.Context, root string) (string, error) {
	raw, err := dispatchRead(ctx, root, "rev-parse", "--path-format=absolute", "--show-toplevel", "--absolute-git-dir", "--git-common-dir")
	parts := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if err != nil || len(parts) != 3 || parts[0] != root {
		return "", errDeliveryRef
	}
	gitDir, common := parts[1], parts[2]
	for _, dir := range []string{gitDir, common, filepath.Join(common, "objects")} {
		if real, err := filepath.EvalSymlinks(dir); err != nil || real != dir {
			return "", errDeliveryRef
		}
	}
	marker := filepath.Join(root, ".git")
	if gitDir == common {
		if marker != common {
			return "", errDeliveryRef
		}
	} else {
		info, err := os.Lstat(marker)
		if err != nil || !info.Mode().IsRegular() || searchHardLink(info) || filepath.Dir(gitDir) != filepath.Join(common, "worktrees") {
			return "", errDeliveryRef
		}
		back, err := os.ReadFile(filepath.Join(gitDir, "gitdir"))
		if err != nil || strings.TrimSuffix(string(back), "\n") != marker {
			return "", errDeliveryRef
		}
	}
	// These can change ancestry, supply external objects or alter the meaning
	// of a worktree despite a matching path. Do not try to repair them.
	for _, p := range []string{"info/grafts", "objects/info/alternates", "shallow"} {
		if _, err := os.Lstat(filepath.Join(common, p)); !errors.Is(err, os.ErrNotExist) {
			return "", errDeliveryRef
		}
	}
	return common, nil
}

func (l *DeliveryLease) bound(ctx context.Context) bool {
	if !l.held() {
		return false
	}
	common, err := deliveryRepository(ctx, l.root)
	if err != nil || common != l.common {
		return false
	}
	worktrees, err := dispatchRead(ctx, l.root, "worktree", "list", "--porcelain", "-z")
	if err != nil || strings.Contains(string(worktrees), "\x00branch refs/lcx/") {
		return false
	}
	for _, dir := range []string{"refs", "refs/lcx", "refs/lcx/delivery", "refs/lcx/dispatch", "logs", "logs/refs", "logs/refs/lcx", "logs/refs/lcx/delivery", "logs/refs/lcx/dispatch"} {
		st, err := os.Lstat(filepath.Join(common, dir))
		if !errors.Is(err, os.ErrNotExist) && (err != nil || !st.IsDir()) {
			return false
		}
	}
	return true
}

// directOID returns the empty string only for a proven absent ref. Do not
// dereference a symbolic ref even when it resolves to the expected object.
func (l *DeliveryLease) directOID(ctx context.Context, ref string) (string, error) {
	err := DispatchGit(ctx, l.root, "symbolic-ref", "-q", ref).Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return "", errDeliveryRef
	}
	raw, err := DispatchGit(ctx, l.root, "rev-parse", "--verify", "--quiet", ref).Output()
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	oid := strings.TrimSuffix(string(raw), "\n")
	if err != nil || !dispatch.ValidOID(oid) {
		return "", errDeliveryRef
	}
	return oid, nil
}

func (l *DeliveryLease) Initialize(ctx context.Context, branch, base string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !strings.HasPrefix(branch, "refs/heads/") || len(branch) > 512 || !dispatch.ValidOID(base) || !l.bound(ctx) || DispatchGit(ctx, l.root, "check-ref-format", branch).Run() != nil {
		return errDeliveryRef
	}
	if l.owner.Token != "" {
		if branch != l.owner.Branch || base != l.owner.Base {
			return errDeliveryRef
		}
		_, err := l.history(ctx)
		return err
	}
	ref := deliveryPrefix + l.owner.Goal
	if tip, err := l.directOID(ctx, branch); err != nil || tip != base {
		return errDeliveryRef
	}
	if current, err := l.directOID(ctx, ref); err != nil || current != "" {
		return errDeliveryRef
	}
	if _, err := os.Lstat(filepath.Join(l.common, "logs", ref)); !errors.Is(err, os.ErrNotExist) {
		return errDeliveryRef
	}
	if typ, err := dispatchRead(ctx, l.root, "cat-file", "-t", base); err != nil || string(typ) != "commit\n" {
		return errDeliveryRef
	}
	// Have Git lock and validate the create-only transaction before sealing the
	// ownership record. EOF before commit aborts: a refused prepare (including
	// a busy ref) leaves no token and can safely retry. Once armed, disappearance
	// without managed history is ambiguous and must not silently reset the tip.
	token := rand.Text()
	msg := deliveryLogMessage(token, ref, "", base)
	cmd := l.refCommand(ctx, "update-ref", "--stdin", "--no-deref", "--create-reflog", "-m", msg)
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	defer func() {
		if cmd.ProcessState == nil {
			input.Close()
			_ = cmd.Wait()
		}
	}()
	if _, err = io.WriteString(input, "start\ncreate "+ref+" "+base+"\nprepare\n"); err != nil {
		return err
	}
	ack := bufio.NewScanner(output)
	if !ack.Scan() || ack.Text() != "start: ok" || !ack.Scan() || ack.Text() != "prepare: ok" || !l.held() {
		return errDeliveryRef
	}
	l.owner.Branch, l.owner.Base, l.owner.Token = branch, base, token
	if err := json.NewEncoder(l.lock).Encode(l.owner); err != nil {
		return err
	}
	if err := l.lock.Sync(); err != nil {
		return err
	}
	if _, err = io.WriteString(input, "commit\n"); err != nil {
		return err
	}
	input.Close()
	if !ack.Scan() || ack.Text() != "commit: ok" {
		return errDeliveryRef
	}
	if err = cmd.Wait(); err != nil {
		return err
	}
	_, err = l.history(ctx)
	return err
}

// Bind each reflog entry to this ownership generation and this exact edge.
// A copied Git message is not evidence for a different old/new pair.
func deliveryLogMessage(token, ref, old, next string) string {
	if old == "" {
		old = strings.Repeat("0", len(next))
	}
	mac := hmac.New(sha256.New, []byte(token))
	io.WriteString(mac, ref+"\x00"+old+"\x00"+next)
	return "lcx-delivery:" + hex.EncodeToString(mac.Sum(nil))
}

func (l *DeliveryLease) update(ctx context.Context, ref, old, next string, authorize func(func() error) error) error {
	if !l.held() {
		return errDeliveryRef
	}
	args := []string{"update-ref", "--no-deref", "--create-reflog", "-m", deliveryLogMessage(l.owner.Token, ref, old, next)}
	if next == "" {
		args = append(args, "-d", ref, old)
	} else {
		args = append(args, ref, next, old)
	}
	cmd := l.refCommand(ctx, args...)
	if next == "" {
		return cmd.Run()
	}
	if authorize == nil {
		return errDeliveryRef
	}
	// Keep the authority barrier through Start, not through the Git wait.
	err := authorize(cmd.Start)
	if cmd.Process == nil {
		if err != nil {
			return err
		}
		return errDeliveryRef
	}
	return errors.Join(err, cmd.Wait())
}

func (l *DeliveryLease) refCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := DispatchGit(ctx, l.root, args...)
	cmd.Env = append(cmd.Env, "GIT_COMMITTER_NAME=LumenCortex", "GIT_COMMITTER_EMAIL=dispatch@localhost")
	cmd.ExtraFiles = []*os.File{l.lock}
	return cmd
}

// Git records the edge proof in the same update that advances the ref.
// A missing/truncated reflog, external update (including an ABA), or a break
// in the actual first-parent object chain makes reconciliation inconclusive.
func (l *DeliveryLease) history(ctx context.Context) ([]string, error) {
	if l.owner.Token == "" || !l.bound(ctx) {
		return nil, errDeliveryRef
	}
	ref := deliveryPrefix + l.owner.Goal
	tip, err := l.directOID(ctx, ref)
	if err != nil || tip == "" {
		return nil, errDeliveryRef
	}
	log, err := os.OpenFile(filepath.Join(l.common, "logs", ref), os.O_RDONLY|searchOpenFlags, 0)
	if err != nil {
		return nil, errDeliveryRef
	}
	defer log.Close()
	if info, err := log.Stat(); err != nil || !info.Mode().IsRegular() || searchHardLink(info) || info.Size() > 32<<20 {
		return nil, errDeliveryRef
	}
	var chain []string
	prev := strings.Repeat("0", len(tip))
	scan := bufio.NewScanner(log)
	for scan.Scan() {
		line := scan.Text()
		from, rest, ok := strings.Cut(line, " ")
		to, _, found := strings.Cut(rest, " ")
		if !ok || !found || from != prev || !dispatch.ValidOID(to) || !strings.HasSuffix(line, "\t"+deliveryLogMessage(l.owner.Token, ref, from, to)) {
			return nil, errDeliveryRef
		}
		chain = append(chain, to)
		prev = to
	}
	if scan.Err() != nil || len(chain) == 0 || chain[0] != l.owner.Base || prev != tip {
		return nil, errDeliveryRef
	}
	raw, err := dispatchRead(ctx, l.root, "rev-list", "--first-parent", "--max-count="+strconv.Itoa(len(chain)), tip)
	if err != nil {
		return nil, errDeliveryRef
	}
	for i := len(chain) - 1; i >= 0; i-- {
		if len(raw) <= len(chain[i]) || string(raw[:len(chain[i])]) != chain[i] || raw[len(chain[i])] != '\n' {
			return nil, errDeliveryRef
		}
		raw = raw[len(chain[i])+1:]
	}
	return chain, nil
}

func (l *DeliveryLease) Current(ctx context.Context) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	chain, err := l.history(ctx)
	if err != nil {
		return "", err
	}
	return chain[len(chain)-1], nil
}

// Publish accepts only the exact pair synthesized under this physical lease.
// A recovering publisher must re-establish its proof and re-synthesize first.
func (l *DeliveryLease) Publish(ctx context.Context, old, next string, authorize func(func() error) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	p := l.prepared
	if p.old != old || p.next != next || old == "" || next == "" || old == next {
		return errDeliveryRef
	}
	chain, err := l.history(ctx)
	if err != nil || chain[len(chain)-1] != old {
		return errDeliveryRef
	}
	if ok, err := CandidatePinned(ctx, l.root, p.id, p.source); err != nil || !ok || !l.validAdvance(ctx, old, next) {
		return errDeliveryRef
	}
	return l.update(ctx, deliveryPrefix+l.owner.Goal, old, next, authorize)
}

func (l *DeliveryLease) validAdvance(ctx context.Context, old, next string) bool {
	if !dispatch.ValidOID(old) || !dispatch.ValidOID(next) || len(old) != len(next) || old == next {
		return false
	}
	raw, err := dispatchRead(ctx, l.root, "rev-list", "--parents", "-1", next)
	ids := strings.Fields(string(raw))
	if err != nil || len(ids) < 2 || len(ids) > 3 || ids[0] != next || ids[1] != old {
		return false
	}
	return DispatchGit(ctx, l.root, "rev-list", "--objects", "--no-object-names", "--missing=error", old+"^{tree}", next+"^{tree}").Run() == nil
}

func (l *DeliveryLease) Observe(ctx context.Context, old, next string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	chain, err := l.history(ctx)
	if err != nil || !l.validAdvance(ctx, old, next) {
		return "outcome_unknown", errDeliveryRef
	}
	i := slices.Index(chain, old)
	if i < 0 {
		return "outcome_unknown", errDeliveryRef
	}
	if i+1 == len(chain) {
		// A lingering Git transaction may still own the destination. Do not
		// remove a lockfile or issue another update to probe its liveness.
		if _, err := os.Lstat(filepath.Join(l.common, deliveryPrefix+l.owner.Goal+".lock")); !errors.Is(err, os.ErrNotExist) {
			return "outcome_unknown", errDeliveryRef
		}
		return "unchanged", nil
	}
	tip := chain[len(chain)-1]
	if tip == next {
		return "applied", nil
	}
	// A later managed integration can contain the exact candidate through
	// its second parent. Only exit 1 proves non-ancestry.
	err = DispatchGit(ctx, l.root, "merge-base", "--is-ancestor", next, tip).Run()
	if err == nil {
		return "applied", nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "superseded_base", nil
	}
	return "outcome_unknown", err
}

// Collect is only the Git half of retention. The caller fences the owner,
// retention deadline, publication/decline, apply and evidence dependencies.
func (l *DeliveryLease) Collect(ctx context.Context, ref, oid string, eligible bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !eligible || !dispatch.ValidOID(oid) {
		return errDeliveryRef
	}
	chain, err := l.history(ctx)
	if err != nil {
		return err
	}
	if id, ok := strings.CutPrefix(ref, dispatchPrefix); ok && refID.MatchString(id) {
		candidate, err := l.source(ctx, oid)
		if err != nil || candidate.id != id || !slices.Contains(chain, candidate.base) {
			return errDeliveryRef
		}
	} else if ref != deliveryPrefix+l.owner.Goal || oid != chain[len(chain)-1] {
		return errDeliveryRef
	}
	return l.update(ctx, ref, oid, "", nil)
}
