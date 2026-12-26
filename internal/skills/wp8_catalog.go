package skills

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// WP8CatalogEntry keeps the snapshot content and physical identity internal.
// The caller must project Skill deliberately; it contains private paths.
type WP8CatalogEntry struct {
	Skill
	Revision string
	content  string
}

type WP8Catalog struct {
	Entries    []WP8CatalogEntry
	Cut        string
	Incomplete bool
}

var ErrWP8CatalogUnavailable = errors.New("skill catalog unavailable")

// InspectWP8 captures catalog precedence, content revision, and metadata from
// one Registry read. It does not mutate the registry or use the run prompt.
func (r *Registry) InspectWP8(scope string) (WP8Catalog, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var all []rawSkill
	var incomplete bool
	switch scope {
	case ScopeGlobal, ScopeProject:
		rows, cut, err := r.wp8ScanScope(scope)
		if err != nil {
			return WP8Catalog{}, err
		}
		all, incomplete = rows, cut
	case ScopeEffective:
		g, gc, err := r.wp8ScanScope(ScopeGlobal)
		if err != nil {
			return WP8Catalog{}, err
		}
		p, pc, err := r.wp8ScanScope(ScopeProject)
		if err != nil {
			return WP8Catalog{}, err
		}
		projectState, err := wp8LoadState(r, ScopeProject)
		if err != nil {
			return WP8Catalog{}, err
		}
		winners := make(map[string]rawSkill, len(g)+len(p))
		for _, row := range g {
			if row.ShadowedBy == "" {
				row.Enabled = enabledIn(projectState, row.ID, row.Enabled)
				winners[row.ID] = row
			}
		}
		for _, row := range p {
			if row.ShadowedBy == "" {
				_, row.Overridden = winners[row.ID]
				winners[row.ID] = row
			}
		}
		all = make([]rawSkill, 0, len(winners))
		for _, row := range winners {
			all = append(all, row)
		}
		sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
		incomplete = gc || pc
	default:
		return WP8Catalog{}, ErrWP8CatalogUnavailable
	}
	result := WP8Catalog{Entries: make([]WP8CatalogEntry, 0, len(all)), Incomplete: incomplete}
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	if err := enc.Encode([]any{scope, result.Incomplete}); err != nil {
		return WP8Catalog{}, err
	}
	for _, raw := range all {
		digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(raw.content)))
		if err := enc.Encode(raw.Skill); err != nil {
			return WP8Catalog{}, err
		}
		if err := enc.Encode(digest); err != nil {
			return WP8Catalog{}, err
		}
		result.Entries = append(result.Entries, WP8CatalogEntry{Skill: raw.Skill, Revision: digest, content: raw.content})
	}
	result.Cut = fmt.Sprintf("sha256:%x", hash.Sum(nil))
	return result, nil
}

// wp8ScanScope uses the established root ordering and enablement rules, but
// keeps an explicit incomplete flag and bounds actual source reads at the
// open file, so a stale size observation cannot promote a larger source.
// wp8LoadState reads the scope's enablement state unless the state directory's
// root redirects outside its configured authority; a redirected root contributes
// no state rather than influence from an unverifiable location.
func wp8LoadState(r *Registry, scope string) (stateFile, error) {
	path := r.statePath(scope)
	if path != "" && wp8RootRedirects(filepath.Dir(path)) {
		return stateFile{Skills: map[string]stateEntry{}}, nil
	}
	return loadState(path)
}

func (r *Registry) wp8ScanScope(scope string) ([]rawSkill, bool, error) {
	state, err := wp8LoadState(r, scope)
	if err != nil {
		return nil, false, err
	}
	var all []rawSkill
	incomplete := false
	winners := map[string]string{}
	for _, root := range r.Roots(scope) {
		if _, err := os.Lstat(root.Path); err == nil && wp8SkillRootRedirects(root) {
			incomplete = true
			continue
		}
		entries, err := os.ReadDir(root.Path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			if root.Writable {
				return nil, false, err
			}
			incomplete = true
			continue
		}
		count := 0
		for _, entry := range entries {
			id := entry.Name()
			linked := entry.Type()&os.ModeSymlink != 0
			if strings.HasPrefix(id, ".") || !skillIDPattern.MatchString(id) || (!linked && !entry.IsDir()) {
				continue
			}
			if count >= MaxSkills {
				incomplete = true
				break
			}
			dir := filepath.Join(root.Path, id)
			row := rawSkill{dir: dir, Skill: Skill{
				ID: id, Name: id, Scope: scope, Source: root.Source, Root: root.Path,
				Path: filepath.Join(dir, "SKILL.md"), Linked: linked, ReadOnly: !root.Writable || linked,
				Enabled: enabledIn(state, id, true),
			}}
			if linked {
				real, e := filepath.EvalSymlinks(dir)
				if e != nil {
					row.Error = "link unavailable"
				} else {
					row.RealPath = real
					if fi, e := os.Stat(real); e != nil || !fi.IsDir() {
						row.Error = "link unavailable"
					}
				}
			}
			if row.Error == "" {
				size, body, e := wp8ReadSkill(root, dir)
				if os.IsNotExist(e) {
					continue
				}
				if e != nil {
					row.Error = "source unavailable"
				} else {
					row.Bytes = size
					row.content = body
					row.Name, row.Description = parseMetadata(id, body)
				}
			}
			if owner, ok := winners[id]; ok {
				row.ShadowedBy = owner
			} else {
				winners[id] = scope + ":" + root.Source
			}
			all = append(all, row)
			count++
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	return all, incomplete, nil
}

func wp8ReadSkill(root Root, dir string) (int64, string, error) {
	if wp8SkillRootRedirects(root) {
		return 0, "", ErrWP8CatalogUnavailable
	}
	if _, err := os.Lstat(dir); err != nil {
		return 0, "", err
	}
	realRoot, err := filepath.EvalSymlinks(root.Path)
	if err != nil {
		return 0, "", err
	}
	base, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return 0, "", err
	}
	relRoot, err := filepath.Rel(realRoot, base)
	if err != nil || relRoot == "." || !filepath.IsLocal(relRoot) {
		return 0, "", ErrWP8CatalogUnavailable
	}
	target, err := filepath.EvalSymlinks(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return 0, "", err
	}
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return 0, "", ErrWP8CatalogUnavailable
	}
	fi, err := os.Lstat(target)
	if err != nil {
		return 0, "", err
	}
	if !fi.Mode().IsRegular() || fi.Size() > MaxSkillBytes {
		return 0, "", ErrWP8CatalogUnavailable
	}
	f, err := os.Open(target)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !actual.Mode().IsRegular() || !os.SameFile(fi, actual) {
		return 0, "", ErrWP8CatalogUnavailable
	}
	// Endpoints can change while the registry is read by another process.
	// Bound the read itself and reject if the observation visibly changed.
	raw, err := io.ReadAll(io.LimitReader(f, MaxSkillBytes+1))
	if err != nil {
		return 0, "", err
	}
	end, err := f.Stat()
	if err != nil || len(raw) > MaxSkillBytes || int64(len(raw)) != actual.Size() ||
		end.Size() != actual.Size() || !end.ModTime().Equal(actual.ModTime()) || !utf8.Valid(raw) {
		return 0, "", ErrWP8CatalogUnavailable
	}
	return int64(len(raw)), string(raw), nil
}

func wp8SkillRootRedirects(root Root) bool {
	if wp8RootRedirects(root.Path) {
		return true
	}
	if root.Source != SourceOMP {
		return false
	}
	// The OMP agent directory may have any name under PI_CODING_AGENT_DIR.
	info, err := os.Lstat(filepath.Dir(root.Path))
	return err != nil || info.Mode()&os.ModeSymlink != 0
}

// wp8RootRedirects rejects a symlink at the root or a directory convention redirecting it.
func wp8RootRedirects(root string) bool {
	if info, err := os.Lstat(root); err != nil || info.Mode()&os.ModeSymlink != 0 {
		return true
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return true
	}
	cur := filepath.VolumeName(abs) + string(filepath.Separator)
	for _, part := range strings.Split(strings.TrimPrefix(abs, cur), string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		if part != ".lumencortex" && part != ".agents" && part != ".claude" && part != ".omp" {
			continue
		}
		info, err := os.Lstat(cur)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// ReadWP8Source selects the exact source from the same read that supplied the
// cut. A missing or shadowed source cannot resolve to a namesake.
func (c WP8Catalog) ReadWP8Source(scope, source, id string) (WP8CatalogEntry, string, bool) {
	// Without full precedence visibility, a candidate winner may be shadowed.
	if c.Incomplete {
		return WP8CatalogEntry{}, "", false
	}
	for _, entry := range c.Entries {
		if entry.Scope != scope || entry.Source != source || entry.ID != id || entry.ShadowedBy != "" {
			continue
		}
		if entry.Error != "" || len(entry.content) > MaxSkillBytes || !utf8.ValidString(entry.content) {
			break
		}
		return entry, entry.content, true
	}
	return WP8CatalogEntry{}, "", false
}
