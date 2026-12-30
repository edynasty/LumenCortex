package opencodeimport

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/chatimport"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/pluginapi"
)

type recordFunc func(msg, part, kind string, data []byte) error

type fingerprint struct {
	sum  [sha256.Size]byte
	size int64
}

// Snapshot fingerprints the same records as LoadSession without constructing
// messages or running a plugin. A root digest also binds all its child digests.
func Snapshot(ctx context.Context, req pluginapi.ImportLoadRequest) (string, int64, error) {
	fp, err := selected(ctx, req, nil)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(fp.sum[:]), fp.size, nil
}

func (Plugin) LoadSession(ctx context.Context, req pluginapi.ImportLoadRequest) (*pluginapi.ImportBundle, error) {
	var bundle pluginapi.ImportBundle
	fp, err := selected(ctx, req, &bundle)
	if err != nil {
		return nil, err
	}
	bundle.Root.SHA256 = hex.EncodeToString(fp.sum[:])
	return &bundle, nil
}

func selected(ctx context.Context, req pluginapi.ImportLoadRequest, bundle *pluginapi.ImportBundle) (fingerprint, error) {
	var fp fingerprint
	if err := ctx.Err(); err != nil {
		return fp, err
	}
	dir := sourceRoot(req.Root)
	rel, ok := strings.CutPrefix(req.Path, dir+string(filepath.Separator))
	if !ok {
		return fp, errSelection
	}
	backing, ok := BackingFile(rel)
	if !ok {
		return fp, errSelection
	}
	id := filepath.Base(rel)
	if backing == rel {
		id = strings.TrimSuffix(id, ".json")
	}
	err := withCatalog(ctx, dir, func(c *catalog) error {
		h := c.items[id]
		if h == nil || h.rel != rel || (bundle != nil && h.ParentID != "") {
			return errSelection
		}
		var out *pluginapi.ImportTranscript
		if bundle != nil {
			out = &bundle.Root
		}
		var err error
		fp, err = c.consume(ctx, h, out, maxBytes)
		if err != nil || h.ParentID != "" || len(h.children) == 0 {
			return err
		}
		tree := sha256.New()
		tree.Write(fp.sum[:])
		remaining, count := 2*maxBytes-fp.size, 0
		var walk func(*header, string, int) error
		walk = func(parent *header, key string, depth int) error {
			slices.SortFunc(parent.children, func(a, b *header) int { return strings.Compare(a.ID, b.ID) })
			for _, child := range parent.children {
				if depth >= 4 || count >= 100 {
					if bundle != nil {
						bundle.ChildrenSkipped++
					}
					continue
				}
				var transcript *pluginapi.ImportTranscript
				if bundle != nil {
					transcript = &pluginapi.ImportTranscript{Key: child.ID, ParentKey: key}
				}
				part, err := c.consume(ctx, child, transcript, min(maxBytes, remaining))
				if err != nil {
					return err
				}
				tree.Write(part.sum[:])
				remaining -= part.size
				count++
				if bundle != nil {
					transcript.SHA256 = hex.EncodeToString(part.sum[:])
					bundle.Children = append(bundle.Children, *transcript)
				}
				if err := walk(child, child.ID, depth+1); err != nil {
					return err
				}
			}
			return ctx.Err()
		}
		if err := walk(h, "", 0); err != nil {
			return err
		}
		tree.Sum(fp.sum[:0])
		return nil
	})
	return fp, err
}

// Frame variable-length fields so neither moving a part to a different
// message nor splicing two records can preserve a selected transcript's hash.
func (c *catalog) consume(ctx context.Context, h *header, out *pluginapi.ImportTranscript, limit int64) (fingerprint, error) {
	var fp fingerprint
	digest := sha256.New()
	var frame [8]byte
	write := func(raw []byte) {
		binary.BigEndian.PutUint64(frame[:], uint64(len(raw)))
		digest.Write(frame[:])
		digest.Write(raw)
		fp.size += int64(len(raw))
	}
	metadata, err := json.Marshal(h)
	if err != nil {
		return fp, err
	}
	write([]byte(h.rel))
	write(metadata)
	if fp.size > limit {
		return fp, safefs.ErrLimit
	}
	var p projection
	if out != nil {
		s := h.summary(c.dir)
		out.SourceID, out.Path, out.ParentSession = s.ID, s.Path, h.ParentID
		out.Title, out.Cwd, out.Goal = s.Title, s.Cwd, s.Title
		out.CreatedAt, out.UpdatedAt, out.ModTime = s.CreatedAt, s.UpdatedAt, s.UpdatedAt
		p = projection{header: h, out: out, byID: make(map[string]*message)}
	}
	records := 0
	read := c.fileRecords
	if strings.HasPrefix(h.rel, c.db+"/") {
		read = c.sqlRecords
	}
	err = read(ctx, h, func(msg, part, kind string, raw []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !chatimport.ValidID(msg) || (part != "" && !chatimport.ValidID(part)) {
			return errSelection
		}
		records++
		if records > maxRecords || fp.size+int64(len(raw)+len(msg)+len(part)+len(kind)) > limit {
			return safefs.ErrLimit
		}
		write([]byte(msg))
		write([]byte(part))
		write([]byte(kind))
		write(raw)
		if out != nil {
			return p.add(msg, part, kind, raw)
		}
		return nil
	})
	if err != nil {
		return fp, err
	}
	if out != nil {
		out.Size = fp.size
		if err := p.finish(); err != nil {
			return fp, err
		}
	}
	digest.Sum(fp.sum[:0])
	return fp, ctx.Err()
}
