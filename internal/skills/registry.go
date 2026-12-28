package skills

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"gopkg.in/yaml.v3"
)

var skillIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// ErrDisabledByConfig means an enable operation cannot change the effective state.
var ErrDisabledByConfig = errors.New("remove this skill from skills.disabled before enabling it")

// Registry reads skills from the roots of two scopes. Within a scope the roots are in precedence
// order; across scopes the project scope overrides the global one. Only a scope's LumenCortex root
// is written; the enablement of every skill of a scope, wherever it lives, is kept in that scope's
// state file beside its LumenCortex root, so another tool's files are never changed.
type Registry struct {
	mu       *sync.RWMutex // shared by all configuration views of the same writable roots
	global   []Root
	project  []Root
	disabled map[string]bool
}

// DefaultRoots lists only LumenCortex and .agents, in precedence order in both scopes.
func DefaultRoots(globalDir, home, workspace string) (global, project []Root) {
	if globalDir != "" {
		global = append(global, Root{Source: SourceLumenCortex, Path: filepath.Join(globalDir, "skills"), Writable: true})
	}
	if home != "" {
		global = append(global, Root{Source: SourceAgents, Path: filepath.Join(home, ".agents", "skills")})
	}
	if workspace != "" {
		project = append(project,
			Root{Source: SourceLumenCortex, Path: filepath.Join(workspace, ".lumencortex", "skills"), Writable: true},
			Root{Source: SourceAgents, Path: filepath.Join(workspace, ".agents", "skills")},
		)
	}
	return global, project
}

// NewRegistry takes the roots of each scope in precedence order. A scope has at most one writable
// root, and a root path appears once (a home directory that is also the workspace would otherwise
// list the same skills in both scopes).
func NewRegistry(global, project []Root) (*Registry, error) {
	seen := map[string]bool{}
	normalize := func(roots []Root) ([]Root, error) {
		out := make([]Root, 0, len(roots))
		writable := false
		for _, root := range roots {
			if root.Path == "" {
				continue
			}
			abs, err := filepath.Abs(root.Path)
			if err != nil {
				return nil, err
			}
			if seen[abs] {
				continue
			}
			seen[abs] = true
			if root.Writable {
				if writable {
					return nil, errors.New("a skill scope has at most one writable root")
				}
				writable = true
			}
			root.Path = abs
			out = append(out, root)
		}
		return out, nil
	}
	g, err := normalize(global)
	if err != nil {
		return nil, err
	}
	p, err := normalize(project)
	if err != nil {
		return nil, err
	}
	if len(g) == 0 && len(p) == 0 {
		return nil, errors.New("at least one skill root is required")
	}
	return &Registry{mu: new(sync.RWMutex), global: g, project: p}, nil
}

// WithConfig derives a view for one effective configuration without mutating the Engine's
// registry. Project roots retain their trust boundary even if repeated in the global list.
func (r *Registry) WithConfig(s config.Skills) *Registry {
	if r == nil || len(s.Roots) == 0 && len(s.Disabled) == 0 {
		return r
	}
	view := &Registry{mu: r.mu, global: r.global, project: r.project}
	if len(s.Disabled) > 0 {
		view.disabled = make(map[string]bool, len(s.Disabled))
		for _, id := range s.Disabled {
			view.disabled[id] = true
		}
	}
	if len(s.Roots) == 0 {
		return view
	}
	seen := make(map[string]bool, len(r.global)+len(r.project)+len(s.Roots))
	var dirs []os.FileInfo
	add := func(path string) bool {
		if seen[path] {
			return false
		}
		seen[path] = true
		// A second spelling (including a symlink or case alias) of a
		// project root must not make it eligible as an untrusted global.
		if info, err := os.Stat(path); err == nil {
			for _, dir := range dirs {
				if os.SameFile(info, dir) {
					return false
				}
			}
			dirs = append(dirs, info)
		}
		return true
	}
	for _, root := range r.global {
		add(root.Path)
	}
	for _, root := range r.project {
		add(root.Path)
	}
	view.global = make([]Root, len(r.global), len(r.global)+len(s.Roots))
	copy(view.global, r.global)
	home, _ := os.UserHomeDir()
	omp := config.OMPAgentDirForHome(home)
	for _, path := range s.Roots {
		if !add(path) {
			continue
		}
		// The Host contract represents other read-only Agent Skills roots as agents.
		source := SourceAgents
		switch {
		case home != "" && path == filepath.Join(home, ".claude", "skills"):
			source = SourceClaude
		case home != "" && path == filepath.Join(home, ".omp", "agent", "skills"),
			omp != "" && path == filepath.Join(omp, "skills"):
			source = SourceOMP
		}
		view.global = append(view.global, Root{Source: source, Path: path})
	}
	return view
}

// Roots returns a scope's roots in precedence order.
func (r *Registry) Roots(scope string) []Root {
	switch scope {
	case ScopeGlobal:
		return append([]Root(nil), r.global...)
	case ScopeProject:
		return append([]Root(nil), r.project...)
	}
	return nil
}

// List returns a scope's skills. The global and project lists include the skills a higher root of
// the same scope shadows (ShadowedBy set), so a conflict is visible; the effective list holds the
// winners only, which is what a run may use.
func (r *Registry) List(scope string) ([]Skill, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	switch scope {
	case ScopeGlobal, ScopeProject:
		all, _, err := r.scanScope(scope)
		if err != nil {
			return nil, err
		}
		state, err := loadState(r.statePath(scope))
		if err != nil {
			return nil, err
		}
		out := make([]Skill, 0, len(all))
		for _, item := range all {
			item.Enabled = r.enabledIn(state, item.ID, true)
			out = append(out, item.Skill)
		}
		return out, nil
	case ScopeEffective, "":
		items, _, err := r.rawEffective(true)
		if err != nil {
			return nil, err
		}
		return sortedSkills(items), nil
	default:
		return nil, errors.New("unknown skill scope")
	}
}

func (r *Registry) Content(scope, id string) (string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id = strings.TrimSpace(id)
	if !skillIDPattern.MatchString(id) {
		return "", errors.New("invalid skill id")
	}
	items, err := r.rawScope(scope)
	if err != nil {
		return "", err
	}
	item, ok := items[id]
	if !ok {
		return "", os.ErrNotExist
	}
	if item.Error != "" {
		return "", errors.New(item.Error)
	}
	return item.content, nil
}

// ErrPartialDelete means a skill was removed but its enablement could not be cleared.
var ErrPartialDelete = errors.New("skill deletion partially committed")

// The writable directory and its state must not redirect a workspace write to
// another scope. Missing components are created by the regular atomic writer.
func (r *Registry) mutationRoot(scope, id string) (Root, error) {
	if strings.HasPrefix(id, ".") || !skillIDPattern.MatchString(id) {
		return Root{}, errors.New("invalid skill id")
	}
	root, err := r.writableRoot(scope)
	if err != nil {
		return Root{}, err
	}
	for _, path := range []string{filepath.Dir(root.Path), root.Path, r.statePath(scope)} {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return Root{}, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return Root{}, errors.New("skill write location is a symbolic link")
		}
	}
	return root, nil
}

// Save writes a skill into the scope's LumenCortex root. A skill of the same id in another tool's
// root stays where it is; the saved copy shadows it.
func (r *Registry) Save(scope, id, content string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	id = strings.TrimSpace(id)
	if strings.TrimSpace(content) == "" {
		return errors.New("skill content is required")
	}
	if len(content) > MaxSkillBytes {
		return errors.New("skill content exceeds 128 KiB limit")
	}
	root, err := r.mutationRoot(scope, id)
	if err != nil {
		return err
	}
	dir := filepath.Join(root.Path, id)
	if info, err := os.Lstat(dir); err == nil && info.Mode()&os.ModeSymlink != 0 {
		// A linked skill belongs to whatever the link points at; writing through it would change
		// another tool's or repository's files.
		return fmt.Errorf("skill %s is a link to %s: edit it where it lives", id, resolvedOr(dir))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, "SKILL.md")
	return writeFileAtomic(path, []byte(content), 0o644)
}

// Delete removes a skill from the scope's LumenCortex root and forgets its enablement. A skill that
// lives only in another tool's root is refused: LumenCortex does not delete files it did not write.
func (r *Registry) Delete(scope, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	id = strings.TrimSpace(id)
	root, err := r.mutationRoot(scope, id)
	if err != nil {
		return err
	}
	dir := filepath.Join(root.Path, id)
	info, err := os.Lstat(dir)
	switch {
	case os.IsNotExist(err):
		all, _, scanErr := r.scanScope(scope)
		if scanErr != nil {
			return scanErr
		}
		for _, item := range all {
			if item.ID == id {
				return fmt.Errorf("skill %s is read-only here (%s): remove it with the tool that installed it, or disable it", id, item.Root)
			}
		}
		return os.ErrNotExist
	case err != nil:
		return err
	case info.Mode()&os.ModeSymlink != 0:
		return fmt.Errorf("skill %s is a link to %s: remove the link yourself or disable it", id, resolvedOr(dir))
	}
	state, err := loadState(r.statePath(scope))
	if err != nil {
		return err
	}
	removeErr := os.Remove(filepath.Join(dir, "SKILL.md"))
	if removeErr != nil && !os.IsNotExist(removeErr) {
		return removeErr
	}
	removedDir := os.Remove(dir) == nil // only when empty: other files a user put there stay
	delete(state.Skills, id)
	err = saveState(r.statePath(scope), state)
	if err != nil && (removeErr == nil || removedDir) {
		return errors.Join(ErrPartialDelete, err)
	}
	return err
}

// SetEnabled records whether a skill is used, in the scope's state file. It works for every skill,
// including one in another tool's root, because it never touches the skill's files. A project
// setting overrides the global one for that workspace.
func (r *Registry) SetEnabled(scope, id string, enabled bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	id = strings.TrimSpace(id)
	if _, err := r.mutationRoot(scope, id); err != nil {
		return err
	}
	effective, _, err := r.rawEffective(true)
	if err != nil {
		return err
	}
	if _, ok := effective[id]; !ok {
		return fmt.Errorf("unknown skill: %s: %w", id, os.ErrNotExist)
	}
	if scope == ScopeGlobal {
		global, _, err := r.winners(ScopeGlobal)
		if err != nil {
			return err
		}
		if _, ok := global[id]; !ok {
			return fmt.Errorf("skill is not defined in global scope: %s: %w", id, os.ErrNotExist)
		}
	}
	if enabled && r.disabled[id] {
		return ErrDisabledByConfig
	}
	state, err := loadState(r.statePath(scope))
	if err != nil {
		return err
	}
	state.Skills[id] = stateEntry{Enabled: enabled}
	return saveState(r.statePath(scope), state)
}

// Eligible lists only usable metadata. Unlike Prompt it neither builds system
// text nor reads untrusted project bodies to produce a withheld-skills report.
func (r *Registry) Eligible(includeProject bool) ([]Skill, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	items, _, err := r.rawEffective(includeProject)
	if err != nil {
		return nil, err
	}
	out := make([]Skill, 0, len(items))
	for _, item := range items {
		if item.eligible() {
			out = append(out, item.Skill)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s Skill) eligible() bool { return s.Enabled && s.Error == "" }

// Prompt returns the skills catalog of a run and the immutable snapshot of eligible skills it offers.
// The catalog names each enabled skill and its description, nothing more: a skill's instructions
// reach the model only when it loads them with read_skill (progressive disclosure), while Eligible
// retains every enabled, error-free skill (with its SKILL.md body) so read_skill(query/offset) and
// read_skill(id) share the exact same run snapshot.
func (r *Registry) Prompt(opts PromptOptions) (PromptResult, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	items, warnings, err := r.rawEffective(opts.IncludeProject)
	if err != nil {
		return PromptResult{}, err
	}
	result := PromptResult{Warnings: warnings}
	if !opts.IncludeProject {
		project, _, err := r.winners(ScopeProject)
		if err != nil {
			return PromptResult{}, err
		}
		state, err := loadState(r.statePath(ScopeProject))
		if err != nil {
			return PromptResult{}, err
		}
		for _, item := range sortedRaw(project) {
			if r.disabled[item.ID] {
				continue
			}
			item.Enabled = r.enabledIn(state, item.ID, true)
			result.Withheld = append(result.Withheld, item.Skill)
		}
	}
	var lines strings.Builder
	var compactLines strings.Builder
	const footerReserve = 128
	fullBudget := MaxCatalogBytes - len(catalogPreamble) - footerReserve
	compactBudget := MaxCompactCatalogBytes - len(compactCatalogPreamble) - footerReserve
	fullStopped := false
	compactStopped := false
	compactListed := 0
	for _, item := range sortedRaw(items) {
		if !item.eligible() {
			continue
		}
		result.Eligible = append(result.Eligible, SnapshottedSkill{
			Skill:   item.Skill,
			Content: item.content,
		})
		if !fullStopped {
			line := catalogLine(item.Skill)
			if lines.Len()+len(line) <= fullBudget {
				lines.WriteString(line)
				result.Included = append(result.Included, item.Skill)
			} else {
				// Stop inline inclusion on the first omitted item so Eligible[0:len(Included)] stays
				// strictly contiguous and read_skill(offset=len(Included)) never skips an omitted skill.
				fullStopped = true
			}
		}
		if !compactStopped {
			cLine := compactCatalogLine(item.Skill)
			if compactLines.Len()+len(cLine) <= compactBudget {
				compactLines.WriteString(cLine)
				compactListed++
			} else {
				compactStopped = true
			}
		}
	}
	if len(result.Eligible) == 0 {
		return result, nil
	}
	text := catalogPreamble + lines.String()
	if omitted := len(result.Eligible) - len(result.Included); omitted > 0 {
		text += fmt.Sprintf(catalogFooter, omitted, len(result.Included))
	}
	result.Text = text

	compactText := compactCatalogPreamble + compactLines.String()
	if compactOmitted := len(result.Eligible) - compactListed; compactOmitted > 0 {
		compactText += fmt.Sprintf(catalogFooter, compactOmitted, compactListed)
	}
	result.CompactText = compactText
	return result, nil
}

// MaxCatalogBytes bounds the skills catalog in the system prompt.
const MaxCatalogBytes = 32 << 10

const skillRouting = "If offered, call read_skill(id) for each match before probing or writing; read large skills separately. " +
	"Match by meaning across languages: consider both the task domain and deliverable intent. " +
	"Match skills to the requested deliverable and its purpose, not merely its implementation medium. " +
	"When an applicable skill contains guidance intended for a different deliverable, retain transferable technical guidance without importing unrelated presentation conventions. " +
	"Repository rules, mandatory workflows and applicable accessibility requirements still apply. " +
	"Do not preload unrelated skills. Follow matching skills unless they conflict with higher-priority instructions, host rules or user constraints. Never add optional verification the user declined. " +
	"Use read_skill(id, path) for needed files relative to the skill directory. Browse with read_skill(query/offset) only for missing matches.\n\n"

const catalogPreamble = "Skills (ids and descriptions only): " + skillRouting
const compactCatalogPreamble = "Skills (compact triggers): " + skillRouting
const catalogFooter = "\n(%d more enabled skills are not listed: if needed, use read_skill with offset=%d or query.)\n"

func catalogLine(s Skill) string {
	label := "`" + s.ID + "`"
	if s.Name != "" && s.Name != s.ID {
		label += " (" + s.Name + ")"
	}
	description := strings.Join(strings.Fields(s.Description), " ")
	if description == "" {
		description = "no description"
	}
	return "- " + label + ": " + description + "\n"
}

func compactCatalogLine(s Skill) string {
	description := strings.Join(strings.Fields(s.Description), " ")
	if description == "" {
		description = "no description"
	}
	if len(description) > CompactTriggerBytes {
		description = truncateRunes(description, CompactTriggerBytes-len("…")) + "…"
	}
	return "- `" + s.ID + "`: " + description + "\n"
}

// ReadResource reads one file or directory of a skill: "" (or "SKILL.md") is its instructions,
// another path is relative to the skill directory. The path must stay inside the directory the
// skill resolves to, also through links, and files are text only and bounded.
func ReadResource(s Skill, rel string) (Resource, error) {
	dir := filepath.Dir(s.Path)
	base, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return Resource{}, fmt.Errorf("skill %s is unavailable: %w", s.ID, err)
	}
	rel = strings.TrimSpace(rel)
	if rel == "" {
		rel = "SKILL.md"
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return Resource{}, fmt.Errorf("path %q is outside skill %s", rel, s.ID)
	}
	target, err := filepath.EvalSymlinks(filepath.Join(base, clean))
	if err != nil {
		return Resource{}, fmt.Errorf("skill %s has no %s", s.ID, filepath.ToSlash(clean))
	}
	if target != base && !strings.HasPrefix(target, base+string(filepath.Separator)) {
		return Resource{}, fmt.Errorf("path %q is outside skill %s", rel, s.ID)
	}
	out := Resource{ID: s.ID, Path: filepath.ToSlash(clean)}
	info, err := os.Stat(target)
	if err != nil {
		return Resource{}, err
	}
	if info.IsDir() {
		entries, err := os.ReadDir(target)
		if err != nil {
			return Resource{}, err
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			if len(out.Entries) == MaxResourceEntries {
				out.Truncated = true
				break
			}
			name := entry.Name()
			if entry.IsDir() {
				name += "/"
			}
			out.Entries = append(out.Entries, name)
		}
		return out, nil
	}
	f, err := os.Open(target)
	if err != nil {
		return Resource{}, err
	}
	defer f.Close()
	buf := make([]byte, MaxResourceBytes+1)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return Resource{}, err
	}
	buf = buf[:n]
	if len(buf) > MaxResourceBytes {
		buf, out.Truncated = buf[:MaxResourceBytes], true
		for len(buf) > 0 && !utf8.Valid(buf) {
			buf = buf[:len(buf)-1] // do not end inside a rune
		}
	}
	if !utf8.Valid(buf) || strings.IndexByte(string(buf), 0) >= 0 {
		return Resource{}, fmt.Errorf("%s in skill %s is not a text file", out.Path, s.ID)
	}
	out.Content = string(buf)
	return out, nil
}

func (r *Registry) rawScope(scope string) (map[string]rawSkill, error) {
	switch scope {
	case ScopeGlobal, ScopeProject:
		items, _, err := r.winners(scope)
		if err != nil {
			return nil, err
		}
		state, err := loadState(r.statePath(scope))
		if err != nil {
			return nil, err
		}
		for id, item := range items {
			item.Enabled = r.enabledIn(state, id, true)
			items[id] = item
		}
		return items, nil
	case ScopeEffective, "":
		items, _, err := r.rawEffective(true)
		return items, err
	default:
		return nil, errors.New("unknown skill scope")
	}
}

// rawEffective merges the scopes by id, project overriding global. includeProject false merges the
// global scope only: it is the prompt of a run in an untrusted workspace (ADR-0013).
func (r *Registry) rawEffective(includeProject bool) (map[string]rawSkill, []string, error) {
	global, globalWarns, err := r.winners(ScopeGlobal)
	if err != nil {
		return nil, nil, err
	}
	warnings := append([]string(nil), globalWarns...)
	project := map[string]rawSkill{}
	if includeProject {
		var projectWarns []string
		if project, projectWarns, err = r.winners(ScopeProject); err != nil {
			return nil, nil, err
		}
		warnings = append(warnings, projectWarns...)
	}
	globalState, err := loadState(r.statePath(ScopeGlobal))
	if err != nil {
		return nil, nil, err
	}
	projectState, err := loadState(r.statePath(ScopeProject))
	if err != nil {
		return nil, nil, err
	}
	out := make(map[string]rawSkill, len(global)+len(project))
	for id, item := range global {
		item.Enabled = r.enabledIn(globalState, id, true)
		// A project can opt out of an inherited skill, but only a trusted project may
		// re-enable one the user disabled globally.
		if includeProject || item.Enabled {
			item.Enabled = r.enabledIn(projectState, id, item.Enabled)
		}
		out[id] = item
	}
	for id, item := range project {
		item.Enabled = r.enabledIn(projectState, id, true)
		if _, ok := global[id]; ok {
			item.Overridden = true
		}
		out[id] = item
	}
	return out, warnings, nil
}

// winners is a scope's skills by id, the first root that has an id providing it.
func (r *Registry) winners(scope string) (map[string]rawSkill, []string, error) {
	all, warnings, err := r.scanScope(scope)
	if err != nil {
		return nil, nil, err
	}
	out := make(map[string]rawSkill, len(all))
	for _, item := range all {
		if item.ShadowedBy == "" {
			out[item.ID] = item
		}
	}
	return out, warnings, nil
}

// scanScope lists every skill of a scope's roots, sorted by id then precedence, marking the ones a
// higher root shadows.
func (r *Registry) scanScope(scope string) ([]rawSkill, []string, error) {
	roots := r.global
	if scope == ScopeProject {
		roots = r.project
	}
	winner := map[string]string{}
	var out []rawSkill
	var warnings []string
	for _, root := range roots {
		items, truncated, err := scanRoot(root, scope)
		if err != nil {
			return nil, nil, err
		}
		if truncated {
			warnings = append(warnings, fmt.Sprintf("skill root %s exceeds the %d-skill per-root limit; remaining skills were truncated", root.Path, MaxSkills))
		}
		for _, item := range items {
			if owner, ok := winner[item.ID]; ok {
				item.ShadowedBy = owner
			} else {
				winner[item.ID] = scope + ":" + root.Source
			}
			out = append(out, item)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, warnings, nil
}

// scanRoot reads <root>/<id>/SKILL.md. A skill directory may be a symbolic link (how skill
// installers share one copy between tools); it is followed one level and reported as linked. A
// root that does not exist has no skills.
func scanRoot(root Root, scope string) ([]rawSkill, bool, error) {
	entries, err := os.ReadDir(root.Path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		if root.Writable {
			return nil, false, err
		}
		// Another tool's directory that cannot be read hides its skills; it does not stop runs.
		return nil, false, nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var out []rawSkill
	truncated := false
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !skillIDPattern.MatchString(name) {
			continue
		}
		dir := filepath.Join(root.Path, name)
		linked := entry.Type()&os.ModeSymlink != 0
		if !entry.IsDir() && !linked {
			continue
		}
		if len(out) >= MaxSkills {
			truncated = true
			break
		}
		item := rawSkill{dir: dir, Skill: Skill{
			ID: name, Name: name, Scope: scope, Source: root.Source, Root: root.Path,
			Path: filepath.Join(dir, "SKILL.md"), Linked: linked, ReadOnly: !root.Writable || linked, Enabled: true,
		}}
		if linked {
			real, err := filepath.EvalSymlinks(dir)
			if err != nil {
				item.Error = "broken link: " + linkTarget(dir)
				out = append(out, item)
				continue
			}
			item.RealPath = real
			if info, err := os.Stat(real); err != nil || !info.IsDir() {
				continue
			}
		}
		info, err := os.Stat(item.Path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			item.Error = err.Error()
			out = append(out, item)
			continue
		}
		item.Bytes = info.Size()
		if info.Size() > MaxSkillBytes {
			item.Error = "SKILL.md exceeds 128 KiB limit"
			out = append(out, item)
			continue
		}
		raw, err := safefs.ReadRegular(item.Path, info, MaxSkillBytes)
		if err != nil {
			item.Error = err.Error()
			out = append(out, item)
			continue
		}
		item.content = string(raw)
		item.Name, item.Description = parseMetadata(item.ID, item.content)
		out = append(out, item)
	}
	return out, truncated, nil
}

func (r *Registry) writableRoot(scope string) (Root, error) {
	roots := r.global
	switch scope {
	case ScopeGlobal:
	case ScopeProject:
		roots = r.project
	default:
		return Root{}, errors.New("skill write scope must be global or project")
	}
	for _, root := range roots {
		if root.Writable {
			return root, nil
		}
	}
	return Root{}, fmt.Errorf("%s skill root is unavailable", scope)
}

func (r *Registry) statePath(scope string) string {
	root, err := r.writableRoot(scope)
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(root.Path), "skills-state.json")
}

func (r *Registry) enabledIn(state stateFile, id string, fallback bool) bool {
	if r.disabled[id] {
		return false
	}
	if entry, ok := state.Skills[id]; ok {
		return entry.Enabled
	}
	return fallback
}

func loadState(path string) (stateFile, error) {
	state := stateFile{Skills: map[string]stateEntry{}}
	if path == "" {
		return state, nil
	}
	raw, err := safefs.ReadRegular(path, nil, MaxStateBytes)
	if os.IsNotExist(err) {
		return state, nil
	}
	if errors.Is(err, safefs.ErrLimit) {
		return state, errors.New("skill state exceeds runtime limit")
	}
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return state, err
	}
	if state.Skills == nil {
		state.Skills = map[string]stateEntry{}
	}
	return state, nil
}

func saveState(path string, state stateFile) error {
	if path == "" {
		return errors.New("skill state path is unavailable")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	if len(raw) > MaxStateBytes {
		return errors.New("skill state exceeds runtime limit")
	}
	return writeFileAtomic(path, append(raw, '\n'), 0o600)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func sortedRaw(items map[string]rawSkill) []rawSkill {
	out := make([]rawSkill, 0, len(items))
	for _, item := range items {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func sortedSkills(items map[string]rawSkill) []Skill {
	raw := sortedRaw(items)
	out := make([]Skill, len(raw))
	for i, item := range raw {
		out[i] = item.Skill
	}
	return out
}

func linkTarget(path string) string {
	target, err := os.Readlink(path)
	if err != nil {
		return path
	}
	return target
}

func resolvedOr(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return linkTarget(path)
}

// parseMetadata reads name and description from the YAML frontmatter of a SKILL.md (quoted,
// folded and block scalars all work); without a description, the first prose line stands in.
func parseMetadata(id, content string) (string, string) {
	name, description := id, ""
	normalized := strings.ReplaceAll(strings.TrimPrefix(content, "\ufeff"), "\r\n", "\n")
	body := normalized
	if strings.HasPrefix(normalized, "---\n") {
		rest := normalized[4:]
		end := strings.Index(rest, "\n---")
		if strings.HasPrefix(rest, "---") {
			end = -1
			body = rest[3:]
		}
		if end >= 0 {
			front := rest[:end]
			body = rest[end+4:]
			var meta struct {
				Name        any `yaml:"name"`
				Description any `yaml:"description"`
			}
			if yaml.Unmarshal([]byte(front), &meta) == nil {
				if v, ok := meta.Name.(string); ok && strings.TrimSpace(v) != "" {
					name = strings.TrimSpace(v)
				}
				if v, ok := meta.Description.(string); ok {
					description = strings.TrimSpace(v)
				}
			} else {
				name, description = lineMetadata(id, front)
			}
		}
	}
	if description == "" {
		for _, line := range strings.Split(body, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") || line == "---" {
				continue
			}
			description = line
			break
		}
	}
	return truncateRunes(name, 128), truncateRunes(description, MaxDescriptionBytes)
}

// lineMetadata is the fallback for frontmatter YAML cannot parse: single-line key: value pairs.
func lineMetadata(id, front string) (string, string) {
	name, description := id, ""
	for _, line := range strings.Split(front, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), "`'\"")
		switch strings.TrimSpace(key) {
		case "name":
			if value != "" {
				name = value
			}
		case "description":
			description = value
		}
	}
	return name, description
}

// truncateRunes cuts s to at most n bytes without splitting a rune.
func truncateRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
