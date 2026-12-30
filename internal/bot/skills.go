package bot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/internal/skills/skillmeta"
)

const (
	skillFile        = "SKILL.md"
	maxPrivateSkills = 512
	maxSkillSnapshot = 1 << 20
)

// SkillInfo names an exact private directory, not a display name from YAML.
// Unlike SOUL and MEMORY, SKILL.md is ordinary Markdown with no revision header.
type SkillInfo struct {
	Name, Digest string
}

func validSkillName(name string) bool {
	return hostapi.ValidBotSkillName(name) && SafeText(name)
}

// Match directory entries, not just successful opens: a case-insensitive
// filesystem must not give the same document two CAS addresses. Linked and
// unrelated entries never become instructions or writable skill directories.
func skillDirs(r *safefs.Root, target string, creating bool) ([]string, bool, error) {
	entries, err := r.Entries("skills", maxPrivateSkills)
	if err != nil {
		return nil, false, err
	}
	names := make([]string, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	found := false
	for _, entry := range entries {
		if target != "" && strings.EqualFold(entry.Name, target) {
			if entry.Name != target || !entry.IsDir() {
				return nil, false, ErrInvalid
			}
			found = true
		}
		if !entry.IsDir() || !validSkillName(entry.Name) {
			continue
		}
		key := strings.ToLower(entry.Name)
		if seen[key] {
			return nil, false, ErrInvalid
		}
		seen[key] = true
		names = append(names, entry.Name)
	}
	if target != "" && !found {
		if !creating {
			return nil, false, os.ErrNotExist
		}
		if len(entries) == maxPrivateSkills {
			return nil, false, ErrInvalid
		}
	}
	return names, found, nil
}

// Only the canonical leaf participates. Never follow a case alias, link or
// supplemental resource, including when the caller expects an absent file.
func skillSize(r *safefs.Root, name string) (int64, error) {
	entries, err := r.Entries("skills/"+name, maxPrivateSkills)
	if err != nil {
		return 0, err
	}
	var size int64 = -1
	for _, entry := range entries {
		if strings.EqualFold(entry.Name, skillFile) {
			if entry.Name != skillFile || !entry.IsRegular() || entry.Size > hostapi.MaxBotSkillBytes {
				return 0, ErrInvalid
			}
			size = entry.Size
		}
	}
	if size < 0 {
		if len(entries) == maxPrivateSkills {
			return 0, ErrInvalid // adding the leaf would exceed the traversal limit
		}
		return 0, os.ErrNotExist
	}
	return size, nil
}

func openSkillDir(r *safefs.Root, path string) (*os.File, string, error) {
	d, err := r.OpenDirectory(path)
	if err != nil {
		return nil, "", err
	}
	id, err := directoryID(d, true)
	if err != nil {
		d.Close()
		return nil, "", err
	}
	return d, id, nil
}

func skillContent(d *os.File) (text, inode string, err error) {
	f, inode, err := openSkillFile(d)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", "", err
	}
	if info.Size() > hostapi.MaxBotSkillBytes {
		return "", "", ErrInvalid
	}
	raw, err := readPrivateFile(f, info)
	if err != nil {
		return "", "", err
	}
	text = string(raw)
	if !SafeText(text) {
		return "", "", ErrInvalid
	}
	return text, inode, nil
}

// SkillSnapshot pairs a private directory ID with its validated Markdown and
// decoded metadata so prompt construction never needs a second YAML pass.
type SkillSnapshot struct {
	ID, Content, Name, Description string
}

func loadSkill(r *safefs.Root, name string, limit int64) (SkillSnapshot, error) {
	d, _, err := openSkillDir(r, "skills/"+name)
	if err != nil {
		return SkillSnapshot{}, err
	}
	defer d.Close()
	size, err := skillSize(r, name)
	if err != nil {
		return SkillSnapshot{}, err
	}
	if size > limit {
		return SkillSnapshot{}, ErrInvalid
	}
	text, _, err := skillContent(d)
	if err != nil {
		return SkillSnapshot{}, err
	}
	if int64(len(text)) != size {
		return SkillSnapshot{}, ErrConflict
	}
	display, description, err := SkillMetadata(name, text)
	if err != nil {
		return SkillSnapshot{}, err
	}
	return SkillSnapshot{ID: name, Content: text, Name: display, Description: description}, nil
}

// WalkSkills captures a single bounded catalog under the same shared Home
// lock used by document readers. The visitor must not re-enter the Home.
func (h *Home) WalkSkills(ctx context.Context, visit func(SkillSnapshot) error) error {
	return h.access(false, func(r *safefs.Root, _ diskProfile) error {
		names, _, err := skillDirs(r, "", false)
		if err != nil {
			return err
		}
		slices.Sort(names)
		remaining := int64(maxSkillSnapshot)
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			skill, err := loadSkill(r, name, remaining)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			remaining -= int64(len(skill.Content))
			if err := visit(skill); err != nil {
				return err
			}
		}
		return ctx.Err()
	})
}

func (h *Home) ListSkills() ([]SkillInfo, error) {
	out := []SkillInfo{}
	err := h.WalkSkills(context.Background(), func(skill SkillSnapshot) error {
		out = append(out, SkillInfo{Name: skill.ID, Digest: digest([]byte(skill.Content))})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (h *Home) ReadSkill(name string) (Document, error) {
	if !validSkillName(name) {
		return Document{}, ErrInvalid
	}
	var doc Document
	err := h.access(false, func(r *safefs.Root, _ diskProfile) error {
		if _, _, err := skillDirs(r, name, false); err != nil {
			return err
		}
		skill, err := loadSkill(r, name, hostapi.MaxBotSkillBytes)
		if err != nil {
			return err
		}
		doc = Document{Content: skill.Content, Digest: digest([]byte(skill.Content))}
		return nil
	})
	return doc, err
}

// SkillMetadata validates the decoded name and description before publication
// and on every read from disk. Check before display truncation:
// YAML escapes or folding can introduce credentials or control characters.
func SkillMetadata(id, text string) (string, string, error) {
	name, description := skillmeta.Decode(id, text)
	if !SafeText(name) || !SafeText(description) {
		return "", "", ErrInvalid
	}
	return name, description, nil
}

func (h *Home) PutSkill(name, expectedDigest, content string) (Document, error) {
	if !validSkillName(name) || len(content) > hostapi.MaxBotSkillBytes || !SafeText(content) {
		return Document{}, ErrInvalid
	}
	if _, _, err := SkillMetadata(name, content); err != nil {
		return Document{}, err
	}
	data := []byte(content)
	if err := h.changeSkill(name, expectedDigest, data); err != nil {
		return Document{}, err
	}
	return Document{Content: content, Digest: digest(data)}, nil
}

func (h *Home) DeleteSkill(name, expectedDigest string) error {
	if !validSkillName(name) || expectedDigest == "" {
		return ErrInvalid
	}
	return h.changeSkill(name, expectedDigest, nil)
}

// A nil image deletes; a non-nil empty image is a real, zero-byte SKILL.md.
// Enforce the snapshot ceiling on writes too, so a successful edit cannot
// prevent future Turns from acquiring their immutable catalog.
func (h *Home) changeSkill(name, expected string, data []byte) error {
	return h.access(true, func(r *safefs.Root, _ diskProfile) error {
		names, found, err := skillDirs(r, name, expected == "")
		if err != nil {
			return err
		}
		if data != nil {
			remaining := int64(maxSkillSnapshot - len(data))
			for _, sibling := range names {
				if sibling == name {
					continue
				}
				size, err := skillSize(r, sibling)
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				if err != nil {
					return err
				}
				remaining -= size
				if remaining < 0 {
					return ErrInvalid
				}
			}
		}
		parent, id, err := openSkillDir(r, "skills")
		if err != nil {
			return err
		}
		defer parent.Close()
		if id != h.layout.Skills {
			return ErrConflict
		}
		if !found {
			if err := mkdirStage(parent, name, name); err != nil {
				return err
			}
			if err := parent.Sync(); err != nil {
				return err
			}
		}
		d, dirID, err := openSkillDir(r, "skills/"+name)
		if err != nil {
			return err
		}
		defer d.Close()
		var inode string
		if _, err := skillSize(r, name); err == nil {
			if expected == "" {
				return ErrConflict
			}
			var before string
			before, inode, err = skillContent(d)
			if err != nil {
				return err
			}
			if digest([]byte(before)) != expected {
				return ErrConflict
			}
		} else if !errors.Is(err, os.ErrNotExist) || expected != "" {
			return err
		}
		if current, err := safefs.PhysicalCatalogDirectory(h.SkillsDir); err != nil || current != id {
			return ErrConflict
		}
		if data == nil {
			err = removeSkill(parent, d, name, dirID, inode)
		} else {
			err = publish(filepath.Join(h.SkillsDir, name), dirID, skillFile, expected, data)
		}
		if err != nil {
			return err
		}
		if current, err := safefs.PhysicalCatalogDirectory(h.SkillsDir); err != nil || current != id {
			return ErrUnknown
		}
		return nil
	})
}
