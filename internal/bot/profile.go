package bot

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"strings"

	"github.com/edynasty/LumenCortex/internal/safefs"
)

const profileFile = "bot.json"

type Profile struct {
	SchemaVersion int    `json:"schemaVersion"`
	ID            string `json:"id"`
	DisplayName   string `json:"displayName"`
	Agent         string `json:"agent"`
	Enabled       bool   `json:"enabled"`
	Revision      int64  `json:"revision"`
	DBIncarnation string `json:"dbIncarnation,omitempty"`
}

type diskProfile struct {
	Profile
	Layout layout `json:"layout"`
}

var incarnationPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

func (p Profile) valid() bool {
	return p.SchemaVersion == 1 && ValidID(p.ID) && p.Agent == "agent" && p.Revision > 0 &&
		len(p.DisplayName) > 0 && len(p.DisplayName) <= 128 && strings.TrimSpace(p.DisplayName) == p.DisplayName &&
		!strings.ContainsRune(p.DisplayName, '\n') && SafeText(p.DisplayName) &&
		(p.DBIncarnation == "" && !p.Enabled || incarnationPattern.MatchString(p.DBIncarnation) && SafeText(p.DBIncarnation))
}

func loadProfile(r *safefs.Root, id string, l layout) (diskProfile, error) {
	raw, err := readPrivate(r, profileFile, 4096)
	if err != nil {
		return diskProfile{}, err
	}
	var p diskProfile
	if json.Unmarshal(raw, &p) != nil || !p.valid() || p.ID != id || p.Layout != l {
		return diskProfile{}, ErrInvalid
	}
	// This is a machine-owned commit record. Reject omitted, extra, ambiguous
	// (including duplicate) fields and any noncanonical representation.
	canonical, err := json.Marshal(p)
	if err != nil || !bytes.Equal(canonical, raw) {
		return diskProfile{}, ErrInvalid
	}
	return p, nil
}

func saveProfile(root string, l layout, expected string, p Profile) error {
	data, err := json.Marshal(diskProfile{Profile: p, Layout: l})
	if err != nil {
		return err
	}
	return publish(root, l.Root, profileFile, expected, data)
}

// SetEnabled never clears or replaces a pinned logical database identity.
// A failed or indeterminate publication leaves this handle at its old revision.
func (h *Home) SetEnabled(enabled bool, incarnation string) error {
	return h.access(true, func(r *safefs.Root, current diskProfile) error {
		if h.original != current.Profile || h.Profile != h.original || current.Revision == math.MaxInt64 {
			return ErrConflict
		}
		next := current.Profile
		if incarnation != "" && incarnation != next.DBIncarnation {
			if next.DBIncarnation != "" {
				return ErrConflict
			}
			if !enabled {
				return ErrInvalid
			}
			next.DBIncarnation = incarnation
		}
		next.Enabled = enabled
		next.Revision++
		if !next.valid() {
			return ErrInvalid
		}
		if enabled {
			if err := checkDocuments(r); err != nil {
				return err
			}
		}
		before, err := json.Marshal(current)
		if err != nil {
			return err
		}
		if err = saveProfile(h.root, h.layout, digest(before), next); err != nil {
			return err
		}
		h.Profile, h.original = next, next
		return nil
	})
}
