package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSignReleasePinsKeyAndPreservesManifest(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(file, []byte(`{"release":true,"arch":"universal","version":"1.2.0","gitTag":"desktop/v1.2.0","artifacts":[{"name":"LumenCortex-Desktop-1.2.0-macos-universal.zip","size":30,"sha256":"`+strings.Repeat("c", 64)+`"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "changes.txt"), []byte("One change"), 0600); err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := sign(dir, "different", bytes.NewReader(data)); err == nil {
		t.Fatal("signed with wrong key")
	}
	if err := sign(dir, base64.StdEncoding.EncodeToString(pub), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Update          string
		UpdateSignature []byte
		Release         bool
	}
	if err := json.Unmarshal(out, &doc); err != nil || !doc.Release || !ed25519.Verify(pub, []byte(doc.Update), doc.UpdateSignature) {
		t.Fatal("invalid signed manifest")
	}
	var fields struct {
		Version, URL, Notes, Platform, SHA256 string
		Size                                  int64
	}
	if json.Unmarshal([]byte(doc.Update), &fields) != nil || fields.Version != "1.2.0" || fields.Notes != "One change" || fields.Size != 30 || fields.Platform != "darwin-universal" || fields.SHA256 != strings.Repeat("c", 64) || !strings.HasSuffix(fields.URL, "/desktop%2Fv1.2.0/LumenCortex-Desktop-1.2.0-macos-universal.zip") {
		t.Fatal("published update does not match release artifacts")
	}
}
