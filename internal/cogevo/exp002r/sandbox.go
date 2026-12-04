package exp002r

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// ErrSandboxUnavailable is returned fail-closed when the OS kernel sandbox runtime cannot be enforced.
var ErrSandboxUnavailable = errors.New("macOS Seatbelt singleton launcher unavailable; refusing unsandboxed execution")

// SandboxConfig describes the OS-enforced isolation backend for Agent bash and external Verifier.
type SandboxInfo struct {
	Backend        string `json:"backend"`
	BinaryPath     string `json:"binaryPath"`
	NetworkBlocked bool   `json:"networkBlocked"`
	DefaultDeny    bool   `json:"defaultDeny"`
}

// CurrentSandboxInfo describes the configured backend. A successful per-job
// policy load and kernel exec notification are required separately at launch.
func CurrentSandboxInfo() (SandboxInfo, error) {
	binary, err := sandboxLauncherPath()
	if err != nil {
		return SandboxInfo{}, err
	}
	return SandboxInfo{
		Backend:        launchBackend,
		BinaryPath:     binary,
		NetworkBlocked: true,
		DefaultDeny:    true,
	}, nil
}

func resolveRealPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func quoteSeatbeltPath(p string) string {
	escaped := strings.ReplaceAll(p, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

const seatbeltCommonHeader = `(version 1)
(deny default)
(allow process-exec)
(deny process-fork)
(allow process-info* (target same-sandbox))
(allow signal (target same-sandbox))
(allow sysctl-read)
(allow file-read-metadata)
(allow file-map-executable
  (subpath "/bin")
  (subpath "/sbin")
  (subpath "/usr")
  (subpath "/System")
  (subpath "/Library/Frameworks/Python.framework")
  (subpath "/Library/Developer/CommandLineTools")
  (subpath "/Applications/Xcode.app/Contents")
  (literal "/Library/Preferences/com.apple.dt.Xcode.plist")
)
(allow file-read*
  (literal "/")
  (subpath "/bin")
  (subpath "/sbin")
  (subpath "/usr")
  (subpath "/System")
  (subpath "/Library/Frameworks/Python.framework")
  (subpath "/Library/Developer/CommandLineTools")
  (subpath "/Applications/Xcode.app/Contents")
  (literal "/Library/Preferences/com.apple.dt.Xcode.plist")
  (subpath "/private/etc")
  (subpath "/private/var/db/dyld")
  (literal "/dev/null")
  (literal "/dev/zero")
  (literal "/var")
  (literal "/private/var")
)
(allow file-write*
  (literal "/dev/null")
  (literal "/dev/zero")
)
`

// BuildAgentSeatbeltProfile generates a default-deny macOS Seatbelt profile for ONE arm's bash tool:
//   - Read+write ONLY inside the arm's own WorkspaceDir, ArmHomeDir, and ArmTmpDir;
//   - WorkspaceDir/.git is read-only (OPUS-FINAL-SNAPSHOT-01): no create, write, rename, unlink,
//     link or chmod of the .git entry or anything under it, so the agent cannot plant Git
//     configuration, hooks, alternates or links that host-side tooling might later consume;
//   - Zero read/list/write access to verifiers/, reference_patches/, sibling arms, proxy state, or host /Users;
//   - (deny network*) enforced at the OS kernel level (blocks external AND loopback sockets!).
func BuildAgentSeatbeltProfile(workspaceDir, armHomeDir, armTmpDir string) (string, error) {
	wsReal, err := resolveRealPath(workspaceDir)
	if err != nil {
		return "", fmt.Errorf("resolve sandbox workspaceDir: %w", err)
	}
	homeReal, err := resolveRealPath(armHomeDir)
	if err != nil {
		return "", fmt.Errorf("resolve sandbox armHomeDir: %w", err)
	}
	tmpReal, err := resolveRealPath(armTmpDir)
	if err != nil {
		return "", fmt.Errorf("resolve sandbox armTmpDir: %w", err)
	}
	var b strings.Builder
	b.WriteString(seatbeltCommonHeader)
	b.WriteString("(allow file-read* file-write*\n")
	b.WriteString("  (subpath " + quoteSeatbeltPath(wsReal) + ")\n")
	b.WriteString("  (subpath " + quoteSeatbeltPath(homeReal) + ")\n")
	b.WriteString("  (subpath " + quoteSeatbeltPath(tmpReal) + ")\n")
	b.WriteString(")\n")
	// Must follow the workspace allow: the last matching rule wins.
	b.WriteString("(deny file-write* (subpath " + quoteSeatbeltPath(filepath.Join(wsReal, ".git")) + "))\n")
	b.WriteString("(deny network*)\n")
	return b.String(), nil
}

// BuildVerifierSeatbeltProfile generates a separate default-deny macOS Seatbelt profile for external
// Verifier execution:
//   - Read-only access to the single target workspaceDir AND the single verifierScriptFile (literal);
//   - Write access ONLY to verifierTmpDir (NEVER mutates target workspace or host paths);
//   - Zero access to sibling arms, reference_patches/, proxy state, or host credentials;
//   - (deny network*) enforced at the OS kernel level!
func BuildVerifierSeatbeltProfile(workspaceDir, verifierScriptFile, verifierTmpDir string) (string, error) {
	wsReal, err := resolveRealPath(workspaceDir)
	if err != nil {
		return "", fmt.Errorf("resolve verifier workspaceDir: %w", err)
	}
	verReal, err := resolveRealPath(verifierScriptFile)
	if err != nil {
		return "", fmt.Errorf("resolve verifierScriptFile: %w", err)
	}
	tmpReal, err := resolveRealPath(verifierTmpDir)
	if err != nil {
		return "", fmt.Errorf("resolve verifierTmpDir: %w", err)
	}
	var b strings.Builder
	b.WriteString(seatbeltCommonHeader)
	b.WriteString("(allow file-read*\n")
	b.WriteString("  (subpath " + quoteSeatbeltPath(wsReal) + ")\n")
	b.WriteString("  (literal " + quoteSeatbeltPath(verReal) + ")\n")
	b.WriteString(")\n")
	b.WriteString("(allow file-read* file-write*\n")
	b.WriteString("  (subpath " + quoteSeatbeltPath(tmpReal) + ")\n")
	b.WriteString(")\n")
	b.WriteString("(deny network*)\n")
	return b.String(), nil
}
