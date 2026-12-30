// Package bot owns the daemon's private Bot Homes. A Home is not a workspace
// and does not open a database, start an engine or confer execution authority.
package bot

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/safefs"
)

var (
	ErrInvalid  = errors.New("invalid bot home or content")
	ErrConflict = errors.New("bot home already exists or revision changed")
	ErrUnknown  = errors.New("bot publication outcome unknown; inspect before retrying")

	idPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	reserved  = regexp.MustCompile(`^(con|prn|aux|nul|com[1-9]|lpt[1-9])$`)
)

func ValidID(id string) bool {
	return idPattern.MatchString(id) && !reserved.MatchString(id) && SafeText(id)
}

// Home carries a snapshot of the profile. Owners serialize access to Profile
// with SetEnabled. Document operations never touch that mutable snapshot.
type Home struct {
	Root, WorkDir, StateDir, SkillsDir string
	Profile                            Profile

	id, root string
	layout   layout
	original Profile
}

// The managed tree is machine-local. Moving it or replacing a mount requires
// explicit repair, never rebinding on discovery (even across a restart).
type layout struct {
	Path   string `json:"pathDigest"`
	Root   string `json:"root"`
	Work   string `json:"work"`
	State  string `json:"state"`
	Skills string `json:"skills"`
	DB     string `json:"db"`
}

func newHome(root, id string) *Home {
	return &Home{Root: root, WorkDir: filepath.Join(root, "work"), StateDir: filepath.Join(root, "state"),
		SkillsDir: filepath.Join(root, "skills"), id: id, root: root}
}

func statePath(state string) (string, error) {
	if !filepath.IsAbs(state) || filepath.Clean(state) != state || state == string(filepath.Separator) {
		return "", ErrInvalid
	}
	// macOS spells its system temp directories through these system aliases.
	// Do not EvalSymlinks on the caller's tree: a planted alias is not a Home.
	if runtime.GOOS == "darwin" && (strings.HasPrefix(state, "/var/") || strings.HasPrefix(state, "/tmp/")) {
		state = "/private" + state
	}
	return state, nil
}

func botsDir(state string, create bool) (*os.File, error) {
	r, err := safefs.Open(state)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	parent, err := r.OpenDirectory(".")
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if _, err = directoryID(parent, false); err != nil {
		return nil, err
	}
	if create {
		if err = r.MkdirAll("bots"); err != nil {
			return nil, err
		}
		if err = parent.Sync(); err != nil {
			return nil, err
		}
	}
	d, err := r.OpenDirectory("bots")
	if err != nil {
		return nil, err
	}
	if _, err = directoryID(d, true); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// IDs includes broken or incomplete entries. One bad Home must not prevent
// the daemon from recovering its peers. Staging names are never valid IDs.
func IDs(stateDir string) ([]string, error) {
	state, err := statePath(stateDir)
	if err != nil {
		return nil, err
	}
	d, err := botsDir(state, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer d.Close()
	names, err := d.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	names = slices.DeleteFunc(names, func(name string) bool { return !ValidID(name) })
	slices.Sort(names)
	return names, nil
}

func Create(stateDir, id, name string) (*Home, error) {
	p := Profile{SchemaVersion: 1, ID: id, DisplayName: name, Agent: "agent", Revision: 1}
	if !p.valid() {
		return nil, ErrInvalid
	}
	state, err := statePath(stateDir)
	if err != nil {
		return nil, err
	}
	parent, err := botsDir(state, true)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	// No caller can discover a half-initialized Home. A crash leaves at most
	// a private, undiscoverable stage, not a partially enabled profile. Never
	// overwrite or recursively remove an occupied ID, even an empty directory.
	stage := ".new-" + rand.Text()
	if err = mkdirStage(parent, stage, id); err != nil {
		return nil, err
	}
	base := filepath.Join(state, "bots")
	root := filepath.Join(base, id)
	if err = initialize(filepath.Join(base, stage), root, p); err != nil {
		// No rename has even been attempted. An ambiguous write within a
		// private stage is not an ambiguous publication of the Home.
		discardStage(base, parent, stage)
		return nil, fmt.Errorf("initialize bot home: %v", err)
	}
	if err = installStage(parent, stage, id); errors.Is(err, os.ErrExist) {
		discardStage(base, parent, stage)
		return nil, ErrConflict
	} else if err != nil {
		return nil, fmt.Errorf("%w: install home: %v", ErrUnknown, err)
	}
	if err = parent.Sync(); err != nil {
		return nil, fmt.Errorf("%w: sync home: %v", ErrUnknown, err)
	}
	h, err := Open(state, id)
	if err != nil {
		return nil, fmt.Errorf("%w: reopen home: %v", ErrUnknown, err)
	}
	return h, nil
}

func discardStage(base string, parent *os.File, stage string) {
	r, err := safefs.Open(base)
	if err != nil {
		return
	}
	defer r.Close()
	d, err := r.OpenDirectory(".")
	if err != nil {
		return
	}
	defer d.Close()
	want, e1 := parent.Stat()
	got, e2 := d.Stat()
	if e1 == nil && e2 == nil && os.SameFile(want, got) {
		_ = r.RemoveAll(stage)
	}
}

func initialize(stage, root string, p Profile) error {
	r, err := safefs.Open(stage)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, dir := range []string{"work", "state", "skills"} {
		if err = r.MkdirAll(dir); err != nil {
			return err
		}
	}
	// Reserve a private inode before SQLite sees the file. OpenBound still
	// exclusively owns migration, binding and logical DB incarnation.
	if err = r.WriteFile("state/lumencortex.db", nil, 0600); err != nil {
		return err
	}
	l, err := inspect(r, root, true)
	if err != nil {
		return err
	}
	for _, doc := range []string{Soul, Memory} {
		if err = publish(stage, l.Root, doc, "", encodeDocument(doc, 1, "")); err != nil {
			return err
		}
	}
	return saveProfile(stage, l, "", p)
}

func Open(stateDir, id string) (*Home, error) {
	if !ValidID(id) {
		return nil, ErrInvalid
	}
	state, err := statePath(stateDir)
	if err != nil {
		return nil, err
	}
	h := newHome(filepath.Join(state, "bots", id), id)
	err = h.access(false, func(r *safefs.Root, p diskProfile) error {
		if err := checkDocuments(r); err != nil {
			return err
		}
		h.Profile, h.original, h.layout = p.Profile, p.Profile, p.Layout
		return nil
	})
	if err != nil {
		return nil, err
	}
	return h, nil
}

// access serializes cooperative writers across instances on the Home directory,
// not the replaceable document inode. A stale handle cannot follow a new tree.
func (h *Home) access(write bool, fn func(*safefs.Root, diskProfile) error) error {
	if h.root == "" || h.Root != h.root || h.WorkDir != filepath.Join(h.root, "work") ||
		h.StateDir != filepath.Join(h.root, "state") || h.SkillsDir != filepath.Join(h.root, "skills") {
		return ErrInvalid
	}
	parent, err := botsDir(filepath.Dir(filepath.Dir(h.root)), false)
	if err != nil {
		return err
	}
	parent.Close()
	r, err := safefs.Open(h.root)
	if err != nil {
		return err
	}
	defer r.Close()
	d, err := r.OpenDirectory(".")
	if err != nil {
		return err
	}
	defer d.Close()
	if err = lockHome(d, write); err != nil {
		return err
	}
	l, err := inspect(r, h.root, false)
	if err != nil {
		return err
	}
	if h.layout.Root != "" && h.layout != l {
		return ErrConflict
	}
	p, err := loadProfile(r, h.id, l)
	if err != nil {
		return err
	}
	return fn(r, p)
}

func inspect(r *safefs.Root, root string, initializing bool) (layout, error) {
	l := layout{Path: digest([]byte(root))}
	for _, item := range []struct {
		name string
		id   *string
	}{{".", &l.Root}, {"work", &l.Work}, {"skills", &l.Skills}, {"state", &l.State}} {
		d, err := r.OpenDirectory(item.name)
		if err != nil {
			return layout{}, err
		}
		*item.id, err = directoryID(d, true)
		if err == nil && item.name == "state" {
			l.DB, err = databaseID(d)
		}
		if err == nil && initializing {
			err = d.Sync()
		}
		d.Close()
		if err != nil {
			return layout{}, err
		}
	}
	return l, nil
}
