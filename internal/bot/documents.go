package bot

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/safefs"
)

const (
	Soul        = "SOUL.md"
	Memory      = "MEMORY.md"
	maxDocument = 8 << 10
)

type Document struct {
	Content  string
	Digest   string
	Revision int64
}

func digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func readPrivate(r *safefs.Root, name string, limit int64) ([]byte, error) {
	f, info, err := r.OpenRegular(name, limit)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readPrivateFile(f, info)
}

func readPrivateFile(f *os.File, info os.FileInfo) ([]byte, error) {
	if err := checkFile(f); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
	if err != nil {
		return nil, err
	}
	end, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != info.Size() || end.Size() != info.Size() || !end.ModTime().Equal(info.ModTime()) {
		return nil, ErrConflict
	}
	return b, nil
}

// Keep revision and body in one published inode. Hash the complete image so
// that clearing or restoring a previous body never revives an old CAS token.
func encodeDocument(name string, revision int64, content string) []byte {
	return fmt.Appendf(nil, "<!-- lcx-bot-v1 %s %d -->\n%s", name, revision, content)
}

func readDocument(r *safefs.Root, name string) (Document, error) {
	b, err := readPrivate(r, name, maxDocument+64)
	if err != nil {
		return Document{}, err
	}
	header, body, ok := bytes.Cut(b, []byte("\n"))
	if !ok {
		return Document{}, ErrInvalid
	}
	s, ok := strings.CutPrefix(string(header), "<!-- lcx-bot-v1 "+name+" ")
	n, end := strings.CutSuffix(s, " -->")
	revision, err := strconv.ParseInt(n, 10, 64)
	if !ok || !end || err != nil || revision < 1 || strconv.FormatInt(revision, 10) != n {
		return Document{}, ErrInvalid
	}
	content := string(body)
	if !validContent(name, content) {
		return Document{}, ErrInvalid
	}
	return Document{Content: content, Digest: digest(b), Revision: revision}, nil
}

func checkDocuments(r *safefs.Root) error {
	for _, name := range []string{Soul, Memory} {
		if _, err := readDocument(r, name); err != nil {
			return err
		}
	}
	return nil
}

func (h *Home) ReadDocument(name string) (Document, error) {
	if name != Soul && name != Memory {
		return Document{}, ErrInvalid
	}
	var doc Document
	err := h.access(false, func(r *safefs.Root, _ diskProfile) error {
		var err error
		doc, err = readDocument(r, name)
		return err
	})
	return doc, err
}

func (h *Home) WriteDocument(name, expectedDigest, content string) (Document, error) {
	if !validContent(name, content) || expectedDigest == "" {
		return Document{}, ErrInvalid
	}
	var doc Document
	err := h.access(true, func(r *safefs.Root, _ diskProfile) error {
		before, err := readDocument(r, name)
		if err != nil {
			return err
		}
		if before.Digest != expectedDigest || before.Revision == math.MaxInt64 {
			return ErrConflict
		}
		data := encodeDocument(name, before.Revision+1, content)
		if err = publish(h.root, h.layout.Root, name, expectedDigest, data); err != nil {
			return err
		}
		doc = Document{Content: content, Digest: digest(data), Revision: before.Revision + 1}
		return nil
	})
	return doc, err
}

// The caller holds the Home lock or owns an unpublished stage. Recheck the
// parent and expected bytes on the actual publication descriptor as well.
func publish(root, parentID, name, expected string, data []byte) error {
	path := filepath.Join(root, name)
	pin, err := safefs.PinCatalogDocument(path)
	if err != nil {
		return err
	}
	defer pin.Close()
	if pin.ParentID() != parentID {
		return ErrConflict
	}
	limit := maxDocument + 64
	if name == skillFile {
		limit = hostapi.MaxBotSkillBytes
	}
	before, exists, err := pin.Read(limit)
	if err != nil {
		return err
	}
	if exists != (expected != "") || exists && digest(before) != expected {
		return ErrConflict
	}
	p := safefs.NewPublication(path, expected, digest(data))
	if err = publicationResult(pin.Publish(p, data)); err != nil {
		return err
	}
	if current, e := safefs.PhysicalCatalogDirectory(root); e != nil || current != parentID {
		return ErrUnknown
	}
	return nil
}

func publicationResult(p safefs.Publication, err error) error {
	if err == nil && p.Outcome == safefs.DurablyPublished {
		return nil
	}
	if errors.Is(err, safefs.ErrSaveUnpublished) {
		return err
	}
	return fmt.Errorf("%w: %s", ErrUnknown, p.Stage)
}
