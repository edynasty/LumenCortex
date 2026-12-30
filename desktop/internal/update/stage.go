package update

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const bundleName = "LumenCortex Desktop.app"
const bundleID = "com.wails.lumencortex-desktop"

var (
	errPermission = errors.New("permission")
	errBundle     = errors.New("bundle")
	errDownload   = errors.New("download")
	errChecksum   = errors.New("checksum")
)

type runCommand func(context.Context, string, ...string) ([]byte, error)

func run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

// Stage in a private sibling so the final two renames can never cross volumes.
// Probe the parent with an actual create, not just mode bits (ACLs, read-only DMGs).
func stagingDir(target string) (string, error) {
	if !filepath.IsAbs(target) || filepath.Base(target) != bundleName {
		return "", errUnsupported
	}
	current, err := os.Lstat(target)
	if err != nil || !current.IsDir() {
		return "", errBundle
	}
	parent := filepath.Dir(target)
	info, err := os.Stat(parent)
	if err != nil || info.Mode().Perm()&0222 == 0 {
		return "", errPermission
	}
	dir, err := os.MkdirTemp(parent, ".lcx-update-")
	if err != nil {
		return "", errPermission
	}
	return dir, nil
}

// The HTTP request owns cancellation during reads. The signed size bounds
// chunked responses too. Progress is coalesced to at most one event per percent.
func (f feed) download(ctx context.Context, r *release, dst *os.File, progress func(int64)) ([32]byte, error) {
	var digest [32]byte
	res, err := f.get(ctx, r.URL)
	if err != nil {
		return digest, err
	}
	defer res.Body.Close()
	if res.ContentLength >= 0 && res.ContentLength != r.Size {
		return digest, errDownload
	}
	h := sha256.New()
	out := io.MultiWriter(dst, h)
	body := io.LimitReader(res.Body, r.Size+1)
	buf := make([]byte, 128<<10)
	var total, last int64
	for {
		n, err := body.Read(buf)
		if n > 0 {
			total += int64(n)
			if total > r.Size {
				return digest, errDownload
			}
			if _, we := out.Write(buf[:n]); we != nil {
				return digest, errDownload
			}
			if percent := total * 100 / r.Size; percent > last {
				last = percent
				progress(total)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return digest, errDownload
		}
	}
	if total != r.Size {
		return digest, errDownload
	}
	h.Sum(digest[:0])
	return digest, nil
}

func (f feed) stage(ctx context.Context, target string, r *release, files bundleFiles, cmd runCommand, progress func(int64), verifying func()) (string, error) {
	dir, err := stagingDir(target)
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	archive, err := os.CreateTemp(dir, "archive-")
	if err != nil {
		return "", errPermission
	}
	// The archive needs no path once open. Only a verified bundle survives staging.
	defer archive.Close()
	if os.Remove(archive.Name()) != nil {
		return "", errPermission
	}
	digest, err := f.download(ctx, r, archive, progress)
	if err != nil {
		return "", err
	}
	verifying()
	if digest != r.digest {
		return "", errChecksum
	}
	if err := f.verify(r.signedUpdate); err != nil {
		return "", err
	}
	if err := files.extract(ctx, archive, r.Size, dir); err != nil {
		return "", errBundle
	}
	if err := verifyBundle(ctx, target, dir, r, cmd); err != nil {
		return "", err
	}
	keep = true
	return dir, nil
}

// An ad-hoc Apple signature alone does not identify the publisher. Keep each
// file's digest from the authenticated ZIP across the wait for user approval.
type bundleFiles map[string][sha256.Size]byte

func (files bundleFiles) extract(ctx context.Context, src io.ReaderAt, size int64, dir string) error {
	z, err := zip.NewReader(src, size)
	if err != nil || len(z.File) > 20000 {
		return errBundle
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var remaining uint64 = 2 << 30
	for _, entry := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := strings.TrimSuffix(entry.Name, "/")
		if !fs.ValidPath(name) || strings.Contains(name, `\`) {
			return errBundle
		}
		// ditto --sequesterRsrc includes AppleDouble metadata, never executable content.
		if name == "__MACOSX" || strings.HasPrefix(name, "__MACOSX/") {
			continue
		}
		if name != bundleName && !strings.HasPrefix(name, bundleName+"/") {
			return errBundle
		}
		if entry.Mode().IsDir() {
			if err := root.MkdirAll(name, 0755); err != nil {
				return err
			}
			continue
		}
		if !entry.Mode().IsRegular() || entry.UncompressedSize64 > remaining {
			return errBundle
		}
		remaining -= entry.UncompressedSize64
		if err := root.MkdirAll(filepath.Dir(name), 0755); err != nil {
			return err
		}
		if err := files.extractFile(ctx, root, entry); err != nil {
			return err
		}
	}
	return nil
}

func (files bundleFiles) extractFile(ctx context.Context, root *os.Root, entry *zip.File) error {
	r, err := entry.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := root.OpenFile(entry.Name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644|entry.Mode().Perm()&0111)
	if err != nil {
		return err
	}
	h := sha256.New()
	err = copyFile(ctx, io.MultiWriter(w, h), r)
	if err := errors.Join(err, w.Close()); err != nil {
		return err
	}
	files[entry.Name] = [sha256.Size]byte(h.Sum(nil))
	return nil
}

func copyFile(ctx context.Context, w io.Writer, r io.Reader) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := io.CopyN(w, r, 1<<20)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (files bundleFiles) verify(ctx context.Context, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	seen := 0
	err = fs.WalkDir(root.FS(), ".", func(name string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		want, ok := files[name]
		if !ok || !e.Type().IsRegular() {
			return errBundle
		}
		f, err := root.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		if copyFile(ctx, h, f) != nil || [sha256.Size]byte(h.Sum(nil)) != want {
			return errBundle
		}
		seen++
		return nil
	})
	if err != nil || seen != len(files) {
		return errBundle
	}
	return nil
}

func verifyBundle(ctx context.Context, current, dir string, r *release, cmd runCommand) error {
	bundle := filepath.Join(dir, bundleName)
	if _, err := cmd(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", bundle); err != nil {
		return errBundle
	}
	matches := func(app, field, expected string) bool {
		value, err := cmd(ctx, "/usr/bin/plutil", "-extract", field, "raw", "-o", "-", filepath.Join(app, "Contents", "Info.plist"))
		return err == nil && string(bytes.TrimSuffix(value, []byte("\n"))) == expected
	}
	if !matches(current, "CFBundleIdentifier", bundleID) || !matches(bundle, "CFBundleIdentifier", bundleID) ||
		!matches(bundle, "CFBundleExecutable", "LumenCortex") || !matches(bundle, "CFBundleShortVersionString", r.Version) || !matches(bundle, "CFBundleVersion", r.Version) {
		return errBundle
	}
	for _, name := range []string{"LumenCortex", "lcx"} {
		path := filepath.Join(bundle, "Contents", "MacOS", name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
			return errBundle
		}
		args := []string{path, "-verify_arch", "arm64"}
		if r.Platform == "darwin-universal" {
			args = append(args, "x86_64")
		}
		if _, err := cmd(ctx, "/usr/bin/lipo", args...); err != nil {
			return errBundle
		}
	}
	return nil
}
