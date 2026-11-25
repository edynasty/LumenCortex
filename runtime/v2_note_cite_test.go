package runtime

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitBlobID is the object id git hash-object gives content with no filters (SHA-1 object format).
func gitBlobID(content []byte) string {
	sum := sha1.Sum(append([]byte(fmt.Sprintf("blob %d\x00", len(content))), content...))
	return hex.EncodeToString(sum[:])
}

// A cite needs a blob id from Git. Without Git on PATH an existing regular file is not verifiable, so the
// note is refused with that reason and nothing is recorded; with Git back on PATH the same file cites its
// blob id, outside any repository.
func TestV2NoteCiteNamesGitWhenNoBlobIsHashed(t *testing.T) {
	workspace := t.TempDir()
	content := []byte("retry loop ignores ctx cancellation\n")
	if err := os.WriteFile(filepath.Join(workspace, "notes.txt"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	cite := citeIn(workspace)
	originalPath := os.Getenv("PATH")

	t.Setenv("PATH", t.TempDir())
	cites, err := cite(context.Background(), []string{"notes.txt"})
	if err == nil || len(cites) != 0 {
		t.Fatalf("cites=%v err=%v, want a refused cite", cites, err)
	}
	for _, want := range []string{"Git", "no citation recorded"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal %q does not name %q", err, want)
		}
	}

	t.Setenv("PATH", originalPath)
	t.Run("cites the blob with git on PATH", func(t *testing.T) {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("git is not installed")
		}
		cites, err := cite(context.Background(), []string{"notes.txt"})
		if err != nil {
			t.Fatalf("cite with Git on PATH: %v", err)
		}
		if len(cites) != 1 || cites[0].Path != "notes.txt" || cites[0].Blob != gitBlobID(content) {
			t.Fatalf("cites = %+v, want notes.txt at %s", cites, gitBlobID(content))
		}
	})

	if _, err := cite(context.Background(), []string{"missing.txt"}); err == nil || !strings.Contains(err.Error(), "no citation recorded") {
		t.Fatalf("missing path: err=%v, want a refused cite", err)
	}
}
