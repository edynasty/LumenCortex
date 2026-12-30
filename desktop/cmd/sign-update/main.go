// sign-update adds an authenticated, platform-specific update descriptor to the
// existing Desktop release manifest. The signing key is read only from stdin.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: sign-update RELEASE_DIRECTORY < ED25519_PKCS8_PEM")
		os.Exit(2)
	}
	if err := sign(os.Args[1], os.Getenv("LCX_UPDATE_PUBLIC_KEY"), os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func sign(dir, expected string, input io.Reader) error {
	keyErr := errors.New("expected a PKCS#8 Ed25519 key matching the pinned public key")
	keyBytes, err := io.ReadAll(io.LimitReader(input, 4096))
	if err != nil {
		return keyErr
	}
	defer clear(keyBytes)
	block, _ := pem.Decode(keyBytes)
	if block == nil || block.Type != "PRIVATE KEY" {
		return keyErr
	}
	defer clear(block.Bytes)
	raw, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	key, ok := raw.(ed25519.PrivateKey)
	if err != nil || !ok || base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)) != expected {
		return keyErr
	}
	defer clear(key)
	file := filepath.Join(dir, "manifest.json")
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var m struct {
		Release               bool
		Version, Arch, GitTag string
		Artifacts             []struct {
			Name, SHA256 string
			Size         int64
		}
	}
	if json.Unmarshal(data, &m) != nil || !m.Release || m.GitTag != "desktop/v"+m.Version || (m.Arch != "arm64" && m.Arch != "universal") {
		return errors.New("invalid Desktop release")
	}
	changes, err := os.ReadFile(filepath.Join(dir, "changes.txt"))
	if err != nil {
		return err
	}
	changes = bytes.TrimSpace(changes)
	if len(changes) > 4096 {
		changes = changes[:4096]
	}
	for _, a := range m.Artifacts {
		if a.Name != "LumenCortex-Desktop-"+m.Version+"-macos-"+m.Arch+".zip" {
			continue
		}
		payload, err := json.Marshal(map[string]any{
			"version": m.Version, "platform": "darwin-" + m.Arch, "size": a.Size, "sha256": a.SHA256,
			"url":   "https://github.com/edynasty/LumenCortex/releases/download/desktop%2Fv" + m.Version + "/" + a.Name,
			"notes": strings.ToValidUTF8(string(changes), ""),
		})
		if err != nil {
			return err
		}
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(data, &doc); err != nil {
			return err
		}
		doc["update"], _ = json.Marshal(string(payload))
		doc["updateSignature"], _ = json.Marshal(ed25519.Sign(key, payload))
		out, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return err
		}
		return os.WriteFile(file, append(out, '\n'), 0644)
	}
	return errors.New("missing release ZIP")
}
